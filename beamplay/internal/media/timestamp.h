#ifndef BP_MEDIA_TIMESTAMP_H
#define BP_MEDIA_TIMESTAMP_H

#include <libavformat/avformat.h>
#include <string.h>

// Choose the timestamp epoch nearest the previous decode timestamp (or the
// requested absolute timestamp after a seek). Limit this to MPEG-TS counters:
// ordinary backwards edits in other containers are not counter wraps.
static inline int64_t bp_timestamp_near(int64_t ts, int64_t reference, int bits) {
    if (ts == AV_NOPTS_VALUE || reference == AV_NOPTS_VALUE || bits <= 0 || bits >= 63) return ts;
    int64_t period = INT64_C(1) << bits;
    __int128 delta = (__int128)ts - reference;
    __int128 turns = delta / period;
    delta %= period;
    if (delta > period / 2) turns++;
    if (delta < -period / 2) turns--;
    __int128 result = (__int128)ts - turns * period;
    return result > INT64_MAX || result < INT64_MIN ? ts : (int64_t)result;
}

static inline void bp_timestamp_packet(AVFormatContext *f, AVPacket *p, int64_t *reference) {
    if (strcmp(f->iformat->name, "mpegts")) return;
    AVStream *s = f->streams[p->stream_index];
    int64_t dts = bp_timestamp_near(p->dts, *reference, s->pts_wrap_bits);
    p->pts = bp_timestamp_near(p->pts, dts == AV_NOPTS_VALUE ? *reference : dts, s->pts_wrap_bits);
    p->dts = dts;
    if (dts != AV_NOPTS_VALUE) *reference = dts;
    else if (p->pts != AV_NOPTS_VALUE) *reference = p->pts;
}
#endif
