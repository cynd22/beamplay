// Rolling beam and flash-length brightness
// Idea: A lit band sweeps down the picture, giving brighter pixels longer flashes.
// Why: Shorter exposure aims to reduce hold blur, while film frames still flash repeatedly.
// Settings: `gain` trades light for shorter flashes, and `crt_hz` sets the tube rate.
// Turn it on: Choose SD 480 at the film default of 96 Hz, then press B once timing is ready.
// Proof: CPU window tests and offscreen GPU comparisons check the beam arithmetic.
// Not known: The seam cause remains open.

// Copyright (c) 2024 Mark Rejhon (@BlurBusters) & Timothy Lottes (@NOTimothyLottes).
// SPDX-License-Identifier: MIT. See BLUR_BUSTERS_LICENSE.txt.
// beam_emission began as a port of Blur Busters and Timothy Lottes'
// MIT-licensed crt-simulator.glsl (2024) and has been extended here.

vec3 beam_emission(ivec2 pos) {
    if (U_BEAM_ENABLED < 0.5) return texelFetch(tex0, pos, 0).rgb * U_BEAM_GAIN;
    float tube = (float(pos.y)+0.5)/float(textureSize(tex0,0).y)*U_BEAM_FPH;
    float start = U_BEAM_PHASE*U_BEAM_FPH;
    // Without decay, each flash starts at a, b or c below and lasts at most
    // fph. Fetch only fields that can meet this
    // refresh's window [start, start+1], widened by the soften ramp (U_SEAM_SOFTEN/2)
    // plus a margin; the rest contribute exactly 0 either way (overlap and
    // window_light return 0 outside). Row-uniform: tube depends on pos.y
    // only. A decay tail (U_DECAY_TAU) can reach any later window, but cannot
    // light a window before its flash starts. Keep the start bound for the
    // two newer fields even with decay. BP_FULL_FETCH always reads all three.
#ifdef BP_FULL_FETCH
    bool need2 = true, need1 = true, need0 = true;
#else
    float m = 0.5*U_SEAM_SOFTEN + 1e-4;
    bool tail = U_DECAY_TAU > 0.0;
    bool need2 = tail || (tube-U_BEAM_FPH < start+1.0+m && tube > start-m);
    bool need1 = tube < start+1.0+m && (tail || tube+U_BEAM_FPH > start-m);
    bool need0 = tube+U_BEAM_FPH < start+1.0+m && (tail || tube+2.0*U_BEAM_FPH > start-m);
#endif
    vec3 previous2 = need2 ? texelFetch(tex2, pos, 0).rgb : vec3(0.0);
    vec3 previous = need1 ? texelFetch(tex1, pos, 0).rgb : vec3(0.0);
    vec3 current = need0 ? texelFetch(tex0, pos, 0).rgb : vec3(0.0);
#ifndef BP_LEGACY_BEAM
    // Equal strengths can still apply the common grille once in beamplay.
    bool field_grille = U_MASK_ENABLED > 0.5 && U_MASK_CUT != U_MASK_STRENGTH;
    vec3 g2, g1, g0;
    if (field_grille) {
        vec3 mask = mask_pattern(pos);
        g2 = grille_of(mask,previous2);
        g1 = grille_of(mask,previous);
        g0 = grille_of(mask,current);
    }
#endif // BP_LEGACY_BEAM
    vec3 result = vec3(0.0);
    // BP_NO_FLASH_BALANCE (a test variant) is the shader without the key.
#ifndef BP_NO_FLASH_BALANCE
    if (U_FLASH_BALANCE > 0.0) {
#ifndef BP_LEGACY_BEAM
        if (field_grille) {
            vec3 v2 = balanced_flash(tube-U_BEAM_FPH, clamp(previous2*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH), start);
            vec3 v1 = balanced_flash(tube, clamp(previous*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH), start);
            vec3 v0 = balanced_flash(tube+U_BEAM_FPH, clamp(current*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH), start);
            vec3 masked = v2*g2+v1*g1+v0*g0;
            if (U_DECAY_TAU > 0.0) masked /= max(v2+v1+v0,vec3(1.0));
            return masked;
        }
#endif // BP_LEGACY_BEAM
        result = balanced_flash(tube-U_BEAM_FPH, clamp(previous2*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH), start)
               + balanced_flash(tube, clamp(previous*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH), start)
               + balanced_flash(tube+U_BEAM_FPH, clamp(current*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH), start);
        // As below: a decay tail can meet the next cycle's flash.
        if (U_DECAY_TAU > 0.0) result = min(result, vec3(1.0));
        return result;
    }
#endif
    for (int ch=0; ch<3; ch++) {
        float a = tube-U_BEAM_FPH;
        float b = tube;
        float c = tube+U_BEAM_FPH;
        // Budget saturation bounds each cycle to at most fph photons.
        float l2 = clamp(previous2[ch]*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH);
        float l1 = clamp(previous[ch]*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH);
        float l0 = clamp(current[ch]*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH);
#ifndef BP_LEGACY_BEAM
        if (field_grille) {
            float v2 = flash_light(a,l2,start), v1 = flash_light(b,l1,start), v0 = flash_light(c,l0,start);
            result[ch] = v2*g2[ch]+v1*g1[ch]+v0*g0[ch];
            // Share the original one-slot decay cap across the fields.
            if (U_DECAY_TAU > 0.0) result[ch] /= max(v2+v1+v0,1.0);
            continue;
        }
#endif // BP_LEGACY_BEAM
        result[ch] = flash_light(a,l2,start) + flash_light(b,l1,start) + flash_light(c,l0,start);
        // A decay tail can overlap the next cycle's flash; discard excess light.
        // Flat white, gain 1, tau .25 loses ~1.5% at fph 2, ~1.2% at 2.5
        // averaged over rows (worst row ~4.6% / ~2.1%). Never exceed one slot.
        if (U_DECAY_TAU > 0.0) result[ch] = min(result[ch], 1.0);
    }
    return result;
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 1
// part: 3
// keys: gain beam
// shared-key: setting=crt_hz reason=The tube-rate feature owns the requested cadence.
// uniform: name=BeamFPH glsl=U_BEAM_FPH pass=beam slot=0 width=1 host_only=false
// uniform: name=BeamPhase glsl=U_BEAM_PHASE pass=beam slot=1 width=1 host_only=false
// uniform: name=BeamGain glsl=U_BEAM_GAIN pass=beam slot=2 width=1 host_only=false
// uniform: name=BeamEnabled glsl=U_BEAM_ENABLED pass=beam slot=3 width=1 host_only=false
// uses:
// precedence:
// idea: reviewed
//   The lit band travels down the picture. Brighter pixels get longer flashes;
//   `gain` trades light for shorter flashes and clearer motion.
// why: reviewed
//   The player aims for CRT motion clarity ([BUILD_SPEC §1 and §4.3](../BUILD_SPEC.md)).
//   Mechanism (reasoned explanation): the panel still holds each 4.17 ms refresh;
//   the beam shortens how long each row is lit over a tube sweep. At 96 Hz,
//   24 fps film flashes four times per frame, so an eye tracking motion can see
//   repeated images. Shorter exposure does not remove those repeated images.
// where: reviewed
//   [pulse_overlap.glsl](../beamplay/shaders/pulse_overlap.glsl): `overlap`;
//   [flash.glsl](../beamplay/shaders/flash.glsl): `flash_light`;
//   [beam.glsl](../beamplay/shaders/beam.glsl): `beam_emission`;
//   keys `gain`, `crt_hz`. `player/native_run.go`: `renderLoop.beam` supplies phase,
//   fph and gain; `gpu/gpu.go`: `refreshParameters`; `gpu/shim.c`: `bp_dispatch_halo`.
// run: reviewed
//   Choose SD 480, leave film at its 96 Hz default, then B when timing is ready.
//   The design review uses slow anime pans to judge motion.
// check: reviewed
//   `beamref/beam_test.go`: `TestEmissionWindowsTileWithoutGapOrDoubleEmission`;
//   `gpu/gpu_test.go`: `TestOffscreenBeamCPUConservation4K`.
//   The intended result is less hold blur; repeated-image visibility still needs
//   a viewing judgement (the mechanism above is reasoning, not a viewing result).
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/beamref -run '^(TestEmissionWindowsTileWithoutGapOrDoubleEmission)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestOffscreenBeamCPUConservation4K)$'
//   ```
// unknown: reviewed
//   The dark-scene seam's physical cause is unconfirmed; the
//   [adversarial review](../reviews/2026-11-12-seam-adversary.md) limits what static
//   readbacks establish. SDL whole-Hz truncation was a main source of measured
//   audio drift; nearest-Hz requests now reduce that bias, and
//   `audio_drift_correction` (on by default) slowly corrects accumulating drift
//   within ±200 ppm (`audio/audio.go`: `nearestStreamRatio`; `audio/drift.go`).
// stage: native
// order: 200
// entries:
// borrowed: U_DECAY_TAU U_FLASH_BALANCE U_MASK_CUT U_MASK_ENABLED U_MASK_STRENGTH U_SEAM_SOFTEN
// reference: beamref:Emit
// test: gpu:TestOffscreenBeamCPUConservation4K
// exception: Helper functions retain their original signatures; no independent dispatch. History reads, channel selection and the decay cap remain in beam_emission. Cross-feature inputs are retained to preserve the existing functions.
// end-beamplay-feature
