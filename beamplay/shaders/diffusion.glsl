// Glass diffusion
// Idea: Mix a little blurred light into the sharp picture while preserving flat white.
// Why: CRT glass was intended to soften bright edges.
// Settings: `diffusion` sets the blurred share and `diffusion_radius` sets its width.
// Turn it on: With diffusion on, try `diffusion_radius = 0.0018` for a closer glow.
// Proof: An independent CPU image reference matches offscreen glass output, and zero diffusion equals absence bit for bit.
// Not known: The model does not include all light crossing between neighbouring grille stripes.

// Diffusion: (1-d) x field + d x upsampled blur (src1, factor U_COMPOSE_DOWNSAMPLE).
// Energy-preserving: flat white stays white and nothing exceeds the field max.
vec4 look_compose(ivec2 pos) {
    vec3 field = texelFetch(src0, pos, 0).rgb;
    ivec2 size = textureSize(src1,0);
    vec2 c = (vec2(pos)+0.5)/max(U_COMPOSE_DOWNSAMPLE,1.0) - 0.5;
    ivec2 i = ivec2(floor(c));
    vec2 f = c - vec2(i);
    ivec2 hi = size - 1;
    vec3 a = texelFetch(src1, clamp(i,ivec2(0),hi), 0).rgb;
    vec3 b = texelFetch(src1, clamp(i+ivec2(1,0),ivec2(0),hi), 0).rgb;
    vec3 c0 = texelFetch(src1, clamp(i+ivec2(0,1),ivec2(0),hi), 0).rgb;
    vec3 d = texelFetch(src1, clamp(i+ivec2(1,1),ivec2(0),hi), 0).rgb;
    vec3 blur = mix(mix(a,b,f.x), mix(c0,d,f.x), f.y);
    return vec4(mix(field, blur, U_COMPOSE_WEIGHT), 1.0);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 15
// part: 1
// keys: diffusion diffusion_radius
// uniform: name=ComposeWeight glsl=U_COMPOSE_WEIGHT pass=compose slot=0 width=1 host_only=false
// uniform: name=ComposeDownsample glsl=U_COMPOSE_DOWNSAMPLE pass=compose slot=1 width=1 host_only=false
// uses: DownFactor BlurDirection BlurSigma BlurScale
// precedence:
// idea: draft
//   Mix a small blurred copy into the sharp picture. This spreads light near
//   bright edges while flat white stays white. A finer width is available
//   after Phosphor, github.com/edenfps/Phosphor.
// why: draft
//   The desired CRT glass softens bright edges, unlike a perfectly sharp digital
//   image ([shader design §3](../reviews/crt-shader-design-2026-11.md)).
// where: draft
//   [halation.glsl](../beamplay/shaders/halation.glsl): `look_down`, `look_blur`;
//   [diffusion.glsl](../beamplay/shaders/diffusion.glsl): `look_compose`.
//   `player/plan/plan.go` sets the blur width, and `picture/draw.go` runs the
//   passes for each source picture. `gpu/look.go` uses the original eighth-size
//   grid for the original blur and a half-size grid for an explicit width.
// run: draft
//   Default shaders use `diffusion = 0.05`; 0 disables it.
//   `diffusion_radius = 0` uses the original 0.8 percent width. Set a fraction
//   from 0.001 to 0.008 of the visible tube height to choose a width on the finer
//   grid. At a tube height of 2160 pixels, 0.0018 requests about 3.9 pixels.
//   The review names credits on black and dark interiors with a lamp.
// check: draft
//   `beamref.Diffusion` derives box means, a direct 2D Gaussian convolution and
//   tent reconstruction from the light-mixing model, independently of the GPU's
//   separable passes. `gpu/image_reference_test.go`: `TestDiffusionIndependentReference`
//   covers 96 coloured/edge/highlight cases across diffusion 0.0001–0.5, four
//   blur widths, and whole/partial edge blocks (float32 tolerance 8e-6).
//   `TestFineDiffusionIndependentReference` checks the finer grid against the
//   same model and measures how tightly it keeps light around an impulse.
//   `TestDrawNearGlowAndSkirt` compares the original glass path bit for bit
//   with both new settings off, then turns each one on independently.
//   `TestDiffusionOffEqualsAbsent` checks exact RGBA bits at zero in float16 and
//   float32: both the skipped production graph and the real compose shader
//   equal the untouched field. Inputs are finite RGB with opaque alpha, as in
//   production; this is not a claim about arbitrary alpha or invalid textures.
//   `gpu/look_test.go`: `TestGlassEnergyAndCeiling` and `TestLookChainCeiling`.
//   The recorded target is a faint near glow, not a broad veil.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestDiffusionIndependentReference|TestDiffusionOffEqualsAbsent|TestGlassEnergyAndCeiling|TestLookChainCeiling)$'
//   ```
// unknown: draft
//   The design review notes that diffusion is masked with the picture rather
//   than modelling all light crossing between neighbouring grille stripes.
//   The fine grid smooths over two-pixel blocks. For very large pictures
//   the shared blur's tap limit can shorten the longest requested widths.
// stage: look
// order: 30
// entries: look_compose
// borrowed:
// reference: beamref:Diffusion
// test: gpu:TestDiffusionIndependentReference
// exception:
// end-beamplay-feature
