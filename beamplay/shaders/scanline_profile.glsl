// Scanlines and fixed beam shape
// Idea: Draw rounded tube lines by averaging their light over panel pixels.
// Why: Correct line counts and area sampling avoid uneven stripes and beats.
// Settings: `scanlines` enables lines and `beam_sigma` sets their width in tube-line units.
// Turn it on: Use SD 480 with `beam_bloom = 0` to inspect the fixed beam shape.
// Proof: Offscreen tests compare line uniformity and fill or overscan geometry with CPU results.
// Not known: Whether scanlines contribute visible texture to the hand-off remains open.

// Area-integrated Gaussian scanlines, nearest source lines; no bilinear line colours.
// U_SL_* names describe the picture geometry, fixed/brightness-dependent spot,
// and overscan clip. Layout and ownership: internal/crt/features.go.
// U_SL_LINES < 0 selects the horizontal pre-pass. In that mode the clip slots
// carry U_SVM_STRENGTH and U_SVM_WIDTH instead, and U_SL_HORIZONTAL_SIGMA is
// white's horizontal sigma. No layout or arithmetic changes between modes.
float erf_approx(float x) {
    float s = sign(x); x = abs(x);
    float t = 1.0/(1.0+0.3275911*x);
    return s*(1.0-(((((1.061405429*t-1.453152027)*t)+1.421413741)*t-0.284496736)*t+0.254829592)*t*exp(-x*x));
}
float line_weight(float lo,float hi,float center) {
    float z=1.4142135623730951*U_SL_WHITE_SIGMA;
    float norm=1.0+2.0*exp(-0.5/(U_SL_WHITE_SIGMA*U_SL_WHITE_SIGMA));
    return U_SL_PITCH*0.5*2.5066282746310005*U_SL_WHITE_SIGMA/norm*(erf_approx((hi-center)/z)-erf_approx((lo-center)/z));
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 11
// part: 1
// keys: scanlines beam_sigma
// shared-key: setting=tube_lines reason=Tube geometry owns the line count used by scanlines.
// uniform: name=SLPitch glsl=U_SL_PITCH pass=scanline slot=1 width=1 host_only=false
// uniform: name=SLWhiteSigma glsl=U_SL_WHITE_SIGMA pass=scanline slot=2 width=1 host_only=false
// uniform: name=SLLines glsl=U_SL_LINES pass=scanline slot=3 width=1 host_only=false
// uses: SLTop SLLeft SLWidth SLClipLeft SLClipTop SLClipRight SLClipBottom SLDarkSigma SLHorizontalSigma
// precedence:
// idea: draft
//   Draw one softly rounded line per tube line, averaging its light over each
//   panel pixel. This avoids a harsh stripe overlay and uneven sampling.
// why: draft
//   The spec calls for lines that follow the tube count; wrong line counts and
//   point sampling produce beats (`signal/hypotheses_test.go`, hypothesis H4;
//   [BUILD_SPEC §4.2](../BUILD_SPEC.md)).
// where: draft
//   [scanline_profile.glsl](../beamplay/shaders/scanline_profile.glsl): `line_weight`;
//   [scanline.glsl](../beamplay/shaders/scanline.glsl): `scanline`.
//   Keys `scanlines`, `tube_lines`, `scanline_fit`, `beam_sigma`;
//   `player/plan/plan.go`: `BuildVariant`; `picture/draw.go`: `Draw`; `gpu/gpu.go`: `ScanlineSpot`;
//   CPU reference in `signal/signal.go`.
// run: draft
//   Use SD 480 with `beam_bloom = 0`; `beam_sigma` sets width in line units.
//   `integer`, `fill`, `overscan` choose even pitch, fractional fill or cropped edges.
//   The tests use flat fields to reveal uneven lines.
// check: draft
//   `gpu/scanline_test.go`: `TestT6ScanlineAreaIntegrationUniformity4K` and
//   `TestScanlineFillAndOverscanMatchCPU`. Above 576 tube lines, scanlines are disabled.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestT6ScanlineAreaIntegrationUniformity4K|TestScanlineFillAndOverscanMatchCPU)$'
//   ```
// unknown: draft
//   The [decay review §2d](../reviews/2026-11-12-phosphor-decay.md) asks whether
//   applying scanlines before the beam contributes visible hand-off texture.
// stage: native
// order: 100
// entries:
// borrowed:
// reference: signal:Weight
// test: gpu:TestT6ScanlineAreaIntegrationUniformity4K
// exception: Helper functions retain their original signatures; no independent dispatch. erf_approx also serves bloom and damper; scanline.glsl is the dispatch half of this feature.
// end-beamplay-feature
