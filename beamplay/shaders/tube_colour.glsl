// Tube colour: primaries, white point and gamma
// Idea: Simulate tube colours, neutral tint and the way signal levels become light.
// Why: The desired TV colour included Trinitron phosphors and deeper middle tones.
// Settings: `tube_primaries`, `tube_white_k` and `tube_gamma` choose the tube colour model.
// Turn it on: Select a colour preset or use Trinitron primaries, 6500 K white and gamma 2.5.
// Proof: CPU matrices and GPU signal tests check the selected gamma and tube white.
// Not known: The listed phosphors are typical or commonly cited values rather than target-TV measurements.

// Per-source-frame look passes (internal/gpu/look.go): tube colour and
// S-video chroma on the tube-line picture, and the glass (diffusion and
// halation) on the low-resolution copy of the field. src0/src1 are bound
// nearest. U_* names are generated from internal/crt/features.go; each look
// entry point reuses the same uniform block with its own named values.
// All maths is linear light unless noted; nothing here runs per refresh.

// --- signal: S-video chroma and tube colour ---------------------------------
// U_SIGNAL_ENCODE_* maps linear BT.2020 to source RGB before encode gamma;
// U_SIGNAL_DECODE_* maps tube RGB back to BT.2020, including the white point.
// U_SIGNAL_SIGMA_I/Q/Y set link softness; U_SIGNAL_OFFSET locates the picture.
vec3 look_encode(ivec2 p) {
    vec3 lin = texelFetch(src0, p, 0).rgb;
    vec3 s = vec3(dot(U_SIGNAL_ENCODE_0,lin), dot(U_SIGNAL_ENCODE_1,lin), dot(U_SIGNAL_ENCODE_2,lin));
    return pow(clamp(s, 0.0, 1.0), vec3(1.0/U_SIGNAL_ENCODE_GAMMA));
}
const mat3 LOOK_RGB2YIQ = mat3(0.299, 0.5959, 0.2115, 0.587, -0.2746, -0.5227, 0.114, -0.3213, 0.3112);
const mat3 LOOK_YIQ2RGB = mat3(1.0, 1.0, 1.0, 0.956, -0.272, -1.106, 0.619, -0.647, 1.703);
// Pass 1 (S-video only): the encoded signal as YIQ, at the picture's size.
vec4 look_yiq(ivec2 pos) {
    return vec4(LOOK_RGB2YIQ*look_encode(pos - ivec2(U_SIGNAL_OFFSET)), 1.0);
}
// Pass 2: S-video filter (src0 = pass 1's YIQ) or plain encode (src0 = the
// picture), then the tube decode.
vec4 look_signal(ivec2 pos) {
    ivec2 p = pos - ivec2(U_SIGNAL_OFFSET);
    vec3 v;
    if (U_SIGNAL_SVIDEO > 0.5) {
        // S-video: luma untouched, I and Q low-passed separately (Gaussian,
        // horizontal, in gamma-encoded signal space like a real Y/C decoder).
        // Composite (U_SIGNAL_SIGMA_Y > 0) low-passes luma too.
        vec3 yiq = texelFetch(src0, p, 0).rgb;
        int n = min(int(ceil(3.0*max(U_SIGNAL_SIGMA_I,U_SIGNAL_SIGMA_Q))), 48);
        int w = textureSize(src0,0).x;
        vec2 sum = vec2(0.0), norm = vec2(0.0);
        vec2 inv = vec2(-0.5/max(U_SIGNAL_SIGMA_I*U_SIGNAL_SIGMA_I,1e-6), -0.5/max(U_SIGNAL_SIGMA_Q*U_SIGNAL_SIGMA_Q,1e-6));
        float invY = -0.5/max(U_SIGNAL_SIGMA_Y*U_SIGNAL_SIGMA_Y,1e-6), sumY = 0.0, normY = 0.0;
        for (int k = -n; k <= n; k++) {
            vec2 wt = exp(inv*float(k*k));
            vec3 s = texelFetch(src0, ivec2(clamp(p.x+k, 0, w-1), p.y), 0).rgb;
            sum += wt*s.yz;
            norm += wt;
            float wy = exp(invY*float(k*k));
            sumY += wy*s.x;
            normY += wy;
        }
        yiq.yz = sum/norm;
        if (U_SIGNAL_SIGMA_Y > 0.0) yiq.x = sumY/normY;
        v = clamp(LOOK_YIQ2RGB*yiq, 0.0, 1.0);
    } else {
        v = look_encode(p);
    }
    vec3 tube = pow(v, vec3(U_SIGNAL_TUBE_GAMMA));
    vec3 out_rgb = vec3(dot(U_SIGNAL_DECODE_0,tube), dot(U_SIGNAL_DECODE_1,tube), dot(U_SIGNAL_DECODE_2,tube));
    return vec4(max(out_rgb, vec3(0.0)), 1.0);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 19
// part: 1
// keys: tube_primaries tube_white_k tube_gamma
// uniform: name=SignalEncode0 glsl=U_SIGNAL_ENCODE_0 pass=signal slot=0 width=3 host_only=false
// uniform: name=SignalDecode0 glsl=U_SIGNAL_DECODE_0 pass=signal slot=16 width=3 host_only=false
// uniform: name=SignalEncode1 glsl=U_SIGNAL_ENCODE_1 pass=signal slot=4 width=3 host_only=false
// uniform: name=SignalDecode1 glsl=U_SIGNAL_DECODE_1 pass=signal slot=20 width=3 host_only=false
// uniform: name=SignalEncode2 glsl=U_SIGNAL_ENCODE_2 pass=signal slot=8 width=3 host_only=false
// uniform: name=SignalDecode2 glsl=U_SIGNAL_DECODE_2 pass=signal slot=24 width=3 host_only=false
// uniform: name=SignalEncodeGamma glsl=U_SIGNAL_ENCODE_GAMMA pass=signal slot=12 width=1 host_only=false
// uniform: name=SignalTubeGamma glsl=U_SIGNAL_TUBE_GAMMA pass=signal slot=28 width=1 host_only=false
// uniform: name=SignalOffset glsl=U_SIGNAL_OFFSET pass=signal slot=30 width=2 host_only=false
// uses:
// precedence:
// idea: draft
//   **Primaries** are the tube's red, green and blue colours; **white point** is
//   its neutral tint. **Gamma** controls how signal levels turn into light.
// why: draft
//   The player wanted TV colour rather than only the source colour, including
//   Trinitron/P22 phosphors and deeper middle tones
//   ([shader design §4](../reviews/crt-shader-design-2026-11.md)).
// where: draft
//   [tube_colour.glsl](../beamplay/shaders/tube_colour.glsl): `look_encode`, `look_signal`.
//   Keys `tube_primaries`, `tube_white_k`, `tube_gamma`; `plan.planLook` calls
//   `look.NewSignalLink`; `gpu.LookSignal` packs colour matrices; `bp_look_pass` runs them.
// run: draft
//   Set `tube_primaries = "trinitron"`, white 6500 and gamma 2.5, or select a
//   colour preset. `off` disables tube colour. The review names skin and blue sky.
// check: draft
//   `look/look_test.go`: `TestSignalMatrices`;
//   `gpu/look_test.go`: `TestSignalPass` checks signal identity and tube white.
//   The CPU test pins the selected gamma and the lower luminance of a 9300 K white.
//   The review expects a cooler tint at 9300 K and deeper mids at higher gamma.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/look -run '^(TestSignalMatrices)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestSignalPass)$'
//   ```
// unknown: draft
//   `look/look.go` calls the P22 values typical and the Trinitron values commonly
//   cited; it does not establish measurements of a particular target tube.
// stage: look
// order: 10
// entries: look_yiq look_signal
// borrowed: U_SIGNAL_SIGMA_I U_SIGNAL_SIGMA_Q U_SIGNAL_SIGMA_Y U_SIGNAL_SVIDEO
// reference: look:NewSignalLink
// test: gpu:TestSignalPass
// exception: Two existing dispatches keep video-link filtering and tube decoding in one function body. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
