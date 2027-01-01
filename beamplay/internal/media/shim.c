#include "shim.h"
#include "display.h"
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <libavcodec/avcodec.h>
#include <libavformat/avformat.h>
#include <libavfilter/avfilter.h>
#include <libavfilter/buffersrc.h>
#include <libavfilter/buffersink.h>
#include <libavutil/avstring.h>
#include <libavutil/cpu.h>
#include <libavutil/display.h>
#include <libavutil/hwcontext.h>
#include <libavutil/hwcontext_vulkan.h>
#include <libavutil/pixdesc.h>
#include "timestamp.h"

struct bp_media {
    AVFormatContext *format;
    AVCodecContext *codec;
    AVPacket *packet;
    AVFilterGraph *graph;
    AVFilterContext *source, *sink;
    int stream, draining, filter_draining;
    int64_t timestamp_reference;
    char *filter;
    bp_media_sub_sink sub_sink;
    void *sub_ctx;
    int sub_stream;
    int display_turns, display_flip, display_warned;
    // Text decoder for a non-ASS text track (SRT, WebVTT, mov_text): its
    // packets are decoded to ASS dialogue lines before the sink.
    AVCodecContext *sub_text;
};

// AVVulkanDeviceContext supplies the actual enabled feature chain; querying
// physical support would wrongly admit shaders whose device features are off.
unsigned bp_media_enabled_features(const VkPhysicalDeviceFeatures2 *features, int expect_extension) {
    if (!features) return 0;
    unsigned enabled = features->features.shaderInt16 ? BP_MEDIA_FEATURE_SHADER_INT16 : 0;
    for (const VkBaseInStructure *f = (const void *)features->pNext; f; f = f->pNext) {
        switch (f->sType) {
        case VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_1_FEATURES: {
            const VkPhysicalDeviceVulkan11Features *v = (const void *)f;
            if (v->storageBuffer16BitAccess) enabled |= BP_MEDIA_FEATURE_STORAGE_16;
            if (v->uniformAndStorageBuffer16BitAccess) enabled |= BP_MEDIA_FEATURE_UNIFORM_STORAGE_16;
            if (v->storagePushConstant16) enabled |= BP_MEDIA_FEATURE_PUSH_CONSTANT_16;
            break;
        }
        case VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_16BIT_STORAGE_FEATURES: {
            const VkPhysicalDevice16BitStorageFeatures *v = (const void *)f;
            if (v->storageBuffer16BitAccess) enabled |= BP_MEDIA_FEATURE_STORAGE_16;
            if (v->uniformAndStorageBuffer16BitAccess) enabled |= BP_MEDIA_FEATURE_UNIFORM_STORAGE_16;
            if (v->storagePushConstant16) enabled |= BP_MEDIA_FEATURE_PUSH_CONSTANT_16;
            break;
        }
        case VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_2_FEATURES:
            if (((const VkPhysicalDeviceVulkan12Features *)f)->scalarBlockLayout) enabled |= BP_MEDIA_FEATURE_SCALAR_LAYOUT;
            break;
        case VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_SCALAR_BLOCK_LAYOUT_FEATURES:
            if (((const VkPhysicalDeviceScalarBlockLayoutFeatures *)f)->scalarBlockLayout) enabled |= BP_MEDIA_FEATURE_SCALAR_LAYOUT;
            break;
        case VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_4_FEATURES:
            if (((const VkPhysicalDeviceVulkan14Features *)f)->shaderExpectAssume) enabled |= BP_MEDIA_FEATURE_EXPECT_ASSUME;
            break;
        case VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_SHADER_EXPECT_ASSUME_FEATURES_KHR:
            if (expect_extension && ((const VkPhysicalDeviceShaderExpectAssumeFeaturesKHR *)f)->shaderExpectAssume) enabled |= BP_MEDIA_FEATURE_EXPECT_ASSUME;
            break;
        default: break;
        }
    }
    return enabled;
}

static enum AVPixelFormat hardware_format(AVCodecContext *codec, const enum AVPixelFormat *formats) {
    for (const enum AVPixelFormat *f = formats; *f != AV_PIX_FMT_NONE; f++) {
        if (*f == AV_PIX_FMT_VULKAN && codec->hw_device_ctx) return *f;
    }
    // FFmpeg retries after removing a failed hardware format. Fall back only
    // to software; another acceleration API would create an unrelated device.
    for (const enum AVPixelFormat *f = formats; *f != AV_PIX_FMT_NONE; f++) {
        const AVPixFmtDescriptor *d = av_pix_fmt_desc_get(*f);
        if (d && !(d->flags & AV_PIX_FMT_FLAG_HWACCEL)) return *f;
    }
    return AV_PIX_FMT_NONE;
}

void bp_media_close(bp_media **ptr) {
    if (!ptr || !*ptr) return;
    bp_media *m = *ptr;
    avfilter_graph_free(&m->graph);
    avcodec_free_context(&m->codec);
    avcodec_free_context(&m->sub_text);
    avformat_close_input(&m->format);
    av_packet_free(&m->packet);
    av_free(m->filter);
    av_freep(ptr);
}

