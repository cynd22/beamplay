#include "shim.h"
#include "perf_probe.h"
#include "uniforms_gen.h"
#include "../media/display.h"
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include <stdatomic.h>
#include <pthread.h>
#include <time.h>
#include <vulkan/vulkan.h>
#include <libplacebo/vulkan.h>
#include <libplacebo/renderer.h>
#include <libplacebo/dispatch.h>
#include <libplacebo/shaders/custom.h>
#include <libplacebo/utils/libav.h>
#include <libavutil/hwcontext_vulkan.h>

// pl_tex/pl_buf/pl_pass/pl_timer are thread-unsafe even when pl_gpu is safe.
// Polling on any GPU object may run callbacks that mutate a different object
// (notably libplacebo 7.360.1's non-atomic Vulkan timer pending field). Serialize
// host API calls across contexts/devices; GPU queue execution remains async.
static pthread_once_t bp_mutex_once = PTHREAD_ONCE_INIT;
static pthread_mutex_t bp_object_mutex;
static atomic_uint_fast64_t bp_object_calls, bp_object_wait_ns, bp_max_object_wait_ns;
static _Thread_local unsigned bp_lock_depth;
static _Thread_local uint64_t bp_outer_lock_wait_ns;
static uint64_t bp_now(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint64_t)t.tv_sec * 1000000000 + t.tv_nsec;
}
static void bp_max(atomic_uint_fast64_t *dest, uint64_t value) {
    uint64_t old = atomic_load(dest);
    while (old < value && !atomic_compare_exchange_weak(dest, &old, value))
        ;
}
static void bp_mutex_init(void) {
    pthread_mutexattr_t a;
    pthread_mutexattr_init(&a);
    pthread_mutexattr_settype(&a, PTHREAD_MUTEX_RECURSIVE);
    pthread_mutex_init(&bp_object_mutex, &a);
    pthread_mutexattr_destroy(&a);
}
static int bp_object_lock(void) {
    pthread_once(&bp_mutex_once, bp_mutex_init);
    uint64_t start = bp_now();
    pthread_mutex_lock(&bp_object_mutex);
    if (!bp_lock_depth++) {
        uint64_t wait = bp_now() - start;
        bp_outer_lock_wait_ns = wait;
        atomic_fetch_add(&bp_object_calls, 1);
        atomic_fetch_add(&bp_object_wait_ns, wait);
        bp_max(&bp_max_object_wait_ns, wait);
#ifdef BP_PERF_PROBE
        bp_perf_enter(bp_now(), wait);
#endif
    }
    return 0;
}
static void bp_object_unlock(int *unused) {
    (void)unused;
#ifdef BP_PERF_PROBE
    if (bp_lock_depth == 1)
        bp_perf_leave(bp_now());
#endif
    bp_lock_depth--;
    pthread_mutex_unlock(&bp_object_mutex);
}
// GCC cleanup releases the recursive guard on every early return.
#define BP_OBJECT_GUARD                                                                            \
    int bp_guard __attribute__((cleanup(bp_object_unlock))) = (BP_PERF_SITE, bp_object_lock())

// Native presentation owns additional libplacebo objects on this device.
// Its host calls must participate in the same callback/object protection.
void bp_gpu_external_object_lock(void) {
    BP_PERF_SITE;
    bp_object_lock();
}
void bp_gpu_external_object_unlock(void) {
    int unused = 0;
    bp_object_unlock(&unused);
}

#define BP_TRACE_DEPTH 32
#define BP_TRACE_SEMAPHORES 64
#define BP_TRACE_COMMANDS 4
#define BP_TRACE_VIEWS 128
struct bp_view_trace {
    uint64_t serial, time_ns, view, image;
    VkFormat format;
    VkImageSubresourceRange range;
    bool live;
};
struct bp_trace_sem {
    uint64_t handle, value, stage;
};
struct bp_video_barrier {
    VkCommandPool pool;
    VkCommandBuffer command;
    VkFence fence;
    VkQueue queue;
    uint32_t family, index;
    bool prepared, used, cleanup_submitted;
};
struct bp_submit_trace {
    uint64_t serial, time_ns, end_ns, thread, queue, image, frame;
    const char *event;
    uint32_t family, index, submit_count, wait_count, signal_count, command_count;
    int result;
    uint64_t commands[BP_TRACE_COMMANDS];
    struct bp_trace_sem waits[BP_TRACE_SEMAPHORES], signals[BP_TRACE_SEMAPHORES];
};
typedef struct bp_beam_pass bp_beam_pass;
static void bp_beam_pass_destroy(bp_gpu *g, bp_beam_pass *p);
#include "interface_layer.h"
struct bp_beam_cache {
    bp_beam_pass *passes[3][5];
    bool tried[3][5];
};
struct bp_gpu {
    struct bp_refresh_pass pass[2];
    float interface_cursor[3];
    float interface_regions[3][4];
    pl_tex interface_image;
    pl_buf interface_staging;
    pl_log log;
    pl_vulkan vk;
    bp_gpu_priority_result priority;
    pl_gpu gpu;
    pl_renderer renderer;
    pl_dispatch dispatch;
    pl_dispatch picture_dispatch;
    pl_cache shader_cache;
    pl_tex upload[4];
    // Black 1x1 stand-ins bound as halo0..2 when a pass has no halation
    // textures (scanline pass, tests, calibration): one per alias slot.
    pl_tex halo_dummy[3];
    pl_timer timer;
    pl_buf clamp_counter[BP_CLAMP_READBACK_SLOTS];
    bool clamp_pending[BP_CLAMP_READBACK_SLOTS];
    atomic_int frame_lease_phase;
    bp_clamp_feedback clamps;
    char *header[5];
    char *special_header[2][5];
    struct bp_beam_cache beam_cache[2]; // hidden, visible
    char name[VK_MAX_PHYSICAL_DEVICE_NAME_SIZE];
    const struct pl_hook *guest;
    struct pl_hook audited_guest;
    unsigned hook_outputs;
    // Look deband (bp_deband_hook): this render's parameters, the luma
    // plane's component kinds (1 = chroma) for its grain neutral, how many
    // planes it debanded, and why it last could not (sticky until
    // bp_deband_reset; BP_DEBAND_*). Probe/test knobs: tile_px overrides
    // the tile size, probe times each tile alone (finished, wall), native
    // hands the deband to libplacebo's own single-dispatch path instead.
    struct pl_hook deband_hook;
    pl_tex deband_tex[4];
    unsigned deband_calls;
    struct pl_deband_params deband;
    bool deband_luma_chroma[4];
    unsigned deband_outputs, deband_tiles;
    uintptr_t source_gate;
    atomic_uint_fast64_t paced_refresh_submit_ns;
    int deband_failed;
    long deband_tile_px;
    bool deband_probe, deband_native;
    int deband_fail;
    pl_timer deband_timer;
    uint64_t deband_tile_max_ns, deband_total_ns;
    atomic_uint references;
    unsigned live_textures;
    atomic_bool failed;
    atomic_uint_fast64_t validation_errors, queue_locks, queue_wait_ns, max_queue_wait_ns;
    atomic_uint_fast64_t video_barrier_submissions, video_barrier_ns, max_video_barrier_ns;
    atomic_uint_fast64_t refresh_calls, refresh_object_wait_ns, max_refresh_object_wait_ns,
        last_refresh_object_wait_ns;
    atomic_uint_fast64_t timer_calls, timer_object_wait_ns, max_timer_object_wait_ns,
        last_timer_object_wait_ns;
    atomic_uint_fast64_t clamp_poll_calls, clamp_poll_object_wait_ns, max_clamp_poll_object_wait_ns,
        last_clamp_poll_object_wait_ns;
    struct pl_vulkan_queue active_queues[3];
    int async_compute_requested;
    bool validation_enabled;
    bp_frame_lease *active_frame;
    const char **hardware_extensions;
    VkFence handoff_fences[64];
    // Picture-worker completion marks (bp_gpu_idle_mark/wait), one per queue.
    VkFence idle_fences[64];
    bool idle_pending;
    VkQueue handoff_queues[64];
    uint32_t handoff_qf[64], handoff_qidx[64];
    int handoff_count;
    AVBufferRef *hardware;
    pthread_mutex_t video_queue_lock[64];
    char hardware_reason[256];
    bp_gpu_info info;
    bool submit_trace;
    atomic_bool trace_dumped;
    pthread_mutex_t trace_mutex;
    uint64_t trace_serial;
    struct bp_submit_trace trace[BP_TRACE_DEPTH];
    PFN_vkQueueSubmit2 trace_submit2;
    PFN_vkQueueSubmit2KHR trace_submit2_khr;
    struct bp_gpu *trace_next;
    VkQueue trace_queues[64];
    uint32_t trace_qf[64], trace_qidx[64], trace_queue_count;
    VkDevice trace_device;
    uint64_t trace_view_serial;
    struct bp_view_trace trace_views[BP_TRACE_VIEWS];
    struct bp_video_barrier video_barriers[64];
    uint32_t video_barrier_count;
};
static pthread_mutex_t bp_trace_registry_mutex = PTHREAD_MUTEX_INITIALIZER;
static bp_gpu *bp_trace_registry;
static VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL bp_ff_get_instance_proc(VkInstance instance,
                                                                        const char *name);
static void bp_trace_register(bp_gpu *g) {
    if (!g->submit_trace)
        return;
    g->trace_device = g->vk->device;
    struct pl_vulkan_queue queues[] = {g->vk->queue_graphics, g->vk->queue_compute,
                                       g->vk->queue_transfer};
    for (int n = 0; n < 3; n++)
        for (uint32_t i = 0; i < queues[n].count; i++) {
            bool duplicate = false;
            for (uint32_t j = 0; j < g->trace_queue_count; j++)
                if (g->trace_qf[j] == queues[n].index && g->trace_qidx[j] == i)
                    duplicate = true;
            if (duplicate || g->trace_queue_count >= 64)
                continue;
            uint32_t j = g->trace_queue_count++;
            g->trace_qf[j] = queues[n].index;
            g->trace_qidx[j] = i;
            vkGetDeviceQueue(g->vk->device, queues[n].index, i, &g->trace_queues[j]);
        }
    pthread_mutex_lock(&bp_trace_registry_mutex);
    g->trace_next = bp_trace_registry;
    bp_trace_registry = g;
    pthread_mutex_unlock(&bp_trace_registry_mutex);
}
static void bp_trace_unregister(bp_gpu *g) {
    pthread_mutex_lock(&bp_trace_registry_mutex);
    bp_gpu **p = &bp_trace_registry;
    while (*p && *p != g)
        p = &(*p)->trace_next;
    if (*p)
        *p = g->trace_next;
    pthread_mutex_unlock(&bp_trace_registry_mutex);
}
static bp_gpu *bp_trace_owner(VkQueue queue, uint32_t *family, uint32_t *index) {
    bp_gpu *found = NULL;
    // Only inspect immutable registered handles. Do not acquire the object
    // guard while a native queue lock is held. Existing GPU/FFmpeg owners
    // retain the context through the submission, including during teardown.
    pthread_mutex_lock(&bp_trace_registry_mutex);
    for (bp_gpu *g = bp_trace_registry; g && !found; g = g->trace_next)
        for (uint32_t i = 0; i < g->trace_queue_count; i++)
            if (g->trace_queues[i] == queue) {
                found = g;
                *family = g->trace_qf[i];
                *index = g->trace_qidx[i];
                break;
            }
    pthread_mutex_unlock(&bp_trace_registry_mutex);
    return found;
}
static bp_gpu *bp_trace_device_owner(VkDevice device) {
    bp_gpu *found = NULL;
    pthread_mutex_lock(&bp_trace_registry_mutex);
    for (bp_gpu *g = bp_trace_registry; g; g = g->trace_next)
        if (g->trace_device == device) {
            found = g;
            break;
        }
    pthread_mutex_unlock(&bp_trace_registry_mutex);
    return found;
}
static _Thread_local bp_gpu *bp_ff_submit_gpu, *bp_rendering_gpu;
static _Thread_local uint32_t bp_ff_submit_family, bp_ff_submit_index;
static _Thread_local bool bp_ff_video_barrier;
static int bp_render_queue(bp_gpu *g, uint32_t qf);
static int bp_video_barriers_finish(bp_gpu *g);
static VkResult bp_ff_submit2(VkQueue queue, uint32_t count, const VkSubmitInfo2 *submits,
                              VkFence fence, bool khr);
struct bp_texture {
    pl_tex tex;
    bool borrowed;
    int subtitle_top; // first subtitle row + 1; zero when there are no subtitles
};

void bp_texture_set_subtitle_top(bp_texture *t, int top) {
    // The picture owner sets this on its own slot before publishing it.
    t->subtitle_top = top;
}
struct bp_frame_lease {
    bp_gpu *gpu;
    struct pl_frame image;
    pl_tex target;
    AVFrame *pool_guard;
    pl_vulkan_sem source_release[AV_NUM_DATA_POINTERS];
    bool unmapped;
    bool (*standard_acquire)(pl_gpu, struct pl_frame *);
    void (*standard_release)(pl_gpu, struct pl_frame *);
};
static void bp_trace_dump(bp_gpu *g) {
    if (!g || !g->submit_trace || atomic_exchange(&g->trace_dumped, true))
        return;
    // The validation callback may run synchronously inside QueueSubmit2.
    // Never wait for a recorder on that path; inputs were published before
    // entering the driver, so the faulting submission normally remains visible.
    if (pthread_mutex_trylock(&g->trace_mutex)) {
        fprintf(stderr, "bp_vk_trace unavailable=recorder_busy\n");
        return;
    }
    uint64_t first_view =
        g->trace_view_serial > BP_TRACE_VIEWS ? g->trace_view_serial - BP_TRACE_VIEWS + 1 : 1;
    for (uint64_t serial = first_view; serial <= g->trace_view_serial; serial++) {
        const struct bp_view_trace *v = &g->trace_views[(serial - 1) % BP_TRACE_VIEWS];
        if (v->serial != serial)
            continue;
        fprintf(
            stderr,
            "bp_vk_view serial=%llu time_ns=%llu live=%d view=0x%llx image=0x%llx format=%d aspect=0x%x base_mip=%u mip_count=%u base_layer=%u layer_count=%u\n",
            (unsigned long long)serial, (unsigned long long)v->time_ns, v->live,
            (unsigned long long)v->view, (unsigned long long)v->image, v->format,
            v->range.aspectMask, v->range.baseMipLevel, v->range.levelCount,
            v->range.baseArrayLayer, v->range.layerCount);
    }
    if (first_view > 1)
        fprintf(stderr, "bp_vk_view overwritten=%llu capacity=%d\n",
                (unsigned long long)(first_view - 1), BP_TRACE_VIEWS);
    uint64_t first = g->trace_serial > BP_TRACE_DEPTH ? g->trace_serial - BP_TRACE_DEPTH + 1 : 1;
    for (uint64_t serial = first; serial <= g->trace_serial; serial++) {
        const struct bp_submit_trace *r = &g->trace[(serial - 1) % BP_TRACE_DEPTH];
        if (r->serial != serial)
            continue;
        fprintf(
            stderr,
            "bp_vk_trace serial=%llu event=%s time_ns=%llu end_ns=%llu thread=0x%llx queue=0x%llx family=%u index=%u image=0x%llx frame=0x%llx submits=%u waits=%u signals=%u commands=%u result=%d\n",
            (unsigned long long)r->serial, r->event, (unsigned long long)r->time_ns,
            (unsigned long long)r->end_ns, (unsigned long long)r->thread,
            (unsigned long long)r->queue, r->family, r->index, (unsigned long long)r->image,
            (unsigned long long)r->frame, r->submit_count, r->wait_count, r->signal_count,
            r->command_count, r->result);
        for (uint32_t i = 0; i < r->command_count && i < BP_TRACE_COMMANDS; i++)
            fprintf(stderr, "bp_vk_trace serial=%llu command[%u]=0x%llx\n",
                    (unsigned long long)serial, i, (unsigned long long)r->commands[i]);
        for (uint32_t i = 0; i < r->wait_count && i < BP_TRACE_SEMAPHORES; i++)
            fprintf(stderr, "bp_vk_trace serial=%llu wait[%u]=0x%llx value=%llu stage=0x%llx\n",
                    (unsigned long long)serial, i, (unsigned long long)r->waits[i].handle,
                    (unsigned long long)r->waits[i].value, (unsigned long long)r->waits[i].stage);
        for (uint32_t i = 0; i < r->signal_count && i < BP_TRACE_SEMAPHORES; i++)
            fprintf(stderr, "bp_vk_trace serial=%llu signal[%u]=0x%llx value=%llu stage=0x%llx\n",
                    (unsigned long long)serial, i, (unsigned long long)r->signals[i].handle,
                    (unsigned long long)r->signals[i].value,
                    (unsigned long long)r->signals[i].stage);
    }
    pthread_mutex_unlock(&g->trace_mutex);
}
int bp_gpu_validation_message(const char *msg) {
    if (!msg)
        return 0;
    if (strstr(msg, "VUID-") || strstr(msg, "Validation") || strstr(msg, "validation") ||
        strstr(msg, "SYNC-HAZARD") || strstr(msg, "VK_ERROR_VALIDATION_FAILED_EXT"))
        return 1;
    // The installed layer/libplacebo callback omits SYNC-HAZARD from some
    // errors, e.g. "vk vkQueueSubmit2(): ... WRITE_AFTER_WRITE hazard detected".
    // Match actual hazard language rather than ordinary shader identifiers.
    if (!strstr(msg, "hazard") && !strstr(msg, "HAZARD"))
        return 0;
    const char *hazards[] = {"READ_AFTER_READ",   "READ_AFTER_WRITE",  "WRITE_AFTER_READ",
                             "WRITE_AFTER_WRITE", "READ_RACING_READ",  "READ_RACING_WRITE",
                             "WRITE_RACING_READ", "WRITE_RACING_WRITE"};
    for (unsigned i = 0; i < sizeof(hazards) / sizeof(hazards[0]); i++)
        if (strstr(msg, hazards[i]))
            return 1;
    return 0;
}
static void bp_log(void *priv, enum pl_log_level level, const char *msg) {
    bp_gpu *g = priv;
    bool validation = bp_gpu_validation_message(msg);
    if (g && strstr(msg, "VK_ERROR_DEVICE_LOST"))
        atomic_store(&g->failed, true);
    if (g && level <= PL_LOG_ERR && validation) {
        atomic_fetch_add(&g->validation_errors, 1);
        atomic_store(&g->failed, true);
    }
    // A parser error can otherwise dump megabytes of hexadecimal LUT data.
    if (msg[0] == '[' && !validation)
        return;
    // Preserve the synchronization scopes after the long image-handle prefix.
    // Bound validation reports generously while ordinary parser logs stay small.
    fprintf(stderr, "libplacebo level=%d msg=%.*s\n", level, validation ? 16384 : 512, msg);
    if (level <= PL_LOG_ERR && validation)
        bp_trace_dump(g);
}

