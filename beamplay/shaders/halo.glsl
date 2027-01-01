// Halation timing
// Idea: Let glow flash and decay with the beam, or keep it steady.
// Why: Steady glow looked pasted on; strobed glow looked smoother during pans.
// Settings: `halation_strobe` chooses timing when halation is enabled.
// Turn it on: Keep the chosen default `halation_strobe = true` for strobed glow.
// Proof: CPU budget and independent history comparisons check glow peaks and timing.
// Not known: Decay overlap and the tiny-glow cutoff prevent exact average-light conservation.

// One field's strobed halo flash starting at t (the beam's start for that
// field). rgb = blur(field)/scanT, a = blur(max(field)^2)/scanT, so
// a/max(rgb) >= the energy-weighted source level f (it uses the largest
// channel blur); the flash lasts f x fph x gain like the beam's, at height
// R x level x fph / length. Cauchy-Schwarz bounds that height by
// R/(scanT x gain), the peak P the budget reserves.
vec3 halo_flash(vec4 h, float t, float s) {
    vec3 v = halo_level(h.rgb);
    float m = max(max(h.r, h.g), h.b);
    // Below a thousandth of a nit on average: skip the flash (dark areas).
    if (m <= 0.0 || U_HALO_NITS*max(max(v.r, v.g), v.b) < 1e-3) return vec3(0.0);
    float len = clamp(h.a/m*U_BEAM_FPH*U_BEAM_GAIN, 1e-3, U_BEAM_FPH);
    vec3 height = min(U_HALO_NITS*v*U_BEAM_FPH/len, vec3(U_HALO_PEAK_NITS));
    return height*flash_light(t, len, s);
}
vec3 halo_raw(ivec2 pos) {
    if (U_HALO_NITS <= 0.0) return vec3(0.0);
    float tube = (float(pos.y)+0.5)/float(textureSize(tex0,0).y)*U_BEAM_FPH;
    if (U_HALO_PEAK_NITS > 0.0 && U_BEAM_ENABLED > 0.5) {
        float start = U_BEAM_PHASE*U_BEAM_FPH;
        vec3 l = halo_flash(halo_bilinear(halo2, pos), tube-U_BEAM_FPH, start)
               + halo_flash(halo_bilinear(halo1, pos), tube, start)
               + halo_flash(halo_bilinear(halo0, pos), tube+U_BEAM_FPH, start);
        return l;
    }
    vec3 h;
    if (U_BEAM_ENABLED < 0.5) {
        h = halo_bilinear(halo0, pos).rgb;
    } else {
        // The halo of the field the beam has already drawn on this row this
        // cycle (tex1), else last cycle's (tex2): it rolls with the picture.
        h = tube < U_BEAM_PHASE*U_BEAM_FPH + 1.0 ? halo_bilinear(halo1, pos).rgb : halo_bilinear(halo2, pos).rgb;
    }
    return U_HALO_NITS * halo_level(h);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 17
// part: 1
// keys: halation_strobe
// shared-key: setting=halation reason=Timing uses the glow amount owned by halation shape.
// uniform: name=HaloNits glsl=U_HALO_NITS pass=beam slot=24 width=1 host_only=false
// uniform: name=HaloPeakNits glsl=U_HALO_PEAK_NITS pass=beam slot=27 width=1 host_only=false
// uniform: name=DownLevel glsl=U_DOWN_LEVEL pass=down slot=1 width=1 host_only=false
// uses: BeamFPH BeamPhase BeamGain BeamEnabled MinFlash SeamSoften DecayTau HaloShape HaloDownsample
// precedence:
// idea: draft
//   Make the glow flash and decay with the beam, or leave it steady.
//   The budget reserves the glow's peak as well as the picture's peak.
// why: reviewed
//   Steady glow looked pasted on and strobed glow made pans smoother
//   ([design notes](../DESIGN.md)); the survey could not choose by precedent.
// where: draft
//   [halo.glsl](../beamplay/shaders/halo.glsl): `halo_flash`, `halo_raw`;
//   [halo_mask.glsl](../beamplay/shaders/halo_mask.glsl): `halo_nits`;
//   key `halation_strobe`. `gpu.ApplyGlass` prepares brightness information;
//   `player/native_run.go`: `renderLoop.beam` supplies halos and reserved peak from
//   `budget.Compute`; `gpu/gpu.go`: `refreshParameters` packs them.
// run: draft
//   With halation enabled, `halation_strobe = true` is the chosen default;
//   false makes it steady. The recorded eye comparison used pans.
// check: reviewed
//   `gpu/halo_strobe_test.go`: `TestStrobedHaloAverageAndPeak`,
//   `TestGlassStrobeLevelBound`; `budget/strobe_test.go`: `TestBudgetStrobedHalo`.
//   The independent CPU/GPU history check is `TestHaloHistoryAndMaskIndependentReference`.
//   The eye finding was smoother pans, not a measured increase in light.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestStrobedHaloAverageAndPeak|TestGlassStrobeLevelBound|TestHaloHistoryAndMaskIndependentReference)$'
//   ```
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/budget -run '^(TestBudgetStrobedHalo)$'
//   ```
// unknown: reviewed
//   There is now an independent CPU reference for halo timing and three-picture
//   history (`beamref/halo.go`), compared with the GPU by
//   `TestHaloHistoryAndMaskIndependentReference` [the earlier gap was recorded
//   in the modularisation map, section F].
//   Decay overlap and the tiny-glow cutoff limit exact average-light conservation
//   (halo.glsl; adversarial seam review).
// stage: native
// order: 30
// entries:
// borrowed: U_BEAM_ENABLED U_BEAM_FPH U_BEAM_GAIN U_BEAM_PHASE
// reference: beamref:Halo.Light
// test: gpu:TestHaloHistoryAndMaskIndependentReference
// exception: Helper functions retain their original signatures; no independent dispatch. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
