// Deflicker
// Idea: Partly cancel small repeated exposure swings while leaving large changes and cuts alone.
// Why: Film-scan exposure pumping could not be fixed by the beam.
// Settings: `deflicker` sets strength and `deflicker_window` sets the smoothing window.
// Turn it on: Enable Deflicker in the Source menu; it is off by default.
// Proof: CPU image references check both GPU passes, and clip tests check flicker and subtitles.
// Not known: Dark motion can defeat it, and small intentional flashes or fades may also be smoothed.

// --- deflicker (look.Deflicker) -----------------------------------------------
// Measure: one cell of the measurement grid per target texel, the mean linear
// BT.2020 luma of src0 (bound linear) over that cell of the picture region
// U_MEAN_ORIGIN and U_MEAN_CELL describe the picture region, from U_MEAN_TAPS.x/y
// bilinear taps on a regular grid (about one per 2x2 texels: the mean of
// each 2x2 block where the cell is small enough, a sparser grid above 64).
const vec3 LOOK_Y2020 = vec3(0.2627, 0.6780, 0.0593);
vec4 look_mean(ivec2 pos) {
    vec2 inv = 1.0/vec2(textureSize(src0,0));
    ivec2 n = ivec2(U_MEAN_TAPS + 0.5);
    vec2 step = U_MEAN_CELL/vec2(n);
    vec2 origin = U_MEAN_ORIGIN + vec2(pos)*U_MEAN_CELL;
    float sum = 0.0;
    for (int y = 0; y < n.y; y++)
        for (int x = 0; x < n.x; x++)
            sum += dot(max(textureLod(src0, (origin + (vec2(x,y)+0.5)*step)*inv, 0.0).rgb, vec3(0.0)), LOOK_Y2020);
    return vec4(sum/float(n.x*n.y), 0.0, 0.0, 1.0);
}
// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 24
// part: 1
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
// order: 50
// entries: look_mean
// borrowed:
// reference: beamref:SampledLuma
// test: gpu:TestDeflickerPassesIndependentReference
// exception:
// end-beamplay-feature
