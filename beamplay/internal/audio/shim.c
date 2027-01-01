#include "shim.h"
#include <libavformat/avformat.h>
#include <libavcodec/avcodec.h>
#include <libswresample/swresample.h>
#include <libavutil/error.h>
#include <libavutil/avstring.h>
#include <stdio.h>
#include <string.h>
#include "../media/timestamp.h"

// The audio subsystem is initialised once and kept: quitting and
// re-initialising on every reopen makes SDL re-announce every device, which
// the player read as device changes (a reopen feedback loop).
SDL_AudioStream *bp_audio_open(int rate,int channels) {
    if (!SDL_WasInit(SDL_INIT_AUDIO) && !SDL_InitSubSystem(SDL_INIT_AUDIO)) return NULL;
    SDL_AudioSpec spec = { .format=SDL_AUDIO_F32, .channels=channels, .freq=rate };
    return SDL_OpenAudioDeviceStream(SDL_AUDIO_DEVICE_DEFAULT_PLAYBACK,&spec,NULL,NULL);
}
void bp_audio_close(SDL_AudioStream *s) { SDL_DestroyAudioStream(s); }
int bp_audio_latency(SDL_AudioStream *s,int *rate,int *frames) {
    SDL_AudioSpec spec;
    if (!SDL_GetAudioDeviceFormat(SDL_GetAudioStreamDevice(s),&spec,frames)) return 0;
    *rate=spec.freq; return 1;
}

