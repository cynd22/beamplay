// Scan velocity modulation (SVM)
// Idea: Move light toward the bright side of an edge for extra punch.
// Why: This models edge enhancement on late consumer TVs.
// Settings: `svm` and `svm_width` set the effect, which needs scanlines and a horizontal spot.
// Turn it on: Choose WEGA 480 or 576 for `svm = 0.3`.
// Proof: CPU energy and edge tests are compared with offscreen GPU results.
// Not known: The reported weak overshoot and dark-side bump still need a look judgement.

// Scan velocity modulation (pre-pass only): the tube-line texel x after
// moving light toward the bright side of luminance edges, energy-
// conserving and in [0, 1]. signal.SVMRow is the CPU reference: flux
// across each boundary b|b+1 is d x the upwind texel, d = strength x the
// difference of mean sqrt(Y) over w texels each side (clamped to 1/2), at
// most half the receiver's headroom; the line's two end boundaries carry
// nothing. Texels beyond the line repeat its ends, as the taps do.
float svm_luma(vec3 c) { return sqrt(max(dot(c,vec3(0.2627,0.6780,0.0593)),0.0)); }
vec3 svm_flux(vec3 a,vec3 b,float d) {
    return d>=0.0 ? min(d*max(a,vec3(0)),0.5*max(vec3(1)-b,vec3(0))) : -min(-d*max(b,vec3(0)),0.5*max(vec3(1)-a,vec3(0)));
}
vec3 svm_texel(int line,int x,int width) {
    int i=clamp(x,0,width-1);
    int w=max(int(U_SVM_WIDTH+0.5),1);
    // Boundary i|i+1 (R): hi = i+1..i+w, lo = i-w+1..i. Boundary i-1|i
    // (L): hi = i..i+w-1, lo = i-w..i-1.
    float hiR=0.0, loR=0.0, hiL=0.0, loL=0.0;
    for (int k=-w;k<=w;k++) {
        float y=svm_luma(texelFetch(tex0,ivec2(clamp(i+k,0,width-1),line),0).rgb);
        if (k>=1) hiR+=y; else if (k>=1-w) loR+=y;
        if (k>=0 && k<w) hiL+=y; else if (k<0) loL+=y;
    }
    float dR=i<width-1 ? clamp(U_SVM_STRENGTH*(hiR-loR)/float(w),-0.5,0.5) : 0.0;
    float dL=i>0 ? clamp(U_SVM_STRENGTH*(hiL-loL)/float(w),-0.5,0.5) : 0.0;
    vec3 c=texelFetch(tex0,ivec2(i,line),0).rgb;
    vec3 r=texelFetch(tex0,ivec2(min(i+1,width-1),line),0).rgb;
    vec3 l=texelFetch(tex0,ivec2(max(i-1,0),line),0).rgb;
    return c-svm_flux(c,r,dR)+svm_flux(l,c,dL);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 23
// part: 1
// keys: svm svm_width
// uniform: name=SVMStrength glsl=U_SVM_STRENGTH pass=horizontal slot=8 width=1 host_only=false
// uniform: name=SVMWidth glsl=U_SVM_WIDTH pass=horizontal slot=9 width=1 host_only=false
// uses: SLLines SLHorizontalSigma
// precedence:
// idea: draft
//   Move some light toward the bright side of an edge, giving it more punch.
//   The line keeps its total light rather than receiving extra sharpening light.
// why: draft
//   It models a late consumer TV's edge enhancement (see
//   [config.example.toml](../beamplay/config.example.toml)).
//   The record does not say that a specific picture fault prompted it.
// where: draft
//   [svm.glsl](../beamplay/shaders/svm.glsl): `svm_luma`, `svm_flux`, `svm_texel`;
//   [horizontal_spot.glsl](../beamplay/shaders/horizontal_spot.glsl): `tap_texel`; keys `svm`, `svm_width`.
//   `player.drawPicture` calls `gpu.BlurHorizontalSVM`; CPU `signal.SVMRow` mirrors it.
// run: draft
//   Choose WEGA 480/576 (`svm = 0.3`) or set it in a custom shader. It requires
//   scanlines and a horizontal spot (automatic or positive width).
//   The tests use brightness steps across a line.
// check: draft
//   `signal/svm_test.go`: `TestSVMEdgeOvershootUndershoot`, `TestSVMRangeAndEnergy`;
//   `gpu/damper_svm_test.go`: `TestOffscreenSVMMatchesCPU`.
//   The documented effect is punchier bright edges with a thin dark neighbour.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/signal -run '^(TestSVMEdgeOvershootUndershoot|TestSVMRangeAndEnergy)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestOffscreenSVMMatchesCPU)$'
//   ```
// unknown: draft
//   A picture judgement is still needed:
//   reported weak overshoot/dark-side bump still need a look judgement, and
//   settings silently do nothing without the horizontal beam. CPU/GPU agreement
//   does not settle the intended TV appearance.
// stage: native
// order: 120
// entries:
// borrowed:
// reference: signal:SVMRow
// test: gpu:TestOffscreenSVMMatchesCPU
// exception: "Helper functions retain their original signatures; no independent dispatch. "
// end-beamplay-feature
