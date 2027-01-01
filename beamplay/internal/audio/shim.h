#ifndef BEAMPLAY_AUDIO_SHIM_H
#define BEAMPLAY_AUDIO_SHIM_H
#include <stdint.h>
#include <SDL3/SDL.h>
typedef struct bp_audio_decoder bp_audio_decoder;
typedef struct { float *data; int frames, rate, channels; double pts; } bp_audio_block;
SDL_AudioStream *bp_audio_open(int rate, int channels);
void bp_audio_close(SDL_AudioStream *);
int bp_audio_latency(SDL_AudioStream *, int *rate, int *frames);
int bp_audio_decoder_open(const char *, const char *, bp_audio_decoder **);
int bp_audio_decoder_stream(bp_audio_decoder *, char *, int);
int bp_audio_decoder_track(bp_audio_decoder *);
int bp_audio_decoder_next(bp_audio_decoder *, bp_audio_block *);
int bp_audio_decoder_seek(bp_audio_decoder *, int64_t);
void bp_audio_decoder_close(bp_audio_decoder **);
void bp_audio_block_free(bp_audio_block *);
void bp_audio_error(int, char *, int);
#endif
