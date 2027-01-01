// Brightness-dependent beam width (bloom)
// Idea: Keep dark lines narrow while bright lines widen without adding halo light.
// Why: A fixed line width missed how bright areas fill the gaps on consumer TVs.
// Settings: `beam_bloom` controls brightness-dependent width relative to `beam_sigma`.
// Turn it on: Compare the soft-spot and fixed-beam presets on bright skies and night scenes.
// Proof: GPU spot comparisons and CPU budget tests check width and light accounting.
// Not known: The recorded extra scanline cost was acceptable, but bloom is not free.

// Brightness-dependent spot (energy-conserving; see signal.SpotLight).
vec3 spot_light(vec3 c,float lo,float hi,float center) {
    float normw=1.0+2.0*exp(-0.5/(U_SL_WHITE_SIGMA*U_SL_WHITE_SIGMA));
    vec3 s=U_SL_DARK_SIGMA+(U_SL_WHITE_SIGMA-U_SL_DARK_SIGMA)*pow(clamp(c,0.0,1.0),vec3(1.0/3.0));
    s=mix(s,vec3(U_SL_WHITE_SIGMA),step(vec3(1.0),c));
    vec3 z=1.4142135623730951*s;
    vec3 e=vec3(erf_approx((hi-center)/z.r),erf_approx((hi-center)/z.g),erf_approx((hi-center)/z.b))
          -vec3(erf_approx((lo-center)/z.r),erf_approx((lo-center)/z.g),erf_approx((lo-center)/z.b));
    return c*(U_SL_WHITE_SIGMA/normw*U_SL_PITCH*0.5*2.5066282746310005)*e;
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 12
// part: 1
// keys: beam_bloom
// shared-key: setting=beam_sigma reason=Bloom narrows from the fixed white beam width.
// uniform: name=SLDarkSigma glsl=U_SL_DARK_SIGMA pass=scanline slot=6 width=1 host_only=false
// uses: SLWhiteSigma
// precedence:
// idea: draft
//   Dark lines stay narrow while bright lines widen. Each line keeps its light
//   when its width changes; this is different from adding a halo.
// why: draft
//   A fixed-width line missed the way bright areas fill the gaps on consumer TVs
//   ([shader design §1](../reviews/crt-shader-design-2026-11.md)).
// where: draft
//   [bloom.glsl](../beamplay/shaders/bloom.glsl): `spot_light`;
//   [horizontal_spot.glsl](../beamplay/shaders/horizontal_spot.glsl): `line_spot`.
//   Keys `beam_sigma`, `beam_bloom`; `picture/draw.go`: `Draw`;
//   `gpu/gpu.go`: `ScanlineSpot`, `BlurHorizontalSpot`; CPU `signal.SpotLight`.
// run: draft
//   Use `presets/beam/2-spot-soft.toml` against `1-fixed.toml` on bright skies and
//   night scenes, the material named in the design review.
// check: draft
//   `gpu/spot_test.go`: `TestOffscreenScanlineSpotMatchesCPU`;
//   `player/bloom_budget_test.go`: `TestBloomBudgetUsesWhiteSpot`.
//   The review expects thin dark lines and wider highlights.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestOffscreenScanlineSpotMatchesCPU)$'
//   ```
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/player -run '^(TestBloomBudgetUsesWhiteSpot)$'
//   ```
// unknown: draft
//   Bloom roughly doubles the scanline pass's cost;
//   the recorded cost was acceptable, not a claim that the extra work is free.
// stage: native
// order: 110
// entries:
// borrowed: U_SL_PITCH U_SL_WHITE_SIGMA
// reference: signal:SpotLight
// test: gpu:TestOffscreenScanlineSpotMatchesCPU
// exception: Helper functions retain their original signatures; no independent dispatch. The horizontal bloom remains inside line_spot in horizontal_spot.glsl. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
