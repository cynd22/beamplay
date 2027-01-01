// Halation shape and spill
// Idea: Add a wider glow shaped as a soft blob, ring or disc, with optional spill-only light.
// Why: The older glow veiled bright areas, and the ring was preferred.
// Settings: `halation` and its radius, shape, kernel and spill keys define the glow.
// Turn it on: Use `halation = 0.025` as in the default shaders, with a 0.05 radius, ring kernel and spill enabled, or 0 to disable it.
// Proof: Offscreen tests check ring energy, disc shape and spill outside bright areas.
// Not known: Large radii are truncated, and the estimated physical radius is not a TV measurement.

// Halation: glow from the glass, added after the mask (next to
// black_lift). halo0..2 are low-resolution blurred copies of the fields
// tex0..2, normalised so flat white is 1 (with halation_spill only the part
// past each texel's own level: look_spill); they alias like tex0..2.
// U_HALO_* = reserve R (nits; 0 = off), shape k (0 highlights only .. 1 linear),
//      downsample factor (field px per halo texel), strobe peak P (nits;
//      0 = steady).
// Steady: never exceeds R per channel (R x budget.MaskFactor with
// halation_mask); budget.Compute reserves that under the ceiling. Strobed
// (halation_strobe, the default): each field's halo flashes with the beam
// (same start, min-flash and decay as flash_light) for the energy-weighted
// flash length of the light it scatters, at the height that keeps the
// steady halo's average; never above P, which the budget reserves.
// U_HALO_MASK = halation mask m (halation_mask): halo_nits carries the grille.
float flash_light(float t, float e, float s); // beam.glsl
// Bilinear (bound linear, clamped: one tap) at panel pixel pos; the halo
// texel centres sit at the centres of their Downsample x Downsample blocks.
vec4 halo_bilinear(sampler2D s, ivec2 pos) {
    return textureLod(s, (vec2(pos)+0.5)/(max(U_HALO_DOWNSAMPLE,1.0)*vec2(textureSize(s,0))), 0.0);
}
vec3 halo_level(vec3 h) {
    vec3 u = clamp(h, 0.0, 1.0);
    return u * mix(u, vec3(1.0), U_HALO_SHAPE);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 16
// part: 1
// keys: halation halation_radius halation_shape halation_kernel halation_spill
// uniform: name=HaloShape glsl=U_HALO_SHAPE pass=beam slot=25 width=1 host_only=false
// uniform: name=HaloDownsample glsl=U_HALO_DOWNSAMPLE pass=beam slot=26 width=1 host_only=false
// uniform: name=DownFactor glsl=U_DOWN_FACTOR pass=down slot=0 width=1 host_only=false
// uniform: name=BlurDirection glsl=U_BLUR_DIRECTION pass=blur slot=0 width=2 host_only=false
// uniform: name=BlurSigma glsl=U_BLUR_SIGMA pass=blur slot=2 width=1 host_only=false
// uniform: name=BlurScale glsl=U_BLUR_SCALE pass=blur slot=3 width=1 host_only=false
// uniform: name=MixA glsl=U_MIX_A pass=mix slot=0 width=1 host_only=false
// uniform: name=MixB glsl=U_MIX_B pass=mix slot=1 width=1 host_only=false
// uniform: name=MixClamp glsl=U_MIX_CLAMP pass=mix slot=2 width=1 host_only=false
// uniform: name=SpillScale glsl=U_SPILL_SCALE pass=spill slot=0 width=1 host_only=false
// uses: HaloNits HaloPeakNits
// precedence:
// idea: draft
//   Halation is the wider glow around bright things. Choose a soft blob, a ring
//   or a disc; spill-only keeps the glow outside the bright area's own level.
// why: reviewed
//   The earlier glow was too strong and veiled bright areas
//   ([halation survey](../reviews/halation-survey-2026-11.md)). A ring was preferred
//   ([design notes](../DESIGN.md)).
// where: draft
//   [halation.glsl](../beamplay/shaders/halation.glsl): `look_down`, `look_blur`, `look_mix`,
//   `look_spill`; [halo_shape.glsl](../beamplay/shaders/halo_shape.glsl): `halo_level`.
//   Keys `halation`, `halation_radius`, `halation_shape`, `halation_kernel`,
//   `halation_spill`; `plan.planLook`, `gpu.ApplyGlass`, `gpu.halation`, `look.NewRingKernel`.
// run: reviewed
//   Default shaders: amount 0.025, radius 0.05 of picture height, ring, spill on.
//   The survey names subtitles, credits and lamps against dark surroundings.
// check: draft
//   `gpu/halo_spill_test.go`: `TestHalationSpillOnlyOutsideBrightAreas`,
//   `TestDiscKernelOnGPU`; `gpu/halo_strobe_test.go`: `TestRingKernelShapeAndEnergy`.
//   Broad bright areas should not acquire the old veil.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestHalationSpillOnlyOutsideBrightAreas|TestDiscKernelOnGPU|TestRingKernelShapeAndEnergy)$'
//   ```
// unknown: draft
//   Large radii are truncated. The survey's physical 5–6% radius is an
//   estimate from patents, not a measurement of the target TV. Older strong
//   halation presets remain an open question.
// stage: native
// order: 20
// entries:
// borrowed:
// reference: beamref:Halo.level
// test: gpu:TestHaloHistoryAndMaskIndependentReference
// exception: Helper functions retain their original signatures; no independent dispatch. Shape/sampling helpers are shared with halo.glsl; image preparation is in halation.glsl.
// end-beamplay-feature
