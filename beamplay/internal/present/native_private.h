#ifndef BEAMPLAY_PRESENT_NATIVE_PRIVATE_H
#define BEAMPLAY_PRESENT_NATIVE_PRIVATE_H
#include "../gpu/priority.h"
#include "native.h"
#include "seat_pointer.h"
#include <SDL3/SDL.h>
#include <SDL3/SDL_vulkan.h>
#include <libplacebo/vulkan.h>
#include <libplacebo/log.h>
#include <libplacebo/dispatch.h>
#include <libplacebo/shaders/custom.h>
#include <pthread.h>
#include <stdatomic.h>
#include <wayland-client.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <limits.h>
#include <stdio.h>
#include <xf86drm.h>
#include <xf86drmMode.h>
#include <fcntl.h>
#include <unistd.h>
#include <sys/stat.h>
#include <sys/sysmacros.h>
#include <poll.h>
#include <errno.h>
#include <math.h>
#include <termios.h>
#include <sys/ioctl.h>
#include <linux/vt.h>
#include <linux/kd.h>
#include <signal.h>

struct bp_named_output {
    struct bp_display *owner;
    struct wl_output *proxy;
    uint32_t global;
    char name[256];
    int transform, width, height, refresh;
};

// Feedback ring between whichever thread dispatches (the RT render thread
// after takeover) and the input thread's 1 ms drain. It must cover the
// longest input-thread stall we tolerate, not just BP_MAX_REQUESTS: 64
// refreshes is ~267 ms at 240 Hz. Overflow still fails timing for good.
#define BP_FEEDBACK_RING 64
// Forwarded key/mouse events (control socket): filled by bp_display_poll,
// drained by the same input thread right after; never touched by render.
struct bp_input_ring {
    int forward, count;
    uint32_t dropped;
    bp_input_event ev[BP_INPUT_RING];
};
// Raw non-repeated keys are separate from UI forwarding: connect/disconnect
// in the same poll must not lose plain bindings, and a plain burst has no
// action-bit accumulator's fixed upper bound. Growth happens only on input.
struct bp_key_ring {
    int count, capacity;
    bp_key_event ev[BP_INPUT_RING], *extra;
};

// freed_* describe the feedback that last completed this slot; wake_* copy them
// at begin so the slot's next present reports what woke the refresh it carries.
struct bp_wake {
    int64_t scanout_ns, dispatch_ns;
    uint64_t present_id;
    int by_render;
};
struct bp_request {
    struct bp_display *owner;
    struct wl_proxy *proxy;
    uint64_t id;
    int64_t submit_ns, submit_return_ns, present_call_ns;
    int sync_count, sync_verified, sync_refused;
    uint32_t unknown_output_id;
    char output_reason[384];
    struct bp_wake freed, wake;
    int64_t begin_ns, present_return_ns, swap_return_ns;
    uint64_t snapshot_present_id;
    // Direct display (native_kms.h): there is no Wayland proxy, so proxy holds
    // the slot's own address while the present is in flight and is never
    // destroyed. kms_presented: vkQueuePresentKHR returned, the id is waitable.
    int kms_presented;
    VkSwapchainKHR kms_chain;
};
struct bp_display {
    struct bp_seat_pointer *pointer;
    SDL_Window *window;
    SDL_DisplayID target_output;
    pl_log log;
    pl_vk_inst instance;
    pl_vulkan vk;
    bp_gpu_priority_result priority;
    pl_swapchain swapchain;
    pl_dispatch overlay;
    double nominal_hz;
    pthread_mutex_t feedback_lock;
    atomic_uint_fast64_t pixel_size;
    atomic_bool geometry_started;
    int swap_width, swap_height;
    VkSurfaceKHR surface;
    struct wl_display *wayland;
    struct wl_surface *wl_surface;
    struct wl_output *sdl_output;
    struct wl_event_queue *queue;
    struct wl_registry *registry;
    struct wl_proxy *presentation;
    atomic_uint clock_id;
    struct bp_request requests[BP_MAX_REQUESTS];
    int nreq;
    struct bp_request *frame_request;
    uint64_t next_present_id;
    pl_tex frame_texture;
    atomic_bool closing;
    bp_feedback feedback[BP_FEEDBACK_RING];
    uint32_t read, write;
    atomic_int overflow;
    int frame_started;
    int output_width, output_height;
    char properties_reason[192], output_name[256], drm_reason[192];
    struct bp_named_output outputs[32];
    int output_count;
    atomic_uint output_generation;
    int window_shown;
    int64_t pixel_change_ns;
    struct bp_input_ring input;
    struct bp_key_ring keys;
    // Input-thread diagnostic events; independent of control forwarding.
    bp_window_event window_events[BP_WINDOW_EVENTS];
    int window_event_count;
    uint64_t window_events_dropped;
    // Fullscreen <-> window switch (control socket). windowed is set by the
    // input thread from the first switch out of fullscreen until the window is
    // back at home_pixels (its fullscreen pixel size) and has held it for
    // BP_MODE_SETTLE_NS; while set, pixel-size changes are expected (not an
    // output change) and the render thread may resize the swapchain.
    // fullscreen/restoring/home_pixels: input thread only. home_width/height:
    // render thread only (the first swapchain size, always a valid resize
    // target, so a return to fullscreen never needs the windowed flag).
    atomic_int windowed;
    int fullscreen, restoring;
    uint64_t home_pixels;
    int home_width, home_height;
    const struct bp_window_ops *ops;
    // Direct-to-display backend (native_kms.h): no window, no compositor.
    int kms;
    struct bp_kms *k;
};

