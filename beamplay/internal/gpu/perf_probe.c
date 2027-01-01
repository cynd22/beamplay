//go:build perfprobe

#include "perf_probe.h"
#include "shim.h"
#include <libplacebo/gpu.h>
#include <stdbool.h>
#include <stdio.h>
#include <string.h>

// All accesses occur under the existing object guard, except the thread-local
// active sample. Fixed storage avoids allocations/printing while holding it.
#define BP_PERF_CAPACITY 200000
static bp_perf_sample samples[BP_PERF_CAPACITY];
static int sample_count;
static uint64_t lost;
static bool enabled;
_Thread_local const char *bp_perf_site;
static _Thread_local bp_perf_sample active;

void bp_perf_enter(uint64_t now, uint64_t wait) {
    active = (bp_perf_sample){.site = bp_perf_site, .begin_ns = now, .wait_ns = wait};
}
void bp_perf_leave(uint64_t now) {
    if (!enabled)
        return;
    active.hold_ns = now - active.begin_ns;
    if (sample_count < BP_PERF_CAPACITY)
        samples[sample_count++] = active;
    else
        lost++;
}
void bp_perf_span(const char *site, uint64_t begin, uint64_t end) {
    if (!enabled)
        return;
    if (sample_count < BP_PERF_CAPACITY)
        samples[sample_count++] =
            (bp_perf_sample){.site = site, .begin_ns = begin, .hold_ns = end - begin};
    else
        lost++;
}
void bp_perf_reset(void) {
    bp_gpu_external_object_lock();
    sample_count = 0;
    lost = 0;
    enabled = true;
    bp_gpu_external_object_unlock();
}
int bp_perf_drain(bp_perf_sample *out, int capacity, uint64_t *dropped) {
    bp_gpu_external_object_lock();
    enabled = false;
    int count = sample_count < capacity ? sample_count : capacity;
    memcpy(out, samples, (size_t)count * sizeof(*out));
    *dropped = lost + (uint64_t)(sample_count - count);
    bp_gpu_external_object_unlock();
    return count;
}
const char *bp_perf_formats(void *handle) {
    bp_gpu_external_object_lock();
    pl_gpu gpu = handle;
    static char report[8192];
    size_t used = 0;
    for (int i = 0; i < gpu->num_formats; i++) {
        pl_fmt f = gpu->formats[i];
        if ((f->type != PL_FMT_FLOAT &&
             !(f->type == PL_FMT_UNORM && f->component_depth[0] == 10)) ||
            f->num_components < 3)
            continue;
        used += snprintf(
            report + used, sizeof(report) - used,
            "%s components=%d depth=%d/%d/%d/%d texel=%zu internal=%zu emulated=%d sample=%d render=%d store=%d linear=%d\n",
            f->name, f->num_components, f->component_depth[0], f->component_depth[1],
            f->component_depth[2], f->component_depth[3], f->texel_size, f->internal_size,
            f->emulated, !!(f->caps & PL_FMT_CAP_SAMPLEABLE), !!(f->caps & PL_FMT_CAP_RENDERABLE),
            !!(f->caps & PL_FMT_CAP_STORABLE), !!(f->caps & PL_FMT_CAP_LINEAR));
        if (used >= sizeof(report))
            break;
    }
    bp_gpu_external_object_unlock();
    return report;
}