int bp_media_open(const char *path, void *hardware, int block_hevc, int block_ffv1, bp_media **out, bp_stream_info *info) {
    int err;
    av_log_set_level(AV_LOG_WARNING);
    bp_media *m = av_mallocz(sizeof(*m));
    if (!m) return AVERROR(ENOMEM);
    if ((err = avformat_open_input(&m->format, path, NULL, NULL)) < 0) goto fail;
    if ((err = avformat_find_stream_info(m->format, NULL)) < 0) goto fail;
    const AVCodec *decoder = NULL;
    if ((err = av_find_best_stream(m->format, AVMEDIA_TYPE_VIDEO, -1, -1, &decoder, 0)) < 0) goto fail;
    m->stream = err;
    AVStream *s = m->format->streams[m->stream];
    m->codec = avcodec_alloc_context3(decoder);
    m->packet = av_packet_alloc();
    if (!m->codec || !m->packet) { err = AVERROR(ENOMEM); goto fail; }
    if ((err = avcodec_parameters_to_context(m->codec, s->codecpar)) < 0) goto fail;
    m->codec->pkt_timebase = s->time_base;
    // HEVC benefits from four workers on larger hosts. Keep two on smaller
    // hosts and for other codecs; bound each decoder even during overlapping
    // seeks instead of using FFmpeg's automatic worker count.
    m->codec->thread_count = s->codecpar->codec_id == AV_CODEC_ID_HEVC && av_cpu_count() >= 8 ? 4 : 2;
    // Do not reference the shared device for a codec rejected by the Go
    // capability policy. Its software decoder must never create a video session.
    int hardware_blocked = hardware && block_hevc && s->codecpar->codec_id == AV_CODEC_ID_HEVC;
    unsigned ffv1_missing_features = 0;
    if (hardware && s->codecpar->codec_id == AV_CODEC_ID_FFV1) {
        const AVHWDeviceContext *device = (const void *)((const AVBufferRef *)hardware)->data;
        const AVVulkanDeviceContext *vk = device && device->type == AV_HWDEVICE_TYPE_VULKAN ? device->hwctx : NULL;
        int expect_extension = 0;
        if (vk) for (int i = 0; i < vk->nb_enabled_dev_extensions; i++)
            if (!strcmp(vk->enabled_dev_extensions[i], VK_KHR_SHADER_EXPECT_ASSUME_EXTENSION_NAME)) expect_extension = 1;
        ffv1_missing_features = BP_MEDIA_FFV1_FEATURES & ~bp_media_enabled_features(vk ? &vk->device_features : NULL, expect_extension);
        if (ffv1_missing_features) hardware_blocked = 2;
        // Complete features do not repair FFmpeg 9.0.2's unbound setup1/3
        // descriptor for integer FFV1. Never initialize that native shader.
        else if (block_ffv1) hardware_blocked = 3;
    }
    if (hardware && !hardware_blocked) {
        m->codec->hw_device_ctx = av_buffer_ref((AVBufferRef *)hardware);
        if (!m->codec->hw_device_ctx) { err = AVERROR(ENOMEM); goto fail; }
        m->codec->get_format = hardware_format;
    }
    if ((err = avcodec_open2(m->codec, decoder, NULL)) < 0) goto fail;
    memset(info, 0, sizeof(*info));
    info->hardware_blocked = hardware_blocked;
    info->ffv1_missing_features = ffv1_missing_features;
    AVRational rate = av_guess_frame_rate(m->format, s, NULL);
    AVRational sar = av_guess_sample_aspect_ratio(m->format, s, NULL);
    info->width = s->codecpar->width; info->height = s->codecpar->height;
    const AVPixFmtDescriptor *format = av_pix_fmt_desc_get(s->codecpar->format);
    info->depth = format ? format->comp[0].depth : s->codecpar->bits_per_raw_sample;
    info->rate_num = rate.num; info->rate_den = rate.den;
    info->time_num = s->time_base.num; info->time_den = s->time_base.den;
    info->sar_num = sar.num; info->sar_den = sar.den;
    info->matrix = s->codecpar->color_space; info->range = s->codecpar->color_range;
    info->primaries = s->codecpar->color_primaries; info->transfer = s->codecpar->color_trc;
    info->chroma = s->codecpar->chroma_location; info->field_order = s->codecpar->field_order;
    info->duration_us = m->format->duration == AV_NOPTS_VALUE ? 0 : m->format->duration;
    info->start_us = m->format->start_time == AV_NOPTS_VALUE ? 0 : m->format->start_time;
    m->timestamp_reference = av_rescale_q(info->start_us, AV_TIME_BASE_Q, s->time_base);
    // These demuxers expose an absolute end timestamp as format duration.
    // MP4 (and most others) already supplies an elapsed duration.
    if ((!strcmp(m->format->iformat->name, "matroska,webm") ||
         !strcmp(m->format->iformat->name, "nut")) &&
        info->start_us > 0 && info->duration_us > info->start_us)
        info->duration_us -= info->start_us;
    const AVPacketSideData *side = av_packet_side_data_get(s->codecpar->coded_side_data,
        s->codecpar->nb_coded_side_data, AV_PKT_DATA_DISPLAYMATRIX);
    if (side) {
        if (side->size >= 9 * sizeof(int32_t))
            info->rotation = av_display_rotation_get((const int32_t *)side->data);
        if (!bp_display_transform((const int32_t *)side->data, side->size, &m->display_turns, &m->display_flip)) {
            fprintf(stderr, "event=display-transform-ignored reason=\"unsupported stream matrix (angle, scale, shear or perspective)\"\n");
            m->display_warned = 1;
        }
    }
    info->display_turns = m->display_turns;
    info->display_flip = m->display_flip;
    snprintf(info->codec, sizeof(info->codec), "%s", decoder->name);
    *out = m;
    return 0;
fail:
    bp_media_close(&m);
    return err;
}

