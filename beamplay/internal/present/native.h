#ifndef BEAMPLAY_PRESENT_NATIVE_H
#define BEAMPLAY_PRESENT_NATIVE_H
#define BP_MAX_REQUESTS 6
#include <stdint.h>
#include "../gpu/priority.h"
typedef struct bp_display bp_display;
typedef struct {uint64_t msc; int64_t ns; uint32_t refresh; int hardware,vsync,discarded,output_verified;uint32_t output_generation;uint64_t present_id;int64_t submit_ns,submit_return_ns,present_call_ns;
 // Wake chain of the refresh that rendered this present (A19 wake latency):
 // the feedback that freed its slot (scanout ns, dispatch ns, id, which thread
 // dispatched it), then render begin, vkQueuePresentKHR return, submit return.
 int64_t wake_scanout_ns,wake_dispatch_ns,begin_ns,present_return_ns,swap_return_ns;uint64_t wake_present_id,snapshot_present_id;int wake_by_render;
 char output_reason[384];} bp_feedback;
// Forwarded input (control socket). kind: BP_INPUT_*; mods bits 1 shift,
// 2 ctrl, 4 alt, 8 gui; x/y in window logical pixels. Button timestamp_ns is
// SDL's capture time (SDL_GetTicksNS), not the time the input ring is drained.
enum {BP_INPUT_KEY=1,BP_INPUT_MOVE=2,BP_INPUT_DOWN=3,BP_INPUT_UP=4,BP_INPUT_WHEEL=5,BP_INPUT_LEAVE=6,BP_INPUT_RING=64};
typedef struct {int kind,key,mods,repeat,button;float x,y,dx,dy;char name[32];uint64_t timestamp_ns;} bp_input_event;
// Raw key-down transport for player bindings; repeats are ignored.
typedef struct {int key,mods;} bp_key_event;
int bp_display_keys(bp_display *,bp_key_event *out,int max);
void bp_display_set_forward(bp_display *,int on);
int bp_display_input(bp_display *,bp_input_event *out,int max);
int bp_display_enable_pointer(bp_display *);
void bp_display_cursor(bp_display *,int visible);
int bp_test_input_ring(void);
bp_display *bp_test_poll_open(void);
void bp_test_poll_close(bp_display *);
int bp_test_poll_key(int key,int mods,int repeat);
int bp_test_poll_audio(int kind,int recording);

int bp_thread_priority(int level,char *out,int n);
bp_display *bp_display_open(const char *output,int width,int height,int fullscreen,int queue,double reference,double peak,int gpu_priority);
// Direct-to-display (KMS) open: no window, no compositor; needs a text VT.
// hz picks the refresh among the largest modes (0 = the fastest).
bp_display *bp_display_open_kms(const char *output,double hz,int queue,double reference,double peak,int gpu_priority);
int bp_test_tty_keys(void);
void *bp_test_tty_parser_new(void);
int bp_test_tty_decode(void *parser,const unsigned char *bytes,int len,int64_t now,bp_input_event *out,int *quit);
int bp_test_kms_feedback(void);
int bp_test_kms_terminal(void);
// Restore KMS terminal input without releasing the VT or retiring GPU owners.
void bp_display_restore_input(bp_display *);
void bp_display_close(bp_display *);
int bp_display_show(bp_display *);
int bp_display_hide(bp_display *);
void bp_display_logical_size(bp_display *,int *w,int *h);
double bp_display_nominal_hz(bp_display *);
int bp_display_poll(bp_display *);
enum {BP_WINDOW_FOCUS=1,BP_WINDOW_FULLSCREEN=2,BP_WINDOW_EVENTS=16};
typedef struct {int kind,on;int64_t ns;} bp_window_event;
int bp_display_window_events(bp_display *,bp_window_event *,int max,uint64_t *dropped);
int bp_test_window_events(void);
const char *bp_display_properties_reason(bp_display *);
int bp_display_startup_ready(bp_display *);
int bp_display_feedback(bp_display *,bp_feedback *);
int bp_display_begin(bp_display *,void **texture,int *width,int *height,int *flipped);
int bp_display_begin_timed(bp_display *,int64_t begin_ns,uint64_t snapshot_present_id,void **texture,int *width,int *height,int *flipped);
typedef struct bp_acquired_frame { void *texture; int width,height,flipped,ok; } bp_acquired_frame;
bp_acquired_frame bp_display_acquire(bp_display *,int64_t begin_ns,uint64_t snapshot_present_id);
int bp_display_wait_feedback(bp_display *,int timeout_us);
int64_t bp_monotonic_ns(void);
int bp_display_submit(bp_display *);
int bp_display_abort(bp_display *);
void bp_display_end_render(void);
int bp_display_timing_ready(bp_display *);
const char *bp_display_error(void);
void *bp_display_gpu(bp_display *);
bp_gpu_priority_result bp_display_priority(bp_display *);
int bp_display_overlay(bp_display *,void *texture,const uint32_t *glyphs,float code);
int bp_test_submit_hooks(bp_feedback *);
int bp_test_hooked_device(void);
int bp_test_only_touches(const int home[6], const int other[6], int width, int height);
int bp_test_pixel_geometry(void);
int bp_test_startup_geometry(void);
typedef struct bp_drm_probe bp_drm_probe;
bp_drm_probe *bp_display_drm_open(bp_display *);
int bp_drm_sample(bp_drm_probe *,uint64_t *,int64_t *);
int bp_drm_check(bp_drm_probe *);
void bp_drm_close(bp_drm_probe *);
uint32_t bp_display_output_generation(bp_display *);
const char *bp_display_drm_reason(bp_display *);
const char *bp_drm_reason(bp_drm_probe *);
int bp_test_physical_mode_pixels(void);
int bp_test_feedback_ring(int pushes);
bp_display *bp_test_closing_display(void);
int bp_test_feedback_output_identity(void);
int bp_display_set_fullscreen(bp_display *,int on,int width,int height);
int bp_display_fullscreen_settled(bp_display *);
int bp_display_windowed(bp_display *);
int bp_test_mode_switch(void);
int bp_test_window_switch(char *log,int len);
#endif
