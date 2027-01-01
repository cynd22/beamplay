#include "shim.h"
#include <fontconfig/fontconfig.h>
#include <ctype.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct text_event {
    struct text_event *next;
    int64_t start, duration;
    int order, size;
    char text[];
} text_event;

struct bp_subs {
    ASS_Library *library;
    ASS_Renderer *renderer;
    ASS_Track *track;
    text_event *text_events[1024];
    int next_text_order;
};

// libass is chatty at info level (one line per font match). Keep errors and
// warnings (missing fonts/glyphs) on stderr, prefixed for the session log.
static void bp_subs_log(int level, const char *fmt, va_list args, void *data) {
    (void)data;
    if (level > 2) return;
    fputs("libass: ", stderr);
    vfprintf(stderr, fmt, args);
    fputc('\n', stderr);
}

bp_subs *bp_subs_create(void) {
    bp_subs *s = calloc(1, sizeof(*s));
    if (!s) return NULL;
    s->library = ass_library_init();
    if (!s->library) { free(s); return NULL; }
    ass_set_message_cb(s->library, bp_subs_log, NULL);
    // Fonts come from attachments (ass_add_font) and fontconfig only; never
    // scan a directory implicitly.
    ass_set_extract_fonts(s->library, 0);
    s->renderer = ass_renderer_init(s->library);
    if (!s->renderer) { ass_library_done(s->library); free(s); return NULL; }
    return s;
}

void bp_subs_destroy(bp_subs *s) {
    if (!s) return;
    for (int i = 0; i < 1024; i++) {
        text_event *e = s->text_events[i];
        while (e) { text_event *next = e->next; free(e); e = next; }
    }
    if (s->track) ass_free_track(s->track);
    ass_renderer_done(s->renderer);
    ass_library_done(s->library);
    free(s);
}

void bp_subs_add_font(bp_subs *s, const char *name, const char *data, int size) {
    ass_add_font(s->library, name, data, size);
}

int bp_subs_embedded(bp_subs *s, const char *header, int size) {
    if (s->track) return 0;
    s->track = ass_new_track(s->library);
    if (!s->track) return 0;
    if (header && size > 0) ass_process_codec_private(s->track, header, size);
    return 1;
}

int bp_subs_file(bp_subs *s, const char *path) {
    if (s->track) return 0;
    s->track = ass_read_file(s->library, path, NULL);
    return s->track != NULL;
}

void bp_subs_fonts(bp_subs *s, int system_fonts) {
    ass_set_fonts(s->renderer, NULL, "sans-serif", system_fonts ? ASS_FONTPROVIDER_AUTODETECT : ASS_FONTPROVIDER_NONE, NULL, 1);
}

int bp_subs_fansub90s(bp_subs *s, const char *families) {
    // Resolve an ordered family list ourselves: libass's FontName is a single
    // family, not a fontconfig pattern. Always append a generic fallback.
    FcPattern *pattern = FcPatternCreate();
    char *list = strdup(families);
    if (!pattern || !list) { if (pattern) FcPatternDestroy(pattern); free(list); return 0; }
    char *save = NULL;
    for (char *name = strtok_r(list, ",", &save); name; name = strtok_r(NULL, ",", &save)) {
        while (isspace((unsigned char)*name)) name++;
        char *end = name + strlen(name);
        while (end > name && isspace((unsigned char)end[-1])) *--end = 0;
        if (*name) FcPatternAddString(pattern, FC_FAMILY, (FcChar8 *)name);
    }
    free(list);
    FcPatternAddString(pattern, FC_FAMILY, (FcChar8 *)"sans-serif");
    FcPatternAddInteger(pattern, FC_WEIGHT, FC_WEIGHT_REGULAR);
    FcPatternAddInteger(pattern, FC_SLANT, FC_SLANT_ROMAN);
    FcConfigSubstitute(NULL, pattern, FcMatchPattern);
    FcDefaultSubstitute(pattern);
    FcResult result;
    FcPattern *match = FcFontMatch(NULL, pattern, &result);
    FcPatternDestroy(pattern);
    FcChar8 *family = NULL;
    if (!match || FcPatternGetString(match, FC_FAMILY, 0, &family) != FcResultMatch) {
        if (match) FcPatternDestroy(match);
        return 0;
    }
    // Selective sizes use libass's 288-line reference space. The visible
    // capitals are about 5% of picture height, with a ~one-tenth-height rim.
    ASS_Style style = {0};
    style.FontName = (char *)family;
    style.FontSize = 20;
    style.PrimaryColour = style.SecondaryColour = 0xE8EF9B00; // RGBA, pale lemon
    style.OutlineColour = style.BackColour = 0x00000000;
    style.ScaleX = style.ScaleY = 1;
    style.BorderStyle = 1;
    style.Outline = 1.5;
    style.Alignment = 2; // bottom centre
    style.MarginL = style.MarginR = s->track->PlayResX > 0 ? s->track->PlayResX / 32 : 10;
    style.MarginV = s->track->PlayResY > 0 ? s->track->PlayResY / 24 : 12;
    style.Blur = 0.25;
    ass_set_selective_style_override(s->renderer, &style);
    ass_set_selective_style_override_enabled(s->renderer,
        ASS_OVERRIDE_BIT_STYLE | ASS_OVERRIDE_BIT_ALIGNMENT |
        ASS_OVERRIDE_BIT_MARGINS | ASS_OVERRIDE_BIT_BLUR);
    FcPatternDestroy(match);
    return 1;
}