int bp_media_filter(bp_media *m, const char *filter) {
    avfilter_graph_free(&m->graph);
    m->source = m->sink = NULL;
    m->filter_draining = 0;
    av_freep(&m->filter);
    if (filter && filter[0]) {
        m->filter = av_strdup(filter);
        if (!m->filter) return AVERROR(ENOMEM);
    }
    return 0;
}

static int build_filter(bp_media *m, const AVFrame *frame) {
    int err;
    char args[256];
    m->graph = avfilter_graph_alloc();
    if (!m->graph) return AVERROR(ENOMEM);
    m->graph->nb_threads = 2;
    AVRational sar = frame->sample_aspect_ratio;
    if (!sar.num || !sar.den) sar = (AVRational){1, 1};
    AVRational tb = m->format->streams[m->stream]->time_base;
    AVRational fps = av_guess_frame_rate(m->format, m->format->streams[m->stream], NULL);
    snprintf(args, sizeof(args), "video_size=%dx%d:pix_fmt=%d:time_base=%d/%d:pixel_aspect=%d/%d:frame_rate=%d/%d:colorspace=%d:range=%d",
        frame->width, frame->height, frame->format, tb.num, tb.den, sar.num, sar.den,
        fps.num, fps.den, frame->colorspace, frame->color_range);
    if ((err = avfilter_graph_create_filter(&m->source, avfilter_get_by_name("buffer"),
        "input", args, NULL, m->graph)) < 0) return err;
    if ((err = avfilter_graph_create_filter(&m->sink, avfilter_get_by_name("buffersink"),
        "output", NULL, NULL, m->graph)) < 0) return err;
    AVFilterInOut *inputs = avfilter_inout_alloc(), *outputs = avfilter_inout_alloc();
    if (!inputs || !outputs) { avfilter_inout_free(&inputs); avfilter_inout_free(&outputs); return AVERROR(ENOMEM); }
    outputs->name = av_strdup("in"); outputs->filter_ctx = m->source;
    inputs->name = av_strdup("out"); inputs->filter_ctx = m->sink;
    err = avfilter_graph_parse_ptr(m->graph, m->filter, &inputs, &outputs, NULL);
    avfilter_inout_free(&inputs); avfilter_inout_free(&outputs);
    if (err < 0) return err;
    return avfilter_graph_config(m->graph, NULL);
}

// A graph that fails to build is freed, so the next frame rebuilds it instead
// of pulling from an unconfigured sink.
static int setup_filter(bp_media *m, const AVFrame *frame) {
    int err = build_filter(m, frame);
    if (err < 0) {
        avfilter_graph_free(&m->graph);
        m->source = m->sink = NULL;
    }
    return err;
}

// A text track libass cannot take as raw packets (text-based, not ASS/SSA)
// is decoded by FFmpeg into ASS dialogue lines first.
static int needs_text_decoder(const AVStream *s) {
    enum AVCodecID id = s->codecpar->codec_id;
    const AVCodecDescriptor *c = avcodec_descriptor_get(id);
    return c && (c->props & AV_CODEC_PROP_TEXT_SUB) && id != AV_CODEC_ID_ASS && id != AV_CODEC_ID_SSA;
}

static int open_text_decoder(const AVStream *s, AVCodecContext **out) {
    *out = NULL;
    const AVCodec *dec = avcodec_find_decoder(s->codecpar->codec_id);
    if (!dec) return AVERROR_DECODER_NOT_FOUND;
    AVCodecContext *c = avcodec_alloc_context3(dec);
    if (!c) return AVERROR(ENOMEM);
    int err = avcodec_parameters_to_context(c, s->codecpar);
    if (err >= 0) {
        c->pkt_timebase = s->time_base;
        err = avcodec_open2(c, dec, NULL);
    }
    if (err < 0) { avcodec_free_context(&c); return err; }
    *out = c;
    return 0;
}

// Converted text has no stable ReadOrder across decoder contexts or seeks.
// Mark it for exact event interning by the subtitle sink instead.
static void sink_text_line(bp_media_sub_sink sink, void *ctx, const char *ass, int rect, int64_t start_ms, int64_t duration_ms) {
    (void)rect;
    const char *rest = strchr(ass, ',');
    if (!rest) return;
    char *line = av_asprintf("-1%s", rest);
    if (!line) return;
    sink(ctx, line, (int)strlen(line), start_ms, duration_ms);
    av_free(line);
}

static int feed_subtitle(const AVFormatContext *f, AVCodecContext *text, AVPacket *p, bp_media_sub_sink sink, void *ctx) {
    int64_t ts = p->pts != AV_NOPTS_VALUE ? p->pts : p->dts;
    if (ts == AV_NOPTS_VALUE || !p->data || p->size <= 0) return 0;
    AVRational tb = f->streams[p->stream_index]->time_base, ms = {1, 1000};
    int64_t start = f->start_time == AV_NOPTS_VALUE ? 0 : f->start_time / 1000;
    int64_t duration = p->duration > 0 ? av_rescale_q(p->duration, tb, ms) : 0;
    int64_t at = av_rescale_q(ts, tb, ms) - start;
    if (!text) {
        sink(ctx, (const char *)p->data, p->size, at, duration);
        return 0;
    }
    AVSubtitle sub = {0};
    int got = 0;
    int err = avcodec_decode_subtitle2(text, &sub, &got, p);
    if (err < 0 || !got) { avsubtitle_free(&sub); return err < 0 ? err : 0; }
    if (duration <= 0 && sub.end_display_time != UINT32_MAX) duration = sub.end_display_time;
    for (unsigned i = 0; i < sub.num_rects; i++)
        if (sub.rects[i]->ass) sink_text_line(sink, ctx, sub.rects[i]->ass, (int)i, at, duration);
    avsubtitle_free(&sub);
    return 0;
}

