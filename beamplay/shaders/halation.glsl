// Halation shape and spill
// Idea: Add a wider glow shaped as a soft blob, ring or disc, with optional spill-only light.
// Why: The older glow veiled bright areas, and the ring was preferred.
// Settings: `halation` and its radius, shape, kernel and spill keys define the glow.
// Turn it on: Use `halation = 0.025` as in the default shaders, with a 0.05 radius, ring kernel and spill enabled, or 0 to disable it.
// Proof: Offscreen tests check ring energy, disc shape and spill outside bright areas.
// Not known: Large radii are truncated, and the estimated physical radius is not a TV measurement.

// --- glass ------------------------------------------------------------------
// Box downsample by U_DOWN_FACTOR (integer) of the full-resolution field src0,
// bound with linear filtering: whole even blocks take one bilinear tap per
// 2x2 texels (exactly their mean), partial edge blocks fetch each texel.
// U_DOWN_LEVEL > 0.5 (strobed halation) also writes the mean of max(rgb)^2 over the
// block's 2x2 means (texels at the edges) to alpha: the strobe's energy-
// weighted source level at 2-px resolution, still a Cauchy-Schwarz bound.
vec4 look_down(ivec2 pos) {
    int f = max(int(U_DOWN_FACTOR+0.5), 1);
    ivec2 size = textureSize(src0,0);
    ivec2 lo = pos*f;
    ivec2 hi = min(lo+ivec2(f), size);
    vec3 sum = vec3(0.0);
    float sq = 0.0;
    if ((f&1) == 0 && hi == lo+ivec2(f)) {
        vec2 inv = 1.0/vec2(size);
        for (int y = lo.y; y < hi.y; y += 2)
            for (int x = lo.x; x < hi.x; x += 2) {
                vec3 c = textureLod(src0, vec2(x+1,y+1)*inv, 0.0).rgb;
                float m = max(max(c.r, c.g), max(c.b, 0.0));
                sum += c;
                sq += m*m;
            }
        float n = float(f*f/4);
        return vec4(sum/n, U_DOWN_LEVEL > 0.5 ? sq/n : 1.0);
    }
    for (int y = lo.y; y < hi.y; y++)
        for (int x = lo.x; x < hi.x; x++) {
            vec3 c = texelFetch(src0, ivec2(x,y), 0).rgb;
            float m = max(max(c.r, c.g), max(c.b, 0.0));
            sum += c;
            sq += m*m;
        }
    float count = float(max((hi.x-lo.x)*(hi.y-lo.y), 1));
    return vec4(sum/count, U_DOWN_LEVEL > 0.5 ? sq/count : 1.0);
}
// Normalised 1D Gaussian along U_BLUR_DIRECTION, sigma U_BLUR_SIGMA texels, edge texels
// repeated (flat stays flat), output scaled by U_BLUR_SCALE. All four channels
// (alpha carries the strobed halo's source level).
vec4 look_blur(ivec2 pos) {
    ivec2 dir = ivec2(U_BLUR_DIRECTION);
    ivec2 hi = textureSize(src0,0) - 1;
    float s = max(U_BLUR_SIGMA, 1e-3);
    int n = min(int(ceil(3.0*s)), 96);
    vec4 sum = vec4(0.0);
    float norm = 0.0;
    for (int k = -n; k <= n; k++) {
        float w = exp(-0.5*float(k*k)/(s*s));
        sum += w*texelFetch(src0, clamp(pos+k*dir, ivec2(0), hi), 0);
        norm += w;
    }
    return U_BLUR_SCALE*sum/norm;
}
// U_MIX_A x src0 + U_MIX_B x src1 (same size), all four channels; U_MIX_CLAMP > 0.5
// clamps at 0. Combines blurs into the ring halation kernel.
vec4 look_mix(ivec2 pos) {
    vec4 v = U_MIX_A*texelFetch(src0, pos, 0) + U_MIX_B*texelFetch(src1, pos, 0);
    return U_MIX_CLAMP > 0.5 ? max(v, vec4(0.0)) : v;
}
// Spill-only halation (halation_spill; easymode-halation's threshold pass,
// crt-yah's "halation - color"): rgb = max(src0 - U_SPILL_SCALE x src1, 0), src0 the
// halo, src1 the downsampled field (its own level, x 1/scanT). A flat field
// spills nothing; the glow lands outside bright areas, never on them. Alpha
// (the strobe's source energy) is scaled by max(spill)/max(halo), so the
// flash length alpha/max(rgb) stays the source's and the strobe's height
// bound still holds (spill <= halo).
vec4 look_spill(ivec2 pos) {
    vec4 h = texelFetch(src0, pos, 0);
    vec3 own = max(U_SPILL_SCALE*texelFetch(src1, pos, 0).rgb, vec3(0.0));
    vec3 s = max(h.rgb - own, vec3(0.0));
    float mh = max(max(h.r, h.g), h.b);
    float ms = max(max(s.r, s.g), s.b);
    return vec4(s, mh > 0.0 ? h.a*min(ms/mh, 1.0) : 0.0);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 16
// part: 2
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
// stage: look
// order: 20
// entries: look_down look_blur look_mix look_spill
// borrowed: U_DOWN_LEVEL
// reference: look:NewRingKernel
// test: gpu:TestHalationSpillOnlyOutsideBrightAreas
// exception: Four existing dispatches prepare the glow; downsample/blur also serve diffusion. The CPU kernel is a partial reference, not a full image-pass mirror. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