struct bp_audio_decoder {
    AVFormatContext *format;
    AVCodecContext *codec;
    AVPacket *packet;
    AVFrame *frame;
    SwrContext *swr;
    AVChannelLayout swr_layout;
    int swr_rate, swr_format;
    int stream, eof, bad_packets;
    double next_pts;
    int64_t timestamp_reference;
};
// Comma-separated ISO 639 language preferences, e.g. "jpn,ja". The first
// matching audio stream wins (in the file's order); otherwise FFmpeg's best.
static int audio_stream_for_language(AVFormatContext *f,const char *langs) {
    if (!langs || !*langs) return -1;
    char buf[128]; snprintf(buf,sizeof(buf),"%s",langs);
    for (char *save=NULL,*want=strtok_r(buf,",",&save);want;want=strtok_r(NULL,",",&save)) {
        // "#N": the Nth audio track (0-based), e.g. one of several dubs.
        if (want[0]=='#') {
            int n=atoi(want+1),k=0;
            for (unsigned i=0;i<f->nb_streams;i++)
                if (f->streams[i]->codecpar->codec_type==AVMEDIA_TYPE_AUDIO && k++==n) return (int)i;
            continue;
        }
        for (unsigned i=0;i<f->nb_streams;i++) {
            AVStream *s=f->streams[i];
            if (s->codecpar->codec_type!=AVMEDIA_TYPE_AUDIO) continue;
            AVDictionaryEntry *e=av_dict_get(s->metadata,"language",NULL,0);
            if (e && !av_strcasecmp(e->value,want)) return (int)i;
        }
    }
    return -1;
}
int bp_audio_decoder_stream(bp_audio_decoder *d,char *out,int n) {
    AVDictionaryEntry *e=av_dict_get(d->format->streams[d->stream]->metadata,"language",NULL,0);
    return snprintf(out,n,"%d %s",d->stream,e?e->value:"und");
}
// The per-type index of the open stream (the --audio-track number).
int bp_audio_decoder_track(bp_audio_decoder *d) {
    int k=0;
    for (int i=0;i<d->stream;i++) if (d->format->streams[i]->codecpar->codec_type==AVMEDIA_TYPE_AUDIO) k++;
    return k;
}
int bp_audio_decoder_open(const char *path,const char *langs,bp_audio_decoder **out) {
    bp_audio_decoder *d=av_mallocz(sizeof(*d));
    if (!d) return AVERROR(ENOMEM);
    int r=avformat_open_input(&d->format,path,NULL,NULL);
    if (r<0) goto fail;
    if ((r=avformat_find_stream_info(d->format,NULL))<0) goto fail;
    const AVCodec *codec=NULL;
    int wanted=audio_stream_for_language(d->format,langs);
    if ((r=av_find_best_stream(d->format,AVMEDIA_TYPE_AUDIO,wanted,-1,&codec,0))<0) goto fail;
    d->stream=r;
    d->timestamp_reference=av_rescale_q(d->format->start_time==AV_NOPTS_VALUE?0:d->format->start_time,AV_TIME_BASE_Q,d->format->streams[d->stream]->time_base);
    d->codec=avcodec_alloc_context3(codec);
    if (!d->codec) { r=AVERROR(ENOMEM); goto fail; }
    if ((r=avcodec_parameters_to_context(d->codec,d->format->streams[d->stream]->codecpar))<0) goto fail;
    d->codec->thread_count=2;
    if ((r=avcodec_open2(d->codec,codec,NULL))<0) goto fail;
    d->packet=av_packet_alloc(); d->frame=av_frame_alloc();
    if (!d->packet || !d->frame) { r=AVERROR(ENOMEM);goto fail; }
    *out=d;return 0;
fail: bp_audio_decoder_close(&d); return r;
}
#define BP_AUDIO_MAX_BAD_PACKETS 64
int bp_audio_decoder_next(bp_audio_decoder *d,bp_audio_block *out) {
    int r;
    for (;;) {
        r=avcodec_receive_frame(d->codec,d->frame);
        if (r==0) { d->bad_packets=0; break; }
        if (r==AVERROR_EOF) return 0;
        // One damaged packet (common in broadcast or disc rips) is skipped;
        // only a long run of them fails the stream.
        if (r==AVERROR_INVALIDDATA && ++d->bad_packets<=BP_AUDIO_MAX_BAD_PACKETS) continue;
        if (r!=AVERROR(EAGAIN)) return r;
        if (d->eof) return 0;
        for (;;) {
            r=av_read_frame(d->format,d->packet);
            if (r<0) {
                if (r!=AVERROR_EOF) return r;
                d->eof=1;r=avcodec_send_packet(d->codec,NULL);break;
            }
            if (d->packet->stream_index==d->stream) {
                bp_timestamp_packet(d->format,d->packet,&d->timestamp_reference);
                r=avcodec_send_packet(d->codec,d->packet);av_packet_unref(d->packet);
                if (r==AVERROR_INVALIDDATA && ++d->bad_packets<=BP_AUDIO_MAX_BAD_PACKETS) continue;
                break;
            }
            av_packet_unref(d->packet);
        }
        if (r<0) return r;
    }
    AVFrame *f=d->frame;
    // This converter changes only sample representation: rate and channel
    // layout are identical on both sides. Reuse it until the input format
    // changes; seek still frees it so no state crosses a discontinuity.
    if (!d->swr || d->swr_rate!=f->sample_rate || d->swr_format!=f->format ||
        av_channel_layout_compare(&d->swr_layout,&f->ch_layout)!=0) {
        swr_free(&d->swr);
        r=swr_alloc_set_opts2(&d->swr,&f->ch_layout,AV_SAMPLE_FMT_FLT,f->sample_rate,
                             &f->ch_layout,f->format,f->sample_rate,0,NULL);
        if (r<0 || (r=swr_init(d->swr))<0) { swr_free(&d->swr);av_frame_unref(f);return r; }
        av_channel_layout_uninit(&d->swr_layout);
        if ((r=av_channel_layout_copy(&d->swr_layout,&f->ch_layout))<0) {
            swr_free(&d->swr);av_frame_unref(f);return r;
        }
        d->swr_rate=f->sample_rate;d->swr_format=f->format;
    }
    out->channels=f->ch_layout.nb_channels;out->rate=f->sample_rate;
    out->data=av_malloc_array((size_t)f->nb_samples*out->channels,sizeof(float));
    if (!out->data) {av_frame_unref(f);return AVERROR(ENOMEM);}
    uint8_t *dest=(uint8_t *)out->data;
    r=swr_convert(d->swr,&dest,f->nb_samples,(const uint8_t **)f->extended_data,f->nb_samples);
    if (r<0) {bp_audio_block_free(out);av_frame_unref(f);return r;}
    out->frames=r;
    double start=d->format->start_time==AV_NOPTS_VALUE?0:d->format->start_time/(double)AV_TIME_BASE;
    out->pts=f->best_effort_timestamp==AV_NOPTS_VALUE ? d->next_pts : f->best_effort_timestamp*av_q2d(d->format->streams[d->stream]->time_base)-start;
    d->next_pts=out->pts+out->frames/(double)out->rate;
    av_frame_unref(f);return 1;
}
int bp_audio_decoder_seek(bp_audio_decoder *d,int64_t us) {
    int64_t start=d->format->start_time==AV_NOPTS_VALUE?0:d->format->start_time;
    int r=av_seek_frame(d->format,-1,us+start,AVSEEK_FLAG_BACKWARD);
    if (r<0) return r;
    d->timestamp_reference=av_rescale_q(us+start,AV_TIME_BASE_Q,d->format->streams[d->stream]->time_base);
    avcodec_flush_buffers(d->codec);av_packet_unref(d->packet);av_frame_unref(d->frame);swr_free(&d->swr);d->eof=0;d->bad_packets=0;d->next_pts=us/(double)AV_TIME_BASE;return 0;
}
void bp_audio_decoder_close(bp_audio_decoder **ptr) {
    bp_audio_decoder *d=*ptr;if (!d) return;
    swr_free(&d->swr);av_frame_free(&d->frame);av_packet_free(&d->packet);
    av_channel_layout_uninit(&d->swr_layout);
    avcodec_free_context(&d->codec);avformat_close_input(&d->format);av_freep(ptr);
}
void bp_audio_block_free(bp_audio_block *b) {av_freep(&b->data);b->frames=0;}
void bp_audio_error(int code,char *out,int len) {av_strerror(code,out,len);}
