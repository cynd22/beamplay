// Halation grille imprint
// Idea: Imprint some grille pattern on the halo while correcting its average light.
// Why: The halation review identified missing masking, and 0.4 became the chosen amount.
// Settings: `halation_mask` sets the imprint using the grille highlight strength.
// Turn it on: Use `halation_mask = 0.4` with halation and mask enabled.
// Proof: Independent CPU/GPU comparisons check weighting, endpoints and the combined ceiling.
// Not known: The imprint still depends on grille information passed between feature files.

// halation_mask: the halo carries mix(1, g, m) of the highlight-strength
// grille g = mix(1, mask, mask_strength) (guest's hmask1), over its mean
// 1 - m x s x (1 - pattern mean) so the halo's average light is unchanged
// (energy-preserving, like the picture's slot over mask transmission). Its
// most is 1/that mean per channel; the budget reserves it (HaloMask).
// beamplay() passes the grille it evaluated, or 1 outside the mask.
vec3 halo_mask_weight(vec3 mask) {
    float m = clamp(U_HALO_MASK, 0.0, 1.0);
    float s = clamp(U_MASK_STRENGTH, 0.0, 1.0);
    vec3 g = mix(vec3(1.0), mask, s);
    return mix(vec3(1.0), g, m) / (1.0 - m*s*(1.0 - mask_pattern_mean()));
}
vec3 halo_nits(ivec2 pos, vec3 halo_grille) {
    vec3 h = halo_raw(pos)*halo_grille;
    // A strobe's decay tail can overlap the next flash; never above the peak.
    return (U_HALO_PEAK_NITS > 0.0 && U_BEAM_ENABLED > 0.5) ? min(h, vec3(U_HALO_PEAK_NITS)) : h;
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 18
// part: 1
// keys: halation_mask
// shared-key: setting=mask_strength reason=The halo imprint uses the grille highlight strength.
// uniform: name=HaloMask glsl=U_HALO_MASK pass=beam slot=31 width=1 host_only=false
// uses: MaskStrength MaskEnabled MaskSize MaskType MaskStripe MaskCell HaloNits HaloPeakNits
// precedence:
// idea: draft
//   Let the halo carry some of the grille pattern. Correct its average light
//   so adding the pattern does not simply darken the glow.
// why: reviewed
//   The survey identified missing halo masking alongside the overly strong glow
//   ([halation survey](../reviews/halation-survey-2026-11.md)); 0.4 became the
//   chosen amount ([design notes](../DESIGN.md)).
// where: draft
//   [halo_mask.glsl](../beamplay/shaders/halo_mask.glsl): `halo_mask_weight`, `halo_nits`;
//   [beam_output.glsl](../beamplay/shaders/beam_output.glsl): `beamplay` sets `halo_grille`.
//   Key `halation_mask`; `player.renderLoop.beam`, `budget.Compute` and
//   `gpu.refreshParameters` supply the weighting and peak reserve.
// run: draft
//   Use `halation_mask = 0.4` with halation and mask enabled; 0 removes the
//   imprint, 1 applies the highlight-strength grille fully. Halo test images
//   use bright objects against dark areas.
// check: reviewed
//   `gpu/halo_spill_test.go`: `TestHalationMaskBlendLimits` and
//   `TestHalationSpillMaskStrobeCeiling` check the endpoints and combined ceiling.
//   `TestHaloHistoryAndMaskIndependentReference` checks the independent mask reference.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestHalationMaskBlendLimits|TestHalationSpillMaskStrobeCeiling|TestHaloHistoryAndMaskIndependentReference)$'
//   ```
// unknown: reviewed
//   The independent `beamref.MaskHalo` reference now checks mask weighting
//   against GPU output (`gpu/halo_reference_test.go`) [previously missing in the
//   modularisation map, section F]. The shader still shares `halo_grille` across
//   files, making that dependency harder to follow.
// stage: native
// order: 40
// entries:
// borrowed: U_BEAM_ENABLED U_HALO_PEAK_NITS U_MASK_STRENGTH
// reference: beamref:MaskHalo
// test: gpu:TestHaloHistoryAndMaskIndependentReference
// exception: Helper functions retain their original signatures; no independent dispatch. halo_grille is now an explicit parameter from beam_output.glsl through output and black lift; scalar helper signatures remain legacy exceptions. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