static bp_gpu *bp_gpu_prepare(const char *header) {
    bp_gpu *g = calloc(1, sizeof(*g));
    if (!g)
        return NULL;
    atomic_init(&g->references, 1);
    atomic_init(&g->failed, false);
    atomic_init(&g->trace_dumped, false);
    pthread_mutex_init(&g->trace_mutex, NULL);
    const char *trace = getenv("BEAMPLAY_VULKAN_SUBMIT_TRACE");
    g->submit_trace = trace && !strcmp(trace, "1");
    atomic_init(&g->frame_lease_phase, 0);
    atomic_init(&g->validation_errors, 0);
    atomic_init(&g->queue_locks, 0);
    atomic_init(&g->queue_wait_ns, 0);
    atomic_init(&g->max_queue_wait_ns, 0);
    atomic_init(&g->video_barrier_submissions, 0);
    atomic_init(&g->video_barrier_ns, 0);
    atomic_init(&g->max_video_barrier_ns, 0);
    atomic_init(&g->refresh_calls, 0);
    atomic_init(&g->refresh_object_wait_ns, 0);
    atomic_init(&g->max_refresh_object_wait_ns, 0);
    atomic_init(&g->last_refresh_object_wait_ns, 0);
    atomic_init(&g->timer_calls, 0);
    atomic_init(&g->timer_object_wait_ns, 0);
    atomic_init(&g->max_timer_object_wait_ns, 0);
    atomic_init(&g->last_timer_object_wait_ns, 0);
    atomic_init(&g->clamp_poll_calls, 0);
    atomic_init(&g->clamp_poll_object_wait_ns, 0);
    atomic_init(&g->max_clamp_poll_object_wait_ns, 0);
    atomic_init(&g->last_clamp_poll_object_wait_ns, 0);
    g->async_compute_requested = -1;
    for (int i = 0; i < 64; i++)
        pthread_mutex_init(&g->video_queue_lock[i], NULL);
    const char *aliases[] = {
        "", "#define tex1 tex0\n#define halo1 halo0\n", "#define tex2 tex0\n#define halo2 halo0\n",
        "#define tex2 tex1\n#define halo2 halo1\n",
        "#define tex1 tex0\n#define tex2 tex0\n#define halo1 halo0\n#define halo2 halo0\n"};
    for (int i = 0; i < 5; i++) {
        g->header[i] = malloc(strlen(aliases[i]) + strlen(header) + 1);
        if (!g->header[i]) {
            bp_gpu_destroy(g);
            return NULL;
        }
        strcpy(g->header[i], aliases[i]);
        strcat(g->header[i], header);
    }
    g->log = pl_log_create(
        PL_API_VER, pl_log_params(.log_cb = bp_log, .log_priv = g, .log_level = PL_LOG_WARN));
    return g;
}
#define BP_DEBAND_SIGNATURE UINT64_C(0x62706465626e6431)
static struct pl_hook_res bp_deband_hook(void *priv, const struct pl_hook_params *hp);
static int bp_gpu_contexts(bp_gpu *g, int disable_timer) {
    if (!g->gpu->limits.thread_safe)
        return 0;
    g->renderer = pl_renderer_create(g->log, g->gpu);
    g->deband_hook = (struct pl_hook){.stages = PL_HOOK_RGB_INPUT | PL_HOOK_LUMA_INPUT |
                                                PL_HOOK_CHROMA_INPUT | PL_HOOK_XYZ_INPUT,
                                      .input = PL_HOOK_SIG_TEX,
                                      .priv = g,
                                      .hook = bp_deband_hook,
                                      .signature = BP_DEBAND_SIGNATURE};
    g->pass[0] = (struct bp_refresh_pass){.body = BP_BEAM_BODY, .first = 1, .num_variables = 10};
    g->pass[1] = (struct bp_refresh_pass){.first = 1, .num_variables = 10};
    g->dispatch = pl_dispatch_create(g->log, g->gpu);
    g->picture_dispatch = pl_dispatch_create(g->log, g->gpu);
    if (!disable_timer)
        g->timer = pl_timer_create(g->gpu);
    for (int i = 0; i < BP_CLAMP_READBACK_SLOTS; i++) {
        g->clamp_counter[i] = pl_buf_create(
            g->gpu, pl_buf_params(.size = sizeof(uint32_t), .storable = true, .host_mapped = true,
                                  .host_readable = true, .host_writable = true));
        if (!g->clamp_counter[i] || !g->clamp_counter[i]->data)
            return 0;
    }
    pl_fmt halo_fmt =
        pl_find_fmt(g->gpu, PL_FMT_FLOAT, 4, 16, 16, PL_FMT_CAP_SAMPLEABLE | PL_FMT_CAP_RENDERABLE);
    if (!halo_fmt)
        return 0;
    for (int i = 0; i < 3; i++) {
        g->halo_dummy[i] = pl_tex_create(
            g->gpu, pl_tex_params(.w = 1, .h = 1, .format = halo_fmt, .sampleable = true,
                                  .renderable = true, .blit_dst = true));
        if (!g->halo_dummy[i])
            return 0;
        pl_tex_clear(g->gpu, g->halo_dummy[i], (float[4]){0, 0, 0, 1});
    }
    pl_vulkan vk = pl_vulkan_get(g->gpu);
    if (!vk)
        return 0;
    struct pl_vulkan_queue queues[] = {vk->queue_graphics, vk->queue_compute, vk->queue_transfer};
    memcpy(g->active_queues, queues, sizeof(queues));
    for (int q = 0; q < 3; q++)
        for (uint32_t index = 0; index < queues[q].count; index++) {
            bool duplicate = false;
            for (int i = 0; i < g->handoff_count; i++)
                if (g->handoff_qf[i] == queues[q].index && g->handoff_qidx[i] == index)
                    duplicate = true;
            if (duplicate)
                continue;
            if (g->handoff_count >= 64)
                return 0;
            int i = g->handoff_count++;
            g->handoff_qf[i] = queues[q].index;
            g->handoff_qidx[i] = index;
            vkGetDeviceQueue(vk->device, queues[q].index, index, &g->handoff_queues[i]);
            if (vkCreateFence(vk->device,
                              &(VkFenceCreateInfo){.sType = VK_STRUCTURE_TYPE_FENCE_CREATE_INFO},
                              NULL, &g->handoff_fences[i]) != VK_SUCCESS)
                return 0;
            if (vkCreateFence(vk->device,
                              &(VkFenceCreateInfo){.sType = VK_STRUCTURE_TYPE_FENCE_CREATE_INFO},
                              NULL, &g->idle_fences[i]) != VK_SUCCESS)
                return 0;
        }
    return g->renderer && g->dispatch && g->picture_dispatch && (disable_timer || g->timer) &&
           g->handoff_count > 0;
}
bp_gpu *bp_gpu_create(const char *header) {
    return bp_gpu_create_options(header, (bp_gpu_options){0});
}
bp_gpu *bp_gpu_create_options(const char *header, bp_gpu_options options) {
    BP_OBJECT_GUARD;
    bp_gpu *g = bp_gpu_prepare(header);
    if (!g)
        return NULL;
    // Deliberately no surface; this device can never display any image.
    const char *video_extensions[] = {"VK_KHR_video_queue",
                                      "VK_KHR_video_decode_queue",
                                      "VK_KHR_video_decode_h264",
                                      "VK_KHR_video_decode_h265",
                                      "VK_KHR_video_decode_av1",
                                      "VK_KHR_video_decode_vp9",
                                      VK_KHR_SHADER_EXPECT_ASSUME_EXTENSION_NAME};
    const char *layers[] = {"VK_LAYER_KHRONOS_validation"};
    struct pl_vk_inst_params instance = {
        .debug = options.validation, .layers = layers, .num_layers = options.validation ? 1 : 0};
    // FFmpeg9's precompiled FFV1 shaders require scalar layout, 16-bit
    // arithmetic/storage and ExpectAssume. Defaults alone omit several bits.
    // libplacebo normalizes core/extension feature structs and filters this
    // request against support; FFmpeg receives only the actual enabled chain.
    VkPhysicalDeviceShaderExpectAssumeFeaturesKHR decoder_expect = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_SHADER_EXPECT_ASSUME_FEATURES_KHR,
        .shaderExpectAssume = VK_TRUE};
    // The core request matches FFmpeg9 device_features_copy_needed. Its own
    // shader compiler queries physical support, so the shared-device adapter
    // must enable supported decoder features rather than just renderer defaults.
    VkPhysicalDeviceVulkan13Features decoder13 = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_3_FEATURES,
        .pNext = &decoder_expect,
        .dynamicRendering = VK_TRUE,
        .maintenance4 = VK_TRUE,
        .synchronization2 = VK_TRUE,
        .computeFullSubgroups = VK_TRUE,
        .subgroupSizeControl = VK_TRUE,
        .shaderZeroInitializeWorkgroupMemory = VK_TRUE};
    VkPhysicalDeviceVulkan12Features decoder12 = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_2_FEATURES,
        .pNext = &decoder13,
        .timelineSemaphore = VK_TRUE,
        .scalarBlockLayout = VK_TRUE,
        .bufferDeviceAddress = VK_TRUE,
        .hostQueryReset = VK_TRUE,
        .storagePushConstant8 = VK_TRUE,
        .shaderInt8 = VK_TRUE,
        .storageBuffer8BitAccess = VK_TRUE,
        .uniformAndStorageBuffer8BitAccess = VK_TRUE,
        .shaderFloat16 = VK_TRUE,
        .shaderBufferInt64Atomics = VK_TRUE,
        .shaderSharedInt64Atomics = VK_TRUE,
        .vulkanMemoryModel = VK_TRUE,
        .vulkanMemoryModelDeviceScope = VK_TRUE,
        .vulkanMemoryModelAvailabilityVisibilityChains = VK_TRUE,
        .uniformBufferStandardLayout = VK_TRUE,
        .runtimeDescriptorArray = VK_TRUE,
        .shaderSubgroupExtendedTypes = VK_TRUE,
        .shaderUniformBufferArrayNonUniformIndexing = VK_TRUE,
        .shaderSampledImageArrayNonUniformIndexing = VK_TRUE,
        .shaderStorageBufferArrayNonUniformIndexing = VK_TRUE,
        .shaderStorageImageArrayNonUniformIndexing = VK_TRUE};
    VkPhysicalDeviceVulkan11Features decoder11 = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_1_FEATURES,
        .pNext = &decoder12,
        .samplerYcbcrConversion = VK_TRUE,
        .storageBuffer16BitAccess = VK_TRUE,
        .uniformAndStorageBuffer16BitAccess = VK_TRUE,
        .storagePushConstant16 = VK_TRUE};
    VkPhysicalDeviceFeatures2 decoder_features = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_FEATURES_2,
        .pNext = &decoder11,
        .features = {.shaderImageGatherExtended = VK_TRUE,
                     .shaderStorageImageReadWithoutFormat = VK_TRUE,
                     .shaderStorageImageWriteWithoutFormat = VK_TRUE,
                     .fragmentStoresAndAtomics = VK_TRUE,
                     .vertexPipelineStoresAndAtomics = VK_TRUE,
                     .shaderInt64 = VK_TRUE,
                     .shaderInt16 = VK_TRUE,
                     .shaderFloat64 = VK_TRUE}};
    g->validation_enabled = options.validation;
    g->async_compute_requested = !options.disable_async_compute;
    g->vk = bp_vulkan_create_priority(
        g->log,
        pl_vulkan_params(.features = options.disable_video ? NULL : &decoder_features,
                         .get_proc_addr = g->submit_trace ? bp_ff_get_instance_proc : NULL,
                         .instance_params = &instance, .allow_software = false,
                         .async_transfer = !options.disable_async_transfer,
                         .async_compute = !options.disable_async_compute,
                         .extra_queues = options.disable_video ? 0 : VK_QUEUE_VIDEO_DECODE_BIT_KHR,
                         .opt_extensions = video_extensions,
                         .num_opt_extensions =
                             options.disable_video
                                 ? 0
                                 : sizeof(video_extensions) / sizeof(video_extensions[0])),
        options.priority, &g->priority);
    if (!g->vk) {
        bp_gpu_destroy(g);
        return NULL;
    }
    if (g->submit_trace) {
        g->trace_submit2 = (PFN_vkQueueSubmit2)vkGetDeviceProcAddr(g->vk->device, "vkQueueSubmit2");
        g->trace_submit2_khr =
            (PFN_vkQueueSubmit2KHR)vkGetDeviceProcAddr(g->vk->device, "vkQueueSubmit2KHR");
        if (!g->trace_submit2)
            g->trace_submit2 = (PFN_vkQueueSubmit2)g->trace_submit2_khr;
        if (!g->trace_submit2_khr)
            g->trace_submit2_khr = (PFN_vkQueueSubmit2KHR)g->trace_submit2;
        bp_trace_register(g);
    }
    g->gpu = g->vk->gpu;
    VkPhysicalDeviceProperties p;
    vkGetPhysicalDeviceProperties(g->vk->phys_device, &p);
    memcpy(g->name, p.deviceName, sizeof(g->name));
    if (!bp_gpu_contexts(g, options.disable_timer)) {
        bp_gpu_destroy(g);
        return NULL;
    }
    return g;
}
bp_gpu *bp_gpu_borrow(void *gpu, const char *header) {
    BP_OBJECT_GUARD;
    if (!gpu)
        return NULL;
    bp_gpu *g = bp_gpu_prepare(header);
    if (!g)
        return NULL;
    g->gpu = (pl_gpu)gpu;
    snprintf(g->name, sizeof(g->name), "borrowed libplacebo GPU");
    if (!bp_gpu_contexts(g, 0)) {
        bp_gpu_destroy(g);
        return NULL;
    }
    return g;
}
// Opt-in cache lifetime belongs to this renderer wrapper. Enable before any
// picture/render workers start, export only after they have joined. File I/O
// is handled by Go outside the GPU object guard.
int bp_gpu_cache_load(bp_gpu *g, const uint8_t *data, size_t size) {
    BP_OBJECT_GUARD;
    if (!g->shader_cache) {
        g->shader_cache = pl_cache_create(
            pl_cache_params(.log = g->log, .max_object_size = BP_SHADER_CACHE_MAX_OBJECT_SIZE,
                            .max_total_size = 64 * 1024 * 1024));
        pl_gpu_set_cache(g->gpu, g->shader_cache);
    }
    if (!size) {
        pl_cache_reset(g->shader_cache);
        return 0;
    }
    int loaded = pl_cache_load(g->shader_cache, data, size);
    if (loaded < 0)
        pl_cache_reset(g->shader_cache);
    return loaded;
}
size_t bp_gpu_cache_save(bp_gpu *g, uint8_t *data, size_t size) {
    BP_OBJECT_GUARD;
    return pl_cache_save(g->shader_cache, data, size);
}
uint64_t bp_gpu_cache_signature(bp_gpu *g) {
    BP_OBJECT_GUARD;
    return pl_cache_signature(g->shader_cache);
}
void bp_gpu_cache_identity(bp_gpu *g, char *out, size_t size) {
    BP_OBJECT_GUARD;
    pl_vulkan vk = pl_vulkan_get(g->gpu);
    if (!vk) {
        if (size)
            out[0] = '\0';
        return;
    }
    VkPhysicalDeviceIDProperties ids = {.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_ID_PROPERTIES};
    VkPhysicalDeviceProperties2 properties = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PROPERTIES_2, .pNext = &ids};
    vkGetPhysicalDeviceProperties2(vk->phys_device, &properties);
    const VkPhysicalDeviceProperties *p = &properties.properties;
    const uint8_t *uuids[] = {p->pipelineCacheUUID, ids.deviceUUID, ids.driverUUID};
    char hex[3][2 * VK_UUID_SIZE + 1];
    for (int u = 0; u < 3; u++)
        for (int i = 0; i < VK_UUID_SIZE; i++)
            snprintf(hex[u] + 2 * i, 3, "%02x", uuids[u][i]);
    snprintf(out, size, "beamplay-shader-cache-v2 %s %u %u %u %u %s %s %s\n", PL_VERSION,
             p->vendorID, p->deviceID, p->driverVersion, vk->api_version, hex[0], hex[1], hex[2]);
}