static void deliver_subtitle(bp_media *m, AVPacket *p) {
    feed_subtitle(m->format, m->sub_text, p, m->sub_sink, m->sub_ctx);
}

int bp_media_stream_count(bp_media *m) { return (int)m->format->nb_streams; }

static void tag(const AVStream *s, const char *key, char *dst, size_t n) {
    const AVDictionaryEntry *e = av_dict_get(s->metadata, key, NULL, 0);
    snprintf(dst, n, "%s", e ? e->value : "");
}
static int describe_stream(const AVFormatContext *f, int i, bp_media_stream_desc *d) {
    memset(d, 0, sizeof(*d));
    if (i < 0 || i >= (int)f->nb_streams) return AVERROR(EINVAL);
    const AVStream *s = f->streams[i];
    const AVCodecDescriptor *c = avcodec_descriptor_get(s->codecpar->codec_id);
    d->type = s->codecpar->codec_type;
    d->codec_id = s->codecpar->codec_id;
    d->is_ass = s->codecpar->codec_id == AV_CODEC_ID_ASS || s->codecpar->codec_id == AV_CODEC_ID_SSA;
    d->is_bitmap = c && (c->props & AV_CODEC_PROP_BITMAP_SUB);
    d->is_text = c && (c->props & AV_CODEC_PROP_TEXT_SUB);
    d->is_default = !!(s->disposition & AV_DISPOSITION_DEFAULT);
    d->is_forced = !!(s->disposition & AV_DISPOSITION_FORCED);
    d->extradata_size = s->codecpar->extradata_size;
    if (s->codecpar->ch_layout.nb_channels > 0)
        av_channel_layout_describe(&s->codecpar->ch_layout, d->layout, sizeof(d->layout));
    d->channels = s->codecpar->ch_layout.nb_channels;
    snprintf(d->codec, sizeof(d->codec), "%s", c ? c->name : "unknown");
    tag(s, "language", d->language, sizeof(d->language));
    tag(s, "title", d->title, sizeof(d->title));
    tag(s, "filename", d->filename, sizeof(d->filename));
    tag(s, "mimetype", d->mimetype, sizeof(d->mimetype));
    return 0;
}
int bp_media_stream_describe(bp_media *m, int i, bp_media_stream_desc *d) { return describe_stream(m->format, i, d); }
const uint8_t *bp_media_stream_extradata(bp_media *m, int i) {
    if (i < 0 || i >= (int)m->format->nb_streams) return NULL;
    return m->format->streams[i]->codecpar->extradata;
}
int bp_media_set_sub_sink(bp_media *m, int stream, bp_media_sub_sink sink, void *ctx) {
    avcodec_free_context(&m->sub_text);
    m->sub_sink = NULL;
    m->sub_ctx = ctx;
    m->sub_stream = stream;
    if (stream < 0 || stream >= (int)m->format->nb_streams || !sink) return 0;
    const AVStream *s = m->format->streams[stream];
    if (needs_text_decoder(s)) {
        int err = open_text_decoder(s, &m->sub_text);
        if (err < 0) return err;
    }
    m->sub_sink = sink;
    return 0;
}

// Chapters in seconds on the decoded-frame timeline (container start
// removed); end < 0 when the container gives none.
int bp_media_chapter_count(bp_media *m) { return (int)m->format->nb_chapters; }
int bp_media_chapter(bp_media *m, int i, double *start, double *end, char *title, int n) {
    if (i < 0 || i >= (int)m->format->nb_chapters) return AVERROR(EINVAL);
    const AVChapter *c = m->format->chapters[i];
    double origin = m->format->start_time == AV_NOPTS_VALUE ? 0 : m->format->start_time / (double)AV_TIME_BASE;
    *start = c->start * av_q2d(c->time_base) - origin;
    *end = c->end == AV_NOPTS_VALUE ? -1 : c->end * av_q2d(c->time_base) - origin;
    const AVDictionaryEntry *e = av_dict_get(c->metadata, "title", NULL, 0);
    snprintf(title, n, "%s", e ? e->value : "");
    return 0;
}

// A demuxer of its own that reads one subtitle stream (every other stream
// discarded), to load a newly selected track's events away from the
// picture owner.
struct bp_sub_reader {
    AVFormatContext *format;
    AVCodecContext *text;
    AVPacket *packet;
    int stream;
};

void bp_sub_reader_close(bp_sub_reader **ptr) {
    if (!ptr || !*ptr) return;
    bp_sub_reader *r = *ptr;
    av_packet_free(&r->packet);
    avcodec_free_context(&r->text);
    avformat_close_input(&r->format);
    av_freep(ptr);
}

