// Spot skirt
// Idea: Spread a small share of each spot's light over its closest neighbours.
// Why: A little light around the spot softens sharp coloured edges.
// Settings: `spot_skirt` is the share of light spread over a few panel pixels.
// Turn it on: Try `spot_skirt = 0.02` in a shader, or use 0 to turn it off.
// Proof: Offscreen readbacks compare light distribution and total light with an independent CPU reference.
// Not known: The preferred amount on the display still needs a viewing comparison.

vec4 look_spot_skirt(ivec2 pos) {
    vec4 sharp = texelFetch(src1, pos, 0);
    if (U_SPOT_SKIRT_WEIGHT == 0.0)
        return sharp;

    // Treat the picture boundary as a closed edge: any tap that would
    // leave the picture keeps its share at this pixel. The resulting
    // filter is symmetric, so it preserves both flat fields and total light.
    ivec2 size = textureSize(src0, 0);
    ivec2 low = ivec2(0);
    ivec2 high = size;
    if (U_SPOT_SKIRT_FRAME.z > U_SPOT_SKIRT_FRAME.x) {
        low = max(low, ivec2(ceil(U_SPOT_SKIRT_FRAME.xy - 0.5)));
        high = min(high, ivec2(ceil(U_SPOT_SKIRT_FRAME.zw - 0.5)));
    }
    if (any(lessThan(pos, low)) || any(greaterThanEqual(pos, high)))
        return sharp;

    ivec2 dir = ivec2(U_SPOT_SKIRT_DIRECTION);
    int axis = dir.y;
    vec3 centre = texelFetch(src0, pos, 0).rgb;
    // A sampled two-pixel Gaussian, truncated at four pixels. These
    // dyadic weights sum to one exactly.
    vec4 sides = vec4(184.0, 127.0, 68.0, 28.0) / 1024.0;
    vec3 blur = centre * (210.0 / 1024.0);
    for (int k = 1; k <= 4; ++k) {
        ivec2 offset = k * dir;
        vec3 a = pos[axis] - k < low[axis] ? centre : texelFetch(src0, pos - offset, 0).rgb;
        vec3 b = pos[axis] + k >= high[axis] ? centre : texelFetch(src0, pos + offset, 0).rgb;
        blur += sides[k-1] * (a + b);
    }
    return vec4(mix(sharp.rgb, blur, U_SPOT_SKIRT_WEIGHT), sharp.a);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 33
// part: 1
// keys: spot_skirt
// uniform: name=SpotSkirtFrame glsl=U_SPOT_SKIRT_FRAME pass=spot-skirt slot=0 width=4 host_only=false
// uniform: name=SpotSkirtAxis glsl=U_SPOT_SKIRT_DIRECTION pass=spot-skirt slot=4 width=2 host_only=false
// uniform: name=SpotSkirtWeight glsl=U_SPOT_SKIRT_WEIGHT pass=spot-skirt slot=6 width=1 host_only=false
// uses:
// precedence:
// idea: draft
//   Replace a small share of the reconstructed spot with its own soft spread,
//   after Phosphor, github.com/edenfps/Phosphor. The spread is about two panel
//   pixels wide (standard deviation) and stays inside the visible picture.
// why: draft
//   Light close to the spot can soften its edges before the glass glow.
// where: draft
//   [spot_skirt.glsl](../beamplay/shaders/spot_skirt.glsl) runs horizontally
//   and vertically after drawing the scanlines or plain field and before glass
//   processing. Both passes run once per source picture.
// run: draft
//   Set `spot_skirt = 0.02` for a subtle first comparison. The amount is
//   a fraction from 0 to 0.1, with 0 off.
// check: draft
//   `beamref.SpotSkirt` distributes each pixel's light directly in both
//   directions. `TestSpotSkirtIndependentReference` checks the resulting
//   light on coloured edges, impulses and flat fields.
//   `TestSpotSkirtOffEqualsAbsent` checks exact pixels at zero.
//   `TestDrawNearGlowAndSkirt` checks the production drawing path with the
//   skirt off and on for plain, NTSC and PAL pictures.
//   `TestNearGlowAndSkirtBudget` checks the encoded output with both effects.
// unknown: draft
//   The mix conserves light inside the picture before the grille and before
//   rounding to the field texture. The preferred amount is a viewing question.
// stage: look
// order: 60
// entries: look_spot_skirt
// borrowed:
// reference: beamref:SpotSkirt
// test: gpu:TestSpotSkirtIndependentReference
// exception:
// end-beamplay-feature
