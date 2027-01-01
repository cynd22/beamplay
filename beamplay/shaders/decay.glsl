// Phosphor decay
// Idea: A flash fades exponentially, sharing its light across whole panel refreshes.
// Why: Decay at 0.25 made the picture feel less clinical; other values were not compared.
// Settings: `phosphor_decay` sets the fade time in refreshes and overrides minimum flash and seam softening.
// Turn it on: Use the approved default `phosphor_decay = 0.25`, or set 0 to disable it.
// Proof: CPU loss tests and distinct-field GPU comparisons check the implemented decay.
// Not known: The best decay amount and the cause of the visible seam remain open.

// Exponential phosphor tail of amplitude A (slots) starting at t1, time
// constant tau (refreshes), integrated over the hard window [s, s+1].
float tail_light(float A, float t1, float tau, float s) {
    float lo = max(s, t1);
    float hi = s + 1.0;
    if (hi <= lo) return 0.0;
    return A*tau*(exp(-(lo-t1)/tau) - exp(-(hi-t1)/tau));
}

// Phosphor decay U_DECAY_TAU = tau: hold at full strength for e-tau, then fade
// exponentially (energy tau). Dimmer pixels (e < tau) are just a fainter
// fade. The isolated flash has energy e; finite history truncates its tail.
// Overlap with the next flash also loses light at the one-slot clamp below.
float decay_light(float t, float e, float s, float tau) {
    if (e >= tau) return overlap(t, t+e-tau, s, s+1.0) + tail_light(1.0, t+e-tau, tau, s);
    return tail_light(e/tau, t, tau, s);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 3
// part: 1
// keys: phosphor_decay
// uniform: name=DecayTau glsl=U_DECAY_TAU pass=beam slot=18 width=1 host_only=false
// uses: BeamFPH BeamPhase BeamGain
// precedence:
// idea: reviewed
//   A flash holds, then fades exponentially: it loses a fixed fraction per unit
//   time. The panel shows that light shared across whole refreshes.
// why: reviewed
//   The original picture felt clinical; visible flicker must be avoided.
//   Decay at 0.25 was accepted. It is a default; no other amount was compared
//   ([design notes](../DESIGN.md)). Its seam mechanism
//   is examined in the [decay review](../reviews/2026-11-12-phosphor-decay.md).
// where: reviewed
//   [decay.glsl](../beamplay/shaders/decay.glsl): `tail_light`, `decay_light`;
//   [flash.glsl](../beamplay/shaders/flash.glsl): `flash_light`;
//   [beam.glsl](../beamplay/shaders/beam.glsl): `beam_emission`; key `phosphor_decay`. `player/native_run.go`: `renderLoop.beam`
//   sets `PhosphorDecay`; `gpu/gpu.go`: `refreshParameters` packs it.
// run: reviewed
//   Default SD/PAL/WEGA shaders use approved, not calibrated `phosphor_decay = 0.25`; 0 disables it. Other presets differ: Comfort SD uses decay 0, minimum flash 1.5 and seam softening 0.5.
//   Dark scenes show the hand-off most clearly; bright moving detail reveals tails.
//
//   [Decay calibration](decay-calibration.md) now supplies a continuous six-value comparison on dim fields, slow pans or a clip. No preferred amount or saved shader changes automatically.
// check: reviewed
//   `gpu/soft_test.go`: `TestOffscreenPhosphorDecayDistinctFieldsMatchesCPU`;
//   `beamref/phosphor_test.go`: `TestPhosphorBrightPixelLoss`.
//   It overrides `min_flash` and `seam_soften`; reads now warn about that.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestOffscreenPhosphorDecayDistinctFieldsMatchesCPU)$'
//   ```
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/beamref -run '^(TestPhosphorBrightPixelLoss)$'
//   ```
// unknown: reviewed
//   There is no recorded comparison for the best decay amount. The calibration tool is now available; the seam cause remains open.
//   The decision was to keep the rendering and document its losses: bright-pixel overlap
//   still loses light, about 1.5% at flat white/fph 2, rather than conserving it.
// stage: native
// order: 170
// entries:
// borrowed:
// reference: beamref:EmitPhosphor
// test: gpu:TestOffscreenPhosphorDecayDistinctFieldsMatchesCPU
// exception: Helper functions retain their original signatures; no independent dispatch. The decay branch is a scalar helper with explicit tau; the original branch expressions stay in their original order.
// end-beamplay-feature
