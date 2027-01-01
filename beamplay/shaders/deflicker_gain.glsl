// Deflicker
// Idea: Partly cancel small repeated exposure swings while leaving large changes and cuts alone.
// Why: Film-scan exposure pumping could not be fixed by the beam.
// Settings: `deflicker` sets strength and `deflicker_window` sets the smoothing window.
// Turn it on: Enable Deflicker in the Source menu; it is off by default.
// Proof: CPU image references check both GPU passes, and clip tests check flicker and subtitles.
// Not known: Dark motion can defeat it, and small intentional flashes or fades may also be smoothed.

// Apply: src0 x U_SOURCE_GAIN, written with src0's (0,0) at U_GAIN_OFFSET;
// target texels outside src0 (LookGain's fill) are black. A gain below 1
// scales every pixel. Above 1 a pixel is lifted at most to max(its own
// max(rgb), 1) (video white), keeping its hue: pixels below white get
// brighter, but none ends above max(itself, white), so the passes after it
// (scanlines, beam, budget, the 0.95 x peak ceiling) see no new highlight.
vec4 look_gain(ivec2 pos) {
    ivec2 at = pos - ivec2(U_GAIN_OFFSET);
    if (any(lessThan(at, ivec2(0))) || any(greaterThanEqual(at, textureSize(src0, 0))))
        return vec4(0.0, 0.0, 0.0, 1.0);
    vec4 c = texelFetch(src0, at, 0);
    float g = U_SOURCE_GAIN;
    float m = max(max(c.r, c.g), c.b);
    if (g <= 1.0) return vec4(c.rgb*g, c.a);
    float top = max(m, 1.0);
    if (m > 0.0) g = min(g, top/m);
    return vec4(min(c.rgb*g, vec3(top)), c.a); // min: the last ulp of top/m x m
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 24
// part: 2
// keys: deflicker deflicker_window
// uniform: name=MeanOrigin glsl=U_MEAN_ORIGIN pass=mean slot=0 width=2 host_only=false
// uniform: name=MeanCell glsl=U_MEAN_CELL pass=mean slot=2 width=2 host_only=false
// uniform: name=MeanTaps glsl=U_MEAN_TAPS pass=mean slot=4 width=2 host_only=false
// uniform: name=SourceGain glsl=U_SOURCE_GAIN pass=gain slot=0 width=1 host_only=false
// uniform: name=GainOffset glsl=U_GAIN_OFFSET pass=gain slot=2 width=2 host_only=false
// uses:
// precedence:
// idea: draft
//   Measure how the whole source picture's exposure changes and partly cancel
//   small repeated swings. Leave large changes and cuts alone.
// why: draft
//   A film-scan Blu-ray had exposure pumping that the beam could not fix
//   ([preset notes](../beamplay/presets/README.md), Deflicker).
// where: draft
//   [deflicker.glsl](../beamplay/shaders/deflicker.glsl): `look_mean`;
//   [deflicker_gain.glsl](../beamplay/shaders/deflicker_gain.glsl): `look_gain`;
//   keys `deflicker`, `deflicker_window`. `picture/deflicker.go` controls measurement;
//   `look.Deflicker` computes the gain; `gpu.LookMean`, `LookGain`, `bp_look_pass` apply it.
// run: draft
//   Source menu → Deflicker, or set `deflicker = 1`, `deflicker_window = 0.5` in
//   the source layer. The notes identify dark film-scan scenes; it is off by default.
// check: draft
//   `picture/deflicker_test.go`: `TestDeflickerSyntheticClip`, `TestDeflickerLeavesSubtitlesSteady`;
//   `look/deflicker_test.go`: `TestDeflickerFadePasses`.
//   `beamref.SampledLuma` independently evaluates the measurement grid's bilinear
//   quadrature; `beamref.ExposureGain` applies a hue-preserving light multiplier
//   bounded by the larger of the original peak and video white.
//   `gpu/deflicker_test.go`: `TestDeflickerPassesIndependentReference` compares
//   colourful, negative and HDR inputs, fractional cells, capped sampling and
//   offset black fill against those references (gain and most luma within 1e-5).
//   The sharp 1100-wide fractional-cell case permits 2.5e-4 luma error; RADV's
//   observed maximum is 1.88e-4, consistent with interpolation precision.
//   This is not an exact area mean or a bound on the controller's exposure error.
//   `TestDeflickerGainNeverPassesWhite` also proves exact gain-one identity.
//   The notes report reduced exposure swings; beamplay's added subtitles stay steady.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/player -run '^(TestDeflickerSyntheticClip|TestDeflickerLeavesSubtitlesSteady)$'
//   go test ./internal/gpu -run '^(TestDeflickerPassesIndependentReference|TestDeflickerGainNeverPassesWhite)$'
//   ```
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/look -run '^(TestDeflickerFadePasses)$'
//   ```
// unknown: draft
//   Heavy dark motion can reset it so often that it helps little. On flickering
//   footage it also partly smooths small intentional flashes and can lag fades
//   (preset notes); it cannot establish the director's intent.
// stage: look
// order: 51
// entries: look_gain
// borrowed:
// reference: beamref:ExposureGain
// test: gpu:TestDeflickerPassesIndependentReference
// exception:
// end-beamplay-feature
