// Damper wires
// Idea: Draw faint wire shadows that remove emitted light without lifting black.
// Why: The wires add Trinitron detail, but their detail was distracting, so they were disabled.
// Settings: `damper_wires` chooses the count and `damper_strength` controls the shadow.
// Turn it on: With the mask enabled, choose one or two wires; the chosen default is zero.
// Proof: CPU profile and offscreen GPU tests check wire positions and shadows.
// Not known: The wire size is an estimate rather than a measurement of a particular TV.

// Damper wires (look.DamperFactor is the CPU mirror): U_DAMPER_* = the two wires'
// centre rows (panel px; look.DamperNone = none), strength at the centre,
// Gaussian sigma (px). Each row keeps 1 - strength x sigma sqrt(2 pi) x
// its share of the profile. Row-uniform; erf only on the few rows near a
// wire.
float damper_share(float y,float c) {
    float d=y-c;
    if (abs(d+0.5) > 4.0*U_DAMPER_SIGMA+1.0) return 0.0;
    float z=1.4142135623730951*U_DAMPER_SIGMA;
    return 0.5*(erf_approx((d+1.0)/z)-erf_approx(d/z));
}
float damper(ivec2 pos) {
    float y=float(pos.y);
    return 1.0-U_DAMPER_STRENGTH*2.5066282746310005*U_DAMPER_SIGMA*(damper_share(y,U_DAMPER_ROW_0)+damper_share(y,U_DAMPER_ROW_1));
}

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 22
// part: 1
// keys: damper_wires damper_strength
// uniform: name=DamperRow0 glsl=U_DAMPER_ROW_0 pass=beam slot=32 width=1 host_only=false
// uniform: name=DamperRow1 glsl=U_DAMPER_ROW_1 pass=beam slot=33 width=1 host_only=false
// uniform: name=DamperStrength glsl=U_DAMPER_STRENGTH pass=beam slot=34 width=1 host_only=false
// uniform: name=DamperSigma glsl=U_DAMPER_SIGMA pass=beam slot=35 width=1 host_only=false
// uses: MaskEnabled
// precedence:
// idea: draft
//   Draw one or two faint horizontal shadows from the wires that hold a tube's
//   aperture grille steady. They remove light rather than drawing grey over black.
// why: reviewed
//   They were added for Trinitron/WEGA detail.
//   The record does not say that a picture fault prompted them; they were judged
//   too faithful and disabled everywhere ([design notes](../DESIGN.md)).
// where: draft
//   [damper.glsl](../beamplay/shaders/damper.glsl): `damper`, applied in
//   [beam_output.glsl](../beamplay/shaders/beam_output.glsl): `beamplay`.
//   Keys `damper_wires`, `damper_strength`; `look.DamperRows`, `player.renderLoop.beam`
//   and `gpu.refreshParameters` supply positions and strength.
// run: reviewed
//   With `mask = true`, set `damper_wires = 1` or 2; 0 is the chosen default.
//   Bright flat areas reveal the wires; black should not.
// check: draft
//   `look/damper_test.go`: `TestDamperProfile`;
//   `gpu/damper_svm_test.go`: `TestOffscreenDamperWires`.
//   One wire sits centrally; two sit at thirds of the tube height.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/look -run '^(TestDamperProfile)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestOffscreenDamperWires)$'
//   ```
// unknown: reviewed
//   The wire shadow size is an estimate; it is not a measurement of a
//   particular TV. No further viewing decision is recorded.
// stage: native
// order: 210
// entries:
// borrowed:
// reference: look:DamperFactor
// test: gpu:TestOffscreenDamperWires
// exception: "Helper functions retain their original signatures; no independent dispatch. "
// end-beamplay-feature