int bp_sub_reader_open(const char *path, int stream, bp_sub_reader **out) {
    int err;
    bp_sub_reader *r = av_mallocz(sizeof(*r));
    if (!r) return AVERROR(ENOMEM);
    r->stream = stream;
    if ((err = avformat_open_input(&r->format, path, NULL, NULL)) < 0) goto fail;
    // The same probing as bp_media_open, so start_time (and with it every
    // event time) matches the playing decoder's timeline.
    if ((err = avformat_find_stream_info(r->format, NULL)) < 0) goto fail;
    if (stream < 0 || stream >= (int)r->format->nb_streams || r->format->streams[stream]->codecpar->codec_type != AVMEDIA_TYPE_SUBTITLE) {
        err = AVERROR(EINVAL);
        goto fail;
    }
    for (unsigned i = 0; i < r->format->nb_streams; i++)
        if ((int)i != stream) r->format->streams[i]->discard = AVDISCARD_ALL;
    if (needs_text_decoder(r->format->streams[stream]) && (err = open_text_decoder(r->format->streams[stream], &r->text)) < 0) goto fail;
    if (!(r->packet = av_packet_alloc())) { err = AVERROR(ENOMEM); goto fail; }
    *out = r;
    return 0;
fail:
    bp_sub_reader_close(&r);
    return err;
}

// The ASS script header: the track's extradata for ASS/SSA, the text
// decoder's generated header otherwise.
const uint8_t *bp_sub_reader_header(bp_sub_reader *r, int *size) {
    if (r->text) { *size = r->text->subtitle_header_size; return r->text->subtitle_header; }
    const AVCodecParameters *p = r->format->streams[r->stream]->codecpar;
    *size = p->extradata_size;
    return p->extradata;
}

// The reader's own view of the container's streams (for attachments).
int bp_sub_reader_stream_count(bp_sub_reader *r) { return (int)r->format->nb_streams; }
int bp_sub_reader_describe(bp_sub_reader *r, int i, bp_media_stream_desc *d) { return describe_stream(r->format, i, d); }
const uint8_t *bp_sub_reader_extradata(bp_sub_reader *r, int i) {
    if (i < 0 || i >= (int)r->format->nb_streams) return NULL;
    return r->format->streams[i]->codecpar->extradata;
}

// Reads up to max_packets packets: 1 = more to read, 0 = end of file.
int bp_sub_reader_read(bp_sub_reader *r, int max_packets, bp_media_sub_sink sink, void *ctx) {
    for (int n = 0; n < max_packets; n++) {
        int err = av_read_frame(r->format, r->packet);
        if (err == AVERROR_EOF) return 0;
        if (err < 0) return err;
        if (r->packet->stream_index == r->stream) err = feed_subtitle(r->format, r->text, r->packet, sink, ctx);
        av_packet_unref(r->packet);
        if (err < 0) return err;
    }
    return 1;
}

// Every text subtitle stream of a file read in one demux pass and kept in
// memory, so switching to any of them later needs no file I/O. Each
// stream's events are recorded exactly as feed_subtitle hands them to a
// sink, then replayed into a renderer's sink. The demuxer is closed as
// soon as the file is read; only the events and headers stay.
typedef struct {
    uint8_t *buf; // records: int64 start, int64 duration, int32 size, bytes
    size_t len, cap;
    int count, kept;
    uint8_t *header;
    int header_size;
} bp_sub_track_events;

struct bp_sub_cache {
    AVFormatContext *format;
    AVCodecContext **text;
    AVPacket *packet;
    bp_sub_track_events *tracks;
    int nb, done;
    size_t bytes;
};

static void bp_sub_cache_close_input(bp_sub_cache *c) {
    if (c->text) for (int i = 0; i < c->nb; i++) avcodec_free_context(&c->text[i]);
    av_freep(&c->text);
    av_packet_free(&c->packet);
    avformat_close_input(&c->format);
}

void bp_sub_cache_close(bp_sub_cache **ptr) {
    if (!ptr || !*ptr) return;
    bp_sub_cache *c = *ptr;
    bp_sub_cache_close_input(c);
    if (c->tracks) for (int i = 0; i < c->nb; i++) { av_free(c->tracks[i].buf); av_free(c->tracks[i].header); }
    av_freep(&c->tracks);
    av_freep(ptr);
}

static int bp_sub_cache_keep_header(bp_sub_track_events *t, const uint8_t *data, int size) {
    if (!data || size <= 0) return 0;
    if (!(t->header = av_malloc(size))) return AVERROR(ENOMEM);
    memcpy(t->header, data, size);
    t->header_size = size;
    return 0;
}

int bp_sub_cache_open(const char *path, bp_sub_cache **out) {
    int err;
    bp_sub_cache *c = av_mallocz(sizeof(*c));
    if (!c) return AVERROR(ENOMEM);
    if ((err = avformat_open_input(&c->format, path, NULL, NULL)) < 0) goto fail;
    // The same probing as bp_media_open, so start_time (and with it every
    // event time) matches the playing decoder's timeline.
    if ((err = avformat_find_stream_info(c->format, NULL)) < 0) goto fail;
    c->nb = (int)c->format->nb_streams;
    c->tracks = av_calloc(c->nb, sizeof(*c->tracks));
    c->text = av_calloc(c->nb, sizeof(*c->text));
    if (!c->tracks || !c->text || !(c->packet = av_packet_alloc())) { err = AVERROR(ENOMEM); goto fail; }
    for (int i = 0; i < c->nb; i++) {
        AVStream *s = c->format->streams[i];
        const AVCodecDescriptor *d = avcodec_descriptor_get(s->codecpar->codec_id);
        int text = s->codecpar->codec_type == AVMEDIA_TYPE_SUBTITLE && d && (d->props & AV_CODEC_PROP_TEXT_SUB);
        if (!text) { s->discard = AVDISCARD_ALL; continue; }
        if (needs_text_decoder(s)) {
            // A track FFmpeg can't decode is left out, not fatal.
            if (open_text_decoder(s, &c->text[i]) < 0) { s->discard = AVDISCARD_ALL; continue; }
            err = bp_sub_cache_keep_header(&c->tracks[i], c->text[i]->subtitle_header, c->text[i]->subtitle_header_size);
        } else {
            err = bp_sub_cache_keep_header(&c->tracks[i], s->codecpar->extradata, s->codecpar->extradata_size);
        }
        if (err < 0) goto fail;
        c->tracks[i].kept = 1;
    }
    *out = c;
    return 0;
fail:
    bp_sub_cache_close(&c);
    return err;
}

