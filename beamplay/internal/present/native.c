// Presentation file map
// native.c owns the render thread's Vulkan hooks, request slots, submit,
// feedback wait and on-screen text. Hooks run on the caller's thread.
// Wayland listeners run on input at startup, then on input or render under the feedback lock.
// The input thread polls SDL, forwards input, drains feedback and changes modes.
// native_kms.h is included here for direct-mode render hooks, the feedback
// worker and input-thread terminal reads. Fixture headers are test entry points.
// native_window.c opens and closes displays on the input/owner thread.
// native_kms_lifetime.c takes and returns the console on the input/owner thread,
// including pointer setup. seat_pointer.c supplies pointer events during poll.
// native_drm.c holds the optional sequence probe (its own sampler) and thread
// priority helpers (each worker sets its own). native_private.h shares state.
// This backend is compiled only. Never invoke it in automated/headless tests.
#include "native_private.h"

// Wire descriptions for the stable wp_presentation protocol. Keeping the
// three messages here avoids a generated-header build step or Qt dependency.
static const struct wl_interface bp_wp_feedback_interface;
static const struct wl_interface *feedback_types[] = {&wl_surface_interface,
                                                      &bp_wp_feedback_interface};
static const struct wl_message presentation_requests[] = {{"destroy", "", NULL},
                                                          {"feedback", "on", feedback_types}};
static const struct wl_message presentation_events[] = {{"clock_id", "u", NULL}};
static const struct wl_interface bp_wp_presentation_interface = {
    "wp_presentation", 2, 2, presentation_requests, 1, presentation_events};
static const struct wl_interface *output_types[] = {&wl_output_interface};
static const struct wl_message feedback_events[] = {
    {"sync_output", "o", output_types}, {"presented", "uuuuuuu", NULL}, {"discarded", "", NULL}};
static const struct wl_interface bp_wp_feedback_interface = {
    "wp_presentation_feedback", 2, 0, NULL, 3, feedback_events};

// Defined in native_kms.h, included at the end of this file.
static PFN_vkVoidFunction kms_hook_proc(const char *name);
static const VkPresentInfoKHR *kms_present_info(bp_display *d, const VkPresentInfoKHR *info,
                                                VkPresentInfoKHR *copy, VkPresentIdKHR *pid,
                                                uint64_t *id);
static void kms_presented(bp_display *d, VkResult result);
static int kms_poll_keys(bp_display *d, int keys);
static int kms_wait_feedback(bp_display *d, int timeout_us);
static int kms_timing_ready(bp_display *d);

const struct bp_window_ops sdl_window_ops = {
    SDL_PumpEvents,         SDL_SetWindowResizable,      SDL_SetWindowSize,
    SDL_SetWindowPosition,  SDL_SetWindowFullscreenMode, SDL_SetWindowFullscreen,
    SDL_GetDisplayForWindow};

#define BP_MODE_SETTLE_NS 250000000
// True only on the render thread while inside bp_display_wait_feedback.
static _Thread_local int render_dispatching;
#include "native_queues.h"

static int64_t monotonic_ns(void);

// SDL/input owns updates; R observes the whole pixel pair atomically. Logical
// window points must never be mistaken for pixels on a scaled Wayland output.
int publish_pixel_size(bp_display *d, int width, int height) {
    uint64_t size = ((uint64_t)(uint32_t)width << 32) | (uint32_t)height;
    uint64_t old = atomic_exchange(&d->pixel_size, size);
    if (old != size)
        d->pixel_change_ns = monotonic_ns();
    return old && old != size && atomic_load(&d->geometry_started);
}
// Input thread: a pixel-size change is an output change (Events bit 16,
// player exits) unless it comes from our own fullscreen <-> window switch.

static int pixel_change_flags(bp_display *d, int width, int height) {
    return publish_pixel_size(d, width, height) && !atomic_load(&d->windowed);
}
// Input thread: a return to fullscreen ends once the window is on the beam
// output again (on_target) and its pixels are back at the fullscreen size
// and have held it for BP_MODE_SETTLE_NS; from then on a pixel or display
// change counts as an output change again.
static void mode_settle_at(bp_display *d, int64_t now, int on_target) {
    if (!d->restoring || !on_target)
        return;
    if (atomic_load(&d->pixel_size) == d->home_pixels && now >= d->pixel_change_ns &&
        now - d->pixel_change_ns >= BP_MODE_SETTLE_NS) {
        d->restoring = 0;
        atomic_store(&d->windowed, 0);
    }
}
// SDL names the display a window touched last. With fractional scaling a
// fullscreen window can reach a fraction of a pixel into the monitor beside or
// below (2160 rows at 1.45 are 1489.66, rounded up to 1490), and SDL then
// names that one though the window is where it was asked to be. So another
// display's name is believed unless the window has exactly the beam output's
// pixels, that display has different ones, and the two share an edge.
struct bp_display_area {
    SDL_Rect bounds;
    int width, height; // physical pixels
};
static int near_px(int a, int b) {
    return abs(a - b) <= 2;
}
static int only_touches(const struct bp_display_area *home, const struct bp_display_area *other,
                        int width, int height) {
    if (!near_px(width, home->width) || !near_px(height, home->height) ||
        (near_px(other->width, home->width) && near_px(other->height, home->height)))
        return 0;
    const SDL_Rect *a = &home->bounds, *b = &other->bounds;
    return a->x <= b->x + b->w + 1 && b->x <= a->x + a->w + 1 && a->y <= b->y + b->h + 1 &&
           b->y <= a->y + a->h + 1;
}
static int display_area(SDL_DisplayID id, struct bp_display_area *out) {
    const SDL_DisplayMode *mode = SDL_GetDesktopDisplayMode(id);
    if (!mode || !SDL_GetDisplayBounds(id, &out->bounds))
        return 0;
    out->width = (int)lroundf((float)mode->w * mode->pixel_density);
    out->height = (int)lroundf((float)mode->h * mode->pixel_density);
    return 1;
}
static SDL_DisplayID window_display(bp_display *d) {
    SDL_DisplayID actual = d->ops->display(d->window);
    if (actual == d->target_output || !d->fullscreen)
        return actual;
    struct bp_display_area home, other;
    uint64_t pixels = atomic_load(&d->pixel_size);
    if (display_area(d->target_output, &home) && display_area(actual, &other) &&
        only_touches(&home, &other, (int)(pixels >> 32), (int)(uint32_t)pixels))
        return d->target_output;
    return actual;
}
// Input thread: the window must stay on the beam output (Events bit 16, the
// player exits), except while it is out of fullscreen (windowed, until a
// return settled): Wayland clients cannot place windows, KWin puts a normal
// window where it likes (often the monitor with focus), and the beam is off.
static int display_check(bp_display *d, int keys, const char *what) {
    SDL_DisplayID actual = window_display(d);
    if (actual != d->target_output && !atomic_load(&d->windowed)) {
        keys |= 16;
        snprintf(d->properties_reason, sizeof(d->properties_reason), "%s: expected %u, actual %u",
                 what, d->target_output, actual);
    }
    return keys;
}
// Render thread: may the swapchain follow the window to pw x ph? Only while
// windowed, or back to the fullscreen size; otherwise restart to re-probe.
static int resize_allowed(bp_display *d, int pw, int ph) {
    return atomic_load(&d->windowed) || (pw == d->home_width && ph == d->home_height);
}
static _Thread_local bp_display *active_frame_owner;

