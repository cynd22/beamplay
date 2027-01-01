// Glass-thickness halo
// Idea: Light reflected inside the faceplate returns in a ring with a dark gap around the highlight.
// Why: Glass thickness gives the ring a physical size and a soft tail beyond its inner edge.
// Settings: Glass thickness and panel width set the ring's size in pixels.
// Turn it on: Choose the glass halation kernel in a look with halation enabled.
// Proof: A CPU reference checks the radial model and offscreen tests cover its picture and brightness.
// Not known: The thickness of the original tube and the appearance on a real display still need checking.

// Treat samples beyond the faceplate as black, with a linear fade across
// half a texel so the outermost texel keeps the same bilinear footprint.
vec4 glass_halo_tap(sampler2D source, vec2 pos, vec2 size, vec2 texel) {
    vec2 edge = clamp(min(pos, size-pos) + 0.5, 0.0, 1.0);
    return (edge.x * edge.y) * textureLod(source, pos*texel, 0.0);
}

// Four rings, with 24 directions each. Fourfold symmetry samples both sides
// of each axis equally. Shift alternate rings by half a direction interval
// to avoid placing the sparse samples along the same spokes.
vec4 glass_halo_band(sampler2D source, vec2 centre, vec4 radii, vec4 weights) {
    const float step_angle = radians(15.0);
    const float cs = cos(step_angle);
    const float sn = sin(step_angle);
    const mat2 turn = mat2(cs, sn, -sn, cs);
    const vec2 stagger = vec2(cos(step_angle/2.0), sin(step_angle/2.0));
    vec2 size = vec2(textureSize(source, 0));
    vec2 texel = 1.0/size;
    vec4 light = vec4(0.0);
    for (int i = 0; i < 4; i++) {
        vec2 offset = radii[i] * ((i & 1) == 0 ? vec2(1.0, 0.0) : stagger);
        vec4 ring = vec4(0.0);
        for (int j = 0; j < 6; j++) {
            vec2 rotated = vec2(-offset.y, offset.x);
            ring += glass_halo_tap(source, centre + offset, size, texel);
            ring += glass_halo_tap(source, centre - offset, size, texel);
            ring += glass_halo_tap(source, centre + rotated, size, texel);
            ring += glass_halo_tap(source, centre - rotated, size, texel);
            offset = turn * offset;
        }
        light += weights[i] * (ring / 24.0);
    }
    return light;
}

vec4 look_glass_halo(ivec2 pos) {
    vec2 centre = vec2(pos) + 0.5;
    vec4 light = glass_halo_band(src0, centre, U_GLASS_HALO_RADIUS_0, U_GLASS_HALO_WEIGHT_0);
    light += glass_halo_band(src1, centre, U_GLASS_HALO_RADIUS_1, U_GLASS_HALO_WEIGHT_1);
    light += glass_halo_band(src1, centre, U_GLASS_HALO_RADIUS_2, U_GLASS_HALO_WEIGHT_2);
    return U_GLASS_HALO_SCALE * light;
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 34
// part: 1
// keys: glass_thickness_mm glass_panel_width_mm
// shared-key: setting=halation_kernel reason=The halation shape feature owns the kernel choice.
// uses:
// precedence:
// uniform: name=GlassHaloRadius0 glsl=U_GLASS_HALO_RADIUS_0 pass=glass_halo slot=0 width=4 host_only=false
// uniform: name=GlassHaloRadius1 glsl=U_GLASS_HALO_RADIUS_1 pass=glass_halo slot=4 width=4 host_only=false
// uniform: name=GlassHaloRadius2 glsl=U_GLASS_HALO_RADIUS_2 pass=glass_halo slot=8 width=4 host_only=false
// uniform: name=GlassHaloWeight0 glsl=U_GLASS_HALO_WEIGHT_0 pass=glass_halo slot=12 width=4 host_only=false
// uniform: name=GlassHaloWeight1 glsl=U_GLASS_HALO_WEIGHT_1 pass=glass_halo slot=16 width=4 host_only=false
// uniform: name=GlassHaloWeight2 glsl=U_GLASS_HALO_WEIGHT_2 pass=glass_halo slot=20 width=4 host_only=false
// uniform: name=GlassHaloScale glsl=U_GLASS_HALO_SCALE pass=glass_halo slot=24 width=1 host_only=false
// idea: reviewed
//   Rays inside a flat glass faceplate reflect from its front surface above about
//   40.5 degrees for glass of refractive index 1.54. Their first return starts
//   about 1.71 times the glass thickness from the highlight. The model stops
//   at 78 degrees and omits weaker reflections below the critical angle and
//   later bounces. The idea is after Phosphor, github.com/edenfps/Phosphor.
// why: reviewed
//   This adds a dark gap and a longer outer tail to compare with the existing
//   ring. The same halo amount, spill removal, flash timing, grille share and
//   peak reserve apply. The close glow from diffusion is separate.
// where: reviewed
//   The picture plan builds twelve weighted rings in `look.NewGlassHaloKernel`.
//   `gpu.ApplyGlass` filters the downsampled field before taking angular samples.
//   It uses the same weights for colour and the source level that times the flash.
//   All added GPU work runs during source picture preparation.
// run: reviewed
//   Duplicate SD 480 as a custom shader and choose `glass` for Halation kernel.
//   The default 13 mm approximates a half-inch (12.7 mm) large TV faceplate
//   cited in the [halation survey](../reviews/halation-survey-2026-11.md).
//   Set `glass_thickness_mm` in the shader file to model another thickness.
//   Set `glass_panel_width_mm` to the screen's active width, without its bezel,
//   for the right physical scale. It starts at 597 mm, roughly a 27-inch 16:9
//   display. With both defaults on a 3840-pixel-wide screen the ring starts
//   about 143 pixels out before smoothing. `halation_radius` applies to the
//   other kernels.
// check: reviewed
//   `look.TestGlassHaloKernel` compares integrated ray positions and weights.
//   `gpu.TestGlassHaloProfile` compares offscreen pictures with a CPU image
//   convolution, and `gpu.TestGlassHaloCeiling` checks the strobed, masked halo
//   through the light budget and encoded ceiling.
// unknown: draft
//   Real faceplates vary in thickness, glass and coatings. The prefilter
//   rounds the inner edge, especially when the gap is only a few halo texels.
//   The approximation and its GPU timing have no on-display measurement.
// stage: look
// order: 70
// entries: look_glass_halo
// borrowed:
// reference: beamref:GlassHalo
// test: gpu:TestGlassHaloProfile
// exception:
// end-beamplay-feature
