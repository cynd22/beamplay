// Scanlines and fixed beam shape
// Idea: Draw rounded tube lines by averaging their light over panel pixels.
// Why: Correct line counts and area sampling avoid uneven stripes and beats.
// Settings: `scanlines` enables lines and `beam_sigma` sets their width in tube-line units.
// Turn it on: Use SD 480 with `beam_bloom = 0` to inspect the fixed beam shape.
// Proof: Offscreen tests compare line uniformity and fill or overscan geometry with CPU results.
// Not known: Whether scanlines contribute visible texture to the hand-off remains open.

vec4 scanline(ivec2 pos) {
    // U_SL_LINES < 0: horizontal beam pre-pass on the native picture, into a
    // target U_SL_WIDTH texels wide (the same width, or wider: it then resamples
    // tube_samples up to the panel with the beam's Gaussian spot).
    if (U_SL_LINES < 0.0) {
        float px=(float(pos.x)+0.5)*float(textureSize(tex0,0).x)/U_SL_WIDTH;
        return vec4(U_SL_DARK_SIGMA<U_SL_WHITE_SIGMA && U_SL_HORIZONTAL_SIGMA>0.0 ? line_spot(pos.y,px) : line_colour(pos.y,px),1);
    }
    float lo=(float(pos.y)-U_SL_TOP)/U_SL_PITCH;
    float hi=lo+1.0/U_SL_PITCH;
    if (lo<0.0 || lo>=U_SL_LINES || float(pos.x)<U_SL_LEFT || float(pos.x)>=U_SL_LEFT+U_SL_WIDTH) return vec4(0,0,0,1);
    if (U_SL_CLIP_RIGHT > U_SL_CLIP_LEFT && (float(pos.x) < U_SL_CLIP_LEFT || float(pos.x) >= U_SL_CLIP_RIGHT || float(pos.y) < U_SL_CLIP_TOP || float(pos.y) >= U_SL_CLIP_BOTTOM)) return vec4(0,0,0,1);
    int line=int(floor((lo+hi)*0.5));
    int other=((lo+hi)*0.5 < float(line)+0.5) ? line-1 : line+1;
    int third=2*line-other;
    float x=(float(pos.x)-U_SL_LEFT+0.5)*float(textureSize(tex0,0).x)/U_SL_WIDTH;
    bool fixedBeam=U_SL_DARK_SIGMA>=U_SL_WHITE_SIGMA;
    vec3 c=vec3(0);
    if (fixedBeam && U_SL_HORIZONTAL_SIGMA <= 0.0) {
        // Default profile, exactly as before (nearest texel, fixed beam).
        int sourceX=clamp(int((float(pos.x)-U_SL_LEFT)*float(textureSize(tex0,0).x)/U_SL_WIDTH),0,textureSize(tex0,0).x-1);
        if(line>=0 && line<int(U_SL_LINES)) c+=texelFetch(tex0,ivec2(sourceX,line),0).rgb*line_weight(lo,hi,float(line)+0.5);
        if(other>=0 && other<int(U_SL_LINES)) c+=texelFetch(tex0,ivec2(sourceX,other),0).rgb*line_weight(lo,hi,float(other)+0.5);
        if(U_SL_WHITE_SIGMA>0.36 && third>=0 && third<int(U_SL_LINES)) c+=texelFetch(tex0,ivec2(sourceX,third),0).rgb*line_weight(lo,hi,float(third)+0.5);
        return vec4(c,1);
    }
    int lines[3]=int[3](line,other,third);
    for (int i=0;i<3;i++) {
        int l=lines[i];
        if (l<0 || l>=int(U_SL_LINES) || (i==2 && U_SL_WHITE_SIGMA<=0.36)) continue;
        vec3 col=line_colour(l,x);
        c+= fixedBeam ? col*line_weight(lo,hi,float(l)+0.5) : spot_light(col,lo,hi,float(l)+0.5);
    }
    return vec4(c,1);
}

#ifndef BP_NO_PANEL_EMITTERS
// Shared geometry for another scanline entry point. The ordinary entry above
// keeps its own sampling arithmetic.
struct ScanlineSampling {
    float top, left, width, pitch, lines, whiteSigma, darkSigma, horizontalSigma;
};
ScanlineSampling scanline_sampling() {
    return ScanlineSampling(U_SL_TOP, U_SL_LEFT, U_SL_WIDTH, U_SL_PITCH,
                            U_SL_LINES, U_SL_WHITE_SIGMA, U_SL_DARK_SIGMA, U_SL_HORIZONTAL_SIGMA);
}
bool scanline_visible(ivec2 pos, ScanlineSampling s) {
    float y = float(pos.y) - s.top;
    precise float fromBottom = fma(-s.lines, s.pitch, y);
    if (y < 0.0 || fromBottom >= 0.0 || float(pos.x) < s.left || float(pos.x) >= s.left + s.width)
        return false;
    return U_SL_CLIP_RIGHT <= U_SL_CLIP_LEFT ||
           (float(pos.x) >= U_SL_CLIP_LEFT && float(pos.x) < U_SL_CLIP_RIGHT &&
            float(pos.y) >= U_SL_CLIP_TOP && float(pos.y) < U_SL_CLIP_BOTTOM);
}
#endif

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 11
// part: 2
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
// order: 140
// entries: scanline
// borrowed: U_SL_CLIP_BOTTOM U_SL_CLIP_LEFT U_SL_CLIP_RIGHT U_SL_CLIP_TOP U_SL_DARK_SIGMA U_SL_HORIZONTAL_SIGMA U_SL_LEFT U_SL_TOP U_SL_WIDTH
// reference: signal:Weight
// test: gpu:TestScanlineFillAndOverscanMatchCPU
// exception: Dispatch selects horizontal and vertical modes; helpers are in scanline_profile.glsl. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