static int64_t monotonic_ns(void) {
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t))
        return 0;
    return (int64_t)t.tv_sec * 1000000000 + t.tv_nsec;
}

static void record_submit(int64_t when, int returned) {
    bp_display *d = active_frame_owner;
    if (!d || !d->frame_request)
        return;
    pthread_mutex_lock(&d->feedback_lock);
    struct bp_request *r = d->frame_request;
    if (returned) {
        if (!r->submit_return_ns)
            r->submit_return_ns = when;
    } else if (!r->submit_ns)
        r->submit_ns = when;
    pthread_mutex_unlock(&d->feedback_lock);
}
static VKAPI_ATTR VkResult VKAPI_CALL native_submit(VkQueue queue, uint32_t count,
                                                    const VkSubmitInfo *info, VkFence fence) {
    struct bp_queue_entry *q = queue_entry(queue);
    if (!q || !q->submit)
        return VK_ERROR_INITIALIZATION_FAILED;
    record_submit(monotonic_ns(), 0);
    VkResult result = q->submit(queue, count, info, fence);
    record_submit(monotonic_ns(), 1);
    return result;
}
static VKAPI_ATTR VkResult VKAPI_CALL native_submit2(VkQueue queue, uint32_t count,
                                                     const VkSubmitInfo2 *info, VkFence fence) {
    struct bp_queue_entry *q = queue_entry(queue);
    if (!q || !q->submit2)
        return VK_ERROR_INITIALIZATION_FAILED;
    record_submit(monotonic_ns(), 0);
    VkResult result = q->submit2(queue, count, info, fence);
    record_submit(monotonic_ns(), 1);
    return result;
}
static VKAPI_ATTR VkResult VKAPI_CALL native_submit2khr(VkQueue queue, uint32_t count,
                                                        const VkSubmitInfo2 *info, VkFence fence) {
    struct bp_queue_entry *q = queue_entry(queue);
    if (!q || !q->submit2khr)
        return VK_ERROR_INITIALIZATION_FAILED;
    record_submit(monotonic_ns(), 0);
    VkResult result = q->submit2khr(queue, count, info, fence);
    record_submit(monotonic_ns(), 1);
    return result;
}
static VkResult present_request(bp_display *d);
static VKAPI_ATTR VkResult VKAPI_CALL native_present(VkQueue queue, const VkPresentInfoKHR *info) {
    struct bp_queue_entry *q = queue_entry(queue);
    if (!q || !q->present)
        return VK_ERROR_INITIALIZATION_FAILED;
    // Acquired images have reset WSI presentation fences. Closing or optional
    // feedback failure must still forward the real call that retires those fences.
    bp_display *d = active_frame_owner;
    if (d && !atomic_load(&d->closing) && present_request(d) != VK_SUCCESS)
        atomic_store(&d->overflow, 1);
    VkPresentInfoKHR with_id;
    VkPresentIdKHR present_id;
    uint64_t id;
    if (d && d->kms)
        info = kms_present_info(d, info, &with_id, &present_id, &id);
    VkResult result = q->present(queue, info);
    if (d) {
        int64_t now = monotonic_ns();
        pthread_mutex_lock(&d->feedback_lock);
        if (d->frame_request && !d->frame_request->present_return_ns)
            d->frame_request->present_return_ns = now;
        pthread_mutex_unlock(&d->feedback_lock);
    }
    if (d && d->kms)
        kms_presented(d, result);
    return result;
}
static VKAPI_ATTR void VKAPI_CALL native_get_queue(VkDevice device, uint32_t family, uint32_t index,
                                                   VkQueue *out) {
    vkGetDeviceQueue(device, family, index, out);
    register_queue(device, *out);
}
// libplacebo gets its queues this way since 7.387.
static VKAPI_ATTR void VKAPI_CALL native_get_queue2(VkDevice device, const VkDeviceQueueInfo2 *info,
                                                    VkQueue *out) {
    vkGetDeviceQueue2(device, info, out);
    register_queue(device, *out);
}
static PFN_vkVoidFunction hook_proc(const char *name, PFN_vkVoidFunction original) {
    if (!original)
        return NULL;
    PFN_vkVoidFunction kms = kms_hook_proc(name);
    if (kms)
        return kms;
    if (!strcmp(name, "vkGetDeviceQueue"))
        return (PFN_vkVoidFunction)native_get_queue;
    if (!strcmp(name, "vkGetDeviceQueue2"))
        return (PFN_vkVoidFunction)native_get_queue2;
    if (!strcmp(name, "vkQueueSubmit"))
        return (PFN_vkVoidFunction)native_submit;
    if (!strcmp(name, "vkQueueSubmit2"))
        return (PFN_vkVoidFunction)native_submit2;
    if (!strcmp(name, "vkQueueSubmit2KHR"))
        return (PFN_vkVoidFunction)native_submit2khr;
    if (!strcmp(name, "vkQueuePresentKHR"))
        return (PFN_vkVoidFunction)native_present;
    return original;
}
static VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL native_device_proc(VkDevice device,
                                                                   const char *name) {
    return hook_proc(name, vkGetDeviceProcAddr(device, name));
}
extern VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL native_instance_proc(VkInstance instance,
                                                                     const char *name) {
    PFN_vkVoidFunction original =
        bp_vulkan_priority_proc(name, vkGetInstanceProcAddr(instance, name));
    if (original && !strcmp(name, "vkGetDeviceProcAddr"))
        return (PFN_vkVoidFunction)native_device_proc;
    return hook_proc(name, original);
}
static void push_feedback(bp_display *d, bp_feedback f) {
    // Caller holds the short feedback mutex, never a GPU acquisition mutex.
    if (d->write - d->read >= BP_FEEDBACK_RING) {
        atomic_store(&d->overflow, 1);
        return;
    }
    d->feedback[d->write % BP_FEEDBACK_RING] = f;
    d->write++;
}
static _Thread_local int fake_output_proxies;
static uint32_t output_proxy_id(struct wl_output *output) {
    return output ? (fake_output_proxies ? (uint32_t)(uintptr_t)output
                                         : wl_proxy_get_id((struct wl_proxy *)output))
                  : 0;
}
static void wake_fields(bp_feedback *f, const struct bp_request *r) {
    f->wake_scanout_ns = r->wake.scanout_ns;
    f->wake_dispatch_ns = r->wake.dispatch_ns;
    f->wake_present_id = r->wake.present_id;
    f->wake_by_render = r->wake.by_render;
    f->begin_ns = r->begin_ns;
    f->present_return_ns = r->present_return_ns;
    f->swap_return_ns = r->swap_return_ns;
    f->snapshot_present_id = r->snapshot_present_id;
}
static void sync_output(void *data, struct wl_proxy *proxy, struct wl_output *output) {
    (void)proxy;
    struct bp_request *r = data;
    bp_display *d = r->owner;
    pthread_mutex_lock(&d->feedback_lock);
    r->sync_count++;
    int found = 0, names = 0;
    for (int i = 0; i < d->output_count; i++) {
        struct bp_named_output *o = &d->outputs[i];
        if (!strcmp(o->name, d->output_name)) {
            names++;
            if ((o->proxy == output || d->sdl_output == output) &&
                o->transform == WL_OUTPUT_TRANSFORM_NORMAL && o->width == d->output_width &&
                o->height == d->output_height)
                found++;
        }
    }
    // presentation-time sync_output emits every bound instance of the same
    // output global (protocol lines 123-132). Own and SDL proxies are aliases;
    // one foreign identity poisons the entire request, regardless of order.
    if (found != 1 || names != 1)
        r->sync_refused = 1;
    r->sync_verified = r->sync_count > 0 && !r->sync_refused;
    if (found != 1 && !r->unknown_output_id)
        r->unknown_output_id = output_proxy_id(output);
    struct bp_named_output *own = NULL;
    for (int i = 0; i < d->output_count; i++)
        if (!strcmp(d->outputs[i].name, d->output_name)) {
            own = &d->outputs[i];
            break;
        }
    snprintf(
        r->output_reason, sizeof(r->output_reason),
        "sync_count=%d found=%d names=%d refused=%d event_id=%u unknown_id=%u SDL_id=%u own_id=%u own_name=%s own_mode=%dx%d transform=%d target=%s target_mode=%dx%d",
        r->sync_count, found, names, r->sync_refused, output_proxy_id(output), r->unknown_output_id,
        output_proxy_id(d->sdl_output), own ? output_proxy_id(own->proxy) : 0,
        own ? own->name : "absent", own ? own->width : 0, own ? own->height : 0,
        own ? own->transform : -1, d->output_name, d->output_width, d->output_height);
    pthread_mutex_unlock(&d->feedback_lock);
}
static void presented(void *data, struct wl_proxy *proxy, uint32_t shi, uint32_t slo, uint32_t nsec,
                      uint32_t refresh, uint32_t mhi, uint32_t mlo, uint32_t flags) {
    struct bp_request *r = data;
    bp_display *d = r->owner;
    pthread_mutex_lock(&d->feedback_lock);
    uint64_t seconds = ((uint64_t)shi << 32) | slo;
    bp_feedback f = {.msc = ((uint64_t)mhi << 32) | mlo,
                     .refresh = refresh,
                     .hardware = (flags & 2) && atomic_load(&d->clock_id) == CLOCK_MONOTONIC,
                     .vsync = (flags & 1) != 0,
                     .output_verified = r->sync_verified,
                     .output_generation = atomic_load(&d->output_generation),
                     .present_id = r->id,
                     .submit_ns = r->submit_ns,
                     .submit_return_ns = r->submit_return_ns,
                     .present_call_ns = r->present_call_ns};
    wake_fields(&f, r);
    SDL_strlcpy(f.output_reason,
                r->output_reason[0] ? r->output_reason : "sync_count=0: no output identity events",
                sizeof(f.output_reason));
    if (nsec >= 1000000000 || seconds > (uint64_t)INT64_MAX / 1000000000 ||
        seconds * 1000000000 + nsec > INT64_MAX) {
        atomic_store(&d->overflow, 1);
        r->freed = (struct bp_wake){
            .present_id = r->id, .dispatch_ns = monotonic_ns(), .by_render = render_dispatching};
    } else {
        f.ns = (int64_t)(seconds * 1000000000 + nsec);
        push_feedback(d, f);
        // Scanout ns is comparable with our clock only on a CLOCK_MONOTONIC presentation clock.
        r->freed =
            (struct bp_wake){.scanout_ns = atomic_load(&d->clock_id) == CLOCK_MONOTONIC ? f.ns : 0,
                             .dispatch_ns = monotonic_ns(),
                             .present_id = r->id,
                             .by_render = render_dispatching};
    }
    wl_proxy_destroy(proxy);
    r->proxy = NULL;
    pthread_mutex_unlock(&d->feedback_lock);
}
static void discarded(void *data, struct wl_proxy *proxy) {
    struct bp_request *r = data;
    pthread_mutex_lock(&r->owner->feedback_lock);
    bp_feedback f = {.discarded = 1,
                     .present_id = r->id,
                     .submit_ns = r->submit_ns,
                     .submit_return_ns = r->submit_return_ns,
                     .present_call_ns = r->present_call_ns};
    wake_fields(&f, r);
    push_feedback(r->owner, f);
    // A discarded commit has no scanout time; the slot's next wake is unmeasurable.
    r->freed = (struct bp_wake){
        .dispatch_ns = monotonic_ns(), .present_id = r->id, .by_render = render_dispatching};
    wl_proxy_destroy(proxy);
    r->proxy = NULL;
    pthread_mutex_unlock(&r->owner->feedback_lock);
}
static const void *feedback_listener[] = {sync_output, presented, discarded};
static VkResult present_request(bp_display *d) {
    pthread_mutex_lock(&d->feedback_lock);
    struct bp_request *r = d->frame_request;
    if (!r || r->proxy) {
        pthread_mutex_unlock(&d->feedback_lock);
        return VK_ERROR_INITIALIZATION_FAILED;
    }
    r->present_call_ns = monotonic_ns();
    if (d->kms)
        r->proxy = (struct wl_proxy *)r; // in flight until the feedback thread sees the flip
    else if (d->presentation) {
        r->proxy =
            wl_proxy_marshal_flags(d->presentation, 1, &bp_wp_feedback_interface,
                                   wl_proxy_get_version(d->presentation), 0, d->wl_surface, NULL);
        if (!r->proxy) {
            pthread_mutex_unlock(&d->feedback_lock);
            return VK_ERROR_INITIALIZATION_FAILED;
        }
        wl_proxy_set_queue(r->proxy, d->queue);
        wl_proxy_add_listener(r->proxy, (void (**)(void))feedback_listener, r);
        wl_display_flush(d->wayland);
    }
    pthread_mutex_unlock(&d->feedback_lock);
    return VK_SUCCESS;
}
static void clock_id(void *data, struct wl_proxy *proxy, uint32_t id) {
    (void)proxy;
    atomic_store(&((bp_display *)data)->clock_id, id);
}
static const void *presentation_listener[] = {clock_id};
static void diagnostic_geometry(void *p, struct wl_output *o, int32_t x, int32_t y, int32_t pw,
                                int32_t ph, int32_t sub, const char *make, const char *model,
                                int32_t transform) {
    (void)o;
    (void)x;
    (void)y;
    (void)pw;
    (void)ph;
    (void)sub;
    (void)make;
    (void)model;
    struct bp_named_output *n = p;
    if (n->transform != transform)
        atomic_fetch_add(&n->owner->output_generation, 1);
    n->transform = transform;
}
static void diagnostic_mode(void *p, struct wl_output *o, uint32_t flags, int32_t w, int32_t h,
                            int32_t hz) {
    (void)o;
    struct bp_named_output *n = p;
    if (flags & WL_OUTPUT_MODE_CURRENT) {
        if (n->width && (n->width != w || n->height != h || n->refresh != hz))
            atomic_fetch_add(&n->owner->output_generation, 1);
        n->width = w;
        n->height = h;
        n->refresh = hz;
    }
}
static void diagnostic_done(void *p, struct wl_output *o) {
    (void)p;
    (void)o;
}
static void diagnostic_scale(void *p, struct wl_output *o, int32_t scale) {
    (void)p;
    (void)o;
    (void)scale;
}
static void diagnostic_name(void *p, struct wl_output *o, const char *name) {
    (void)o;
    struct bp_named_output *n = p;
    if (n->name[0] && strcmp(n->name, name))
        atomic_fetch_add(&n->owner->output_generation, 1);
    SDL_strlcpy(n->name, name, 256);
}
static void diagnostic_description(void *p, struct wl_output *o, const char *name) {
    (void)p;
    (void)o;
    (void)name;
}
static const struct wl_output_listener diagnostic_output_listener = {
    diagnostic_geometry, diagnostic_mode, diagnostic_done,
    diagnostic_scale,    diagnostic_name, diagnostic_description};