// Startup only, before either rendering owner can use this context. Copy the
// same history-alias prefixes as the generic program; descriptors stay fixed.
int bp_gpu_specialize_beam(bp_gpu *g, const char *header, const char *grille) {
    BP_OBJECT_GUARD;
    if (!g || !header || !grille || g->special_header[0][0])
        return 0;
    size_t generic_len = strlen(g->header[0]);
    const char *programs[] = {header, grille};
    for (int p = 0; p < 2; p++) {
        size_t special_len = strlen(programs[p]);
        for (int i = 0; i < 5; i++) {
            size_t prefix_len = strlen(g->header[i]) - generic_len;
            g->special_header[p][i] = malloc(prefix_len + special_len + 1);
            if (!g->special_header[p][i])
                return 0;
            memcpy(g->special_header[p][i], g->header[i], prefix_len);
            memcpy(g->special_header[p][i] + prefix_len, programs[p], special_len + 1);
        }
    }
    return 1;
}

static int bp_gpu_release(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (!g)
        return 1;
    if (atomic_fetch_sub(&g->references, 1) != 1)
        return 0;
    if (g->gpu) {
        // Fail-stop quarantine applies even if a caller mistakenly closes a
        // failed device. Completion must be proven before any owner is freed.
        if (bp_gpu_failed(g)) {
            atomic_store(&g->references, 1);
            return 0;
        }
        // Native video prefix commands are not tracked by libplacebo. A final
        // empty queue tail proves their completion before any pool is freed.
        if (!bp_video_barriers_finish(g)) {
            atomic_store(&g->failed, true);
            atomic_store(&g->references, 1);
            return 0;
        }
        pl_gpu_finish(g->gpu);
        if (bp_gpu_failed(g)) {
            atomic_store(&g->references, 1);
            return 0;
        }
        pl_vulkan vk = pl_vulkan_get(g->gpu);
        // pl_gpu_finish knows only libplacebo submissions. Idle marks are
        // external submissions and need their own bounded completion check
        // before destruction; a timeout retains all owners.
        if (g->idle_pending && vkWaitForFences(vk->device, g->handoff_count, g->idle_fences,
                                               VK_TRUE, 100000000) != VK_SUCCESS) {
            atomic_store(&g->failed, true);
            atomic_store(&g->references, 1);
            return 0;
        }
        pl_tex_destroy(g->gpu, &g->interface_image);
        pl_buf_destroy(g->gpu, &g->interface_staging);
        for (int i = 0; i < 4; i++)
            pl_tex_destroy(g->gpu, &g->upload[i]);
        for (int i = 0; i < 3; i++)
            pl_tex_destroy(g->gpu, &g->halo_dummy[i]);
        for (int i = 0; i < 4; i++)
            pl_tex_destroy(g->gpu, &g->deband_tex[i]);
        for (int visible = 0; visible < 2; visible++)
            for (int program = 0; program < 3; program++)
                for (int variant = 0; variant < 5; variant++)
                    bp_beam_pass_destroy(g, g->beam_cache[visible].passes[program][variant]);
        pl_timer_destroy(g->gpu, &g->deband_timer);
        pl_timer_destroy(g->gpu, &g->timer);
        for (int i = 0; i < BP_CLAMP_READBACK_SLOTS; i++)
            pl_buf_destroy(g->gpu, &g->clamp_counter[i]);
        for (int i = 0; vk && i < g->handoff_count; i++) {
            vkDestroyFence(vk->device, g->handoff_fences[i], NULL);
            vkDestroyFence(vk->device, g->idle_fences[i], NULL);
        }
        for (uint32_t i = 0; vk && i < g->video_barrier_count; i++) {
            vkDestroyFence(vk->device, g->video_barriers[i].fence, NULL);
            vkDestroyCommandPool(vk->device, g->video_barriers[i].pool, NULL);
        }
    }
    pl_dispatch_destroy(&g->dispatch);
    pl_dispatch_destroy(&g->picture_dispatch);
    pl_renderer_destroy(&g->renderer);
    pl_mpv_user_shader_destroy(&g->guest);
    if (g->shader_cache) {
        pl_gpu_set_cache(g->gpu, NULL);
        pl_cache_destroy(&g->shader_cache);
    }
    pl_vulkan_destroy(&g->vk);
    bp_trace_unregister(g);
    pl_log_destroy(&g->log);
    for (int i = 0; i < 64; i++)
        pthread_mutex_destroy(&g->video_queue_lock[i]);
    pthread_mutex_destroy(&g->trace_mutex);
    for (int i = 0; i < 5; i++) {
        free(g->header[i]);
        free(g->special_header[0][i]);
        free(g->special_header[1][i]);
    }
    free(g->hardware_extensions);
    free(g);
    return 1;
}
int bp_gpu_destroy_report(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (!g)
        return 1;
    AVBufferRef *hardware = g->hardware;
    g->hardware = NULL;
    av_buffer_unref(&hardware);
    return bp_gpu_release(g);
}
void bp_gpu_destroy(bp_gpu *g) {
    (void)bp_gpu_destroy_report(g);
}
int bp_gpu_destroy_safely(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (!g)
        return 1;
    // A borrowed leaf cannot authorize parent destruction until every exposed
    // texture, mapped frame and external AVHW owner has retired. Failed or
    // timed-out cleanup keeps the caller's native reference for quarantine.
    if (atomic_load(&g->failed) || g->active_frame || g->live_textures)
        return 0;
    unsigned expected = 1 + (g->hardware != NULL);
    if (atomic_load(&g->references) != expected)
        return 0;
    if (g->hardware && av_buffer_get_ref_count(g->hardware) != 1)
        return 0;
    if (g->gpu) {
        pl_gpu_finish(g->gpu);
        if (bp_gpu_failed(g))
            return 0;
    }
    AVBufferRef *hardware = g->hardware;
    g->hardware = NULL;
    av_buffer_unref(&hardware);
    if (atomic_load(&g->references) != 1)
        return 0;
    return bp_gpu_release(g);
}