int bp_sub_cache_stream_count(bp_sub_cache *c) { return c->format ? (int)c->format->nb_streams : 0; }
int bp_sub_cache_describe(bp_sub_cache *c, int i, bp_media_stream_desc *d) {
    if (!c->format) return AVERROR(EINVAL);
    return describe_stream(c->format, i, d);
}
const uint8_t *bp_sub_cache_extradata(bp_sub_cache *c, int i) {
    if (!c->format || i < 0 || i >= (int)c->format->nb_streams) return NULL;
    return c->format->streams[i]->codecpar->extradata;
}

typedef struct { bp_sub_cache *cache; bp_sub_track_events *track; int failed; } bp_sub_record;

static void bp_sub_cache_record(void *ctx, const char *data, int size, int64_t start_ms, int64_t duration_ms) {
    bp_sub_record *r = ctx;
    bp_sub_track_events *t = r->track;
    if (r->failed || size < 0) return;
    size_t need = t->len + 2 * sizeof(int64_t) + sizeof(int32_t) + (size_t)size;
    if (need > t->cap) {
        size_t cap = t->cap ? t->cap : 4096;
        while (cap < need) cap *= 2;
        uint8_t *buf = av_realloc(t->buf, cap);
        if (!buf) { r->failed = 1; return; }
        r->cache->bytes += cap - t->cap;
        t->buf = buf;
        t->cap = cap;
    }
    int32_t n = size;
    memcpy(t->buf + t->len, &start_ms, sizeof(start_ms)); t->len += sizeof(start_ms);
    memcpy(t->buf + t->len, &duration_ms, sizeof(duration_ms)); t->len += sizeof(duration_ms);
    memcpy(t->buf + t->len, &n, sizeof(n)); t->len += sizeof(n);
    memcpy(t->buf + t->len, data, (size_t)size); t->len += (size_t)size;
    t->count++;
}

// Reads up to max_packets packets: 1 = more to read, 0 = the file is read
// (the demuxer is closed then).
int bp_sub_cache_read(bp_sub_cache *c, int max_packets) {
    if (c->done) return 0;
    for (int n = 0; n < max_packets; n++) {
        int err = av_read_frame(c->format, c->packet);
        if (err == AVERROR_EOF) { c->done = 1; bp_sub_cache_close_input(c); return 0; }
        if (err < 0) return err;
        int i = c->packet->stream_index;
        if (i >= 0 && i < c->nb && c->tracks[i].kept) {
            bp_sub_record r = { c, &c->tracks[i], 0 };
            err = feed_subtitle(c->format, c->text[i], c->packet, bp_sub_cache_record, &r);
            if (err < 0) { av_packet_unref(c->packet); return err; }
            if (r.failed) { av_packet_unref(c->packet); return AVERROR(ENOMEM); }
        }
        av_packet_unref(c->packet);
    }
    return 1;
}

int bp_sub_cache_has(bp_sub_cache *c, int stream) { return c->done && stream >= 0 && stream < c->nb && c->tracks[stream].kept; }
size_t bp_sub_cache_bytes(bp_sub_cache *c) { return c->bytes; }
const uint8_t *bp_sub_cache_header(bp_sub_cache *c, int stream, int *size) {
    *size = 0;
    if (stream < 0 || stream >= c->nb || !c->tracks[stream].kept) return NULL;
    *size = c->tracks[stream].header_size;
    return c->tracks[stream].header;
}

// Replays every recorded event of stream into sink: the event count, or -1
// for a stream not in the cache. Read-only, so several replays may run at
// once after the file is read.
int bp_sub_cache_replay(bp_sub_cache *c, int stream, bp_media_sub_sink sink, void *ctx) {
    if (!bp_sub_cache_has(c, stream)) return -1;
    const bp_sub_track_events *t = &c->tracks[stream];
    size_t at = 0;
    int count = 0;
    while (at + 2 * sizeof(int64_t) + sizeof(int32_t) <= t->len) {
        int64_t start, duration;
        int32_t n;
        memcpy(&start, t->buf + at, sizeof(start)); at += sizeof(start);
        memcpy(&duration, t->buf + at, sizeof(duration)); at += sizeof(duration);
        memcpy(&n, t->buf + at, sizeof(n)); at += sizeof(n);
        sink(ctx, (const char *)t->buf + at, n, start, duration);
        at += (size_t)n;
        count++;
    }
    return count;
}

