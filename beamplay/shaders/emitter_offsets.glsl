// Panel emitter offsets
// Idea: Sample each colour where its light comes out of the panel pixel.
// Why: Staggered emitters can give bright edges a coloured rim.
// Settings: `emitter_layout` enables six signed offsets in panel pixels.
// Turn it on: Pick SD 480 QD-OLED under Shaders → All.
// Proof: Offscreen and CPU tests check shifted light, black bars and the output ceiling.
// Not known: The best offsets and visible effect depend on the panel and its colour conversion.

#ifndef BP_NO_PANEL_EMITTERS
// Division can round an exact boundary down when lowered to a reciprocal
// multiply. Use the quotient to find the nearest boundary, then choose
// its side in the original units. At equality the next cell starts.
int emitter_cell(float position, float spacing) {
    int edge = int(roundEven(position / spacing));
    precise float fromEdge = fma(-float(edge), spacing, position);
    return edge - int(fromEdge < 0.0);
}

float emitter_horizontal(int row, int channel, float x, float sigma) {
    int width = textureSize(tex0, 0).x;
    float centre = x - 0.5;
    int base = int(floor(centre));
    float fraction = fract(centre);
    float nearest = min(fraction, 1.0 - fraction);
    int radius = int(ceil(2.5 * sigma));
    // Divide weights by the nearest tap's weight before summing. With a
    // very narrow spot the ordinary weights can all underflow off centre.
    sigma = max(sigma, 1e-8);
    float total = 0.0;
    float weights = 0.0;
    for (int i = -radius; i <= radius + 1; i++) {
        float distance = float(i) - fraction;
        float weight = exp(-0.5 * (distance * distance - nearest * nearest) / (sigma * sigma));
        total += tap_texel(row, base + i, width)[channel] * weight;
        weights += weight;
    }
    return total / weights;
}

vec4 emitter_offsets(ivec2 pos) {
    ScanlineSampling s = scanline_sampling();
    int samples = textureSize(tex0, 0).x;
    if (s.lines < 0.0) {
        // The horizontal pass has one output column per panel column.
        float scale = float(samples) / s.width;
        vec3 x = (float(pos.x) + 0.5 + U_EMITTER_X) * scale;
        if (s.darkSigma < s.whiteSigma)
            return vec4(line_spot(pos.y, x.r).r, line_spot(pos.y, x.g).g, line_spot(pos.y, x.b).b, 1.0);
        return vec4(emitter_horizontal(pos.y, 0, x.r, s.horizontalSigma),
                    emitter_horizontal(pos.y, 1, x.g, s.horizontalSigma),
                    emitter_horizontal(pos.y, 2, x.b, s.horizontalSigma), 1.0);
    }
    if (!scanline_visible(pos, s))
        return vec4(0.0, 0.0, 0.0, 1.0);

    // With a horizontal pre-pass, the X offsets have already been applied.
    // Otherwise pick from the held source samples at the shifted positions.
    bool fixedBeam = s.darkSigma >= s.whiteSigma;
    float x0 = float(pos.x) - s.left;
    vec3 x = x0 + 0.5 + U_EMITTER_X;
    if (fixedBeam)
        x = mix(x, vec3(x0), equal(U_EMITTER_X, vec3(0.0)));
    float y0 = float(pos.y) - s.top;
    vec3 lo = (y0 + U_EMITTER_Y) / s.pitch;
    vec3 hi = lo + 1.0 / s.pitch;
    float norm = 1.0 + 2.0 * exp(-0.5 / (s.whiteSigma * s.whiteSigma));
    float energy = s.pitch * s.whiteSigma * 1.2533141373155003 / norm;
    vec3 light = vec3(0.0);
    int taps = s.whiteSigma > 0.36 ? 3 : 2;
    for (int c = 0; c < 3; c++) {
        int sourceX = clamp(emitter_cell(x[c] * float(samples), s.width), 0, samples - 1);
        float rowCentre = y0 + 0.5 + U_EMITTER_Y[c];
        int line = emitter_cell(rowCentre, s.pitch);
        precise float fromCentre = fma(-(float(line) + 0.5), s.pitch, rowCentre);
        int direction = fromCentre < 0.0 ? -1 : 1;
        int lines[3] = int[3](line, line + direction, line - direction);
        for (int i = 0; i < taps; i++) {
            int k = lines[i];
            if (k < 0 || k >= int(s.lines))
                continue;
            float value = texelFetch(tex0, ivec2(sourceX, k), 0)[c];
            float sigma = s.whiteSigma;
            if (!fixedBeam && value < 1.0)
                sigma = s.darkSigma + (s.whiteSigma - s.darkSigma) *
                        pow(clamp(value, 0.0, 1.0), 1.0 / 3.0);
            float centre = float(k) + 0.5;
            float z = 1.4142135623730951 * sigma;
            light[c] += value * energy *
                        (erf_approx((hi[c] - centre) / z) - erf_approx((lo[c] - centre) / z));
        }
    }
    return vec4(light, 1.0);
}
#endif

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 35
// part: 1
// keys: emitter_layout emitter_r_x emitter_g_x emitter_b_x emitter_r_y emitter_g_y emitter_b_y
// shared-key: setting=scanlines reason=The offsets are applied while drawing the tube spot.
// uniform: name=EmitterX glsl=U_EMITTER_X pass=scanline slot=12 width=3 host_only=false
// uniform: name=EmitterY glsl=U_EMITTER_Y pass=scanline slot=16 width=3 host_only=false
// uses:
// precedence:
// idea: reviewed
//   Sample the tube picture at each colour emitter's position inside the
//   panel pixel (after Phosphor, github.com/edenfps/Phosphor). Positive X
//   is right and positive Y is down, measured from the pixel centre.
// why: reviewed
//   Red, green and blue can sit at different heights and positions on a
//   QD-OLED panel. Sampling at those positions is intended to align their
//   edges. Colour-balanced flash is a separate control for flash timing.
// where: reviewed
//   [emitter_offsets.glsl](../beamplay/shaders/emitter_offsets.glsl) shifts
//   the horizontal sample and the vertical pixel footprint in the existing
//   spot passes before glass. This is source-picture work. The grille and
//   rolling scan continue to use the panel's pixel grid. The visible picture
//   boundary clips at the original grid, so black bars stay black. Brightness
//   planning uses the light passed by the shifted scanline profiles.
// run: reviewed
//   Pick SD 480 QD-OLED under Shaders → All. To tune it, copy its TOML file
//   into your custom shader folder. With `emitter_layout = true`, set `emitter_r_x`,
//   `emitter_g_x`, `emitter_b_x` and the corresponding `_y` keys between
//   -0.5 and +0.5 panel pixels. The example uses a triangle calibrated by
//   eye on a different panel. The feature starts off by default and applies
//   on looks that draw scanlines. Resizing changes how the offsets line up
//   with the screen, so judge it at the display's native resolution.
// check: reviewed
//   GPU readbacks compare offset edges, scanline light and the unchanged
//   off path. The output test checks the budget with glass, grille, black
//   lift and dither enabled, including the encoded ceiling and black bars.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run 'TestOffscreenEmitter'
//   ```
// unknown: draft
//   These offsets move the linear BT.2020 channels. Display colour conversion
//   can mix them before they reach the physical emitters. How well this
//   approximation reduces the fringe and which offsets work best are open.
// stage: native
// order: 230
// entries: emitter_offsets
// borrowed:
// reference: signal:EmitterLineLight
// test: gpu:TestOffscreenEmitterOffsetsMatchCPU
// exception:
// end-beamplay-feature