static void registry_global(void *data, struct wl_registry *registry, uint32_t name,
                            const char *interface, uint32_t version) {
    bp_display *d = data;
    if (!strcmp(interface, "wl_output") && version >= 4 && d->output_count < 32) {
        struct bp_named_output *o = &d->outputs[d->output_count++];
        o->owner = d;
        o->global = name;
        o->proxy = wl_registry_bind(registry, name, &wl_output_interface, 4);
        wl_proxy_set_queue((struct wl_proxy *)o->proxy, d->queue);
        wl_output_add_listener(o->proxy, &diagnostic_output_listener, o);
        return;
    }
    if (strcmp(interface, "wp_presentation") || d->presentation)
        return;
    d->presentation =
        wl_registry_bind(registry, name, &bp_wp_presentation_interface, version < 2 ? version : 2);
    wl_proxy_set_queue(d->presentation, d->queue);
    wl_proxy_add_listener(d->presentation, (void (**)(void))presentation_listener, d);
}
static void registry_remove(void *data, struct wl_registry *registry, uint32_t name) {
    (void)registry;
    bp_display *d = data;
    for (int i = 0; i < d->output_count; i++)
        if (d->outputs[i].global == name) {
            d->outputs[i].name[0] = 0;
            atomic_fetch_add(&d->output_generation, 1);
        }
}
const struct wl_registry_listener registry_listener = {registry_global, registry_remove};