static int decode_frame(bp_media *m, AVFrame *frame) {
    for (;;) {
        int err = avcodec_receive_frame(m->codec, frame);
        if (err == 0) {
            // idet can rewrite AVFrame field flags. Preserve the decoder's
            // original evidence before filters so flag-first policy stays true.
            av_dict_set(&frame->metadata, "beamplay.decoded_interlaced",
                frame->flags & AV_FRAME_FLAG_INTERLACED ? "1" : "0", 0);
            av_dict_set(&frame->metadata, "beamplay.decoded_hardware",
                frame->format == AV_PIX_FMT_VULKAN ? "1" : "0", 0);
            frame->pts = frame->best_effort_timestamp;
            frame->time_base = m->format->streams[m->stream]->time_base;
            return 0;
        }
        if (err != AVERROR(EAGAIN)) return err;
        if (m->draining) return AVERROR_EOF;
        for (;;) {
            err = av_read_frame(m->format, m->packet);
            if (err < 0) {
                if (err != AVERROR_EOF) return err;
                m->draining = 1;
                err = avcodec_send_packet(m->codec, NULL);
                if (err < 0 && err != AVERROR_EOF) return err;
                break;
            }
            if (m->sub_sink && m->packet->stream_index == m->sub_stream) {
                deliver_subtitle(m, m->packet);
                av_packet_unref(m->packet);
                continue;
            }
            if (m->packet->stream_index == m->stream) {
                // Theora represents an unchanged picture with an empty packet.
                // Keep the previous picture until the next timestamp; an empty
                // input is not accepted by the send/receive decoder API.
                if (m->codec->codec_id == AV_CODEC_ID_THEORA && m->packet->size == 0) {
                    av_packet_unref(m->packet);
                    continue;
                }
                bp_timestamp_packet(m->format, m->packet, &m->timestamp_reference);
                err = avcodec_send_packet(m->codec, m->packet);
                av_packet_unref(m->packet);
                if (err < 0) return err;
                break;
            }
            av_packet_unref(m->packet);
        }
    }
}

// Carry the validated stream transform through every decode/filter path.
// Frame-varying orientation cannot change a fixed tube/subtitle layout; ignore
// it with one diagnostic. libplacebo must never round an unsupported matrix.
static int display_frame(bp_media *m, AVFrame *frame, AVFrame **out) {
    AVFrameSideData *side = av_frame_get_side_data(frame, AV_FRAME_DATA_DISPLAYMATRIX);
    if (side) {
        int turns = 0, flip = 0;
        if ((!bp_display_transform((const int32_t *)side->data, side->size, &turns, &flip) ||
             turns != m->display_turns || flip != m->display_flip) && !m->display_warned) {
            fprintf(stderr, "event=display-transform-ignored reason=\"frame matrix differs from fixed stream orientation\"\n");
            m->display_warned = 1;
        }
        av_frame_remove_side_data(frame, AV_FRAME_DATA_DISPLAYMATRIX);
    }
    if (m->display_turns || m->display_flip) {
        side = av_frame_new_side_data(frame, AV_FRAME_DATA_DISPLAYMATRIX, 9 * sizeof(int32_t));
        if (!side) { av_frame_free(&frame); return AVERROR(ENOMEM); }
        av_display_rotation_set((int32_t *)side->data, 90 * m->display_turns);
        av_display_matrix_flip((int32_t *)side->data, m->display_flip, 0);
    }
    *out = frame;
    return 0;
}

int bp_media_next(bp_media *m, AVFrame **out) {
    AVFrame *frame = av_frame_alloc();
    if (!frame) return AVERROR(ENOMEM);
    int err;
    for (;;) {
        if (m->graph) {
            err = av_buffersink_get_frame(m->sink, frame);
            if (!err) { frame->time_base = av_buffersink_get_time_base(m->sink); return display_frame(m, frame, out); }
            if (err != AVERROR(EAGAIN)) break;
        }
        err = decode_frame(m, frame);
        if (err == AVERROR_EOF && m->graph && !m->filter_draining) {
            m->filter_draining = 1;
            err = av_buffersrc_add_frame_flags(m->source, NULL, 0);
            if (err < 0) break;
            continue;
        }
        if (err < 0) break;
        if (!m->filter) return display_frame(m, frame, out);
        if (frame->format == AV_PIX_FMT_VULKAN) {
            AVFrame *software = av_frame_alloc();
            if (!software) { err = AVERROR(ENOMEM); break; }
            err = av_hwframe_transfer_data(software, frame, 0);
            if (err >= 0) err = av_frame_copy_props(software, frame);
            if (err < 0) { av_frame_free(&software); break; }
            av_frame_free(&frame);
            frame = software;
        }
        if (!m->graph && (err = setup_filter(m, frame)) < 0) break;
        err = av_buffersrc_add_frame_flags(m->source, frame, 0);
        av_frame_unref(frame);
        if (err < 0) break;
    }
    av_frame_free(&frame);
    return err;
}

int bp_media_seek(bp_media *m, int64_t us) {
    int64_t start = m->format->start_time == AV_NOPTS_VALUE ? 0 : m->format->start_time;
    // MPEG-TS timestamp seeking can land after the first GOP because its
    // presentation timestamp follows the first packet's decode timestamp.
    // A byte rewind preserves that initial packet and its reference pictures.
    int err;
    if (us == 0 && !strcmp(m->format->iformat->name, "mpegts"))
        err = av_seek_frame(m->format, -1, 0, AVSEEK_FLAG_BYTE);
    else
        err = avformat_seek_file(m->format, -1, INT64_MIN, us + start, us + start, 0);
    if (err < 0) return err;
    m->timestamp_reference = av_rescale_q(us + start, AV_TIME_BASE_Q, m->format->streams[m->stream]->time_base);
    avcodec_flush_buffers(m->codec);
    av_packet_unref(m->packet);
    m->draining = m->filter_draining = 0;
    avfilter_graph_free(&m->graph);
    m->source = m->sink = NULL;
    return 0;
}