void bp_subs_configure(bp_subs *s, int frame_w, int frame_h, int storage_w, int storage_h) {
    // The frame is exactly the picture rectangle (no margins). libass's
    // default pixel aspect, (frame_w/frame_h)/(storage_w/storage_h), also
    // covers a frame drawn at tube-line height and stretched vertically.
    ass_set_frame_size(s->renderer, frame_w, frame_h);
    ass_set_storage_size(s->renderer, storage_w, storage_h);
    ass_set_margins(s->renderer, 0, 0, 0, 0);
    ass_set_use_margins(s->renderer, 0);
    ass_set_hinting(s->renderer, ASS_HINTING_NONE);
    ass_set_shaper(s->renderer, ASS_SHAPING_COMPLEX);
}

int bp_subs_ycbcr(bp_subs *s) { return s->track ? (int)s->track->YCbCrMatrix : 0; }
int bp_subs_events(bp_subs *s) { return s->track ? s->track->n_events : 0; }

void bp_subs_sink(void *ctx, const char *data, int size, int64_t start_ms, int64_t duration_ms) {
    bp_subs *s = ctx;
    if (!s || !s->track) return;
    if (size >= 3 && !memcmp(data, "-1,", 3)) {
        // Hash only chooses a bucket: exact time, duration and dialogue
        // comparisons keep distinct captions even when their hashes collide.
        data += 2; size -= 2;
        unsigned h = (unsigned)start_ms ^ (unsigned)duration_ms;
        for (int i = 0; i < size; i++) h = (h ^ (unsigned char)data[i]) * 16777619u;
        unsigned bucket = h % 1024;
        text_event *e = s->text_events[bucket];
        for (; e; e = e->next)
            if (e->start == start_ms && e->duration == duration_ms &&
                e->size == size && !memcmp(e->text, data, size)) return;
        e = malloc(sizeof(*e) + size);
        char *line = malloc((size_t)size + 32);
        if (!e || !line) { free(e); free(line); return; }
        e->start = start_ms; e->duration = duration_ms; e->size = size;
        e->order = s->next_text_order++;
        memcpy(e->text, data, size);
        e->next = s->text_events[bucket]; s->text_events[bucket] = e;
        int prefix = sprintf(line, "%d", e->order);
        memcpy(line + prefix, data, size);
        ass_process_chunk(s->track, line, prefix + size, start_ms, duration_ms);
        free(line);
        return;
    }
    ass_process_chunk(s->track, data, size, start_ms, duration_ms);
}
void *bp_subs_sink_fn(void) { return (void *)bp_subs_sink; }

ASS_Image *bp_subs_render(bp_subs *s, int64_t now_ms, int *change) {
    *change = 0;
    if (!s->track) return NULL;
    return ass_render_frame(s->renderer, s->track, now_ms, change);
}

static float clamp01(float v) { return v < 0 ? 0 : v > 1 ? 1 : v; }

// Compare exactly the coverage pixels that packing would write. Gutters remain
// zero because every source rectangle must match its previous packing. Position
// and colour are deliberately excluded; those belong to the part list.
int bp_subs_atlas_matches(const ASS_Image *img, const uint8_t *atlas, int width, int height, const float *parts, int count) {
    int x = 1, y = 1, shelf = 0, n = 0;
    for (; img; img = img->next) {
        if (img->w <= 0 || img->h <= 0 || img->w + 2 > width) continue;
        if (x + img->w + 1 > width) { x = 1; y += shelf + 1; shelf = 0; }
        if (y + img->h + 1 > height) return 0;
        if (n >= count) return 0;
        const float *p = parts + 12 * n;
        if (p[0] != x || p[1] != y || p[2] != x + img->w || p[3] != y + img->h) return 0;
        for (int r = 0; r < img->h; r++)
            if (memcmp(atlas + (size_t)(y + r) * width + x, img->bitmap + (size_t)r * img->stride, img->w)) return 0;
        n++;
        x += img->w + 1;
        if (img->h > shelf) shelf = img->h;
    }
    return n == count;
}

int bp_subs_pack(const ASS_Image *img, uint8_t *atlas, int width, int height, float *parts, int max_parts, const float *matrix, int *rows) {
    // One-pixel gutters keep linear sampling from bleeding between parts.
    int x = 1, y = 1, shelf = 0, n = 0;
    for (; img; img = img->next) {
        if (img->w <= 0 || img->h <= 0) continue;
        if (img->w + 2 > width) continue; // cannot happen when width >= frame width
        if (x + img->w + 1 > width) { x = 1; y += shelf + 1; shelf = 0; }
        if (atlas || parts) {
            if (n >= max_parts || y + img->h + 1 > height) break;
            if (atlas)
                for (int r = 0; r < img->h; r++)
                    memcpy(atlas + (size_t)(y + r) * width + x, img->bitmap + (size_t)r * img->stride, img->w);
            float rgb[3] = {((img->color >> 24) & 255) / 255.f, ((img->color >> 16) & 255) / 255.f, ((img->color >> 8) & 255) / 255.f};
            float *p = parts + 12 * n;
            p[0] = x; p[1] = y; p[2] = x + img->w; p[3] = y + img->h;
            p[4] = img->dst_x; p[5] = img->dst_y; p[6] = img->dst_x + img->w; p[7] = img->dst_y + img->h;
            for (int c = 0; c < 3; c++)
                p[8 + c] = clamp01(matrix[4 * c] * rgb[0] + matrix[4 * c + 1] * rgb[1] + matrix[4 * c + 2] * rgb[2] + matrix[4 * c + 3]);
            p[11] = 1.f - (img->color & 255) / 255.f;
        }
        n++;
        x += img->w + 1;
        if (img->h > shelf) shelf = img->h;
    }
    *rows = n ? y + shelf + 1 : 0;
    if ((atlas || parts) && *rows > height) *rows = height;
    return n;
}
