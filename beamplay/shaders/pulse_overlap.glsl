// Rolling beam and flash-length brightness
// Idea: A lit band sweeps down the picture, giving brighter pixels longer flashes.
// Why: Shorter exposure aims to reduce hold blur, while film frames still flash repeatedly.
// Settings: `gain` trades light for shorter flashes, and `crt_hz` sets the tube rate.
// Turn it on: Choose SD 480 at the film default of 96 Hz, then press B once timing is ready.
// Proof: CPU window tests and offscreen GPU comparisons check the beam arithmetic.
// Not known: The seam cause remains open.

// Copyright (c) 2024 Mark Rejhon (@BlurBusters) & Timothy Lottes (@NOTimothyLottes).
// SPDX-License-Identifier: MIT. See BLUR_BUSTERS_LICENSE.txt.
// Faithful interval port of Blur Busters and Timothy Lottes' MIT-licensed
// crt-simulator.glsl (2024). Input has already been linearized (§4.3).
// U_BEAM_* = fph, phase (computed by integer MSC arithmetic in Go), gain, beam-on.
// Uniform names and owners: internal/crt/features.go.
float overlap(float a, float b, float c, float d) {
    return max(0.0, min(b,d)-max(a,c));
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 1
// part: 1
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
// order: 150
// entries:
// borrowed:
// reference: beamref:Overlap
// test: beamref:TestEmissionWindowsTileWithoutGapOrDoubleEmission
// exception: Helper functions retain their original signatures; no independent dispatch. Shared interval primitive; emission is in beam.glsl and shaping is in flash.glsl.
// end-beamplay-feature
