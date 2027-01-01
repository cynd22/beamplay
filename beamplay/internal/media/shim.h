#ifndef BEAMPLAY_MEDIA_SHIM_H
#define BEAMPLAY_MEDIA_SHIM_H
#include <stdint.h>
#include <libavutil/frame.h>
#include <vulkan/vulkan.h>
enum {
    BP_MEDIA_FEATURE_SCALAR_LAYOUT = 1 << 0,
    BP_MEDIA_FEATURE_SHADER_INT16 = 1 << 1,
    BP_MEDIA_FEATURE_STORAGE_16 = 1 << 2,
    BP_MEDIA_FEATURE_UNIFORM_STORAGE_16 = 1 << 3,
    BP_MEDIA_FEATURE_EXPECT_ASSUME = 1 << 4,
    BP_MEDIA_FEATURE_PUSH_CONSTANT_16 = 1 << 5,
    BP_MEDIA_FFV1_FEATURES = (1 << 6) - 1,
};
unsigned bp_media_enabled_features(const VkPhysicalDeviceFeatures2 *, int);
typedef struct bp_media bp_media;
typedef struct {
    int depth, width, height, rate_num, rate_den, time_num, time_den;
    int sar_num, sar_den, matrix, range, primaries, transfer, chroma, field_order;
    int64_t duration_us, start_us;
    double rotation;
    int display_turns, display_flip;
    char codec[64];
    int hardware_blocked;
    unsigned ffv1_missing_features;
} bp_stream_info;
typedef struct {
    int width, height, format, sar_num, sar_den;
    int matrix, range, primaries, transfer, chroma, interlaced, top_first, repeat;
    int time_num, time_den;
    int decoded_interlaced, has_decoded_field_flags;
    int hardware, decoded_hardware;
    int64_t pts, duration;
    char idet_single[16], idet_multi[16], idet_repeat[16];
} bp_frame_info;
// Subtitle packets met while demuxing video are handed to an optional sink
// (e.g. libass ass_process_chunk). Times are milliseconds on the same
// timeline as decoded frame timestamps (stream PTS minus container start).
typedef void (*bp_media_sub_sink)(void *ctx, const char *data, int size, int64_t start_ms, int64_t duration_ms);
typedef struct {
    int type, codec_id, is_ass, is_bitmap, is_text, is_default, is_forced, extradata_size, channels;
    char layout[128], codec[32], language[16], title[256], filename[256], mimetype[128];
} bp_media_stream_desc;
int bp_media_stream_count(bp_media *);
int bp_media_stream_describe(bp_media *, int, bp_media_stream_desc *);
const uint8_t *bp_media_stream_extradata(bp_media *, int);
int bp_media_set_sub_sink(bp_media *, int, bp_media_sub_sink, void *);
int bp_media_chapter_count(bp_media *);
int bp_media_chapter(bp_media *, int, double *start, double *end, char *title, int n);
typedef struct bp_sub_reader bp_sub_reader;
int bp_sub_reader_open(const char *path, int stream, bp_sub_reader **);
const uint8_t *bp_sub_reader_header(bp_sub_reader *, int *size);
int bp_sub_reader_read(bp_sub_reader *, int max_packets, bp_media_sub_sink, void *);
void bp_sub_reader_close(bp_sub_reader **);
int bp_sub_reader_stream_count(bp_sub_reader *);
int bp_sub_reader_describe(bp_sub_reader *, int, bp_media_stream_desc *);
const uint8_t *bp_sub_reader_extradata(bp_sub_reader *, int);
typedef struct bp_sub_cache bp_sub_cache;
int bp_sub_cache_open(const char *path, bp_sub_cache **);
int bp_sub_cache_read(bp_sub_cache *, int max_packets);
int bp_sub_cache_has(bp_sub_cache *, int stream);
size_t bp_sub_cache_bytes(bp_sub_cache *);
const uint8_t *bp_sub_cache_header(bp_sub_cache *, int stream, int *size);
int bp_sub_cache_replay(bp_sub_cache *, int stream, bp_media_sub_sink, void *);
void bp_sub_cache_close(bp_sub_cache **);
int bp_sub_cache_stream_count(bp_sub_cache *);
int bp_sub_cache_describe(bp_sub_cache *, int, bp_media_stream_desc *);
const uint8_t *bp_sub_cache_extradata(bp_sub_cache *, int);
int bp_media_open(const char *, void *, int, int, bp_media **, bp_stream_info *);
void bp_media_close(bp_media **);
int bp_media_filter(bp_media *, const char *);
int bp_media_next(bp_media *, AVFrame **);
int bp_media_seek(bp_media *, int64_t);
int bp_media_packet_pts(bp_media *, int64_t *);
void bp_media_frame_color(AVFrame *, int, int, int, int, int);
int bp_media_frame_luma(const AVFrame *, float *, int);
void bp_media_frame_info(const AVFrame *, bp_frame_info *);
void bp_media_frame_free(AVFrame **);
void bp_media_error(int, char *, int);
const char *bp_media_version(void);
const char *bp_media_color_name(int, int);
#endif
