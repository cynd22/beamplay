// Horizontal beam spot
// Idea: Spread samples sideways with a rounded spot that can follow the vertical beam.
// Why: A sharp horizontal picture fought the grille and made line art beat in motion.
// Settings: `beam_h_sigma` is automatic at -1, sharp at 0, or an explicit positive width.
// Turn it on: Use `beam_h_sigma = -1` for the automatic round spot.
// Proof: CPU energy tests and offscreen GPU comparisons check the horizontal filter.
// Not known: Exact energy preservation at every fractional resampling ratio is not established.

// A tap of the horizontal beam: the texel, or its SVM value in the pre-pass.
vec3 tap_texel(int line,int x,int width) {
    if (U_SL_LINES < 0.0 && U_SVM_STRENGTH > 0.0) return svm_texel(line,x,width);
    return texelFetch(tex0,ivec2(clamp(x,0,width-1),line),0).rgb;
}
// One source line's colour at this column: nearest texel, or a normalised
// horizontal Gaussian (video bandwidth, roadmap item 2) of U_SL_HORIZONTAL_SIGMA texels.
vec3 line_colour(int line,float x) {
    int width=textureSize(tex0,0).x;
    if (U_SL_HORIZONTAL_SIGMA <= 0.0) return texelFetch(tex0,ivec2(clamp(int(x),0,width-1),line),0).rgb;
#ifndef BP_LEGACY_BEAM
    // Below 1/8 texel the ordinary weights can all underflow off centre.
    if (U_SL_HORIZONTAL_SIGMA < 0.125) {
        float centre = x-0.5;
        int base = int(floor(centre));
        float f = centre-float(base);
        if (U_SL_HORIZONTAL_SIGMA <= 1e-18) {
            // In the narrow limit only the closest tap survives, or both at a tie.
            if (f == 0.5) return 0.5*(tap_texel(line,base,width)+tap_texel(line,base+1,width));
            return tap_texel(line,base+int(f > 0.5),width);
        }
        float nearest = min(f,1.0-f);
        vec3 sum = vec3(0);
        float weights = 0.0;
        // The original radius is one throughout this range. Divide each
        // weight by the closest tap's weight so their sum is at least one.
        float inv_variance = (1.0/U_SL_HORIZONTAL_SIGMA)/U_SL_HORIZONTAL_SIGMA;
        for (int k=-1;k<=2;k++) {
            float d = abs(float(k)-f);
            // Factor the difference of squares to keep it exactly zero at a closest tap.
            float w = exp(-0.5*(d-nearest)*(d+nearest)*inv_variance);
            sum += tap_texel(line,base+k,width)*w;
            weights += w;
        }
        return sum/weights;
    }
#endif // BP_LEGACY_BEAM
    float centre=x-0.5;
    int r=int(ceil(2.5*U_SL_HORIZONTAL_SIGMA));
    vec3 sum=vec3(0); float wsum=0.0;
    for (int k=-r;k<=r+1;k++) {
        int tx=int(floor(centre))+k;
        float d=(float(tx)-centre)/U_SL_HORIZONTAL_SIGMA;
        float w=exp(-0.5*d*d);
        sum+=tap_texel(line,tx,width)*w; wsum+=w;
    }
    return sum/wsum;
}
// The brightness-dependent horizontal spot, pre-pass only: each texel
// scatters with its own width, U_SL_HORIZONTAL_SIGMA x spot sigma / white sigma (the vertical
// spot's ratio, so the spot is round at every brightness). Each tap's kernel
// is normalised by the window sum of its own sigma: with one sigma
// everywhere this is line_colour exactly, and every texel's light summed
// over the output is the same whatever its width (energy kept, as in
// spot_light; see signal.HSpotRow). Weights are scaled by the nearest tap's
// exp so tiny sigmas cannot underflow to 0/0.
vec3 line_spot(int line,float x) {
    int width=textureSize(tex0,0).x;
    float centre=x-0.5;
    int base=int(floor(centre));
    int r=int(ceil(2.5*U_SL_HORIZONTAL_SIGMA));
    float f=centre-float(base);
    float dmin=min(f,1.0-f);
    vec3 sum=vec3(0);
    for (int k=-r;k<=r+1;k++) {
        vec3 c=tap_texel(line,base+k,width);
        vec3 s=U_SL_DARK_SIGMA+(U_SL_WHITE_SIGMA-U_SL_DARK_SIGMA)*pow(clamp(c,0.0,1.0),vec3(1.0/3.0));
        s=mix(s,vec3(U_SL_WHITE_SIGMA),step(vec3(1.0),c))*(U_SL_HORIZONTAL_SIGMA/U_SL_WHITE_SIGMA);
        vec3 inv=0.5/(s*s);
        vec3 ws=vec3(0);
        for (int j=-r;j<=r+1;j++) {
            float dj=float(j)-f;
            ws+=exp(-(dj*dj-dmin*dmin)*inv);
        }
        float d=float(k)-f;
        sum+=c*exp(-(d*d-dmin*dmin)*inv)/ws;
    }
    return sum;
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 13
// part: 1
// keys: beam_h_sigma
// shared-key: setting=beam_sigma reason=Automatic horizontal width follows the vertical spot.
// shared-key: setting=beam_bloom reason=The round horizontal spot follows brightness bloom.
// uniform: name=SLHorizontalSigma glsl=U_SL_HORIZONTAL_SIGMA pass=scanline slot=7 width=1 host_only=false
// uses: SLWhiteSigma SLDarkSigma
// precedence:
// idea: draft
//   Spread each sample sideways with a rounded spot. Automatic mode makes it
//   as wide as the vertical spot, including when bright lines bloom.
// why: draft
//   The sharp horizontal picture fought the grille and made line art beat in
//   motion ([shader design §2](../reviews/crt-shader-design-2026-11.md));
//   SD uses 720 samples across the tube and a round spot.
// where: draft
//   [horizontal_spot.glsl](../beamplay/shaders/horizontal_spot.glsl): `line_colour`, `line_spot`.
//   Keys `beam_h_sigma`, `tube_samples`, `beam_sigma`, `beam_bloom`;
//   `player/plan/plan.go`: `PictureSetup.NativeHSigma`; `picture/draw.go`: `Draw`;
//   `gpu/gpu.go`: `BlurHorizontal`, `BlurHorizontalSpot`.
// run: draft
//   `beam_h_sigma = -1` is automatic; 0 is sharp, positive values give an explicit
//   width. The review names slow pans in DVD anime line art.
// check: draft
//   `signal/hspot_test.go`: `TestHSpotRoundEnergyFlat`;
//   `gpu/spot_test.go`: `TestOffscreenBlurHorizontalSpotMatchesCPU`.
//   The intended eye result is less fizzing against the grille.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/signal -run '^(TestHSpotRoundEnergyFlat)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestOffscreenBlurHorizontalSpotMatchesCPU)$'
//   ```
// unknown: draft
//   The implementation preserves exact energy at integer resampling ratios;
//   it does not establish that same exactness for every fractional ratio.
// stage: native
// order: 130
// entries:
// borrowed: U_SL_DARK_SIGMA U_SL_LINES U_SL_WHITE_SIGMA U_SVM_STRENGTH
// reference: signal:HSpotRow
// test: gpu:TestOffscreenBlurHorizontalSpotMatchesCPU
// exception: Helper functions retain their original signatures; no independent dispatch. line_spot contains the horizontal bloom expression; tap_texel selects SVM. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