static int bp_render_queue(bp_gpu *g, uint32_t qf) {
    return (g->vk->queue_graphics.count && qf == g->vk->queue_graphics.index) ||
           (g->vk->queue_compute.count && qf == g->vk->queue_compute.index) ||
           (g->vk->queue_transfer.count && qf == g->vk->queue_transfer.index);
}
#if FF_API_VULKAN_SYNC_QUEUES
static void bp_hardware_lock(AVHWDeviceContext *ctx, uint32_t qf, uint32_t qidx) {
    bp_gpu *g = ctx->user_opaque;
    uint64_t start = bp_now();
    if (bp_render_queue(g, qf))
        g->vk->lock_queue(g->vk, qf, qidx);
    else
        pthread_mutex_lock(&g->video_queue_lock[qf]);
    bp_ff_submit_gpu = g;
    bp_ff_submit_family = qf;
    bp_ff_submit_index = qidx;
    uint64_t wait = bp_now() - start;
    atomic_fetch_add(&g->queue_locks, 1);
    atomic_fetch_add(&g->queue_wait_ns, wait);
    bp_max(&g->max_queue_wait_ns, wait);
    // The nominal native->graphics->native semaphore chain validates badly
    // after sampling a coincident DPB image on this stack. Add a direct native
    // decode-write dependency; this is a conservative workaround, not proof
    // of the cause of the original hang seen with software-decoded frames.
    for (uint32_t i = 0; i < g->video_barrier_count; i++) {
        struct bp_video_barrier *b = &g->video_barriers[i];
        if (b->family != qf || b->index != qidx)
            continue;
        b->used = true;
        bp_ff_video_barrier = true;
        uint64_t begin = bp_now();
        VkResult result = bp_ff_submit2(
            b->queue, 1,
            &(VkSubmitInfo2){.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO_2,
                             .commandBufferInfoCount = 1,
                             .pCommandBufferInfos =
                                 &(VkCommandBufferSubmitInfo){
                                     .sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_SUBMIT_INFO,
                                     .commandBuffer = b->command}},
            VK_NULL_HANDLE, false);
        uint64_t elapsed = bp_now() - begin;
        atomic_fetch_add(&g->video_barrier_submissions, 1);
        atomic_fetch_add(&g->video_barrier_ns, elapsed);
        bp_max(&g->max_video_barrier_ns, elapsed);
        bp_ff_video_barrier = false;
        if (result != VK_SUCCESS)
            atomic_store(&g->failed, true);
        break;
    }
}
static void bp_hardware_unlock(AVHWDeviceContext *ctx, uint32_t qf, uint32_t qidx) {
    bp_gpu *g = ctx->user_opaque;
    if (bp_render_queue(g, qf))
        g->vk->unlock_queue(g->vk, qf, qidx);
    else
        pthread_mutex_unlock(&g->video_queue_lock[qf]);
    bp_ff_submit_gpu = NULL;
}
#endif
static VkResult bp_ff_submit2(VkQueue queue, uint32_t count, const VkSubmitInfo2 *submits,
                              VkFence fence, bool khr) {
    bp_gpu *g = bp_ff_submit_gpu;
    if (g && atomic_load(&g->failed))
        return VK_ERROR_DEVICE_LOST;
    bool ff = g != NULL;
    uint32_t family = bp_ff_submit_family, index = bp_ff_submit_index;
    if (!g)
        g = bp_trace_owner(queue, &family, &index);
    uint64_t serial = 0;
    if (g && g->submit_trace) {
        pthread_mutex_lock(&g->trace_mutex);
        serial = ++g->trace_serial;
        struct bp_submit_trace *r = &g->trace[(serial - 1) % BP_TRACE_DEPTH];
        *r = (struct bp_submit_trace){.serial = serial,
                                      .time_ns = bp_now(),
                                      .thread = (uintptr_t)pthread_self(),
                                      .queue = (uintptr_t)queue,
                                      .event = bp_ff_video_barrier ? "video-barrier"
                                               : ff                ? "ff-submit"
                                                                   : "pl-submit",
                                      .family = family,
                                      .index = index,
                                      .submit_count = count,
                                      .result = VK_NOT_READY};
        for (uint32_t s = 0; s < count; s++) {
            for (uint32_t i = 0; i < submits[s].commandBufferInfoCount; i++) {
                uint32_t n = r->command_count++;
                if (n < BP_TRACE_COMMANDS)
                    r->commands[n] = (uintptr_t)submits[s].pCommandBufferInfos[i].commandBuffer;
            }
            for (uint32_t i = 0; i < submits[s].waitSemaphoreInfoCount; i++) {
                const VkSemaphoreSubmitInfo *v = &submits[s].pWaitSemaphoreInfos[i];
                uint32_t n = r->wait_count++;
                if (n < BP_TRACE_SEMAPHORES)
                    r->waits[n] =
                        (struct bp_trace_sem){(uintptr_t)v->semaphore, v->value, v->stageMask};
            }
            for (uint32_t i = 0; i < submits[s].signalSemaphoreInfoCount; i++) {
                const VkSemaphoreSubmitInfo *v = &submits[s].pSignalSemaphoreInfos[i];
                uint32_t n = r->signal_count++;
                if (n < BP_TRACE_SEMAPHORES)
                    r->signals[n] =
                        (struct bp_trace_sem){(uintptr_t)v->semaphore, v->value, v->stageMask};
            }
        }
        pthread_mutex_unlock(&g->trace_mutex);
    }
    PFN_vkQueueSubmit2 submit =
        g ? (khr ? (PFN_vkQueueSubmit2)g->trace_submit2_khr : g->trace_submit2) : NULL;
    VkResult result = submit ? submit(queue, count, submits, fence)
                             : vkQueueSubmit2(queue, count, submits, fence);
    if (g && result < 0)
        atomic_store(&g->failed, true);
    if (serial) {
        pthread_mutex_lock(&g->trace_mutex);
        struct bp_submit_trace *r = &g->trace[(serial - 1) % BP_TRACE_DEPTH];
        if (r->serial == serial) {
            r->result = result;
            r->end_ns = bp_now();
        }
        pthread_mutex_unlock(&g->trace_mutex);
    }
    return result;
}
static VKAPI_ATTR VkResult VKAPI_CALL bp_ff_queue_submit2(VkQueue queue, uint32_t count,
                                                          const VkSubmitInfo2 *submits,
                                                          VkFence fence) {
    return bp_ff_submit2(queue, count, submits, fence, false);
}
static VKAPI_ATTR VkResult VKAPI_CALL bp_ff_queue_submit2_khr(VkQueue queue, uint32_t count,
                                                              const VkSubmitInfo2 *submits,
                                                              VkFence fence) {
    return bp_ff_submit2(queue, count, submits, fence, true);
}
static VKAPI_ATTR VkResult VKAPI_CALL
bp_trace_create_image_view(VkDevice device, const VkImageViewCreateInfo *info,
                           const VkAllocationCallbacks *allocation, VkImageView *view) {
    VkResult result = vkCreateImageView(device, info, allocation, view);
    bp_gpu *g = bp_trace_device_owner(device);
    if (g && result == VK_SUCCESS) {
        pthread_mutex_lock(&g->trace_mutex);
        uint64_t serial = ++g->trace_view_serial;
        g->trace_views[(serial - 1) % BP_TRACE_VIEWS] =
            (struct bp_view_trace){.serial = serial,
                                   .time_ns = bp_now(),
                                   .view = (uintptr_t)*view,
                                   .image = (uintptr_t)info->image,
                                   .format = info->format,
                                   .range = info->subresourceRange,
                                   .live = true};
        pthread_mutex_unlock(&g->trace_mutex);
    }
    return result;
}
static VKAPI_ATTR void VKAPI_CALL bp_trace_destroy_image_view(
    VkDevice device, VkImageView view, const VkAllocationCallbacks *allocation) {
    bp_gpu *g = bp_trace_device_owner(device);
    if (g) {
        pthread_mutex_lock(&g->trace_mutex);
        for (int i = 0; i < BP_TRACE_VIEWS; i++)
            if (g->trace_views[i].view == (uintptr_t)view)
                g->trace_views[i].live = false;
        pthread_mutex_unlock(&g->trace_mutex);
    }
    vkDestroyImageView(device, view, allocation);
}
static VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL bp_ff_get_device_proc(VkDevice device,
                                                                      const char *name) {
    PFN_vkVoidFunction original = vkGetDeviceProcAddr(device, name);
    if (original && !strcmp(name, "vkQueueSubmit2"))
        return (PFN_vkVoidFunction)bp_ff_queue_submit2;
    if (original && !strcmp(name, "vkQueueSubmit2KHR"))
        return (PFN_vkVoidFunction)bp_ff_queue_submit2_khr;
    if (original && !strcmp(name, "vkCreateImageView"))
        return (PFN_vkVoidFunction)bp_trace_create_image_view;
    if (original && !strcmp(name, "vkDestroyImageView"))
        return (PFN_vkVoidFunction)bp_trace_destroy_image_view;
    return original;
}
static VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL bp_ff_get_instance_proc(VkInstance instance,
                                                                        const char *name) {
    if (!strcmp(name, "vkGetDeviceProcAddr"))
        return (PFN_vkVoidFunction)bp_ff_get_device_proc;
    PFN_vkVoidFunction original =
        bp_vulkan_priority_proc(name, vkGetInstanceProcAddr(instance, name));
    // Both loaders may resolve device commands through either resolver.
    // FFmpeg also uses it for unconditional prefix-error fail-stop. The owned
    // libplacebo context installs it only for the opt-in diagnostic.
    if (original && !strcmp(name, "vkQueueSubmit2"))
        return (PFN_vkVoidFunction)bp_ff_queue_submit2;
    if (original && !strcmp(name, "vkQueueSubmit2KHR"))
        return (PFN_vkVoidFunction)bp_ff_queue_submit2_khr;
    if (original && !strcmp(name, "vkCreateImageView"))
        return (PFN_vkVoidFunction)bp_trace_create_image_view;
    if (original && !strcmp(name, "vkDestroyImageView"))
        return (PFN_vkVoidFunction)bp_trace_destroy_image_view;
    return original;
}
static int bp_video_barrier_prepare(bp_gpu *g, uint32_t family) {
    for (uint32_t i = 0; i < g->video_barrier_count; i++)
        if (g->video_barriers[i].family == family)
            return g->video_barriers[i].prepared;
    if (g->video_barrier_count >= 64)
        return 0;
    struct bp_video_barrier *b = &g->video_barriers[g->video_barrier_count++];
    b->family = family;
    b->index = 0;
    vkGetDeviceQueue(g->vk->device, family, 0, &b->queue);
    if (vkCreateFence(g->vk->device,
                      &(VkFenceCreateInfo){.sType = VK_STRUCTURE_TYPE_FENCE_CREATE_INFO}, NULL,
                      &b->fence) != VK_SUCCESS)
        return 0;
    if (vkCreateCommandPool(
            g->vk->device,
            &(VkCommandPoolCreateInfo){.sType = VK_STRUCTURE_TYPE_COMMAND_POOL_CREATE_INFO,
                                       .queueFamilyIndex = family},
            NULL, &b->pool) != VK_SUCCESS)
        return 0;
    if (vkAllocateCommandBuffers(
            g->vk->device,
            &(VkCommandBufferAllocateInfo){.sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_ALLOCATE_INFO,
                                           .commandPool = b->pool,
                                           .level = VK_COMMAND_BUFFER_LEVEL_PRIMARY,
                                           .commandBufferCount = 1},
            &b->command) != VK_SUCCESS)
        return 0;
    // This immutable barrier may be in flight in multiple submissions. Never
    // reset or rerecord it; the final per-queue tail fence owns its lifetime.
    if (vkBeginCommandBuffer(
            b->command, &(VkCommandBufferBeginInfo){
                            .sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO,
                            .flags = VK_COMMAND_BUFFER_USAGE_SIMULTANEOUS_USE_BIT}) != VK_SUCCESS)
        return 0;
    PFN_vkCmdPipelineBarrier2 barrier =
        (PFN_vkCmdPipelineBarrier2)vkGetDeviceProcAddr(g->vk->device, "vkCmdPipelineBarrier2");
    if (!barrier)
        barrier = (PFN_vkCmdPipelineBarrier2)vkGetDeviceProcAddr(g->vk->device,
                                                                 "vkCmdPipelineBarrier2KHR");
    if (!barrier)
        return 0;
    barrier(b->command,
            &(VkDependencyInfo){
                .sType = VK_STRUCTURE_TYPE_DEPENDENCY_INFO,
                .memoryBarrierCount = 1,
                .pMemoryBarriers = &(VkMemoryBarrier2){
                    .sType = VK_STRUCTURE_TYPE_MEMORY_BARRIER_2,
                    .srcStageMask = VK_PIPELINE_STAGE_2_VIDEO_DECODE_BIT_KHR,
                    .srcAccessMask = VK_ACCESS_2_VIDEO_DECODE_WRITE_BIT_KHR,
                    .dstStageMask = VK_PIPELINE_STAGE_2_ALL_COMMANDS_BIT,
                    .dstAccessMask = VK_ACCESS_2_MEMORY_READ_BIT | VK_ACCESS_2_MEMORY_WRITE_BIT}});
    b->prepared = vkEndCommandBuffer(b->command) == VK_SUCCESS;
    return b->prepared;
}
static int bp_video_barriers_finish(bp_gpu *g) {
    VkFence fences[64];
    uint32_t count = 0;
    for (uint32_t i = 0; i < g->video_barrier_count; i++) {
        struct bp_video_barrier *b = &g->video_barriers[i];
        if (!b->used)
            continue;
        if (!b->cleanup_submitted) {
            if (bp_render_queue(g, b->family))
                g->vk->lock_queue(g->vk, b->family, b->index);
            else
                pthread_mutex_lock(&g->video_queue_lock[b->family]);
            VkResult result = vkQueueSubmit2(
                b->queue, 1, &(VkSubmitInfo2){.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO_2}, b->fence);
            if (bp_render_queue(g, b->family))
                g->vk->unlock_queue(g->vk, b->family, b->index);
            else
                pthread_mutex_unlock(&g->video_queue_lock[b->family]);
            if (result != VK_SUCCESS)
                return 0;
            b->cleanup_submitted = true;
        }
        fences[count++] = b->fence;
    }
    return !count ||
           vkWaitForFences(g->vk->device, count, fences, VK_TRUE, 100000000) == VK_SUCCESS;
}
static void bp_hardware_free(AVHWDeviceContext *ctx) {
    bp_gpu_release(ctx->user_opaque);
}
void *bp_gpu_hardware_device(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return NULL;
    if (g->hardware)
        return g->hardware;
    if (!g->vk) {
        snprintf(g->hardware_reason, sizeof(g->hardware_reason),
                 "borrowed pl_gpu does not expose Vulkan device/queue ownership");
        return NULL;
    }
    int video_enabled = 0;
    for (int i = 0; i < g->vk->num_extensions; i++)
        if (!strcmp(g->vk->extensions[i], "VK_KHR_video_decode_queue"))
            video_enabled = 1;
    if (!video_enabled) {
        snprintf(g->hardware_reason, sizeof(g->hardware_reason),
                 "VK_KHR_video_decode_queue unavailable; software fallback");
        return NULL;
    }
    AVBufferRef *buffer = av_hwdevice_ctx_alloc(AV_HWDEVICE_TYPE_VULKAN);
    if (!buffer)
        return NULL;
    AVHWDeviceContext *ctx = (AVHWDeviceContext *)buffer->data;
    AVVulkanDeviceContext *vk = ctx->hwctx;
    ctx->user_opaque = g;
    ctx->free = bp_hardware_free;
    atomic_fetch_add(&g->references, 1);
    vk->inst = g->vk->instance;
    vk->phys_dev = g->vk->phys_device;
    vk->act_dev = g->vk->device;
    vk->get_proc_addr = g->vk->get_proc_addr;
    // The FF-only submit wrapper also stops subsequent native work if the
    // prefix barrier fails; a void queue-lock callback cannot return an error.
    vk->get_proc_addr = bp_ff_get_instance_proc;
    vk->device_features = *g->vk->features;
    // FFmpeg currently infers maintenance features from extension names.
    // Advertising maintenance2 without videoMaintenance2 caused VUID10398.
    // The renderer does not enable either maintenance feature, so do not
    // advertise these extensions to the borrowed FFmpeg context.
    free(g->hardware_extensions);
    g->hardware_extensions = calloc(g->vk->num_extensions, sizeof(*g->hardware_extensions));
    if (!g->hardware_extensions) {
        av_buffer_unref(&buffer);
        return NULL;
    }
    for (int i = 0; i < g->vk->num_extensions; i++) {
        const char *extension = g->vk->extensions[i];
        if (!strcmp(extension, "VK_KHR_video_maintenance1") ||
            !strcmp(extension, "VK_KHR_video_maintenance2"))
            continue;
        g->hardware_extensions[vk->nb_enabled_dev_extensions++] = extension;
    }
    vk->enabled_dev_extensions = g->hardware_extensions;
#if FF_API_VULKAN_SYNC_QUEUES
    // FFmpeg 9's replacement requires internally synchronized queues at
    // VkDevice creation, which libplacebo cannot request. Its legacy callbacks
    // are still required to share libplacebo's existing queue locks safely.
#pragma GCC diagnostic push
#pragma GCC diagnostic ignored "-Wdeprecated-declarations"
    vk->lock_queue = bp_hardware_lock;
    vk->unlock_queue = bp_hardware_unlock;
#pragma GCC diagnostic pop
#else
    snprintf(g->hardware_reason, sizeof(g->hardware_reason),
             "shared queue lock API unavailable; software fallback");
    av_buffer_unref(&buffer);
    return NULL;
#endif
    uint32_t count = 0;
    vkGetPhysicalDeviceQueueFamilyProperties2(vk->phys_dev, &count, NULL);
    if (count > 64) {
        av_buffer_unref(&buffer);
        return NULL;
    }
    VkQueueFamilyProperties2 properties[64] = {0};
    VkQueueFamilyVideoPropertiesKHR videos[64] = {0};
    for (uint32_t i = 0; i < count; i++) {
        properties[i].sType = VK_STRUCTURE_TYPE_QUEUE_FAMILY_PROPERTIES_2;
        properties[i].pNext = &videos[i];
        videos[i].sType = VK_STRUCTURE_TYPE_QUEUE_FAMILY_VIDEO_PROPERTIES_KHR;
    }
    vkGetPhysicalDeviceQueueFamilyProperties2(vk->phys_dev, &count, properties);
    for (uint32_t i = 0; i < count; i++) {
        if (!bp_render_queue(g, i) &&
            !(properties[i].queueFamilyProperties.queueFlags & VK_QUEUE_VIDEO_DECODE_BIT_KHR))
            continue;
        unsigned queues = properties[i].queueFamilyProperties.queueCount;
        // libplacebo creates every queue but its lock API covers the active
        // queue_count subset. FFmpeg may only submit through that same subset.
        if (bp_render_queue(g, i)) {
            queues = 0;
            if (i == g->vk->queue_graphics.index)
                queues = g->vk->queue_graphics.count;
            if (i == g->vk->queue_compute.index && g->vk->queue_compute.count > queues)
                queues = g->vk->queue_compute.count;
            if (i == g->vk->queue_transfer.index && g->vk->queue_transfer.count > queues)
                queues = g->vk->queue_transfer.count;
        }
        if (properties[i].queueFamilyProperties.queueFlags & VK_QUEUE_VIDEO_DECODE_BIT_KHR) {
            // The direct decode-write barrier is specific to one queue.
            // Advertise one video queue per family to keep that guarantee.
            queues = 1;
            if (!bp_video_barrier_prepare(g, i)) {
                snprintf(g->hardware_reason, sizeof(g->hardware_reason),
                         "native video barrier setup unavailable; software fallback");
                av_buffer_unref(&buffer);
                return NULL;
            }
        }
        vk->qf[vk->nb_qf++] =
            (AVVulkanDeviceQueueFamily){.idx = i,
                                        .num = queues,
                                        .flags = properties[i].queueFamilyProperties.queueFlags,
                                        .video_caps = videos[i].videoCodecOperations};
    }
    int err = av_hwdevice_ctx_init(buffer);
    if (err < 0) {
        av_strerror(err, g->hardware_reason, sizeof(g->hardware_reason));
        av_buffer_unref(&buffer);
        return NULL;
    }
    snprintf(
        g->hardware_reason, sizeof(g->hardware_reason),
        "FFmpeg Vulkan shares renderer VkDevice/queue locks; direct video-write barrier; one video queue per family");
    g->hardware = buffer;
    return buffer;
}
const char *bp_gpu_hardware_reason(bp_gpu *g) {
    return g->hardware_reason;
}
const char *bp_gpu_name(bp_gpu *g) {
    return g->name;
}
bp_gpu_info bp_gpu_probe_info(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (!g->vk)
        return g->info;
    VkPhysicalDeviceDriverProperties driver = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_DRIVER_PROPERTIES};
    VkPhysicalDeviceProperties2 properties = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PROPERTIES_2, .pNext = &driver};
    vkGetPhysicalDeviceProperties2(g->vk->phys_device, &properties);
    bp_gpu_info info = {.driver_version = properties.properties.driverVersion,
                        .api_version = properties.properties.apiVersion};
    memcpy(info.driver_name, driver.driverName, sizeof(info.driver_name));
    memcpy(info.driver_info, driver.driverInfo, sizeof(info.driver_info));
    uint32_t count = 0;
    if (vkEnumerateDeviceExtensionProperties(g->vk->phys_device, NULL, &count, NULL) ==
        VK_SUCCESS) {
        VkExtensionProperties *extensions = calloc(count, sizeof(*extensions));
        if (extensions && vkEnumerateDeviceExtensionProperties(g->vk->phys_device, NULL, &count,
                                                               extensions) == VK_SUCCESS) {
            for (uint32_t i = 0; i < count; i++) {
                const char *name = extensions[i].extensionName;
                if (!strcmp(name, "VK_EXT_present_timing"))
                    info.present_timing = 1;
                if (!strcmp(name, "VK_KHR_present_id2"))
                    info.present_id2 = 1;
                if (!strcmp(name, "VK_KHR_present_wait2"))
                    info.present_wait2 = 1;
                if (!strcmp(name, "VK_EXT_hdr_metadata"))
                    info.hdr_metadata = 1;
            }
        }
        free(extensions);
    }
    count = 0;
    if (vkEnumerateInstanceExtensionProperties(NULL, &count, NULL) == VK_SUCCESS) {
        VkExtensionProperties *extensions = calloc(count, sizeof(*extensions));
        if (extensions &&
            vkEnumerateInstanceExtensionProperties(NULL, &count, extensions) == VK_SUCCESS) {
            for (uint32_t i = 0; i < count; i++)
                if (!strcmp(extensions[i].extensionName, "VK_EXT_swapchain_colorspace"))
                    info.swapchain_colorspace = 1;
        }
        free(extensions);
    }
    return info;
}
#ifdef BP_PERF_PROBE
bp_texture *bp_perf_target(bp_gpu *g, int w, int h) {
    BP_OBJECT_GUARD;
    pl_fmt fmt = NULL;
    for (int i = 0; i < g->gpu->num_formats; i++) {
        pl_fmt f = g->gpu->formats[i];
        if (f->type == PL_FMT_UNORM && f->num_components == 4 && f->component_depth[0] == 10 &&
            f->component_depth[1] == 10 && f->component_depth[2] == 10 &&
            f->component_depth[3] == 2 && (f->caps & PL_FMT_CAP_RENDERABLE)) {
            fmt = f;
            break;
        }
    }
    if (!fmt)
        return NULL;
    bp_texture *t = calloc(1, sizeof(*t));
    if (!t)
        return NULL;
    t->tex =
        pl_tex_create(g->gpu, pl_tex_params(.w = w, .h = h, .format = fmt, .renderable = true));
    if (!t->tex) {
        free(t);
        return NULL;
    }
    g->live_textures++;
    return t;
}
#endif
bp_texture *bp_texture_create(bp_gpu *g, int w, int h, int bits) {
    BP_OBJECT_GUARD;
    pl_fmt fmt = pl_find_fmt(g->gpu, PL_FMT_FLOAT, 4, bits, bits,
                             PL_FMT_CAP_SAMPLEABLE | PL_FMT_CAP_RENDERABLE | PL_FMT_CAP_STORABLE);
    if (!fmt)
        return NULL;
    bp_texture *t = calloc(1, sizeof(*t));
    if (!t)
        return NULL;
    t->tex = pl_tex_create(g->gpu, pl_tex_params(.w = w, .h = h, .format = fmt, .sampleable = true,
                                                 .renderable = true, .storable = true,
                                                 .host_readable = true, .host_writable = true,
                                                 .blit_src = true, .blit_dst = true));
    if (!t->tex) {
        free(t);
        return NULL;
    }
    g->live_textures++;
    return t;
}
void bp_texture_destroy(bp_gpu *g, bp_texture *t) {
    BP_OBJECT_GUARD;
    if (!t)
        return;
    // Quarantine objects after failure and while a mapped source still uses
    // them. The process must stop; freeing live objects would hide a UAF.
    if (bp_gpu_failed(g))
        return;
    if (g->active_frame) {
        if (t->tex == g->active_frame->target)
            return;
        for (int i = 0; i < g->active_frame->image.num_planes; i++)
            if (t->tex == g->active_frame->image.planes[i].texture)
                return;
    }
    if (!t->borrowed)
        pl_tex_destroy(g->gpu, &t->tex);
    g->live_textures--;
    free(t);
}
bp_texture *bp_texture_wrap(bp_gpu *g, void *texture) {
    BP_OBJECT_GUARD;
    if (!texture || bp_gpu_failed(g))
        return NULL;
    bp_texture *t = calloc(1, sizeof(*t));
    if (!t)
        return NULL;
    t->tex = (pl_tex)texture;
    t->borrowed = true;
    g->live_textures++;
    return t;
}
bp_texture_shape bp_texture_rebind(bp_texture *t, void *texture) {
    BP_OBJECT_GUARD;
    if (!t)
        return (bp_texture_shape){0};
    if (t && t->borrowed)
        t->tex = (pl_tex)texture;
    // Return the new target's metadata under the same guard: the render
    // thread needs all three values on every swapchain acquisition.
    return (bp_texture_shape){t->tex->params.w, t->tex->params.h,
                              t->tex->params.format->component_depth[0]};
}
int bp_texture_width(bp_texture *t) {
    BP_OBJECT_GUARD;
    return t->tex->params.w;
}
int bp_texture_height(bp_texture *t) {
    BP_OBJECT_GUARD;
    return t->tex->params.h;
}
int bp_texture_bits(bp_texture *t) {
    BP_OBJECT_GUARD;
    return t->tex->params.format->component_depth[0];
}
void *bp_gpu_handle(bp_gpu *g) {
    BP_OBJECT_GUARD;
    return (void *)g->gpu;
}
void *bp_texture_handle(bp_texture *t) {
    BP_OBJECT_GUARD;
    return (void *)t->tex;
}
int bp_texture_upload(bp_gpu *g, bp_texture *t, const void *data) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g) || !t || !data || !g->gpu->limits.buf_transfer)
        return 0;
    const struct pl_tex_params *params = &t->tex->params;
    // pl_tex_transfer_size is internal in this installed API. Check each
    // multiplication before allocating the tightly packed two-dimensional copy.
    size_t pixel = params->format->texel_size;
    if (params->w <= 0 || params->h <= 0 || !pixel || (size_t)params->w > SIZE_MAX / pixel)
        return 0;
    size_t row = (size_t)params->w * pixel;
    if ((size_t)params->h > SIZE_MAX / row)
        return 0;
    size_t size = row * (size_t)params->h;
    if (size > g->gpu->limits.max_buf_size)
        return 0;
    // libplacebo 7.360.1's unmapped vk_buf_write tracks CmdUpdateBuffer as
    // COPY rather than CLEAR. Mandatory mapped staging avoids that writer;
    // pl_buf_write retains the backend's noncoherent flush bookkeeping.
    pl_buf staging =
        pl_buf_create(g->gpu, pl_buf_params(.size = size, .host_writable = true,
                                            .host_mapped = true, .memory_type = PL_BUF_MEM_HOST));
    if (!staging)
        return 0;
    pl_buf_write(g->gpu, staging, 0, data, size);
    int ok = pl_tex_upload(g->gpu, pl_tex_transfer_params(.tex = t->tex, .buf = staging));
    // Static/setup uploads may block. This wait owns the staging lifetime;
    // it is not being used to repair the missing UpdateBuffer dependency.
    pl_gpu_finish(g->gpu);
    if (bp_gpu_failed(g))
        return 0; // quarantine resources after device failure
    pl_buf_destroy(g->gpu, &staging);
    return ok;
}
int bp_texture_download(bp_gpu *g, bp_texture *t, void *data) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return 0;
    return pl_tex_download(g->gpu, pl_tex_transfer_params(.tex = t->tex, .ptr = data));
}
void bp_texture_clear(bp_gpu *g, bp_texture *t, const float rgba[4]) {
    BP_OBJECT_GUARD;
    if (!bp_gpu_failed(g)) {
        pl_tex_clear(g->gpu, t->tex, rgba);
        pl_gpu_flush(g->gpu);
    }
}
int bp_gpu_failed(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (!g || !g->gpu)
        return 1;
    if (atomic_load(&g->failed))
        return 1;
    if (pl_gpu_is_failed(g->gpu)) {
        atomic_store(&g->failed, true);
        return 1;
    }
    return 0;
}
void bp_gpu_finish(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (!bp_gpu_failed(g))
        pl_gpu_finish(g->gpu);
}
uint64_t bp_gpu_time(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (g && bp_lock_depth == 1) {
        atomic_fetch_add(&g->timer_calls, 1);
        atomic_fetch_add(&g->timer_object_wait_ns, bp_outer_lock_wait_ns);
        bp_max(&g->max_timer_object_wait_ns, bp_outer_lock_wait_ns);
        atomic_store(&g->last_timer_object_wait_ns, bp_outer_lock_wait_ns);
    }
    if (bp_gpu_failed(g) || !g->timer)
        return 0;
    uint64_t result = pl_timer_query(g->gpu, g->timer);
    return bp_gpu_failed(g) ? 0 : result;
}
int bp_clamp_available_slot(uint32_t unavailable) {
    for (int i = 0; i < BP_CLAMP_READBACK_SLOTS; i++)
        if (!(unavailable & (UINT32_C(1) << i)))
            return i;
    return -1; // diagnostic skipped, never a rendering error
}
bp_clamp_feedback bp_clamp_record_dispatch(bp_clamp_feedback feedback, int counter, int requested) {
    if (counter >= 0)
        feedback.submitted++;
    else if (requested)
        feedback.clamps_skipped++;
    feedback.pending = (int)(feedback.submitted - feedback.completed);
    feedback.valid = feedback.submitted > 0 && !feedback.pending && !feedback.clamps_skipped;
    return feedback;
}
bp_clamp_feedback bp_gpu_poll_clamps(bp_gpu *g) {
    BP_OBJECT_GUARD;
    // Nested polling inside dispatch acquires no independent outer mutex.
    if (g && bp_lock_depth == 1) {
        atomic_fetch_add(&g->clamp_poll_calls, 1);
        atomic_fetch_add(&g->clamp_poll_object_wait_ns, bp_outer_lock_wait_ns);
        bp_max(&g->max_clamp_poll_object_wait_ns, bp_outer_lock_wait_ns);
        atomic_store(&g->last_clamp_poll_object_wait_ns, bp_outer_lock_wait_ns);
    }
    if (bp_gpu_failed(g)) {
        bp_clamp_feedback f = g ? g->clamps : (bp_clamp_feedback){0};
        f.failed = 1;
        f.valid = 0;
        f.pending = (int)(f.submitted - f.completed);
        return f;
    }
    // Zero timeout never waits. Mapped memory is accessed only after the GPU
    // releases this slot; no image download, transfer, or blocking buf_read.
    for (int i = 0; i < BP_CLAMP_READBACK_SLOTS; i++)
        if (g->clamp_pending[i] && !pl_buf_poll(g->gpu, g->clamp_counter[i], 0)) {
            uint32_t count;
            memcpy(&count, g->clamp_counter[i]->data, sizeof(count));
            g->clamps.clamped_pixels += count;
            g->clamps.completed++;
            g->clamp_pending[i] = false;
        }
    g->clamps.pending = (int)(g->clamps.submitted - g->clamps.completed);
    g->clamps.valid = g->clamps.submitted > 0 && !g->clamps.pending && !g->clamps.clamps_skipped;
    if (bp_gpu_failed(g)) {
        g->clamps.failed = 1;
        g->clamps.valid = 0;
    }
    return g->clamps;
}
int bp_gpu_reset_clamps(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return 0;
    if (bp_gpu_poll_clamps(g).pending)
        return 0;
    memset(&g->clamps, 0, sizeof(g->clamps));
    return 1;
}
// Upload changed CPU bitmaps through mapped staging, without a GPU finish.
static int bp_stage_upload(bp_gpu *g, pl_buf *staging, const void *pixels, size_t size,
                           struct pl_tex_transfer_params transfer) {
    // Reuse the mapped staging buffer unless a previous upload still reads it.
    if (*staging && ((*staging)->params.size < size || pl_buf_poll(g->gpu, *staging, 0)))
        pl_buf_destroy(g->gpu, staging);
    if (!*staging) {
        size_t want = size < ((size_t)1 << 20) ? ((size_t)1 << 20) : size;
        if (want > g->gpu->limits.max_buf_size)
            want = size;
        if (want > g->gpu->limits.max_buf_size)
            return 0;
        *staging = pl_buf_create(g->gpu, pl_buf_params(.size = want, .host_writable = true,
                                                       .host_mapped = true,
                                                       .memory_type = PL_BUF_MEM_HOST));
        if (!*staging)
            return 0;
    }
    pl_buf_write(g->gpu, *staging, 0, pixels, size);
    transfer.buf = *staging;
    return pl_tex_upload(g->gpu, &transfer);
}
#include "interface_layer.inc"
int bp_dispatch_scanline(bp_gpu *g, bp_texture *target, bp_texture *source, bp_params params,
                         int emitters) {
    const char *body = emitters ? "color=emitter_offsets(ivec2(gl_FragCoord.xy));"
                                : "color=scanline(ivec2(gl_FragCoord.xy));";
    return bp_dispatch_halo(g, target, source, source, source, NULL, NULL, NULL, params, body, 0);
}
// The history pattern selects the header variant (#define tex1 tex0 ...).
extern int bp_go_source_gate(uintptr_t handle);
void bp_set_source_gate(bp_gpu *g, uintptr_t handle) {
    g->source_gate = handle;
}
uint64_t bp_paced_refresh_submit_ns(bp_gpu *g) {
    return atomic_load(&g->paced_refresh_submit_ns);
}