int bp_media_packet_pts(bp_media *m, int64_t *pts) {
    for (;;) {
        int err = av_read_frame(m->format, m->packet);
        if (err < 0) return err;
        int video = m->packet->stream_index == m->stream;
        if (video) bp_timestamp_packet(m->format, m->packet, &m->timestamp_reference);
        *pts = m->packet->pts;
        av_packet_unref(m->packet);
        if (video && *pts != AV_NOPTS_VALUE) return 0;
    }
}

void bp_media_frame_color(AVFrame *f, int matrix, int range, int primaries, int transfer, int chroma) {
    if (f->colorspace == AVCOL_SPC_UNSPECIFIED) f->colorspace = matrix;
    if (f->color_range == AVCOL_RANGE_UNSPECIFIED) f->color_range = range;
    if (f->color_primaries == AVCOL_PRI_UNSPECIFIED) f->color_primaries = primaries;
    if (f->color_trc == AVCOL_TRC_UNSPECIFIED) f->color_trc = transfer;
    if (f->chroma_location == AVCHROMA_LOC_UNSPECIFIED) f->chroma_location = chroma;
}

static void metadata_text(const AVFrame *f, const char *key, char *dst, size_t n) {
    const AVDictionaryEntry *e = av_dict_get(f->metadata, key, NULL, 0);
    snprintf(dst, n, "%s", e ? e->value : "");
}
void bp_media_frame_info(const AVFrame *f, bp_frame_info *i) {
    memset(i, 0, sizeof(*i));
    i->width = f->width; i->height = f->height; i->format = f->format;
    i->sar_num = f->sample_aspect_ratio.num; i->sar_den = f->sample_aspect_ratio.den;
    i->matrix = f->colorspace; i->range = f->color_range; i->primaries = f->color_primaries;
    i->transfer = f->color_trc; i->chroma = f->chroma_location;
    i->interlaced = !!(f->flags & AV_FRAME_FLAG_INTERLACED);
    i->top_first = !!(f->flags & AV_FRAME_FLAG_TOP_FIELD_FIRST); i->repeat = f->repeat_pict;
    i->pts = f->pts; i->duration = f->duration;
    i->time_num = f->time_base.num; i->time_den = f->time_base.den;
    const AVDictionaryEntry *raw = av_dict_get(f->metadata, "beamplay.decoded_interlaced", NULL, 0);
    i->has_decoded_field_flags = raw != NULL;
    i->decoded_interlaced = raw && raw->value[0] == '1';
    raw = av_dict_get(f->metadata, "beamplay.decoded_hardware", NULL, 0);
    i->decoded_hardware = raw && raw->value[0] == '1';
    i->hardware = f->format == AV_PIX_FMT_VULKAN;
    metadata_text(f, "lavfi.idet.single.current_frame", i->idet_single, sizeof(i->idet_single));
    metadata_text(f, "lavfi.idet.multiple.current_frame", i->idet_multi, sizeof(i->idet_multi));
    metadata_text(f, "lavfi.idet.repeated.current_frame", i->idet_repeat, sizeof(i->idet_repeat));
}
void bp_media_frame_free(AVFrame **frame) { av_frame_free(frame); }
int bp_media_frame_luma(const AVFrame *frame, float *out, int count) {
    AVFrame *software = NULL;
    int err = 0;
    if (frame->format == AV_PIX_FMT_VULKAN) {
        software = av_frame_alloc();
        if (!software) return AVERROR(ENOMEM);
        err = av_hwframe_transfer_data(software, frame, 0);
        if (err < 0) { av_frame_free(&software); return err; }
        frame = software;
    }
    const AVPixFmtDescriptor *desc = av_pix_fmt_desc_get(frame->format);
    if (!desc || (desc->flags & (AV_PIX_FMT_FLAG_RGB | AV_PIX_FMT_FLAG_BITSTREAM)) ||
        frame->width <= 0 || frame->height <= 0 || (int64_t)frame->width * frame->height > count) {
        err = AVERROR(EINVAL); goto done;
    }
    const AVComponentDescriptor *c = &desc->comp[0];
    if (c->depth > 16 || c->depth <= 0 || c->step <= 0) { err = AVERROR(EINVAL); goto done; }
    unsigned mask = (1u << c->depth) - 1;
    for (int y = 0; y < frame->height; y++) {
        const uint8_t *row = frame->data[c->plane] + (ptrdiff_t)y * frame->linesize[c->plane];
        for (int x = 0; x < frame->width; x++) {
            const uint8_t *p = row + (ptrdiff_t)x * c->step + c->offset;
            unsigned value = p[0];
            if (c->depth + c->shift > 8) value = desc->flags & AV_PIX_FMT_FLAG_BE ? ((unsigned)p[0] << 8) | p[1] : p[0] | ((unsigned)p[1] << 8);
            value = (value >> c->shift) & mask;
            out[(ptrdiff_t)y * frame->width + x] = (float)value / mask;
        }
    }
done:
    av_frame_free(&software);
    return err;
}
void bp_media_error(int err, char *out, int size) { av_strerror(err, out, size); }
const char *bp_media_version(void) { return av_version_info(); }
const char *bp_media_color_name(int type, int value) {
    const char *name = NULL;
    switch (type) {
    case 0: name = av_color_space_name(value); break;
    case 1: name = av_color_range_name(value); break;
    case 2: name = av_color_primaries_name(value); break;
    case 3: name = av_color_transfer_name(value); break;
    case 4: name = av_chroma_location_name(value); break;
    }
    return name ? name : "unknown";
}
