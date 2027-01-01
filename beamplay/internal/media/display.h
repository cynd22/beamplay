#ifndef BEAMPLAY_DISPLAY_H
#define BEAMPLAY_DISPLAY_H
#include <stddef.h>
#include <stdint.h>

// The eight unit right-angle transforms. Turns are clockwise, then mirrored
// horizontally in display coordinates. Translation only moves the image's
// origin and disappears when fitting its bounding box to the picture window.
// Reject scale, shear, perspective and arbitrary angles rather than rounding
// them to a different picture. Two fixed-point units allow trig rounding.
static inline int bp_display_transform(const int32_t *m, size_t size, int *turns, int *flip) {
    static const int basis[4][4] = {{1,0,0,1}, {0,1,-1,0}, {-1,0,0,-1}, {0,-1,1,0}};
    if (size < 9 * sizeof(*m) || m[2] || m[5] || m[8] != (1 << 30)) return 0;
    for (int r = 0; r < 4; r++) for (int f = 0; f < 2; f++) {
        int match = 1;
        for (int i = 0; i < 4; i++) {
            int index = (i / 2) * 3 + i % 2;
            int sign = f && !(i % 2) ? -1 : 1;
            int64_t delta = (int64_t)m[index] - sign * basis[r][i] * 65536;
            if (delta < -2 || delta > 2) match = 0;
        }
        if (match) { *turns = r; *flip = f; return 1; }
    }
    return 0;
}
#endif
