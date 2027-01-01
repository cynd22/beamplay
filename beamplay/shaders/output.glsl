// Output dither
// Idea: Add tiny changing noise after PQ encoding to make 10-bit steps less visible.
// Why: The output specification requires temporal dither for the 10-bit path.
// Settings: There is no user key; encoded rendering supplies the dither seed.
// Turn it on: Normal encoded output enables it while bars remain exact zero.
// Proof: CPU hash tests and GPU ceiling checks cover the dither and quantization.
// Not known: Zero-mean code noise is not exactly unbiased physical light, and panel interactions remain unmeasured.

vec3 output_code(vec3 emission, ivec2 pos, vec3 halo_grille) {
    if (!inside_picture(pos)) return vec3(0.0);
    vec3 nits = physical_nits(emission, pos, halo_grille);
    if (U_ABSOLUTE_PQ < 0.5) nits *= 203.0/U_REFERENCE_NITS;
    vec3 code = pq_encode(nits);
    if (U_DITHER_ENABLED > 0.5) {
        // Uniform zero-mean, temporally changed hash; applied after encode (§4.5).
        uint h = uint(pos.x)*1664525u + uint(pos.y)*1013904223u + uint(U_DITHER_SEED)*747796405u;
        h ^= h>>16; h *= 2246822519u; h ^= h>>13;
        code += vec3((float(h&65535u)/65535.0-0.5)/1023.0);
    }
    // Nearest 10-bit quantization can brighten even undithered ceiling pixels.
    // A small conservative epsilon covers float roundoff at exact grid edges.
    float ceiling_nits=BP_HEADROOM*U_PEAK_NITS;
    if (U_ABSOLUTE_PQ < 0.5) ceiling_nits*=203.0/U_REFERENCE_NITS;
    vec3 ceiling_code=floor(pq_encode(vec3(ceiling_nits))*1023.0-0.0001)/1023.0;
    code=min(code,ceiling_code);
    return clamp(code,vec3(0),vec3(1));
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 27
// part: 1
// keys:
// uniform: name=DitherEnabled glsl=U_DITHER_ENABLED pass=beam slot=12 width=1 host_only=false
// uniform: name=DitherSeed glsl=U_DITHER_SEED pass=beam slot=13 width=1 host_only=false
// uses:
// precedence:
// idea: reviewed
//   Add tiny changing noise after PQ encoding so 10-bit steps are less visible.
//   Keep the result below the conservative brightness ceiling.
// why: draft
//   The output spec requires temporal dither for the 10-bit path
//   ([BUILD_SPEC §4.5](../BUILD_SPEC.md)). The record does not say which observed
//   picture problem first prompted it.
// where: reviewed
//   [output.glsl](../beamplay/shaders/output.glsl): `output_code` hash/noise block.
//   No user key: `player.renderLoop.beam` sets `TemporalSeed` from the refresh index;
//   `gpu.refreshParameters` packs it; rendering initializes `Dither = true`.
//   CPU reference: `budget.DitherPQ`.
// run: reviewed
//   It is on with normal encoded output. The tests use gradients and near-ceiling
//   values; bars bypass it and remain exact zero.
// check: draft
//   `budget/dither_test.go`: `TestDitherPQPreservesHashAndNoiseBelowCeiling`,
//   `TestDitherPQHeadroomSurvivesPNGAndSwapchainQuantization`;
//   `gpu/clamp_test.go`: `TestDitherAtPhysicalCeiling`.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/budget -run '^(TestDitherPQPreservesHashAndNoiseBelowCeiling|TestDitherPQHeadroomSurvivesPNGAndSwapchainQuantization)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestDitherAtPhysicalCeiling)$'
//   ```
// unknown: draft
//   Zero-mean noise in PQ codes is not exactly unbiased physical light; the
//   adversarial seam review also leaves possible panel interactions unmeasured.
// stage: native
// order: 90
// entries:
// borrowed: U_ABSOLUTE_PQ U_PEAK_NITS U_REFERENCE_NITS
// reference: beamref:Output.Code
// test: gpu:TestOutputStageIndependentReference
// exception: output_code retains PQ scaling, dither and the encoded ceiling in one body. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
