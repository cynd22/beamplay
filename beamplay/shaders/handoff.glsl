// Soft refresh hand-off
// Idea: Soften the edges of each refresh window, with possible light loss on bottom rows.
// Why: This experiment addressed a seam that persisted even at 40 nits.
// Settings: `seam_soften` sets the window softness and only applies when decay is off.
// Turn it on: Set `phosphor_decay = 0` and `seam_soften = 0.25` for the recorded experiment.
// Proof: CPU tests pin window tiling and history loss, and GPU tests compare the softened window.
// Not known: The seam cause and the future of this experiment remain open.

// Integral of a ramp rising 0..1 over [-w/2, w/2]; x beyond it.
float ramp_integral(float x, float w) {
    if (x <= -0.5*w) return 0.0;
    if (x >= 0.5*w) return x;
    float q = x+0.5*w;
    return q*q/(2.0*w);
}
// Light of [a,b] inside refresh window s..s+1 whose edges ramp over w. The
// windows of consecutive refreshes sum to 1, but the three-field history
// truncates long flashes on bottom rows. w=0 is exact hard overlap.
float window_light(float a, float b, float s, float w) {
    if (w <= 0.0) return overlap(a,b,s,s+1.0);
    // Wholly outside the ramped window: exactly 0 (the difference below
    // leaves float roundoff there), so a skipped field equals a computed one.
    if (b <= a || b <= s-0.5*w || a >= s+1.0+0.5*w) return 0.0;
    return (ramp_integral(b-s,w)-ramp_integral(a-s,w)) - (ramp_integral(b-s-1.0,w)-ramp_integral(a-s-1.0,w));
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 6
// part: 1
// keys: seam_soften
// uniform: name=SeamSoften glsl=U_SEAM_SOFTEN pass=beam slot=16 width=1 host_only=false
// uses: BeamFPH DecayTau MinFlash
// precedence:
// idea: reviewed
//   Ramp the edges of the refresh's light-collection window instead of using a
//   hard boundary. Adjacent windows tile, but three-field history can lose light
//   from long flashes on bottom rows.
// why: draft
//   The fixed or drifting seam persisted even at 40 nits.
//   The soft hand-off was an experiment; long flashes on bottom rows lose light.
// where: reviewed
//   [handoff.glsl](../beamplay/shaders/handoff.glsl): `ramp_integral`, `window_light`;
//   [flash.glsl](../beamplay/shaders/flash.glsl): `flash_light`; key `seam_soften`. `player/native_run.go`: `renderLoop.beam`
//   sets `SeamSoften`; `gpu/gpu.go`: `refreshParameters` packs it.
// run: reviewed
//   `phosphor_decay = 0`, `seam_soften = 0.25` is a recorded experimental setting.
//   Dim flat grey was the revealing material; 0 restores the hard window.
// check: draft
//   `beamref/soft_test.go`: `TestSoftWindowsConserveEnergy`, `TestSoftHistoryLoss`;
//   `gpu/soft_test.go`: `TestOffscreenSoftSeamMatchesCPU`.
//   The session records a seam-versus-strobing trade, not a free improvement.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/beamref -run '^(TestSoftWindowsConserveEnergy|TestSoftHistoryLoss)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestOffscreenSoftSeamMatchesCPU)$'
//   ```
// unknown: reviewed
//   The design notes leave its future open. Decay overrides it, and the visible seam's
//   cause has not been settled by the later reviews.
// stage: native
// order: 160
// entries:
// borrowed:
// reference: beamref:WindowLight
// test: gpu:TestOffscreenSoftSeamMatchesCPU
// exception: Helper functions retain their original signatures; no independent dispatch.
// end-beamplay-feature