static int bp_alias_variant(const void *a, const void *b, const void *c) {
    return a == b ? (a == c ? 4 : 1) : (a == c ? 2 : (b == c ? 3 : 0));
}
#include "beam_pass.h"
// halo0..2 are the low-resolution halation images of the three fields. They
// alias exactly like tex0..2 (one per field slot), so they add no shader
// variant; NULL binds black stand-ins with the same alias pattern. A scanline
// body selects a picture pass. Refreshes pass NULL and choose the beam body.
int bp_dispatch_halo(bp_gpu *g, bp_texture *target, bp_texture *t0, bp_texture *t1, bp_texture *t2,
                     bp_texture *h0, bp_texture *h1, bp_texture *h2, bp_params params,
                     const char *scanline, int program) {
    BP_OBJECT_GUARD;
    if (g && !scanline && bp_lock_depth == 1) {
        atomic_fetch_add(&g->refresh_calls, 1);
        atomic_fetch_add(&g->refresh_object_wait_ns, bp_outer_lock_wait_ns);
        bp_max(&g->max_refresh_object_wait_ns, bp_outer_lock_wait_ns);
        atomic_store(&g->last_refresh_object_wait_ns, bp_outer_lock_wait_ns);
    }
    if (bp_gpu_failed(g))
        return -2;
    int variant = bp_alias_variant(t0, t1, t2);
    pl_tex halos[3];
    if (h0 || h1 || h2) {
        if (!h0 || !h1 || !h2 || bp_alias_variant(h0, h1, h2) != variant)
            return 0;
        halos[0] = h0->tex;
        halos[1] = h1->tex;
        halos[2] = h2->tex;
    } else {
        // Stand-ins follow the field textures' alias pattern.
        bp_texture *textures[] = {t0, t1, t2};
        for (int i = 0; i < 3; i++) {
            int first = i;
            for (int j = 0; j < i; j++)
                if (textures[j] == textures[i]) {
                    first = j;
                    break;
                }
            halos[i] = g->halo_dummy[first];
        }
    }
    const float *p = params.v;
    int counter = -1;
    if (!scanline && p[BP_U_COUNT_CLAMPS] > 0.5f) {
        bp_gpu_poll_clamps(g);
        if (bp_gpu_failed(g))
            return -2;
        uint32_t unavailable = 0;
        for (int i = 0; i < BP_CLAMP_READBACK_SLOTS; i++)
            if (g->clamp_pending[i])
                unavailable |= UINT32_C(1) << i;
        while ((counter = bp_clamp_available_slot(unavailable)) >= 0) {
            if (!pl_buf_poll(g->gpu, g->clamp_counter[counter], 0))
                break;
            unavailable |= UINT32_C(1) << counter;
        }
        if (bp_gpu_failed(g))
            return -2;
        // Measurement is optional. Exhaustion leaves every busy slot untouched
        // and selects the identical shader without its counter descriptor.
        if (counter >= 0)
            memset(g->clamp_counter[counter]->data, 0, sizeof(uint32_t));
    }
    bool ok;
    struct bp_refresh_pass *pass = &g->pass[!!scanline];
    bool visible = pass->first == 0;
    const float *regions = &g->interface_regions[0][0];
    float unobstructed[12];
    if (visible && g->interface_regions[2][3] > 0) {
        const float *toast = g->interface_regions[2];
        float bottom = toast[1] + toast[3];
        if ((t0->subtitle_top && t0->subtitle_top - 1 < bottom) ||
            (t1->subtitle_top && t1->subtitle_top - 1 < bottom) ||
            (t2->subtitle_top && t2->subtitle_top - 1 < bottom)) {
            // The toast never paints over positioned subtitles. A toast-only
            // atlas can disappear entirely with the ordinary beam pass.
            visible = regions[3] > 0 || regions[7] > 0;
            memcpy(unobstructed, regions, sizeof(unobstructed));
            unobstructed[11] = 0;
            regions = unobstructed;
        }
    }
    // Compile each uncounted program once, during native startup warmup.
    // Custom headers keep pl_dispatch (calibration can supply arbitrary GLSL).
    // A second target format also falls back rather than replacing a live pass.
    if (!scanline && counter < 0 && program >= 0 && program < 3 && g->special_header[0][0]) {
        struct bp_beam_cache *cache = &g->beam_cache[visible];
        bp_beam_pass **cached = &cache->passes[program][variant];
        if (!cache->tried[program][variant]) {
            cache->tried[program][variant] = true;
            *cached = bp_beam_pass_create(g, target, variant, program, visible);
        }
        if (*cached && (*cached)->pass->params.target_format->signature ==
                           target->tex->params.format->signature) {
            pl_tex objects[] = {t0->tex, t1->tex, t2->tex, halos[0], halos[1], halos[2]};
            BP_PERF_START(pass_start);
            bp_beam_pass_run(g, *cached, target->tex, objects, &params, visible, regions);
            BP_PERF_END(pass_start, "span/beam_pass_run");
            ok = !bp_gpu_failed(g);
            goto submitted;
        }
        if (bp_gpu_failed(g))
            return -2;
    }
    BP_PERF_START(assemble_start);
    pl_dispatch dispatch = scanline ? g->picture_dispatch : g->dispatch;
    pl_dispatch_reset_frame(dispatch);
    pl_shader sh = pl_dispatch_begin(dispatch);
    struct pl_shader_desc *desc = pass->descriptors;
    const char *names[] = {"tex0", "tex1", "tex2", "halo0", "halo1", "halo2"};
    pl_tex objects[] = {t0->tex, t1->tex, t2->tex, halos[0], halos[1], halos[2]};
    int nd = 1;
    for (int i = 0; i < 6; i++) {
        int alias = -1;
        for (int j = (i / 3) * 3; j < i; j++)
            if (objects[j] == objects[i]) {
                alias = j;
                break;
            }
        if (alias >= 0)
            continue;
        desc[nd] = (struct pl_shader_desc){0};
        desc[nd].desc.name = names[i];
        desc[nd].desc.type = PL_DESC_SAMPLED_TEX;
        desc[nd].binding.object = objects[i];
        // Halos are smooth low-res glows read with one hardware-bilinear
        // tap per field (halo.glsl halo_bilinear); fields stay nearest.
        desc[nd].binding.sample_mode = i >= 3 ? PL_TEX_SAMPLE_LINEAR : PL_TEX_SAMPLE_NEAREST;
        desc[nd].binding.address_mode = PL_TEX_ADDRESS_CLAMP;
        nd++;
    }
    struct pl_buffer_var count_var = {.var = pl_var_uint("clamped_pixels")};
    if (counter >= 0) {
        count_var.layout = pl_std430_layout(0, &count_var.var);
        desc[nd] = (struct pl_shader_desc){0};
        desc[nd].desc.name = "clamp_counter";
        desc[nd].desc.type = PL_DESC_BUF_STORAGE;
        desc[nd].desc.access = PL_DESC_ACCESS_READWRITE;
        desc[nd].binding.object = g->clamp_counter[counter];
        desc[nd].buffer_vars = &count_var;
        desc[nd].num_buffer_vars = 1;
        nd++;
    }
    struct pl_shader_var *vars = pass->variables;
    const char *vnames[] = {"p0", "p1", "p2", "p3", "p4", "p5", "p6", "p7", "p8", "p9"};
    for (int i = 0; i < 10; i++) {
        vars[i].var = pl_var_vec4(vnames[i]);
        vars[i].data = p + 4 * i;
        vars[i].dynamic = true;
    }
    int first = visible ? 0 : 1;
    if (visible)
        vars[11].data = regions;
    struct pl_custom_shader custom = {
        .prelude = counter >= 0 ? "#define BP_COUNT_CLAMPS\n" : NULL,
        .header = program > 0 && program <= 2 && g->special_header[program - 1][variant]
                      ? g->special_header[program - 1][variant]
                      : g->header[variant],
        .body = scanline  ? scanline
                : visible ? pass->body
                          : BP_BEAM_BODY,
        .description = scanline ? "area integrated scanlines" : "Blur Busters beam, grille, PQ",
        .output = PL_SHADER_SIG_COLOR,
        .descriptors = &desc[first],
        .num_descriptors = nd - first,
        .variables = vars,
        .num_variables = visible ? pass->num_variables : 10,
    };
    ok = pl_shader_custom(sh, &custom);
    BP_PERF_END(assemble_start, "span/beam_assemble");
    if (!ok) {
        pl_dispatch_abort(dispatch, &sh);
        return 0;
    }
    BP_PERF_START(finish_start);
    ok = pl_dispatch_finish(dispatch, pl_dispatch_params(.shader = &sh, .target = target->tex,
                                                         .timer = scanline ? NULL : g->timer));
    BP_PERF_END(finish_start, "span/beam_dispatch_finish");
submitted:
    // Per-source-frame passes are submitted one at a time: there is one GFX
    // ring, and a compositor job queued behind us waits for the whole
    // submission already on it. One pass (<= ~0.45 ms at 4K) per submit
    // instead of the frame's whole chain (~1.5 ms) in one.
    if (ok && scanline)
        pl_gpu_flush(g->gpu);
    if (ok && !scanline) {
        if (counter >= 0)
            g->clamp_pending[counter] = true;
        g->clamps = bp_clamp_record_dispatch(g->clamps, counter, p[BP_U_COUNT_CLAMPS] > 0.5f);
        // Counter-less refreshes have no buffer poll to submit pending GPU
        // commands. Flush every refresh explicitly, without waiting for work.
        if (g->source_gate)
            atomic_store(&g->paced_refresh_submit_ns, bp_now());
        BP_PERF_START(refresh_flush_start);
        pl_gpu_flush(g->gpu);
        BP_PERF_END(refresh_flush_start, "span/beam_flush");
    }
    return bp_gpu_failed(g) ? -2 : ok;
}
// Per-source-frame look passes (glass, colour, chroma) on the picture
// worker's dispatch. Every pass binds src0 and src1 (src1 aliases src0 when
// NULL, always for the one-input passes), so each body is one pipeline.
int bp_look_pass(bp_gpu *g, bp_texture *target, int x0, int y0, int x1, int y1, bp_texture *s0,
                 bp_texture *s1, int linear, bp_params params, const char *header,
                 const char *body) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return -2;
    if (!target || !s0 || !header || !body || s0 == target || s1 == target || x0 < 0 || y0 < 0 ||
        x1 > target->tex->params.w || y1 > target->tex->params.h || x1 <= x0 || y1 <= y0)
        return 0;
    pl_dispatch dispatch = g->picture_dispatch;
    pl_dispatch_reset_frame(dispatch);
    pl_shader sh = pl_dispatch_begin(dispatch);
    struct pl_shader_desc desc[2] = {0};
    const char *names[] = {"src0", "src1"};
    bp_texture *sources[] = {s0, s1};
    int nd = 0;
    for (int i = 0; i < 2; i++) {
        if (!sources[i] || (i == 1 && s1 == s0))
            continue;
        desc[nd].desc.name = names[i];
        desc[nd].desc.type = PL_DESC_SAMPLED_TEX;
        desc[nd].binding.object = sources[i]->tex;
        desc[nd].binding.sample_mode =
            (linear & (1 << i)) ? PL_TEX_SAMPLE_LINEAR : PL_TEX_SAMPLE_NEAREST;
        desc[nd].binding.address_mode = PL_TEX_ADDRESS_CLAMP;
        nd++;
    }
    struct pl_shader_var vars[8] = {0};
    const char *vnames[] = {"q0", "q1", "q2", "q3", "q4", "q5", "q6", "q7"};
    for (int i = 0; i < 8; i++) {
        vars[i].var = pl_var_vec4(vnames[i]);
        vars[i].data = params.v + 4 * i;
        vars[i].dynamic = true;
    }
    struct pl_custom_shader custom = {
        .prelude = nd == 1 ? "#define src1 src0\n" : NULL,
        .header = header,
        .body = body,
        .description = "beamplay look pass",
        .output = PL_SHADER_SIG_COLOR,
        .descriptors = desc,
        .num_descriptors = nd,
        .variables = vars,
        .num_variables = 8,
    };
    bool ok = pl_shader_custom(sh, &custom);
    if (!ok) {
        pl_dispatch_abort(dispatch, &sh);
        return 0;
    }
    ok = pl_dispatch_finish(dispatch, pl_dispatch_params(.shader = &sh, .target = target->tex,
                                                         .rect = {x0, y0, x1, y1}));
    if (ok)
        pl_gpu_flush(g->gpu); // one pass per submit, as in bp_dispatch_halo
    return bp_gpu_failed(g) ? -2 : ok;
}
// The readback buffer is host-mapped: start never blocks (buffer transfers
// are asynchronous) and poll reads the mapping only once pl_buf_poll says
// the GPU released it, like the clamp counters. The picture worker waits
// between the two outside the GPU-object lock (IdleMark/IdleWait).
struct bp_readback {
    pl_buf buf;
    pl_tex tex;
    size_t size;
    bool pending;
};
bp_readback *bp_readback_create(bp_gpu *g, bp_texture *t) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g) || !t || !g->gpu->limits.buf_transfer)
        return NULL;
    const struct pl_tex_params *params = &t->tex->params;
    size_t size = (size_t)params->w * (size_t)params->h * params->format->texel_size;
    if (!size || size > g->gpu->limits.max_buf_size)
        return NULL;
    bp_readback *r = calloc(1, sizeof(*r));
    if (!r)
        return NULL;
    r->buf =
        pl_buf_create(g->gpu, pl_buf_params(.size = size, .host_mapped = true,
                                            .host_readable = true, .memory_type = PL_BUF_MEM_HOST));
    if (!r->buf || !r->buf->data) {
        pl_buf_destroy(g->gpu, &r->buf);
        free(r);
        return NULL;
    }
    r->tex = t->tex;
    r->size = size;
    return r;
}
int bp_readback_start(bp_gpu *g, bp_readback *r) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return -2;
    if (!r || r->pending)
        return 0;
    if (!pl_tex_download(g->gpu, pl_tex_transfer_params(.tex = r->tex, .buf = r->buf)))
        return bp_gpu_failed(g) ? -2 : 0;
    pl_gpu_flush(g->gpu);
    r->pending = true;
    return bp_gpu_failed(g) ? -2 : 1;
}
int bp_readback_poll(bp_gpu *g, bp_readback *r, void *data) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return -2;
    if (!r || !r->pending)
        return -1;
    if (pl_buf_poll(g->gpu, r->buf, 0))
        return bp_gpu_failed(g) ? -2 : 0;
    memcpy(data, r->buf->data, r->size);
    r->pending = false;
    return 1;
}
void bp_readback_destroy(bp_gpu *g, bp_readback *r) {
    BP_OBJECT_GUARD;
    if (!r)
        return;
    // As for textures: quarantine after a failure or while still in use.
    if (bp_gpu_failed(g) || (r->pending && pl_buf_poll(g->gpu, r->buf, 0)))
        return;
    pl_buf_destroy(g->gpu, &r->buf);
    free(r);
}
static struct pl_hook_res bp_audit_hook(void *priv, const struct pl_hook_params *params) {
    bp_gpu *g = priv;
    struct pl_hook_res r = g->guest->hook(g->guest->priv, params);
    if (!r.failed && r.output != PL_HOOK_SIG_NONE)
        g->hook_outputs++;
    return r;
}
static void bp_reset_hook(void *priv) {
    bp_gpu *g = priv;
    if (g->guest->reset)
        g->guest->reset(g->guest->priv);
}
int bp_gpu_load_guest(bp_gpu *g, const char *text) {
    BP_OBJECT_GUARD;
    pl_mpv_user_shader_destroy(&g->guest);
    g->guest = pl_mpv_user_shader_parse(g->gpu, text, strlen(text));
    if (!g->guest)
        return 0;
    g->audited_guest = *g->guest;
    g->audited_guest.priv = g;
    g->audited_guest.hook = bp_audit_hook;
    g->audited_guest.reset = bp_reset_hook;
    pl_renderer_flush_cache(g->renderer);
    return 1;
}
static void bp_trace_frame(bp_gpu *g, const char *event, const AVVkFrame *frame, int result) {
    if (!g || !g->submit_trace)
        return;
    pthread_mutex_lock(&g->trace_mutex);
    uint64_t serial = ++g->trace_serial;
    struct bp_submit_trace *r = &g->trace[(serial - 1) % BP_TRACE_DEPTH];
    *r = (struct bp_submit_trace){.serial = serial,
                                  .time_ns = bp_now(),
                                  .thread = (uintptr_t)pthread_self(),
                                  .image = (uintptr_t)frame->img[0],
                                  .frame = (uintptr_t)frame,
                                  .family = UINT32_MAX,
                                  .index = UINT32_MAX,
                                  .event = event,
                                  .result = result};
    for (int i = 0; i < AV_NUM_DATA_POINTERS; i++)
        if (frame->sem[i]) {
            // The acquire row records the release_ex wait target, not a native
            // submit: stage=0 means the eventual libplacebo wait stage is unobserved.
            if (!strcmp(event, "pl-acquire")) {
                uint32_t n = r->wait_count++;
                r->waits[n] =
                    (struct bp_trace_sem){(uintptr_t)frame->sem[i], frame->sem_value[i], 0};
            } else {
                uint32_t n = r->signal_count++;
                r->signals[n] = (struct bp_trace_sem){(uintptr_t)frame->sem[i], frame->sem_value[i],
                                                      VK_PIPELINE_STAGE_2_ALL_COMMANDS_BIT};
            }
        }
    pthread_mutex_unlock(&g->trace_mutex);
}
static bool bp_acquire_decoder_trace(pl_gpu gpu, struct pl_frame *image) {
    bp_gpu *g = bp_rendering_gpu;
    if (!g || !g->active_frame || !g->active_frame->standard_acquire)
        return false;
    bool ok = g->active_frame->standard_acquire(gpu, image);
    if (ok) {
        // The standard callback leaves the FFmpeg frame lock held for release.
        AVFrame *frame = pl_get_mapped_avframe(image);
        bp_trace_frame(g, "pl-acquire", (AVVkFrame *)frame->data[0], VK_SUCCESS);
    }
    return ok;
}
static void bp_release_decoder_trace(pl_gpu gpu, struct pl_frame *image) {
    bp_gpu *g = bp_rendering_gpu;
    AVFrame *frame = pl_get_mapped_avframe(image);
    AVHWFramesContext *hwfc = (void *)frame->hw_frames_ctx->data;
    AVVulkanFramesContext *vkfc = hwfc->hwctx;
    AVVkFrame *vkf = (AVVkFrame *)frame->data[0];
    g->active_frame->standard_release(gpu, image);
    // The standard release has unlocked the frame. This row is explicitly a
    // later locked snapshot: decoder activity may already have advanced it.
    // Actual pl-submit rows remain the authority for the emitted handoff value.
    vkfc->lock_frame(hwfc, vkf);
    bp_trace_frame(g, "pl-release-postlock", vkf, VK_NOT_READY);
    vkfc->unlock_frame(hwfc, vkf);
}
struct bp_overlay {
    pl_tex tex;
    pl_buf staging;
    struct pl_overlay_part *parts;
    int count, capacity;
};
bp_overlay *bp_overlay_create(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return NULL;
    bp_overlay *o = calloc(1, sizeof(*o));
    if (o)
        g->live_textures++;
    return o;
}
int bp_overlay_parts(bp_overlay *o) {
    return o ? o->count : 0;
}
void bp_overlay_destroy(bp_gpu *g, bp_overlay *o) {
    BP_OBJECT_GUARD;
    if (!o)
        return;
    // Same quarantine rule as textures: never free beneath a failed device.
    if (bp_gpu_failed(g))
        return;
    pl_tex_destroy(g->gpu, &o->tex);
    pl_buf_destroy(g->gpu, &o->staging);
    free(o->parts);
    free(o);
    g->live_textures--;
}
// Picture-worker only. Uploads `rows` atlas rows (tightly packed, `width`
// bytes each) and replaces the part list. count==0 just hides the overlay.
int bp_overlay_update(bp_gpu *g, bp_overlay *o, const uint8_t *atlas, int width, int height,
                      int rows, const float *parts, int count) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g) || !o || count < 0)
        return 0;
    o->count = 0;
    if (!count)
        return 1;
    if (!atlas || !parts || width <= 0 || height <= 0 || rows <= 0 || rows > height)
        return 0;
    if (!o->tex || o->tex->params.w != width || o->tex->params.h < height) {
        pl_fmt fmt = pl_find_named_fmt(g->gpu, "r8");
        if (!fmt || !(fmt->caps & PL_FMT_CAP_SAMPLEABLE))
            return 0;
        pl_tex_destroy(g->gpu, &o->tex);
        o->tex = pl_tex_create(g->gpu, pl_tex_params(.w = width, .h = height, .format = fmt,
                                                     .sampleable = true, .host_writable = true));
        if (!o->tex)
            return 0;
    }
    size_t size = (size_t)width * (size_t)rows;
    if (!bp_stage_upload(g, &o->staging, atlas, size,
                         (struct pl_tex_transfer_params){.tex = o->tex,
                                                         .rc = {0, 0, 0, width, rows, 1},
                                                         .row_pitch = (size_t)width}))
        return 0;
    return bp_overlay_update_parts(g, o, parts, count);
}

