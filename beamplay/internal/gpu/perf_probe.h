#ifndef BP_PERF_PROBE_H
#define BP_PERF_PROBE_H

// Compiled only with `go test -tags perfprobe`. Normal builds add no calls,
// clocks, branches, storage or exported Go API to the refresh path.
#ifdef BP_PERF_PROBE
#include <stdint.h>
#include "shim.h"
extern _Thread_local const char *bp_perf_site;
typedef struct bp_perf_sample {
    const char *site;
    uint64_t begin_ns, wait_ns, hold_ns;
} bp_perf_sample;
void bp_perf_enter(uint64_t now, uint64_t wait);
void bp_perf_leave(uint64_t now);
void bp_perf_span(const char *site, uint64_t begin, uint64_t end);
void bp_perf_reset(void);
int bp_perf_drain(bp_perf_sample *out, int capacity, uint64_t *dropped);
const char *bp_perf_formats(void *gpu);
bp_texture *bp_perf_target(bp_gpu *gpu, int width, int height);
#define BP_PERF_SITE (bp_perf_site = __func__)
#define BP_PERF_START(name) uint64_t name = bp_now()
#define BP_PERF_END(name, label) bp_perf_span(label, name, bp_now())
#else
#define BP_PERF_SITE ((void)0)
#define BP_PERF_START(name) ((void)0)
#define BP_PERF_END(name, label) ((void)0)
#endif
#endif
