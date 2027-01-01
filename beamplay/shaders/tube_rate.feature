// Tube rate and pulldown
// Idea: Repeat each source frame for whole tube cycles, with optional uneven repetition called pulldown.
// Why: 96 Hz was chosen for film because the seam was more noticeable at 120 Hz.
// Settings: `crt_hz` and `pulldown` control cadence; 120 Hz has the same light budget as 96 Hz.
// Turn it on: Leave `crt_hz = 0` and `pulldown = false` for the normal film, 25p and 30p defaults.
// Proof: Planner tests check default rates, measured timing and pulldown.
// Not known: The physical cause of the visible seam is not established.

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 2
// part: 1
// keys: crt_hz pulldown
// shared-key: setting=gain reason=The cadence planner and brightness budget use the rolling beam gain.
// uses: BeamFPH BeamPhase
// precedence:
// idea: reviewed
//   The planner repeats each source frame for whole tube cycles. Optional
//   pulldown gives frames uneven numbers of cycles at a chosen tube rate.
// why: reviewed
//   Historically, film at 72 Hz flickered and 120 Hz showed a fixed seam.
//   96 Hz was chosen for film: the seam was more noticeable at 120.
//   The 96/120 Hz light budgets are equal; the physical seam cause is unestablished.
//   Default `fph_slew = 0.001` deliberately rolls the whole-number-ratio phase.
//   96 Hz is the film choice, with 100 Hz for 25p and 120 Hz for 30p
//   ([design notes](../DESIGN.md)).
// where: reviewed
//   [beam.glsl](../beamplay/shaders/beam.glsl): `beam_emission` consumes the result.
//   Keys `crt_hz`, `pulldown`; `clock/planner.go`, `player/plan/plan.go`: `BuildVariant`,
//   and `player/native_run.go`: `renderLoop.beam` feed `gpu.RefreshParameters`.
// run: reviewed
//   Leave `crt_hz = 0`, `pulldown = false` for ordinary film, 25p or 30p.
//   For **25p**, `crt_hz = 120`, `pulldown = true` gives uneven repetitions
//   (120 ÷ 25 = 4.8 cycles per frame); 24p and 30p divide 120 evenly.
// check: reviewed
//   `clock/clock_test.go`: `TestPlannerDefaultsAndMeasuredRate`;
//   `clock/planner_pulldown_test.go`: `TestPlanPulldown`.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/clock -run '^(TestPlannerDefaultsAndMeasuredRate|TestPlanPulldown)$'
//   ```
// unknown: reviewed
//   Variable-rate video now honours `crt_hz` while retaining original timestamps
//   (`clock/vfr.go`: `PlanVFR`). Unsuitable 25 Hz tube plans on 144/165 Hz
//   panels are experiments, not viewing recipes.
// stage: none
// order: 0
// entries:
// borrowed:
// reference: clock:Plan
// test: clock:TestPlanPulldown
// exception:
// end-beamplay-feature
