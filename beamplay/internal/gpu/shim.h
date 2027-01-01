#ifndef BEAMPLAY_GPU_H
#define BEAMPLAY_GPU_H
#include <stdint.h>
#include <stddef.h>
#include "priority.h"

void bp_gpu_external_object_lock(void);
void bp_gpu_external_object_unlock(void);
#define BP_CLAMP_READBACK_SLOTS 16
#define BP_SHADER_CACHE_MAX_OBJECT_SIZE (16 * 1024 * 1024)
typedef struct bp_gpu bp_gpu;
typedef struct bp_texture bp_texture;
typedef struct bp_frame_lease bp_frame_lease;
enum bp_frame_phase { BP_FRAME_NONE, BP_FRAME_MAPPED, BP_FRAME_FENCES, BP_FRAME_RETIREMENT, BP_FRAME_RENDERING, BP_FRAME_MAPPING, BP_FRAME_UNMAPPING };
typedef struct bp_gpu_options { int validation,disable_async_transfer,disable_async_compute,disable_timer,disable_video,priority; } bp_gpu_options;
typedef struct bp_gpu_diagnostics { uint64_t validation_errors,object_calls,object_wait_ns,max_object_wait_ns,queue_locks,queue_wait_ns,max_queue_wait_ns,refresh_calls,refresh_object_wait_ns,max_refresh_object_wait_ns,last_refresh_object_wait_ns,timer_calls,timer_object_wait_ns,max_timer_object_wait_ns,last_timer_object_wait_ns,clamp_poll_calls,clamp_poll_object_wait_ns,max_clamp_poll_object_wait_ns,last_clamp_poll_object_wait_ns; uint64_t video_barrier_submissions,video_barrier_ns,max_video_barrier_ns; uint32_t graphics_queue_family,graphics_queue_count,compute_queue_family,compute_queue_count,transfer_queue_family,transfer_queue_count; int scalar_block_layout_enabled,shader_int16_enabled,storage_buffer16_bit_access_enabled,uniform_and_storage_buffer16_bit_access_enabled,storage_push_constant16_enabled,shader_expect_assume_enabled,pending_frame,validation_enabled,async_compute_configured,async_compute_requested,frame_lease_phase; } bp_gpu_diagnostics;
// p0..p9 (ten vec4 uniforms) for the beam and scanline passes; the look
// passes read the first eight as q0..q7.
typedef struct bp_params { float v[40]; } bp_params;
typedef struct bp_clamp_feedback {
    uint64_t submitted,completed,clamped_pixels,clamps_skipped;
    int pending,valid,failed;
} bp_clamp_feedback;
typedef struct bp_gpu_info {
    char driver_name[256],driver_info[256];
    uint32_t driver_version,api_version;
    int present_timing,present_id2,present_wait2,hdr_metadata,swapchain_colorspace;
} bp_gpu_info;
bp_gpu *bp_gpu_create(const char *header);
bp_gpu *bp_gpu_create_options(const char *header,bp_gpu_options options);
bp_gpu_diagnostics bp_gpu_get_diagnostics(bp_gpu *g);
uint64_t bp_gpu_last_refresh_object_wait_ns(bp_gpu *g);
bp_gpu *bp_gpu_borrow(void *gpu,const char *header);
int bp_gpu_cache_load(bp_gpu *g,const uint8_t *data,size_t size);
size_t bp_gpu_cache_save(bp_gpu *g,uint8_t *data,size_t size);
uint64_t bp_gpu_cache_signature(bp_gpu *g);
void bp_gpu_cache_identity(bp_gpu *g,char *out,size_t size);
int bp_gpu_specialize_beam(bp_gpu *g,const char *header,const char *grille);
void bp_gpu_destroy(bp_gpu *g);
int bp_gpu_destroy_report(bp_gpu *g);
int bp_gpu_destroy_safely(bp_gpu *g);
const char *bp_gpu_name(bp_gpu *g);
bp_gpu_info bp_gpu_probe_info(bp_gpu *g);
bp_texture *bp_texture_create(bp_gpu *g, int w, int h, int bits);
bp_texture *bp_texture_wrap(bp_gpu *g,void *texture);
typedef struct bp_texture_shape { int width,height,bits; } bp_texture_shape;
bp_texture_shape bp_texture_rebind(bp_texture *t,void *texture);
int bp_texture_width(bp_texture *t);
int bp_texture_height(bp_texture *t);
int bp_texture_bits(bp_texture *t);
void *bp_gpu_handle(bp_gpu *g);
void *bp_texture_handle(bp_texture *t);
void *bp_gpu_hardware_device(bp_gpu *g);
const char *bp_gpu_hardware_reason(bp_gpu *g);
void bp_texture_destroy(bp_gpu *g, bp_texture *t);
int bp_texture_upload(bp_gpu *g,bp_texture *t,const void *data);
int bp_texture_download(bp_gpu *g,bp_texture *t,void *data);
void bp_texture_clear(bp_gpu *g,bp_texture *t,const float rgba[4]);
void bp_texture_set_subtitle_top(bp_texture *t, int top);
void bp_set_interface_cursor(bp_gpu *g,int x,int y,int scale);
int bp_set_interface(bp_gpu *g,int w,int h,const uint8_t *rgba,const float *regions);
int bp_dispatch_scanline(bp_gpu *g,bp_texture *target,bp_texture *source,bp_params params,int emitters);
int bp_dispatch_halo(bp_gpu *g,bp_texture *target,bp_texture *t0,bp_texture *t1,bp_texture *t2,bp_texture *h0,bp_texture *h1,bp_texture *h2,bp_params params,const char *scanline,int program);
// One per-source-frame "look" pass (look.glsl): src0/src1 (nearest, src1 may
// be NULL), uniforms q0..q7, drawn into target's rect [x0,x1)x[y0,y1).
int bp_look_pass(bp_gpu *g,bp_texture *target,int x0,int y0,int x1,int y1,bp_texture *s0,bp_texture *s1,int linear,bp_params params,const char *header,const char *body);
// An asynchronous texture readback (the deflicker measurement): start copies
// the texture into a host-mapped buffer without waiting; poll copies it out
// once the GPU is done (1), else returns 0 (busy), -1 (nothing started) or
// -2 (device lost).
typedef struct bp_readback bp_readback;
bp_readback *bp_readback_create(bp_gpu *g,bp_texture *t);
int bp_readback_start(bp_gpu *g,bp_readback *r);
int bp_readback_poll(bp_gpu *g,bp_readback *r,void *data);
void bp_readback_destroy(bp_gpu *g,bp_readback *r);
int bp_render_frame(bp_gpu *g, bp_texture *target, const void *frame, int left, int top, int width, int height);
bp_frame_lease *bp_render_frame_begin(bp_gpu *g,bp_texture *target,const void *frame,int left,int top,int width,int height);
int bp_frame_poll(bp_frame_lease *lease);
// A subtitle overlay: a single-channel coverage atlas plus parts of 12 floats
// each (src x0,y0,x1,y1 in atlas pixels; dst x0,y0,x1,y1 relative to the
// render crop; straight-alpha RGBA colour in the picture's own colour space).
typedef struct bp_overlay bp_overlay;
bp_overlay *bp_overlay_create(bp_gpu *g);
bp_frame_lease *bp_render_frame_begin_with_overlay(bp_gpu *g,bp_texture *target,const void *frame,int left,int top,int width,int height,bp_overlay *overlay);
// libplacebo's deband shader (pl_deband_params, the one mpv runs), run on
// the source planes in their own encoding inside the picture render, in
// row tiles submitted one by one; iterations 0 = off (the render is then
// master's). Subtitle overlays are drawn after it, never debanded.
typedef struct { int iterations; float threshold, radius, grain; } bp_deband;
bp_frame_lease *bp_render_frame_begin_deband(bp_gpu *g,bp_texture *target,const void *frame,int left,int top,int width,int height,bp_overlay *overlay,bp_deband deband);
// Why the deband last could not run (0 = it ran or was not asked for).
// Sticky: while set, renders skip the deband; bp_deband_reset clears it
// (and libplacebo's disabled-hook record) so the next render retries.
enum { BP_DEBAND_OK=0, BP_DEBAND_SKIPPED=1, BP_DEBAND_NO_FBO=2, BP_DEBAND_SHADER=3 };
int bp_deband_failed(bp_gpu *g);
void bp_deband_reset(bp_gpu *g);
// Tests and cost probes: tile_px > 0 overrides the tile size, probe times
// each tile finished alone (GPU time), native uses libplacebo's
// single-dispatch deband, fail fakes a failure (1 shader, 2 skipped).
void bp_deband_probe(bp_gpu *g,long tile_px,int probe,int native,int fail);
void bp_deband_probe_result(bp_gpu *g,unsigned *tiles,uint64_t *max_ns,uint64_t *total_ns);
int bp_overlay_update(bp_gpu *g,bp_overlay *o,const uint8_t *atlas,int width,int height,int rows,const float *parts,int count);
int bp_overlay_update_parts(bp_gpu *g,bp_overlay *o,const float *parts,int count);
int bp_overlay_parts(bp_overlay *o);
void bp_overlay_destroy(bp_gpu *g,bp_overlay *o);
int bp_render_frame_overlay(bp_gpu *g,bp_texture *target,const void *frame,int left,int top,int width,int height,bp_overlay *overlay);
// The subtitles alone onto target's crop, as bp_render_frame_overlay draws
// them after the picture (colours from frame's metadata); no other pixel is
// written. 1 = drawn or nothing to draw, 0 = failed, -2 = device lost.
int bp_overlay_draw(bp_gpu *g,bp_texture *target,const void *frame,int left,int top,int width,int height,bp_overlay *overlay);
int bp_texture_idle(bp_gpu *g,bp_texture *t);
int bp_gpu_idle_mark(bp_gpu *g);
int bp_gpu_idle_wait(bp_gpu *g,uint64_t timeout_ns);
uint64_t bp_gpu_time(bp_gpu *g);
int bp_clamp_available_slot(uint32_t unavailable);
bp_clamp_feedback bp_clamp_record_dispatch(bp_clamp_feedback feedback,int counter,int requested);
bp_clamp_feedback bp_gpu_poll_clamps(bp_gpu *g);
int bp_gpu_reset_clamps(bp_gpu *g);
int bp_gpu_failed(bp_gpu *g);
int bp_gpu_frame_phase(bp_gpu *g);
int bp_gpu_validation_message(const char *msg);
void bp_gpu_finish(bp_gpu *g);
int bp_gpu_load_guest(bp_gpu *g,const char *text);
void bp_set_source_gate(bp_gpu *g, uintptr_t handle);
uint64_t bp_paced_refresh_submit_ns(bp_gpu *g);
bp_gpu_priority_result bp_gpu_priority(bp_gpu *g);
int bp_gpu_priority_families(bp_gpu *g,bp_gpu_priority_family *out,int capacity,int *strict_supported);
#endif