// The SDL window calls the display check and the fullscreen <-> window
// switch make (input thread). bp_test_window_switch records them instead.
struct bp_window_ops {
    void (*pump)(void);
    bool (*set_resizable)(SDL_Window *, bool);
    bool (*set_size)(SDL_Window *, int, int);
    bool (*set_position)(SDL_Window *, int, int);
    bool (*set_mode)(SDL_Window *, const SDL_DisplayMode *);
    bool (*set_fullscreen)(SDL_Window *, bool);
    SDL_DisplayID (*display)(SDL_Window *);
};

struct bp_queue_entry {
    atomic_bool active;
    VkDevice device;
    _Atomic(VkQueue) queue;
    PFN_vkQueueSubmit submit;
    PFN_vkQueueSubmit2 submit2;
    PFN_vkQueueSubmit2KHR submit2khr;
    PFN_vkQueuePresentKHR present;
};

// Only a standalone Esc expires. Once a sequence starts, consume it through
// its terminator even across long stalls; never reinterpret its tail as input.
// parameters counts stored bytes; 4 means invalid/too long until the final.
struct bp_tty_parser {
    int state, parameters;
    unsigned char parameter[3];
    int64_t escape_ns;
};
struct bp_kms {
    // feedback_lock guards swapchain, waiting, stop and the request slots.
    VkSwapchainKHR swapchain;
    int waiting, stop;
    PFN_vkWaitForPresentKHR wait;
    pthread_t thread;
    int thread_started;
    pthread_cond_t work, slot, idle;
    // Feedback thread only.
    int drm_fd, attach_tries, attach_abandoned;
    uint32_t connector, crtc;
    uint64_t last_seq;
    uint32_t refresh_ns;
    uint64_t presents, skipped, dropped, timeouts, attribution_suspect;
    atomic_int sequence_failed;
    // Input thread only.
    int tty, tty_raw, vt_held;
    struct termios saved;
    struct vt_mode saved_vt;
    struct bp_tty_parser parser;
};

// Helpers used by both startup and the synthetic fixtures.
// SDL modes may be in logical points; density is the API's pixels conversion.
static inline int physical_mode_pixels(int logical, float density) {
    double pixels = (double)logical * density;
    return logical > 0 && density > 0 && pixels <= 65535 ? (int)(pixels + 0.5) : 0;
}

static inline void input_summary(const struct bp_input_ring *r, FILE *out) {
    if (r->dropped)
        fprintf(out, "event=input_drops count=%u\n", r->dropped);
}

// A feedback slot stays occupied until this present is shown or discarded.
// Keep the usual GPU submission depth for short queues. Extra swapchain
// images (including any the driver requires) can stay idle.
static inline int swapchain_depth(int queue) {
    if (queue < 3) {
        fprintf(stderr, "event=present_queue feedback_slots=%d gpu_submission_depth=3\n", queue);
        return 3;
    }
    return queue;
}

// Package-internal symbols shared by the native C files.
#define BP_PRIVATE __attribute__((visibility("hidden")))
BP_PRIVATE void retire_queues(VkDevice device);
extern BP_PRIVATE const struct wl_registry_listener registry_listener;
extern BP_PRIVATE const struct bp_window_ops sdl_window_ops;
extern BP_PRIVATE bp_display *kms_owner;
BP_PRIVATE VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL native_instance_proc(VkInstance, const char *);
BP_PRIVATE void *kms_feedback_thread(void *);
BP_PRIVATE void display_log(void *, enum pl_log_level, const char *);
BP_PRIVATE int publish_pixel_size(bp_display *, int, int);
BP_PRIVATE void kms_stop(bp_display *d);
BP_PRIVATE void kms_free(bp_display *d);

#endif
