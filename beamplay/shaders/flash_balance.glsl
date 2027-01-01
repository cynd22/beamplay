// Colour-balanced flash
// Idea: Align colour-channel flash timing while preserving each isolated flash's light.
// Why: Different channel lengths are a proposed cause of coloured fringes in saturated motion.
// Settings: `flash_balance` ranges from original timing at 0 to full alignment at 1.
// Turn it on: Set it in a custom shader or use tune keys X/Z; every preset leaves it off.
// Proof: CPU/GPU comparisons check timing, including a broad identity check with the feature off.
// Not known: Appearance, panel colour shifts and enabled timing cost still need viewing or playback evidence.

// Colour-balanced flash (U_FLASH_BALANCE = flash_balance, 0 = off; beamref.EmitBalanced
// is the CPU mirror). Upstream gives each channel its own flash length, so a
// saturated colour's bright channel is still lit after the others have
// finished and trails them on tracked motion (a colour fringe). Here a
// channel of energy e takes the time profile of a flash of energy
// e' = e + U_FLASH_BALANCE*(m - e), m the field's brightest channel at this pixel,
// scaled by e/e': at 1 the three channels start, hold and fade together.
// Energy per channel is unchanged, a channel never exceeds e/e' <= 1 slot
// per field, and a grey pixel (e = m) is unchanged bit for bit.
vec3 balanced_flash(float t, vec3 e, float s) {
    float m = max(e.r, max(e.g, e.b));
    if (m <= 0.0) return vec3(0.0);
    // Fully balanced: one profile for the pixel.
    if (U_FLASH_BALANCE >= 1.0) return flash_light(t, m, s)*mix(e/m, vec3(1.0), equal(e, vec3(m)));
    vec3 light;
    for (int ch=0; ch<3; ch++) {
        float shaped = e[ch] + U_FLASH_BALANCE*(m-e[ch]);
        float f = flash_light(t, shaped, s);
        light[ch] = shaped == e[ch] ? f : f*(e[ch]/shaped);
    }
    return light;
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 30
// part: 1
// keys: flash_balance
// uniform: name=FlashBalance glsl=U_FLASH_BALANCE pass=beam slot=36 width=1 host_only=false
// uses: BeamFPH BeamGain MinFlash SeamSoften DecayTau
// precedence:
// idea: reviewed
//   Give a pixel's colour channels the timing of its brightest channel, with
//   lower channel intensities to keep their isolated-flash light unchanged.
// why: reviewed
//   Separate channel flash lengths can leave coloured fringes on moving saturated detail. This is the proposed mechanism in [the colour-balanced flash review](../reviews/2026-11-12-colour-balanced-flash.md), not a viewing result on a pan.
// where: reviewed
//   [flash_balance.glsl](../beamplay/shaders/flash_balance.glsl): `balanced_flash`;
//   [beam.glsl](../beamplay/shaders/beam.glsl): `beam_emission`;
//   key `flash_balance`; CPU reference `beamref/beam.go`.
// run: reviewed
//   In a custom shader, `flash_balance = 0` keeps existing channel timing;
//   1 aligns all three, and intermediate values partly align them. It is off by
//   default and no preset enables it; tune mode X/Z changes it.
// check: reviewed
//   `beamref/balance_test.go`: `TestBalanceRemovesChannelTimingSpread`;
//   `gpu/flash_balance_test.go`: `TestOffscreenFlashBalanceMatchesCPU`.
//   The numerical checks establish timing and CPU/GPU agreement, not appearance.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/beamref -run '^(TestBalanceRemovesChannelTimingSpread)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestOffscreenFlashBalanceMatchesCPU)$'
//   ```
//
//   The unchanged-off path is pinned by `TestBalanceOffIsBitIdentical` and the GPU tests `TestOffscreenFlashBalanceOffEqualsShaderWithoutKey` and `TestOffscreenFlashBalanceOffProductionBuilds`; grey equality, per-channel energy and finite-history losses have separate CPU tests in `beamref/balance_test.go`.
// unknown: reviewed
//   Moving saturated detail has not been judged. Aligning the channels trades coloured fringes for longer, softer flashes on the weaker channels; decay overlap and finite history still lose light. Panel colour shifts and misses per minute with this setting enabled remain unverified. See [the review](../reviews/2026-11-12-colour-balanced-flash.md).
// stage: native
// order: 190
// entries:
// borrowed:
// reference: beamref:EmitBalanced
// test: gpu:TestOffscreenFlashBalanceMatchesCPU
// exception: "Helper functions retain their original signatures; no independent dispatch. "
// end-beamplay-feature
