/* Unbound stream: no SDL_Init, device, window or sound.
 * cc -Wall -Wextra tools/sdl_audio_rate_probe.c -o /tmp/sdl-audio-rate-probe \
 *   $(pkg-config --cflags --libs sdl3) -lm
 * /tmp/sdl-audio-rate-probe
 */
#include <SDL3/SDL.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>

int main(void)
{
    printf("SDL %d\n", SDL_GetVersion());
    const float ratios[] = {1.0f, 1.000992f, 1.000980f, 1.001f, .999999f};
    int failed = 0;
    for (unsigned i = 0; i < sizeof(ratios) / sizeof(*ratios); i++) {
        SDL_AudioSpec src = {.format = SDL_AUDIO_F32, .channels = 1, .freq = 48000};
        SDL_AudioSpec dst = src;
        SDL_AudioStream *s = SDL_CreateAudioStream(&src, &dst);
        if (!s || !SDL_SetAudioStreamFrequencyRatio(s, ratios[i])) {
            fprintf(stderr, "%s\n", SDL_GetError());
            return 1;
        }
        const int frames = 48000 * 60;
        float *pcm = calloc(frames, sizeof(float));
        if (!pcm || !SDL_PutAudioStreamData(s, pcm, frames * sizeof(float)) ||
            !SDL_FlushAudioStream(s)) {
            fprintf(stderr, "allocation/queue: %s\n", SDL_GetError());
            return 1;
        }
        float buf[4096];
        long total = 0;
        int n;
        while ((n = SDL_GetAudioStreamData(s, buf, sizeof(buf))) > 0)
            total += n / sizeof(float);
        if (n < 0) {
            fprintf(stderr, "%s\n", SDL_GetError());
            return 1;
        }
        int hz = (int)(48000.0f * ratios[i]);
        double floor_frames = (double)frames * 48000 / hz;
        printf("ratio=%.9f getter=%.9f applied_Hz=%d output_frames=%ld "
               "expected_floor=%.3f expected_fractional=%.3f\n",
               ratios[i], SDL_GetAudioStreamFrequencyRatio(s), hz, total,
               floor_frames, (double)frames / ratios[i]);
        /* Flush can round the last fractional output frame up. */
        if (fabs(total - floor_frames) > 1.1)
            failed = 1;
        free(pcm);
        SDL_DestroyAudioStream(s);
    }
    if (failed)
        fprintf(stderr, "installed SDL differs from the whole-Hz floor model\n");
    return failed;
}
