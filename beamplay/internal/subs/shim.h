#ifndef BEAMPLAY_SUBS_SHIM_H
#define BEAMPLAY_SUBS_SHIM_H
#include <stdint.h>
#include <ass/ass.h>

typedef struct bp_subs bp_subs;
bp_subs *bp_subs_create(void);
void bp_subs_destroy(bp_subs *);
void bp_subs_add_font(bp_subs *, const char *name, const char *data, int size);
// Exactly one of these creates the track.
int bp_subs_embedded(bp_subs *, const char *header, int size);
int bp_subs_file(bp_subs *, const char *path);
// After fonts are added: system_fonts=0 disables fontconfig (tests).
void bp_subs_fonts(bp_subs *, int system_fonts);
int bp_subs_fansub90s(bp_subs *, const char *families);
void bp_subs_configure(bp_subs *, int frame_w, int frame_h, int storage_w, int storage_h);
int bp_subs_ycbcr(bp_subs *);
int bp_subs_events(bp_subs *);
// Matches media's bp_media_sub_sink; ctx is the bp_subs.
void bp_subs_sink(void *ctx, const char *data, int size, int64_t start_ms, int64_t duration_ms);
void *bp_subs_sink_fn(void);
ASS_Image *bp_subs_render(bp_subs *, int64_t now_ms, int *change);
// Shelf-pack images into a width-wide 8-bit atlas. With atlas and parts NULL
// only measures: returns the image count and sets *rows. Otherwise writes at most
// max_parts parts (12 floats each, see gpu.OverlayPartFloats), colour
// converted by the 3x4 affine `matrix`, and returns the parts written.
// With only atlas NULL, retains the pixels and updates the parts alone.
int bp_subs_pack(const ASS_Image *, uint8_t *atlas, int width, int height, float *parts, int max_parts, const float *matrix, int *rows);
int bp_subs_atlas_matches(const ASS_Image *, const uint8_t *atlas, int width, int height, const float *parts, int count);
#endif
