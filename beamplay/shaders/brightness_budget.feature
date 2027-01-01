// Brightness budget
// Idea: Calculate a flash peak that fits the requested white beneath the panel limit.
// Why: Scanlines, grille, tube colour and glow must fit within the available light.
// Settings: `white_nits` requests average white, with `gain` and `peak_nits` limiting what can be delivered.
// Turn it on: Set `white_nits` in a custom shader and inspect the delivered budget.
// Proof: CPU budget tests check headroom with the picture and halation settings.
// Not known: The budget does not model panel compression or decay loss.

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 8
// part: 1
// keys: white_nits
// shared-key: setting=gain reason=The budget limits the peak of the rolling beam flash.
// shared-key: setting=peak_nits reason=The ceiling feature owns the reported panel peak used by the budget.
// uniform: name=SlotNits glsl=U_SLOT_NITS pass=beam slot=4 width=1 host_only=false
// uses: BeamGain HaloNits HaloPeakNits BlackLift
// precedence:
// idea: reviewed
//   Calculate the flash peak needed for the requested average white after the
//   scanlines, grille and tube colour remove light. Lower white if it will not fit.
// why: draft
//   A bright CRT picture must fit below the panel's peak, including lift and glow
//   ([BUILD_SPEC §4.5](../BUILD_SPEC.md)).
// where: reviewed
//   `budget/budget.go`: `Compute`; keys `white_nits`, `gain`, `peak_nits`, plus
//   mask, scanline, tube-colour and halation settings. `player/native_run.go`:
//   `renderLoop.beam` computes it; [black_lift.glsl](../beamplay/shaders/black_lift.glsl)
//   `physical_nits` uses `SlotNits` packed by `gpu/gpu.go`.
// run: reviewed
//   Set `white_nits` in a custom shader. `play --check --look PATH FILE` prints
//   the requested configuration and display probe as JSON without a window;
//   it does not calculate the brightness budget. Flat white is the budget's
//   reference picture; the tests below call the actual budget calculation.
// check: draft
//   `budget/budget_test.go`: `TestBudgetNeverExceedsHeadroom` and
//   `TestBudgetCeilingWithHalationProperty`; `budget/strobe_test.go`: `TestBudgetStrobedHalo`.
//   Check delivered white rather than assuming the request was possible.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/budget -run '^(TestBudgetNeverExceedsHeadroom|TestBudgetCeilingWithHalationProperty|TestBudgetStrobedHalo)$'
//   ```
// unknown: reviewed
//   The design notes leave compensation for roughly 10% less light from
//   high-output flashes open [top-of-range compression, A14].
//   The budget is an arithmetic prediction; it does not model that panel loss or decay loss.
// stage: none
// order: 0
// entries:
// borrowed:
// reference: budget:Compute
// test: budget:TestBudgetNeverExceedsHeadroom
// exception:
// end-beamplay-feature
