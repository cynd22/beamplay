// Resizing the windowed picture
// Idea: Average actual light before encoding the picture at the window size.
// Why: Averaging PQ codes directly would darken alternating bright and black lines.
// Settings: Output dimensions select this pass without a separate user setting.
// Turn it on: Use the plain player in windowed mode, where the beam stays off.
// Proof: Independent CPU area integration matches fractional sizes, large reductions and exact black boundaries.
// Not known: No display judgement or GPU duration measurement is recorded for very small windows.

// --- window still -----------------------------------------------------------
// Area resample of the PQ-encoded beam-off output src0 into a window of
// another size (U_SCALE_SIZE = target size): each target pixel averages the source
// texels its footprint covers, weighted by overlap, in linear light (PQ
// decoded, averaged, re-encoded), so scanline/mask detail averages to the
// same light instead of darkening. Runs only while windowed.
vec3 look_pq_decode(vec3 c) {
    vec3 y = pow(clamp(c,0.0,1.0), vec3(32.0/2523.0));
    return pow(max(y-3424.0/4096.0,0.0)/((2413.0/128.0)-(2392.0/128.0)*y), vec3(16384.0/2610.0));
}
vec3 look_pq_encode(vec3 l) {
    vec3 y = pow(max(l,vec3(0.0)), vec3(2610.0/16384.0));
    return pow((3424.0/4096.0+(2413.0/128.0)*y)/(1.0+(2392.0/128.0)*y), vec3(2523.0/32.0));
}
vec4 look_scale(ivec2 pos) {
    ivec2 size = textureSize(src0,0);
    // Keep footprint edges rational until after overlap is computed. A float
    // reciprocal of the target size can move an exact boundary into a bright
    // neighbour (including at 1:1 and integer enlargement).
    ivec2 target = ivec2(U_SCALE_SIZE);
    ivec2 lo = pos*size;
    ivec2 hi = (pos+1)*size;
    ivec2 a = lo/target;
    ivec2 b = min((hi+target-1)/target, size);
    vec3 sum = vec3(0.0);
    float norm = 0.0;
    for (int y = a.y; y < b.y; y++) {
        float wy = float(min(hi.y, (y+1)*target.y) - max(lo.y, y*target.y));
        for (int x = a.x; x < b.x; x++) {
            float w = wy*float(min(hi.x, (x+1)*target.x) - max(lo.x, x*target.x));
            if (w <= 0.0) continue;
            sum += w*look_pq_decode(texelFetch(src0, ivec2(x,y), 0).rgb);
            norm += w;
        }
    }
    return vec4(look_pq_encode(sum/max(norm,1e-9)), 1.0);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 28
// part: 1
// keys:
// uniform: name=ScaleSize glsl=U_SCALE_SIZE pass=scale slot=0 width=2 host_only=false
// uses:
// precedence:
// idea: draft
//   Average the fullscreen picture's actual light before encoding it again at
//   the window's size. Fine scanlines and grille then keep their mean brightness.
// why: draft
//   Averaging PQ codes directly darkens the picture: the existing test's alternating
//   200-nit/black rows would become about 10 nits instead of 100
//   (`gpu/scale_test.go`, opening comment).
// where: draft
//   [scale.glsl](../beamplay/shaders/scale.glsl): `look_pq_decode`, `look_pq_encode`,
//   `look_scale`. No look key; window dimensions select it.
//   `player.renderLoop.present` calls `gpu.ScaleEncoded`; C `bp_look_pass` dispatches it.
// run: draft
//   The plain player's windowed mode selects this pass when output dimensions
//   differ. Alternating bright/dark scanline rows are the existing test material;
//   the beam stays off in this mode (`player/native_run.go`).
// check: reviewed
//   `gpu/scale_test.go`: `TestScaleEncodedKeepsMeanLight` checks patterned
//   mean light only at smaller sizes, including fractional reductions. Its
//   48 × 40 enlargement checks a flat field only. The record gives no separate
//   eye judgement.
//   `beamref.AreaScalePQ` independently integrates source-pixel light over
//   destination rectangles. `gpu/image_reference_test.go` compares fractional
//   enlargement/reduction, 1:1, 2x enlargement, and reductions wider than 16
//   source texels per axis (code tolerance 2e-5). Exact black boundaries stay
//   black: integer footprint coordinates prevent reciprocal-rounding leakage.
//   `player.TestWindowScaleSD480Reference` compares the default SD 480 look's
//   3840 x 2160 beam-off output with that reference at 1920 x 1080,
//   1280 x 720, 960 x 540, 192 x 108 and 120 x 67 (mean error <= .01 nits;
//   worst channel error <= .05 nits).
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh
//   go test ./internal/gpu -run '^(TestAreaScale|TestScaleEncoded)'
//   go test ./internal/player -run '^TestWindowScaleSD480Reference$'
//   ```
// unknown: reviewed
//   No display judgement or GPU duration measurement is recorded for very small
//   windows. All contributing source pixels are read: for an integer reduction
//   of k per axis, k*k texture reads per output pixel, with PQ decode per read.
//   Fullscreen bypasses the pass in player.renderLoop.present, so its cost and
//   output are unchanged. Reduced detail averages to the footprint's mean light.
// stage: look
// order: 40
// entries: look_scale
// borrowed:
// reference: beamref:AreaScalePQ
// test: gpu:TestAreaScaleIndependentReference
// exception:
// end-beamplay-feature