int bp_display_show(bp_display *d) {
    atomic_store(&d->closing, false);
    if (d->kms) {
        d->pixel_change_ns = monotonic_ns();
        return 1;
    }
    if (!SDL_ShowWindow(d->window))
        return 0;
    SDL_PumpEvents();
    int width, height;
    SDL_GetWindowSizeInPixels(d->window, &width, &height);
    publish_pixel_size(d, width, height);
    d->pixel_change_ns = monotonic_ns();
    return 1;
}
int bp_display_hide(bp_display *d) {
    atomic_store(&d->closing, true);
    return d->kms ? 1 : SDL_HideWindow(d->window);
}
void bp_display_logical_size(bp_display *d, int *w, int *h) {
    if (d && d->window)
        SDL_GetWindowSize(d->window, w, h);
    else if (d && d->kms) {
        *w = d->output_width;
        *h = d->output_height;
    }
}
double bp_display_nominal_hz(bp_display *d) {
    return d->nominal_hz;
}
// input_push records one key-down or mouse event while forwarding is on;
// consecutive motion collapses into one entry. A full ring drops (counted).
static void input_push(struct bp_input_ring *r, const SDL_Event *e) {
    if (!r->forward)
        return;
    bp_input_event v;
    memset(&v, 0, sizeof v);
    switch (e->type) {
    case SDL_EVENT_KEY_DOWN: {
        v.kind = BP_INPUT_KEY;
        v.key = (int)e->key.key;
        v.repeat = e->key.repeat ? 1 : 0;
        SDL_Keymod m = e->key.mod;
        v.mods = ((m & SDL_KMOD_SHIFT) ? 1 : 0) | ((m & SDL_KMOD_CTRL) ? 2 : 0) |
                 ((m & SDL_KMOD_ALT) ? 4 : 0) | ((m & SDL_KMOD_GUI) ? 8 : 0);
        const char *name = SDL_GetKeyName(e->key.key);
        SDL_strlcpy(v.name, name ? name : "", sizeof v.name);
        break;
    }
    case SDL_EVENT_MOUSE_MOTION:
        if (r->count > 0 && r->ev[r->count - 1].kind == BP_INPUT_MOVE) {
            bp_input_event *p = &r->ev[r->count - 1];
            p->x = e->motion.x;
            p->y = e->motion.y;
            p->dx += e->motion.xrel;
            p->dy += e->motion.yrel;
            return;
        }
        v.kind = BP_INPUT_MOVE;
        v.x = e->motion.x;
        v.y = e->motion.y;
        v.dx = e->motion.xrel;
        v.dy = e->motion.yrel;
        break;
    case SDL_EVENT_MOUSE_BUTTON_DOWN:
    case SDL_EVENT_MOUSE_BUTTON_UP:
        v.kind = e->type == SDL_EVENT_MOUSE_BUTTON_DOWN ? BP_INPUT_DOWN : BP_INPUT_UP;
        v.button = e->button.button;
        v.x = e->button.x;
        v.y = e->button.y;
        v.timestamp_ns = e->button.timestamp;
        break;
    case SDL_EVENT_MOUSE_WHEEL: {
        float flip = e->wheel.direction == SDL_MOUSEWHEEL_FLIPPED ? -1.f : 1.f;
        v.kind = BP_INPUT_WHEEL;
        v.x = e->wheel.mouse_x;
        v.y = e->wheel.mouse_y;
        v.dx = e->wheel.x * flip;
        v.dy = e->wheel.y * flip;
        break;
    }
    case SDL_EVENT_WINDOW_MOUSE_LEAVE:
        v.kind = BP_INPUT_LEAVE;
        break;
    default:
        return;
    }
    if (r->count >= BP_INPUT_RING) {
        r->dropped++;
        return;
    }
    r->ev[r->count++] = v;
}
void bp_display_set_forward(bp_display *d, int on) {
    d->input.forward = on;
    d->input.count = 0;
}
int bp_display_input(bp_display *d, bp_input_event *out, int max) {
    int n = d->input.count < max ? d->input.count : max;
    if (n > 0)
        memcpy(out, d->input.ev, (size_t)n * sizeof *out);
    if (n < d->input.count)
        memmove(d->input.ev, d->input.ev + n, (size_t)(d->input.count - n) * sizeof *out);
    d->input.count -= n;
    if (d->pointer && d->input.forward && n < max)
        n += bp_pointer_read(d->pointer, out + n, max - n);
    return n;
}
// Raw key transport only. Esc also travels outside storage, so an allocation
// failure cannot lose it. The player (or connected UI) decides its action.
static int key_push(bp_display *d, const SDL_Event *e) {
    if (e->type != SDL_EVENT_KEY_DOWN || e->key.repeat)
        return 0;
    int escape = e->key.key == SDLK_ESCAPE;
    struct bp_key_ring *r = &d->keys;
    if (r->count >= BP_INPUT_RING && r->count >= r->capacity) {
        int capacity = 2 * r->count;
        bp_key_event *extra = realloc(r->extra, (size_t)capacity * sizeof *extra);
        if (!extra) {
            d->input.dropped++;
            return escape;
        }
        if (!r->extra)
            memcpy(extra, r->ev, sizeof r->ev);
        r->extra = extra;
        r->capacity = capacity;
    }
    SDL_Keymod m = e->key.mod;
    int mods = ((m & SDL_KMOD_SHIFT) ? 1 : 0) | ((m & SDL_KMOD_CTRL) ? 2 : 0) |
               ((m & SDL_KMOD_ALT) ? 4 : 0) | ((m & SDL_KMOD_GUI) ? 8 : 0);
    bp_key_event *events = r->extra ? r->extra : r->ev;
    events[r->count++] = (bp_key_event){.key = (int)e->key.key, .mods = mods};
    return escape;
}
int bp_display_keys(bp_display *d, bp_key_event *out, int max) {
    struct bp_key_ring *r = &d->keys;
    if (!out && max == 0)
        return r->count;
    bp_key_event *events = r->extra ? r->extra : r->ev;
    int n = r->count < max ? r->count : max;
    if (n > 0)
        memcpy(out, events, (size_t)n * sizeof *out);
    if (n < r->count)
        memmove(events, events + n, (size_t)(r->count - n) * sizeof *out);
    r->count -= n;
    return n;
}
// Main/input thread only (SDL cursor calls, like bp_display_poll).
void bp_display_cursor(bp_display *d, int visible) {
    if (d->kms)
        return;
    if (visible)
        SDL_ShowCursor();
    else
        SDL_HideCursor();
}
static void window_event(bp_display *d, int kind, int on, int64_t ns) {
    if (d->window_event_count == BP_WINDOW_EVENTS) {
        d->window_events_dropped++;
        return;
    }
    d->window_events[d->window_event_count++] = (bp_window_event){kind, on, ns};
}
static int64_t window_event_ns(const SDL_Event *e) {
    int64_t now = monotonic_ns();
    uint64_t ticks = SDL_GetTicksNS();
    // SDL timestamps have a different origin. Preserve event age when a
    // busy input owner drains it later; malformed/unspecified times use now.
    if (e->common.timestamp && ticks >= e->common.timestamp &&
        ticks - e->common.timestamp < (uint64_t)now)
        now -= (int64_t)(ticks - e->common.timestamp);
    return now;
}
int bp_display_window_events(bp_display *d, bp_window_event *out, int max, uint64_t *dropped) {
    int count = d->window_event_count < max ? d->window_event_count : max;
    memcpy(out, d->window_events, count * sizeof(*out));
    memmove(d->window_events, d->window_events + count,
            (d->window_event_count - count) * sizeof(*out));
    d->window_event_count -= count;
    *dropped = d->window_events_dropped;
    return count;
}
int bp_display_poll(bp_display *d) {
    d->properties_reason[0] = 0;
    int keys = 0;
    SDL_Event e;
    while (SDL_PollEvent(&e)) {
        if (!d->kms && e.window.windowID == SDL_GetWindowID(d->window)) {
            switch (e.type) {
            case SDL_EVENT_WINDOW_FOCUS_GAINED:
            case SDL_EVENT_WINDOW_FOCUS_LOST:
                window_event(d, BP_WINDOW_FOCUS, e.type == SDL_EVENT_WINDOW_FOCUS_GAINED,
                             window_event_ns(&e));
                continue;
            case SDL_EVENT_WINDOW_ENTER_FULLSCREEN:
            case SDL_EVENT_WINDOW_LEAVE_FULLSCREEN:
                window_event(d, BP_WINDOW_FULLSCREEN, e.type == SDL_EVENT_WINDOW_ENTER_FULLSCREEN,
                             window_event_ns(&e));
                continue;
            }
        }
        if (e.type == SDL_EVENT_WINDOW_SHOWN && e.window.windowID == SDL_GetWindowID(d->window)) {
            d->window_shown = 1;
            d->pixel_change_ns = monotonic_ns();
            continue;
        }
        // Raw device event kinds; the player decides whether audio must reopen.
        if (e.type == SDL_EVENT_AUDIO_DEVICE_ADDED || e.type == SDL_EVENT_AUDIO_DEVICE_REMOVED ||
            e.type == SDL_EVENT_AUDIO_DEVICE_FORMAT_CHANGED) {
            int kind = e.type == SDL_EVENT_AUDIO_DEVICE_ADDED     ? 0
                       : e.type == SDL_EVENT_AUDIO_DEVICE_REMOVED ? 1
                                                                  : 2;
            keys |= 512 << (kind + (e.adevice.recording ? 3 : 0));
            continue;
        }
        // Window close also sets 1<<26, so control mode can tell it from Esc.
        if (e.type == SDL_EVENT_QUIT || e.type == SDL_EVENT_WINDOW_CLOSE_REQUESTED) {
            keys |= 1 | (1 << 26);
            continue;
        }
        if (e.type == SDL_EVENT_WINDOW_DISPLAY_CHANGED) {
            keys = display_check(d, keys, "display changed");
            continue;
        }
        if (e.type == SDL_EVENT_WINDOW_HDR_STATE_CHANGED) {
            if (!SDL_GetBooleanProperty(SDL_GetDisplayProperties(d->target_output),
                                        SDL_PROP_DISPLAY_HDR_ENABLED_BOOLEAN, false)) {
                keys |= 16;
                snprintf(d->properties_reason, sizeof(d->properties_reason),
                         "target display HDR disabled");
            }
            continue;
        }
        if (e.type == SDL_EVENT_WINDOW_PIXEL_SIZE_CHANGED) {
            int w, h;
            SDL_GetWindowSizeInPixels(d->window, &w, &h);
            uint64_t old = atomic_load(&d->pixel_size);
            if (pixel_change_flags(d, w, h)) {
                keys |= 16;
                snprintf(d->properties_reason, sizeof(d->properties_reason),
                         "physical pixels changed: %ux%u to %dx%d", (uint32_t)(old >> 32),
                         (uint32_t)old, w, h);
            }
            continue;
        }
        input_push(&d->input, &e);
        keys |= key_push(d, &e);
    }
    if (d->kms)
        keys = kms_poll_keys(d, keys);
    else
        keys = display_check(d, keys, "window on different display");
    // Listener installation and dispatch share only this short recursive mutex;
    // GPU acquisition/submission never runs while the input owner holds it.
    // The render thread also dispatches (bp_display_wait_feedback) while it
    // waits for a slot; this 1 ms path keeps feedback flowing while it is busy
    // or blocked in acquire/present. Both dispatch under feedback_lock.
    if (d->queue) {
        pthread_mutex_lock(&d->feedback_lock);
        if (wl_display_dispatch_queue_pending(d->wayland, d->queue) < 0)
            atomic_store(&d->overflow, 1);
        pthread_mutex_unlock(&d->feedback_lock);
    }
    if (atomic_load(&d->overflow))
        keys |= 8;
    if (!d->kms)
        mode_settle_at(d, monotonic_ns(), window_display(d) == d->target_output);
    if (d->keys.count) {
        keys |= 32; // raw keys waiting; quiet polls need no input-drain call
        if (d->keys.count > BP_INPUT_RING)
            keys |= 64; // oversized burst: query its size before draining
    }
    return keys;
}
// Input (SDL main) thread only, like bp_display_poll. off: leave borderless
// fullscreen into a resizable width x height window (logical size, as at
// creation), asked for on the beam output (KWin may still place it on
// another monitor; display_check tolerates that while windowed); on:
// borderless desktop fullscreen on the beam output again. Pixel-size and
// display changes are expected from here until the window is back on the
// beam output at its fullscreen pixels and holds them (mode_settle_at).
int bp_display_set_fullscreen(bp_display *d, int on, int width, int height) {
    if (d->kms) {
        SDL_SetError("the direct display has no window to leave fullscreen into");
        return 0;
    }
    if (!d->home_pixels)
        d->home_pixels = atomic_load(&d->pixel_size);
    int was_windowed = atomic_exchange(&d->windowed, 1);
    const struct bp_window_ops *o = d->ops;
    if (!on) {
        // The size and position apply to the window state left fullscreen for.
        o->set_resizable(d->window, true);
        if (width > 0 && height > 0)
            o->set_size(d->window, width, height);
        o->set_position(d->window, SDL_WINDOWPOS_CENTERED_DISPLAY(d->target_output),
                        SDL_WINDOWPOS_CENTERED_DISPLAY(d->target_output));
        if (!o->set_fullscreen(d->window, false)) {
            atomic_store(&d->windowed, was_windowed);
            o->set_resizable(d->window, !d->fullscreen);
            return 0;
        }
        d->restoring = 0;
        d->fullscreen = 0;
        return 1;
    }
    o->set_resizable(d->window, false);
    // Fullscreen on the beam output explicitly. With the NULL (desktop)
    // mode SDL 3.4 takes the display from pending_displayID, which a position
    // request sets, and Wayland_SetWindowFullscreen passes that display's
    // wl_output to xdg_toplevel.set_fullscreen only while the position request
    // is the latest word on placement (last_position_pending, cleared by any
    // compositor move); otherwise the output is NULL and KWin keeps the window
    // on whatever monitor it is on. Pumping first applies any move still
    // queued. The position call itself reports "cannot position" on Wayland:
    // ignored. (An exclusive mode would name the display too, but switches SDL
    // to emulated mode sizes and viewport scaling, unlike startup.)
    o->pump();
    o->set_position(d->window, SDL_WINDOWPOS_CENTERED_DISPLAY(d->target_output),
                    SDL_WINDOWPOS_CENTERED_DISPLAY(d->target_output));
    if (!o->set_mode(d->window, NULL) || !o->set_fullscreen(d->window, true)) {
        atomic_store(&d->windowed, was_windowed);
        o->set_resizable(d->window, !d->fullscreen);
        return 0;
    }
    d->fullscreen = 1;
    d->restoring = 1;
    d->pixel_change_ns = monotonic_ns();
    return 1;
}
// Input thread: fullscreen requested and the switch back has settled (on the
// beam output, at the fullscreen pixels).
int bp_display_fullscreen_settled(bp_display *d) {
    if (d->kms)
        return 1;
    return d->fullscreen && !d->restoring && !atomic_load(&d->windowed) &&
           window_display(d) == d->target_output;
}
// Input thread: out of fullscreen (from the switch out until a return
// settled). Presentation feedback may then come from another output.
int bp_display_windowed(bp_display *d) {
    return atomic_load(&d->windowed);
}
const char *bp_display_properties_reason(bp_display *d) {
    return d->properties_reason;
}
// This settles initial Wayland configuration only; it is never a source of
// refresh rate or beam phase. SDL/input alone owns these readiness fields.
static int startup_ready_at(bp_display *d, int64_t now) {
    uint64_t pixels = atomic_load(&d->pixel_size);
    return d->window_shown && (pixels >> 32) > 0 && (uint32_t)pixels > 0 &&
           now >= d->pixel_change_ns && now - d->pixel_change_ns >= 100000000;
}
int bp_display_startup_ready(bp_display *d) {
    return (d->kms || window_display(d) == d->target_output) && startup_ready_at(d, monotonic_ns());
}
int bp_display_feedback(bp_display *d, bp_feedback *out) {
    pthread_mutex_lock(&d->feedback_lock);
    if (d->read == d->write) {
        pthread_mutex_unlock(&d->feedback_lock);
        return 0;
    }
    *out = d->feedback[d->read % BP_FEEDBACK_RING];
    d->read++;
    pthread_mutex_unlock(&d->feedback_lock);
    return 1;
}
int bp_display_begin(bp_display *d, void **texture, int *width, int *height, int *flipped) {
    return bp_display_begin_timed(d, monotonic_ns(), 0, texture, width, height, flipped);
}
// Return output metadata by value. Passing four Go output addresses through
// cgo otherwise puts those variables on the heap on every native refresh.
bp_acquired_frame bp_display_acquire(bp_display *d, int64_t begin_ns,
                                     uint64_t snapshot_present_id) {
    bp_acquired_frame frame = {0};
    frame.ok = bp_display_begin_timed(d, begin_ns, snapshot_present_id, &frame.texture,
                                      &frame.width, &frame.height, &frame.flipped);
    return frame;
}
// No window or Vulkan objects. Exercises the real BeginAt cgo boundary,
// returning before acquisition. The fixture must never be passed to Close.
bp_display *bp_test_closing_display(void) {
    static bp_display d = {.closing = true};
    return &d;
}
int bp_display_begin_timed(bp_display *d, int64_t begin_ns, uint64_t snapshot_present_id,
                           void **texture, int *width, int *height, int *flipped) {
    active_frame_owner = NULL;
    if (atomic_load(&d->closing)) {
        SDL_SetError("display is closing");
        return 0;
    }
    if (d->frame_started) {
        SDL_SetError("previous frame has not been submitted");
        return 0;
    }
    pthread_mutex_lock(&d->feedback_lock);
    int full = 1;
    for (int i = 0; i < d->nreq; i++)
        if (!d->requests[i].proxy)
            full = 0;
    pthread_mutex_unlock(&d->feedback_lock);
    if (full) {
        SDL_SetError("all presentation feedbacks remain in flight");
        return 0;
    }
    // Explicitly size Vulkan's undefined-currentExtent surfaces. The input
    // owner already showed/pumped SDL before R starts. Later changes require a
    // restart so existing field geometry/mask phase cannot silently scale.
    atomic_store(&d->geometry_started, true);
    uint64_t pixels = atomic_load(&d->pixel_size);
    int pw = pixels >> 32, ph = (uint32_t)pixels;
    if (pw <= 0 || ph <= 0) {
        SDL_SetError("window has no physical pixel extent");
        return 0;
    }
    if (!d->swap_width) {
        int w = pw, h = ph;
        if (!pl_swapchain_resize(d->swapchain, &w, &h) || w != pw || h != ph) {
            SDL_SetError("swapchain cannot preserve window physical pixel extent");
            return 0;
        }
        d->swap_width = d->home_width = w;
        d->swap_height = d->home_height = h;
    } else if (pw != d->swap_width || ph != d->swap_height) {
        // Only our own fullscreen <-> window switch may resize (libplacebo
        // recreates the swapchain at the next start_frame); any other change
        // still requires a restart.
        if (!resize_allowed(d, pw, ph)) {
            SDL_SetError("window pixel extent changed; restart to re-probe");
            return 0;
        }
        int w = pw, h = ph;
        if (!pl_swapchain_resize(d->swapchain, &w, &h)) {
            SDL_SetError("swapchain resize to window failed");
            return 0;
        }
        d->swap_width = pw;
        d->swap_height = ph;
    }
    struct pl_swapchain_frame frame;
    if (!pl_swapchain_start_frame(d->swapchain, &frame)) {
        SDL_SetError("HDR swapchain acquisition failed");
        return 0;
    }
    d->frame_started = 1;
    d->frame_texture = frame.fbo;
    if (frame.color_space.transfer != PL_COLOR_TRC_PQ ||
        frame.color_space.primaries != PL_COLOR_PRIM_BT_2020 ||
        frame.color_repr.bits.color_depth < 10) {
        // Submit a black frame if a colorspace hint was ignored, then refuse output.
        pl_tex_clear(d->vk->gpu, frame.fbo, (float[4]){0, 0, 0, 1});
        pl_swapchain_submit_frame(d->swapchain);
        d->frame_started = 0;
        SDL_SetError("swapchain did not honor HDR10/BT2020/10bit request");
        return 0;
    }
    pthread_mutex_lock(&d->feedback_lock);
    struct bp_request *request = NULL;
    for (int i = 0; i < d->nreq; i++)
        if (!d->requests[i].proxy) {
            request = &d->requests[i];
            break;
        }
    if (request) {
        request->sync_count = request->sync_verified = request->sync_refused = 0;
        request->unknown_output_id = 0;
        request->output_reason[0] = 0;
        request->id = ++d->next_present_id;
        request->submit_ns = request->submit_return_ns = request->present_call_ns = 0;
        request->wake = request->freed;
        request->begin_ns = begin_ns;
        request->snapshot_present_id = snapshot_present_id;
        request->present_return_ns = request->swap_return_ns = 0;
        d->frame_request = request;
    }
    pthread_mutex_unlock(&d->feedback_lock);
    if (!request) {
        SDL_SetError("all presentation feedbacks remain in flight");
        return 0;
    }
    active_frame_owner = d;
    *texture = (void *)frame.fbo;
    *width = frame.fbo->params.w;
    *height = frame.fbo->params.h;
    *flipped = frame.flipped;
    return 1;
}
int bp_display_submit(bp_display *d) {
    if (!d->frame_started) {
        active_frame_owner = NULL;
        SDL_SetError("no acquired frame");
        return 0;
    }
    int ok = pl_swapchain_submit_frame(d->swapchain);
    struct bp_request *r = d->frame_request;
    active_frame_owner = NULL;
    d->frame_started = 0;
    d->frame_request = NULL;
    if (!ok) {
        SDL_SetError("HDR frame submission failed");
        return 0;
    }
    pl_swapchain_swap_buffers(d->swapchain);
    // swap_buffers throttles on in-flight GPU frames; its return closes the refresh.
    // Both threads dispatch (input poll and bp_display_wait_feedback): if r's
    // feedback already ran, r->proxy is NULL and this refresh has no swap time.
    if (r) {
        int64_t now = monotonic_ns();
        pthread_mutex_lock(&d->feedback_lock);
        if (r->proxy)
            r->swap_return_ns = now;
        pthread_mutex_unlock(&d->feedback_lock);
    }
    return 1;
}
int64_t bp_monotonic_ns(void) {
    return monotonic_ns();
}
static int slot_free(bp_display *d) {
    for (int i = 0; i < d->nreq; i++)
        if (!d->requests[i].proxy)
            return 1;
    return 0;
}
// Render-thread wait for a free feedback slot, reading the Wayland socket
// itself so the wake does not depend on the (non-RT) input thread's 1 ms tick.
// Standard multi-reader protocol: prepare_read_queue only succeeds with our
// queue empty (else dispatch and retry); then flush, poll the display fd, and
// either read_events (we may be the last reader, or wait for SDL's thread to
// finish its read) or cancel_read on timeout/error, so another thread's
// read_events is never left waiting on us. Every iteration either blocks in
// poll/read or dispatches newly queued events, and the total wait is bounded
// by timeout_us, so a real-time caller never spins and still proceeds if
// feedback stalls. Returns 1 slot free, 0 timeout, -1 connection error.
int bp_display_wait_feedback(bp_display *d, int timeout_us) {
    timeout_us = timeout_us < 0 ? 0 : timeout_us > 999999 ? 999999 : timeout_us;
    if (d->kms)
        return kms_wait_feedback(d, timeout_us);
    if (!d->queue || !d->wayland) {
        struct timespec t = {0, (long)timeout_us * 1000};
        nanosleep(&t, NULL);
        return 0;
    }
    int64_t deadline = monotonic_ns() + (int64_t)timeout_us * 1000;
    int fd = wl_display_get_fd(d->wayland);
    for (;;) {
        pthread_mutex_lock(&d->feedback_lock);
        render_dispatching = 1;
        int n = wl_display_dispatch_queue_pending(d->wayland, d->queue);
        render_dispatching = 0;
        int has_slot = slot_free(d);
        pthread_mutex_unlock(&d->feedback_lock);
        if (n < 0) {
            atomic_store(&d->overflow, 1);
            return -1;
        }
        if (has_slot)
            return 1;
        int64_t left = deadline - monotonic_ns();
        if (left <= 0)
            return 0;
        if (wl_display_prepare_read_queue(d->wayland, d->queue) != 0) {
            if (errno == EAGAIN)
                continue;
            atomic_store(&d->overflow, 1);
            return -1;
        }
        if (wl_display_flush(d->wayland) < 0 && errno != EAGAIN) {
            wl_display_cancel_read(d->wayland);
            atomic_store(&d->overflow, 1);
            return -1;
        }
        struct pollfd p = {.fd = fd, .events = POLLIN};
        int ready = poll(&p, 1, (int)((left + 999999) / 1000000));
        if (ready <= 0 || !(p.revents & POLLIN)) {
            int poll_errno = errno;
            wl_display_cancel_read(d->wayland);
            if (ready < 0 && poll_errno != EINTR) {
                atomic_store(&d->overflow, 1);
                return -1;
            }
            if (ready > 0) {
                atomic_store(&d->overflow, 1);
                return -1;
            } // POLLERR/POLLHUP without data
            continue;
        }
        if (wl_display_read_events(d->wayland) < 0) {
            atomic_store(&d->overflow, 1);
            return -1;
        }
    }
}
int bp_display_abort(bp_display *d) {
    if (!d->frame_started) {
        active_frame_owner = NULL;
        return 1;
    }
    active_frame_owner = d;
    pl_tex_clear(d->vk->gpu, d->frame_texture, (float[4]){0, 0, 0, 1});
    return bp_display_submit(d);
}
void bp_display_end_render(void) {
    active_frame_owner = NULL;
}
int bp_display_timing_ready(bp_display *d) {
    if (d->kms)
        return kms_timing_ready(d);
    return d->presentation && atomic_load(&d->clock_id) == CLOCK_MONOTONIC &&
           !atomic_load(&d->overflow);
}
int bp_display_overlay(bp_display *d, void *texture, const uint32_t *glyphs, float code) {
    pl_tex target = texture;
    pl_dispatch_reset_frame(d->overlay);
    pl_shader sh = pl_dispatch_begin(d->overlay);
    struct pl_shader_var vars[2] = {
        {.var = {.name = "glyphs", .type = PL_VAR_UINT, .dim_v = 1, .dim_m = 1, .dim_a = 192},
         .data = glyphs,
         .dynamic = true},
        {.var = pl_var_float("white"), .data = &code, .dynamic = true}};
    bool ok = pl_shader_custom(
        sh,
        &(struct pl_custom_shader){
            .description = "un-strobed safety OSD",
            .output = PL_SHADER_SIG_COLOR,
            .variables = vars,
            .num_variables = 2,
            .body =
                "ivec2 p=(ivec2(gl_FragCoord.xy)-ivec2(16))/4; int col=p.x/4; int row=p.y/7; ivec2 q=ivec2(p.x%4,p.y%7); bool ink=false; if(col>=0&&col<64&&row>=0&&row<3&&q.x<3&&q.y<5){uint g=glyphs[row*64+col];ink=(g&(1u<<uint(q.y*3+2-q.x)))!=0u;} color=vec4(ink?vec3(white):vec3(0.0),1.0);"});
    if (!ok) {
        pl_dispatch_abort(d->overlay, &sh);
        return 0;
    }
    return pl_dispatch_finish(
        d->overlay,
        pl_dispatch_params(.shader = &sh, .target = target,
                           .rect = {16, 16, target->params.w < 1040 ? target->params.w : 1040,
                                    target->params.h < 100 ? target->params.h : 100}));
}
void *bp_display_gpu(bp_display *d) {
    return (void *)d->vk->gpu;
}
const char *bp_display_error(void) {
    return SDL_GetError();
}

uint32_t bp_display_output_generation(bp_display *d) {
    return atomic_load(&d->output_generation);
}

#include "native_fixtures.h"

#include "native_kms.h"
