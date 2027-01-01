// Minimum flash
// Idea: Lengthen dim flashes and lower their intensity to keep their isolated-flash light unchanged.
// Why: This experiment addressed a centre line seen on dim grey, with a cost to strobing clarity.
// Settings: `min_flash` sets the minimum length and only applies when decay is off.
// Turn it on: Set `phosphor_decay = 0` and `min_flash = 1` to reproduce the recorded experiment.
// Proof: CPU seam tests and offscreen GPU comparisons check minimum-flash behaviour.
// Not known: Whether to keep this experiment is still open.

// A flash of energy e (slot-refreshes) starting at t. With a minimum flash
// length U_MIN_FLASH, dim pixels glow longer at proportionally lower intensity:
// same energy, peak still <= 1 slot. With decay off, U_MIN_FLASH = U_SEAM_SOFTEN = 0 is
// upstream's pulse exactly.
float flash_light(float t, float e, float s) {
    if (e <= 0.0) return 0.0;
    float tau = U_DECAY_TAU;
    if (tau > 0.0) return decay_light(t, e, s, tau);
    return minflash_light(t, e, s);
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 5
// part: 1
// keys: min_flash
// uniform: name=MinFlash glsl=U_MIN_FLASH pass=beam slot=17 width=1 host_only=false
// uses: BeamFPH DecayTau SeamSoften
// precedence: flash_light returns zero for nonpositive energy; positive decay selects hold plus exponential tail and bypasses minimum flash and soft hand-off; otherwise minimum flash sets duration and soft hand-off integrates the window. Colour balance chooses the energy profile before calling flash_light.
// idea: reviewed
//   Make a dim pixel's flash longer and proportionally fainter.
//   Its total light stays the same while more rows share neighbouring refreshes.
// why: draft
//   A centre line appeared on 40/90-nit grey but not 160-nit grey or long-exposure
//   photos. The original timing diagnosis remains a hypothesis
//   ([adversarial review](../reviews/2026-11-12-seam-adversary.md)).
// where: reviewed
//   [min_flash.glsl](../beamplay/shaders/min_flash.glsl): `minflash_light`;
//   [flash.glsl](../beamplay/shaders/flash.glsl): `flash_light`; key `min_flash`.
//   `player/native_run.go`: `renderLoop.beam` sets `MinFlash`;
//   `gpu/gpu.go`: `refreshParameters` packs it.
// run: reviewed
//   Set `phosphor_decay = 0`, `min_flash = 1` to reproduce the recorded setting;
//   flat dim grey exposed the original hand-off. Leave the tube rate at least 96 Hz.
// check: draft
//   `beamref/flash_test.go`: `TestMinFlashWidensDarkSeam`;
//   `gpu/soft_test.go`: `TestOffscreenMinFlashMatchesCPU`.
//   The session review says it hides the seam at a cost to strobing clarity.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/beamref -run '^(TestMinFlashWidensDarkSeam)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestOffscreenMinFlashMatchesCPU)$'
//   ```
// unknown: reviewed
//   Whether to keep this experiment is still open.
//   Default SD/PAL/WEGA shaders set `min_flash = 0`; their positive `phosphor_decay`
//   also takes precedence over minimum flash (`presets/sd480.toml`; `flash.glsl`). Comfort SD instead uses decay 0, minimum flash 1.5 and seam softening 0.5; other presets differ.
// stage: native
// order: 180
// entries:
// borrowed: U_DECAY_TAU
// reference: beamref:EmitShaped
// test: gpu:TestOffscreenMinFlashMatchesCPU
// exception: Scalar orchestration helper; no independent dispatch. It reads decay only to select the named branch. Extracted expressions are checked by inverse substitution and the unchanged pre-extraction RGBA grid.
// end-beamplay-feature