// Reuse coverage pixels when only placement/colour changes.
int bp_overlay_update_parts(bp_gpu *g, bp_overlay *o, const float *parts, int count) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g) || !o || count < 0)
        return 0;
    o->count = 0;
    if (!count)
        return 1;
    if (!o->tex || !parts)
        return 0;
    if (count > o->capacity) {
        struct pl_overlay_part *p = realloc(o->parts, sizeof(*p) * (size_t)count);
        if (!p)
            return 0;
        o->parts = p;
        o->capacity = count;
    }
    for (int i = 0; i < count; i++) {
        const float *v = parts + 12 * i;
        o->parts[i] = (struct pl_overlay_part){.src = {v[0], v[1], v[2], v[3]},
                                               .dst = {v[4], v[5], v[6], v[7]},
                                               .color = {v[8], v[9], v[10], v[11]}};
    }
    o->count = count;
    return bp_gpu_failed(g) ? 0 : 1;
}
static bp_frame_lease *bp_render_frame_begin_overlay(bp_gpu *g, bp_texture *target,
                                                     const void *frame, int left, int top,
                                                     int width, int height, bp_overlay *overlay,
                                                     const bp_deband *deband);
// The look deband, as a plane-input hook: libplacebo's own deband shader
// (pl_shader_deband, the one mpv runs, with the renderer's own grain
// scaling and grain neutral, renderer.c plane_deband), but dispatched in
// row tiles, each submitted alone. libplacebo's built-in path debands a
// plane in one dispatch: a UHD 10-bit luma plane at 4 passes and radius 64
// is a single ~5 ms GFX job, longer than most of a 240 Hz refresh, where the
// rest of the picture chain keeps every submission under ~0.6 ms so KWin's
// composite is never queued behind one long job. The tiles share
// the frame's prng seed and write the absolute pixel positions, so the
// result is the single-dispatch deband's, seams included (deband tests).
// Tile size: each tile's estimated GPU time stays under BP_DEBAND_TILE_NS
// (measured worst tile ~0.3 ms: the estimate runs a little low past r 32).
// The estimate is fitted to libplacebo's single-dispatch deband of a UHD
// 16-bit luma plane on the RX 9060 XT (TestDebandTileCost "untiled", GPU
// time): ~0.4 ms to read and write the plane, plus per
// pass i (radius i x radius, as libplacebo widens it) ~0.18 ms, rising
// ~linearly past radius ~32 as the samples leave the cache (0.42 ms at 64,
// 1.9 ms at 256). 8-bit and chroma planes cost less per pixel, so they
// come out under it.
#define BP_DEBAND_TILE_NS 200000.0
static double bp_deband_ns_per_px(const struct pl_deband_params *p) {
    double ms = 0.4;
    for (int i = 1; i <= p->iterations; i++) {
        double g = 0.0075 * i * p->radius - 0.06;
        ms += g > 0.18 ? g : 0.18;
    }
    return ms * 1e6 / (3840.0 * 2160.0);
}
static void bp_deband_plan(bp_gpu *g, const struct pl_frame *image) {
    memset(g->deband_luma_chroma, 0, sizeof(g->deband_luma_chroma));
    for (int i = 0; i < image->num_planes; i++) {
        const struct pl_plane *pl = &image->planes[i];
        bool luma = false;
        for (int c = 0; c < pl->components; c++)
            luma |= pl->component_mapping[c] == PL_CHANNEL_Y;
        if (!luma)
            continue;
        // As plane_deband's neutral: one entry per Y/U/V component, in order.
        for (int c = 0, idx = 0; c < pl->components && idx < 4; c++) {
            int m = pl->component_mapping[c];
            if (m == PL_CHANNEL_Y)
                g->deband_luma_chroma[idx++] = false;
            else if (m == PL_CHANNEL_U || m == PL_CHANNEL_V)
                g->deband_luma_chroma[idx++] = true;
        }
        break;
    }
}
static struct pl_hook_res bp_deband_hook(void *priv, const struct pl_hook_params *hp) {
    bp_gpu *g = priv;
    const struct pl_hook_res none = {0}; // SIG_NONE: the plane goes on undebanded
    if (g->deband_fail == 1) {
        g->deband_failed = BP_DEBAND_SHADER;
        return none;
    }
    if (g->deband_fail == 2)
        return none; // as if never called: the render notices
    pl_tex in = hp->tex;
    if (!in) {
        g->deband_failed = BP_DEBAND_SKIPPED;
        return none;
    }
    int w = in->params.w, h = in->params.h;
    // Its own output (one per plane debanded this render, kept across
    // frames: the planes come in the same order each time), renderable
    // but not storable, so libplacebo always draws each tile as a fragment
    // pass, whose gl_FragCoord (the grain and sampling prng's seed) is the
    // absolute pixel. On a storable target (get_tex's) pl_dispatch_finish
    // upgrades a fragment pass to compute when the GPU has more compute
    // than fragment queues (dispatch.c), and there gl_FragCoord counts from
    // the tile's corner: every tile would get the same noise, grain
    // repeating down the picture. (Not the case on the RX 9060 XT, where
    // both targets render the same; this keeps it so elsewhere.)
    if (g->deband_calls >= 4) {
        g->deband_failed = BP_DEBAND_NO_FBO;
        return none;
    }
    pl_tex *slot = &g->deband_tex[g->deband_calls++];
    pl_fmt fmt = pl_find_fmt(hp->gpu, PL_FMT_FLOAT, 4, 16, 16,
                             PL_FMT_CAP_RENDERABLE | PL_FMT_CAP_SAMPLEABLE | PL_FMT_CAP_LINEAR);
    if (!fmt || !pl_tex_recreate(hp->gpu, slot,
                                 pl_tex_params(.w = w, .h = h, .format = fmt, .sampleable = true,
                                               .renderable = true, .debug_tag = PL_DEBUG_TAG))) {
        g->deband_failed = BP_DEBAND_NO_FBO;
        return none;
    }
    pl_tex out = *slot;
    struct pl_color_repr repr = hp->repr;
    float scale = pl_color_repr_normalize(&repr);
    struct pl_deband_params dp = g->deband;
    // renderer.c plane_deband: grain independent of an HDR source's peak (an
    // SDR file may state its mastering peak too, which says nothing about its
    // code values), and no grain at the plane's neutral (black luma, grey chroma).
    if (pl_color_transfer_is_hdr(hp->orig_color->transfer))
        dp.grain /= hp->orig_color->hdr.max_luma / PL_COLOR_SDR_WHITE;
    int bits = hp->orig_repr->bits.sample_depth;
    float out_scale = bits ? (1llu << bits) / ((1llu << bits) - 1.0f) : 1.0f;
    float neutral_luma = 0, neutral_chroma = .5f * out_scale;
    if (pl_color_levels_guess(hp->orig_repr) == PL_COLOR_LEVELS_LIMITED)
        neutral_luma = 16 / 256.0f * out_scale;
    if (!pl_color_system_is_ycbcr_like(hp->orig_repr->sys))
        neutral_chroma = neutral_luma;
    for (int c = 0; c < 3; c++) {
        bool chroma = hp->stage == PL_HOOK_CHROMA_INPUT ||
                      (hp->stage == PL_HOOK_LUMA_INPUT && g->deband_luma_chroma[c]);
        dp.grain_neutral[c] = chroma ? neutral_chroma : neutral_luma;
    }
    double px = g->deband_tile_px > 0 ? (double)g->deband_tile_px
                                      : BP_DEBAND_TILE_NS / bp_deband_ns_per_px(&dp);
    int rows = (int)(px / w);
    if (rows < 8)
        rows = 8;
    if (rows > h)
        rows = h;
    for (int y0 = 0; y0 < h; y0 += rows) {
        // Keep the object guard: this is a libplacebo renderer callback.
        // Unlocking mid-render would expose mutable renderer state to polling.
        if (g->source_gate && !bp_go_source_gate(g->source_gate)) {
            g->deband_failed = BP_DEBAND_SHADER;
            return none;
        }
        int y1 = y0 + rows < h ? y0 + rows : h;
        pl_shader sh = pl_dispatch_begin(hp->dispatch);
        pl_shader_deband(sh,
                         &(struct pl_sample_src){.tex = in,
                                                 .rect = {0, (float)y0, (float)w, (float)y1},
                                                 .components = hp->components,
                                                 .scale = scale,
                                                 .new_w = w,
                                                 .new_h = y1 - y0},
                         &dp);
        uint64_t t0 = 0;
        if (g->deband_probe) {
            pl_gpu_finish(hp->gpu);
            while (pl_timer_query(hp->gpu, g->deband_timer))
                ;
            t0 = bp_now();
        }
        if (!pl_dispatch_finish(
                hp->dispatch,
                &(struct pl_dispatch_params){.shader = &sh,
                                             .target = out,
                                             .rect = {0, y0, w, y1},
                                             .timer = g->deband_probe ? g->deband_timer : NULL})) {
            g->deband_failed = BP_DEBAND_SHADER;
            return none;
        }
        pl_gpu_flush(hp->gpu);
        g->deband_tiles++;
        if (g->deband_probe) {
            // The tile's GPU time (timestamp queries), else its wall time.
            pl_gpu_finish(hp->gpu);
            uint64_t t = pl_timer_query(hp->gpu, g->deband_timer);
            if (!t)
                t = bp_now() - t0;
            g->deband_total_ns += t;
            if (t > g->deband_tile_max_ns)
                g->deband_tile_max_ns = t;
        }
    }
    g->deband_outputs++;
    return (struct pl_hook_res){.output = PL_HOOK_SIG_TEX,
                                .tex = out,
                                .repr = repr,
                                .color = hp->color,
                                .components = hp->components,
                                .rect = hp->rect};
}
int bp_deband_failed(bp_gpu *g) {
    BP_OBJECT_GUARD;
    return g ? g->deband_failed : 0;
}
void bp_deband_reset(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (!g || !g->renderer)
        return;
    g->deband_failed = 0;
    uint64_t sig = BP_DEBAND_SIGNATURE;
    pl_renderer_reset_errors(
        g->renderer,
        &(struct pl_render_errors){.errors = PL_RENDER_ERR_HOOKS | PL_RENDER_ERR_DEBANDING,
                                   .disabled_hooks = &sig,
                                   .num_disabled_hooks = 1});
}
void bp_deband_probe(bp_gpu *g, long tile_px, int probe, int native, int fail) {
    BP_OBJECT_GUARD;
    if (probe && !g->deband_timer)
        g->deband_timer = pl_timer_create(g->gpu);
    g->deband_tile_px = tile_px;
    g->deband_probe = probe;
    g->deband_native = native;
    g->deband_fail = fail;
    g->deband_tiles = 0;
    g->deband_tile_max_ns = 0;
    g->deband_total_ns = 0;
}
void bp_deband_probe_result(bp_gpu *g, unsigned *tiles, uint64_t *max_ns, uint64_t *total_ns) {
    BP_OBJECT_GUARD;
    *tiles = g->deband_tiles;
    *max_ns = g->deband_tile_max_ns;
    *total_ns = g->deband_total_ns;
}
bp_frame_lease *bp_render_frame_begin(bp_gpu *g, bp_texture *target, const void *frame, int left,
                                      int top, int width, int height) {
    return bp_render_frame_begin_overlay(g, target, frame, left, top, width, height, NULL, NULL);
}
bp_frame_lease *bp_render_frame_begin_with_overlay(bp_gpu *g, bp_texture *target, const void *frame,
                                                   int left, int top, int width, int height,
                                                   bp_overlay *overlay) {
    return bp_render_frame_begin_overlay(g, target, frame, left, top, width, height, overlay, NULL);
}
bp_frame_lease *bp_render_frame_begin_deband(bp_gpu *g, bp_texture *target, const void *frame,
                                             int left, int top, int width, int height,
                                             bp_overlay *overlay, bp_deband deband) {
    return bp_render_frame_begin_overlay(g, target, frame, left, top, width, height, overlay,
                                         deband.iterations > 0 ? &deband : NULL);
}
// libplacebo reports each finished render pass here; submitting it at once
// keeps an HD->4K render (~1.1 ms of passes) from being one GFX-ring job.
static void bp_flush_render_pass(void *priv, const struct pl_render_info *info) {
    (void)info;
    BP_PERF_START(flush_start);
    pl_gpu_flush(((bp_gpu *)priv)->gpu);
    BP_PERF_END(flush_start, "span/pass_flush");
}
// The picture's render target: linear BT.2020 light, the crop the picture
// (and its subtitles, PL_OVERLAY_COORDS_DST_CROP) is drawn into.
static struct pl_frame bp_render_target(bp_texture *target, int left, int top, int width,
                                        int height) {
    return (struct pl_frame){
        .num_planes = 1,
        .planes = {{.texture = target->tex, .components = 4, .component_mapping = {0, 1, 2, 3}}},
        .repr = {.sys = PL_COLOR_SYSTEM_RGB, .levels = PL_COLOR_LEVELS_FULL},
        .color = {.primaries = PL_COLOR_PRIM_BT_2020, .transfer = PL_COLOR_TRC_LINEAR},
        .crop = {(float)left, (float)top, (float)(left + width), (float)(top + height)},
    };
}
// Subtitles are drawn by libplacebo onto the render target after the
// picture, in the target's linear BT.2020 light, so they then pass through
// the scanline, beam, mask and output-ceiling stages like the video itself.
// Colours are in the picture's own (SDR) space: white text = video white.
static bool bp_subtitle_overlay(struct pl_overlay *sub, const bp_overlay *overlay,
                                const struct pl_color_space *video) {
    if (!overlay || !overlay->count || !overlay->tex)
        return false;
    *sub = (struct pl_overlay){.tex = overlay->tex,
                               .mode = PL_OVERLAY_MONOCHROME,
                               .coords = PL_OVERLAY_COORDS_DST_CROP,
                               .repr = pl_color_repr_rgb,
                               .color = *video,
                               .parts = overlay->parts,
                               .num_parts = overlay->count};
    pl_color_space_infer(&sub->color);
    if (pl_color_space_is_hdr(&sub->color))
        sub->color = pl_color_space_bt709;
    return true;
}
// The subtitles alone, blended onto target's crop as the picture render
// would have (same target space, same colours from frame's metadata),
// without touching any other pixel (border PL_CLEAR_SKIP): for a pass that
// changes the picture but must not change its subtitles (the deflicker
// gain). 1 = drawn (or nothing to draw), 0 = failed, -2 = device lost.
int bp_overlay_draw(bp_gpu *g, bp_texture *target, const void *frame, int left, int top, int width,
                    int height, bp_overlay *overlay) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return -2;
    if (!overlay || !overlay->count || !overlay->tex)
        return 1;
    if (!target || !frame)
        return 0;
    struct pl_frame image;
    pl_frame_from_avframe(&image, (const AVFrame *)frame);
    struct pl_frame out = bp_render_target(target, left, top, width, height);
    struct pl_overlay sub;
    bp_subtitle_overlay(&sub, overlay, &image.color);
    out.overlays = &sub;
    out.num_overlays = 1;
    struct pl_render_params params = pl_render_default_params;
    params.upscaler = &pl_filter_spline36;
    params.downscaler = &pl_filter_mitchell;
    params.dither_params = NULL; // as the picture render
    params.border = PL_CLEAR_SKIP;
    bool ok = pl_render_image(g->renderer, NULL, &out, &params);
    pl_gpu_flush(g->gpu);
    if (bp_gpu_failed(g))
        return -2;
    return ok;
}
static bp_frame_lease *bp_render_frame_begin_overlay(bp_gpu *g, bp_texture *target,
                                                     const void *frame, int left, int top,
                                                     int width, int height, bp_overlay *overlay,
                                                     const bp_deband *deband) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g) || g->active_frame)
        return NULL;
    bp_frame_lease *lease = calloc(1, sizeof(*lease));
    if (!lease)
        return NULL;
    lease->gpu = g;
    lease->target = target->tex;
    lease->pool_guard = av_frame_clone((const AVFrame *)frame);
    if (!lease->pool_guard) {
        free(lease);
        return NULL;
    }
    struct pl_frame *image = &lease->image;
    atomic_store(&g->frame_lease_phase, BP_FRAME_MAPPING);
    BP_PERF_START(map_start);
    if (!pl_map_avframe(g->gpu, image, g->upload, (const AVFrame *)frame)) {
        atomic_store(&g->frame_lease_phase, BP_FRAME_NONE);
        av_frame_free(&lease->pool_guard);
        free(lease);
        return NULL;
    }
    BP_PERF_END(map_start, "span/map_avframe");
    // Apply orientation in this existing colour/scale pass, once per source
    // picture. libplacebo's AVFrame helper handles only an angle, losing
    // reflections. Flip the source crop before rotation (Y for odd turns),
    // equivalent to the matrix's horizontal flip after rotation.
    const AVFrameSideData *display =
        av_frame_get_side_data((const AVFrame *)frame, AV_FRAME_DATA_DISPLAYMATRIX);
    if (display) {
        int turns = 0, flip = 0;
        bp_display_transform((const int32_t *)display->data, display->size, &turns, &flip);
        image->rotation = turns;
        if (flip) {
            float tmp;
            if (turns % 2) {
                tmp = image->crop.y0;
                image->crop.y0 = image->crop.y1;
                image->crop.y1 = tmp;
            } else {
                tmp = image->crop.x0;
                image->crop.x0 = image->crop.x1;
                image->crop.x1 = tmp;
            }
        }
    }
    if (lease->pool_guard->format == AV_PIX_FMT_VULKAN && g->submit_trace) {
        lease->standard_acquire = image->acquire;
        lease->standard_release = image->release;
        image->acquire = bp_acquire_decoder_trace;
        image->release = bp_release_decoder_trace;
    }
    // Retain the mapping and its AVFrame clone through GPU completion. Device
    // loss leaves it quarantined, keeping decoder pools/device resources alive.
    atomic_fetch_add(&g->references, 1);
    g->active_frame = lease;
    struct pl_frame out = bp_render_target(target, left, top, width, height);
    struct pl_overlay sub;
    if (bp_subtitle_overlay(&sub, overlay, &image->color)) {
        out.overlays = &sub;
        out.num_overlays = 1;
    }
    // libplacebo fills the target outside the crop with the target's own
    // black, which since 7.387 is 1/1000 of white here, not zero: grey bars
    // on an OLED. Clear to zero and have libplacebo leave the rest alone. A
    // picture that covers the target needs neither. TestDrawPictureClears.
    bool bars = left > 0 || top > 0 || left + width < target->tex->params.w ||
                top + height < target->tex->params.h;
    if (bars)
        pl_tex_clear(g->gpu, target->tex, (float[4]){0, 0, 0, 1});
    struct pl_render_params params = pl_render_default_params;
    params.upscaler = &pl_filter_spline36;
    params.downscaler = &pl_filter_mitchell;
    params.dither_params = NULL;
    params.border = PL_CLEAR_SKIP;
    params.info_callback = bp_flush_render_pass;
    params.info_priv = g;
    // Deband (look deband): on each source plane as libplacebo reads it, in
    // the source's own encoding (YCbCr, gamma or PQ), before any scaling or
    // colour conversion (bp_deband_hook: libplacebo's pl_shader_deband in
    // row tiles). Overlays (subtitles) are drawn after it. A deband that
    // failed stays off until bp_deband_reset (no per-frame retry).
    struct pl_deband_params native_deband;
    const struct pl_hook *hooks[2];
    int num_hooks = 0;
    bool want_deband = deband && deband->iterations > 0 && !g->deband_failed;
    g->deband_outputs = 0;
    g->deband_calls = 0;
    if (want_deband) {
        g->deband = (struct pl_deband_params){.iterations = deband->iterations,
                                              .threshold = deband->threshold,
                                              .radius = deband->radius,
                                              .grain = deband->grain};
        if (g->deband_native)
            params.deband_params = (native_deband = g->deband, &native_deband);
        else {
            bp_deband_plan(g, image);
            hooks[num_hooks++] = &g->deband_hook;
        }
    }
    if (g->guest) {
        hooks[num_hooks++] = &g->audited_guest;
        g->hook_outputs = 0;
    }
    if (num_hooks) {
        params.hooks = hooks;
        params.num_hooks = num_hooks;
    }
    atomic_store(&g->frame_lease_phase, BP_FRAME_RENDERING);
    bp_gpu *previous_gpu = bp_rendering_gpu;
    bp_rendering_gpu = g;
    BP_PERF_START(render_start);
    bool ok = pl_render_image(g->renderer, image, &out, &params);
    BP_PERF_END(render_start, "span/render_image");
    bp_rendering_gpu = previous_gpu;
    BP_PERF_START(flush_start);
    pl_gpu_flush(g->gpu);
    BP_PERF_END(flush_start, "span/final_flush");
    atomic_store(&g->frame_lease_phase, BP_FRAME_MAPPED);
    if (lease->pool_guard->format == AV_PIX_FMT_VULKAN) {
        // DPB references can update this frame from FFmpeg's other threads.
        // Freeze the release targets under FFmpeg's own frame mutex; our
        // libplacebo object mutex alone does not protect AVVkFrame properties.
        AVHWFramesContext *hwfc = (void *)lease->pool_guard->hw_frames_ctx->data;
        AVVulkanFramesContext *vkfc = hwfc->hwctx;
        AVVkFrame *frame = (AVVkFrame *)lease->pool_guard->data[0];
        vkfc->lock_frame(hwfc, frame);
        for (int i = 0; i < AV_NUM_DATA_POINTERS; i++)
            lease->source_release[i] =
                (pl_vulkan_sem){.sem = frame->sem[i], .value = frame->sem_value[i]};
        vkfc->unlock_frame(hwfc, frame);
    }
    if (g->guest && !g->hook_outputs)
        ok = false;
    // No plane outputs is only a failure if there was a picture to draw.
    // libplacebo legitimately skips all input hooks for an empty/clipped-out
    // target crop. Use its inferred crop (including rotation and the default
    // full-target crop) so that no-op does not disable later visible frames.
    if (ok && want_deband && !g->deband_native && !g->deband_outputs && !g->deband_failed) {
        struct pl_frame inferred_image = *image, inferred_out = out;
        pl_frames_infer(g->renderer, &inferred_image, &inferred_out);
        if (pl_rect_w(inferred_out.crop) && pl_rect_h(inferred_out.crop))
            g->deband_failed = BP_DEBAND_SKIPPED;
    }
    if (!ok)
        atomic_store(&g->failed, true);
    return lease;
}
int bp_texture_idle(bp_gpu *g, bp_texture *t) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return -2;
    bool busy = pl_tex_poll(g->gpu, t->tex, 0);
    return bp_gpu_failed(g) ? -2 : !busy;
}
// A completion mark for the picture worker: flush, then an empty batch with
// a fence on every renderer queue, so its fences signal once everything
// submitted so far has completed. bp_gpu_idle_wait blocks on them WITHOUT
// the object lock (the fences are touched only by this pair, on one
// thread), so the render thread is never held up by the wait. Pair it with
// bp_texture_idle, which stays the authority on a texture being free.
int bp_gpu_idle_mark(bp_gpu *g) {
    BP_OBJECT_GUARD;
    if (bp_gpu_failed(g))
        return -2;
    pl_vulkan vk = pl_vulkan_get(g->gpu);
    pl_gpu_flush(g->gpu);
    // A cancelled or timed-out wait left the last mark with the GPU. Its
    // fences may not be reset yet, so that mark stands: once it completes the
    // caller polls its texture and, if newer work is still running, marks again.
    if (g->idle_pending)
        return 1;
    if (vkResetFences(vk->device, g->handoff_count, g->idle_fences) != VK_SUCCESS) {
        atomic_store(&g->failed, true);
        return -2;
    }
    g->idle_pending = true;
    for (int i = 0; i < g->handoff_count; i++) {
        vk->lock_queue(vk, g->handoff_qf[i], g->handoff_qidx[i]);
        VkResult result = vkQueueSubmit(g->handoff_queues[i], 1,
                                        &(VkSubmitInfo){.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO},
                                        g->idle_fences[i]);
        vk->unlock_queue(vk, g->handoff_qf[i], g->handoff_qidx[i]);
        // A partial mark leaves unsubmitted fences unsignaled; fail-stop.
        if (result != VK_SUCCESS) {
            atomic_store(&g->failed, true);
            return -2;
        }
    }
    return 1;
}
// 1 = the last mark completed, 0 = timeout, -2 = device failure.
int bp_gpu_idle_wait(bp_gpu *g, uint64_t timeout_ns) {
    if (atomic_load(&g->failed))
        return -2;
    if (!g->idle_pending)
        return 1;
    VkResult result = vkWaitForFences(pl_vulkan_get(g->gpu)->device, g->handoff_count,
                                      g->idle_fences, VK_TRUE, timeout_ns);
    if (result == VK_TIMEOUT)
        return 0;
    if (result != VK_SUCCESS) {
        atomic_store(&g->failed, true);
        return -2;
    }
    g->idle_pending = false;
    return 1;
}
int bp_frame_poll(bp_frame_lease *lease) {
    BP_OBJECT_GUARD;
    bp_gpu *g = lease->gpu;
    if (bp_gpu_failed(g))
        return -2;
    pl_vulkan vk = pl_vulkan_get(g->gpu);
    if (!lease->unmapped) {
        if (pl_tex_poll(g->gpu, lease->target, 0))
            return 0;
        if (lease->pool_guard->format == AV_PIX_FMT_VULKAN) {
            // Renderer release marks these wrapped textures HELD, on which
            // pl_tex_poll is undefined. Poll FFmpeg's release timelines instead.
            for (int i = 0; i < AV_NUM_DATA_POINTERS; i++)
                if (lease->source_release[i].sem) {
                    uint64_t value;
                    VkResult result = vkGetSemaphoreCounterValue(
                        vk->device, lease->source_release[i].sem, &value);
                    if (result != VK_SUCCESS) {
                        atomic_store(&g->failed, true);
                        return -2;
                    }
                    if (value < lease->source_release[i].value)
                        return 0;
                }
        } else {
            for (int i = 0; i < lease->image.num_planes; i++)
                if (pl_tex_poll(g->gpu, lease->image.planes[i].texture, 0))
                    return 0;
        }
        if (bp_gpu_failed(g))
            return -2;
        atomic_store(&g->frame_lease_phase, BP_FRAME_UNMAPPING);
        pl_unmap_avframe(g->gpu, &lease->image);
        lease->unmapped = true;
        atomic_store(&g->frame_lease_phase, BP_FRAME_FENCES);
        // Unmap can enqueue resource retirement. Keep an extra AVFrame clone
        // (and decoder pools) until a fence after unmap completes on every
        // active renderer queue. Submission uses libplacebo's shared locks.
        pl_gpu_flush(g->gpu);
        if (vkResetFences(vk->device, g->handoff_count, g->handoff_fences) != VK_SUCCESS) {
            atomic_store(&g->failed, true);
            return -2;
        }
        for (int i = 0; i < g->handoff_count; i++) {
            vk->lock_queue(vk, g->handoff_qf[i], g->handoff_qidx[i]);
            VkResult result = vkQueueSubmit(g->handoff_queues[i], 1,
                                            &(VkSubmitInfo){.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO},
                                            g->handoff_fences[i]);
            vk->unlock_queue(vk, g->handoff_qf[i], g->handoff_qidx[i]);
            if (result != VK_SUCCESS) {
                atomic_store(&g->failed, true);
                return -2;
            }
        }
    }
    for (int i = 0; i < g->handoff_count; i++) {
        VkResult result = vkGetFenceStatus(vk->device, g->handoff_fences[i]);
        if (result == VK_NOT_READY)
            return 0;
        if (result != VK_SUCCESS) {
            atomic_store(&g->failed, true);
            return -2;
        }
    }
    // Flush only submits commands; it does not run completion callbacks.
    // Poll an owned (never held) target to retire libplacebo's finished command
    // callbacks before dropping the last decoder pool guard.
    atomic_store(&g->frame_lease_phase, BP_FRAME_RETIREMENT);
    if (pl_tex_poll(g->gpu, lease->target, 0))
        return 0;
    if (bp_gpu_failed(g))
        return -2;
    av_frame_free(&lease->pool_guard);
    g->active_frame = NULL;
    atomic_store(&g->frame_lease_phase, BP_FRAME_NONE);
    free(lease);
    bp_gpu_release(g);
    return 1;
}
int bp_render_frame(bp_gpu *g, bp_texture *target, const void *frame, int left, int top, int width,
                    int height) {
    return bp_render_frame_overlay(g, target, frame, left, top, width, height, NULL);
}
int bp_render_frame_overlay(bp_gpu *g, bp_texture *target, const void *frame, int left, int top,
                            int width, int height, bp_overlay *overlay) {
    if (bp_gpu_failed(g))
        return -2;
    bp_frame_lease *lease =
        bp_render_frame_begin_overlay(g, target, frame, left, top, width, height, overlay, NULL);
    if (!lease)
        return bp_gpu_failed(g) ? -2 : 0;
    uint64_t deadline = bp_now() + 5000000000ull;
    for (;;) {
        int result = bp_frame_poll(lease);
        if (result)
            return result;
        if (bp_now() > deadline) {
            atomic_store(&g->failed, true);
            return -4;
        }
        // Compatibility path only; the picture worker uses begin/poll with
        // fence waits (player.renderAV).
        // The shared GPU-object mutex is released between completion polls.
        struct timespec pause = {.tv_nsec = 250000};
        nanosleep(&pause, NULL);
    }
}
uint64_t bp_gpu_last_refresh_object_wait_ns(bp_gpu *g) {
    return g ? atomic_load(&g->last_refresh_object_wait_ns) : 0;
}
bp_gpu_diagnostics bp_gpu_get_diagnostics(bp_gpu *g) {
    BP_OBJECT_GUARD;
    bp_gpu_diagnostics out = (bp_gpu_diagnostics){
        .validation_errors = g ? atomic_load(&g->validation_errors) : 0,
        .object_calls = atomic_load(&bp_object_calls),
        .object_wait_ns = atomic_load(&bp_object_wait_ns),
        .max_object_wait_ns = atomic_load(&bp_max_object_wait_ns),
        .queue_locks = g ? atomic_load(&g->queue_locks) : 0,
        .queue_wait_ns = g ? atomic_load(&g->queue_wait_ns) : 0,
        .max_queue_wait_ns = g ? atomic_load(&g->max_queue_wait_ns) : 0,
        .refresh_calls = g ? atomic_load(&g->refresh_calls) : 0,
        .refresh_object_wait_ns = g ? atomic_load(&g->refresh_object_wait_ns) : 0,
        .max_refresh_object_wait_ns = g ? atomic_load(&g->max_refresh_object_wait_ns) : 0,
        .last_refresh_object_wait_ns = g ? atomic_load(&g->last_refresh_object_wait_ns) : 0,
        .timer_calls = g ? atomic_load(&g->timer_calls) : 0,
        .timer_object_wait_ns = g ? atomic_load(&g->timer_object_wait_ns) : 0,
        .max_timer_object_wait_ns = g ? atomic_load(&g->max_timer_object_wait_ns) : 0,
        .last_timer_object_wait_ns = g ? atomic_load(&g->last_timer_object_wait_ns) : 0,
        .clamp_poll_calls = g ? atomic_load(&g->clamp_poll_calls) : 0,
        .clamp_poll_object_wait_ns = g ? atomic_load(&g->clamp_poll_object_wait_ns) : 0,
        .max_clamp_poll_object_wait_ns = g ? atomic_load(&g->max_clamp_poll_object_wait_ns) : 0,
        .last_clamp_poll_object_wait_ns = g ? atomic_load(&g->last_clamp_poll_object_wait_ns) : 0,
        .graphics_queue_family = g ? g->active_queues[0].index : 0,
        .graphics_queue_count = g ? g->active_queues[0].count : 0,
        .compute_queue_family = g ? g->active_queues[1].index : 0,
        .compute_queue_count = g ? g->active_queues[1].count : 0,
        .transfer_queue_family = g ? g->active_queues[2].index : 0,
        .transfer_queue_count = g ? g->active_queues[2].count : 0,
        .pending_frame = g && g->active_frame,
        .validation_enabled = g && g->validation_enabled,
        .async_compute_configured = g && g->async_compute_requested >= 0,
        .async_compute_requested = g && g->async_compute_requested > 0,
        .frame_lease_phase = g ? atomic_load(&g->frame_lease_phase) : BP_FRAME_NONE};
    pl_vulkan vk = g && g->gpu ? pl_vulkan_get(g->gpu) : NULL;
    if (vk)
        out.shader_int16_enabled = vk->features->features.shaderInt16;
    for (const VkBaseInStructure *f = vk ? (const void *)vk->features : NULL; f; f = f->pNext) {
        if (f->sType == VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_1_FEATURES) {
            const VkPhysicalDeviceVulkan11Features *v = (const void *)f;
            out.storage_buffer16_bit_access_enabled = v->storageBuffer16BitAccess;
            out.uniform_and_storage_buffer16_bit_access_enabled =
                v->uniformAndStorageBuffer16BitAccess;
            out.storage_push_constant16_enabled = v->storagePushConstant16;
        }
        if (f->sType == VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_16BIT_STORAGE_FEATURES) {
            const VkPhysicalDevice16BitStorageFeatures *v = (const void *)f;
            out.storage_buffer16_bit_access_enabled = v->storageBuffer16BitAccess;
            out.uniform_and_storage_buffer16_bit_access_enabled =
                v->uniformAndStorageBuffer16BitAccess;
            out.storage_push_constant16_enabled = v->storagePushConstant16;
        }
        if (f->sType == VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_2_FEATURES)
            out.scalar_block_layout_enabled =
                ((const VkPhysicalDeviceVulkan12Features *)f)->scalarBlockLayout;
        if (f->sType == VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_SCALAR_BLOCK_LAYOUT_FEATURES)
            out.scalar_block_layout_enabled =
                ((const VkPhysicalDeviceScalarBlockLayoutFeatures *)f)->scalarBlockLayout;
        if (f->sType == VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_4_FEATURES)
            out.shader_expect_assume_enabled =
                ((const VkPhysicalDeviceVulkan14Features *)f)->shaderExpectAssume;
        if (f->sType == VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_SHADER_EXPECT_ASSUME_FEATURES_KHR)
            out.shader_expect_assume_enabled =
                ((const VkPhysicalDeviceShaderExpectAssumeFeaturesKHR *)f)->shaderExpectAssume;
    }
    out.video_barrier_submissions = g ? atomic_load(&g->video_barrier_submissions) : 0;
    out.video_barrier_ns = g ? atomic_load(&g->video_barrier_ns) : 0;
    out.max_video_barrier_ns = g ? atomic_load(&g->max_video_barrier_ns) : 0;
    return out;
}
int bp_gpu_frame_phase(bp_gpu *g) {
    return g ? atomic_load(&g->frame_lease_phase) : BP_FRAME_NONE;
}

bp_gpu_priority_result bp_gpu_priority(bp_gpu *g) {
    return g->priority;
}

int bp_gpu_priority_families(bp_gpu *g, bp_gpu_priority_family *out, int capacity,
                             int *strict_supported) {
    return bp_vulkan_priority_families(pl_vulkan_get(g->gpu), out, capacity, strict_supported);
}
