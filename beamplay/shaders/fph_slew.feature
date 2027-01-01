// fph slew
// Idea: Nudge whole-number refresh ratios so their hand-off moves instead of staying fixed.
// Why: A moving seam was preferred to a fixed centre line.
// Settings: `fph_slew` adds a small amount to whole-number refreshes per tube cycle.
// Turn it on: Keep the default `fph_slew = 0.001` for whole-number ratios such as 240/120.
// Proof: Clock tests check which ratios move and how the hand-off moves across cycles.
// Not known: Moving the symptom does not establish its cause, and fractional ratios can repeat fixed positions.

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 7
// part: 1
// keys: fph_slew
// uses: BeamFPH
// precedence:
// idea: reviewed
//   Slightly increase a whole-number refreshes-per-cycle ratio, such as 2 to
//   2.001. The hand-off then moves through the picture instead of staying fixed.
// why: reviewed
//   A fixed centre line at fph 2 was visible; the moving version was preferred
//   ([design notes](../DESIGN.md)).
// where: reviewed
//   [beam.glsl](../beamplay/shaders/beam.glsl): `beam_emission` consumes fph/phase.
//   Key `fph_slew`; `clock/slew.go`: `Slew`, `clock/rational.go`: `Phase`, and
//   `player/native_run.go`: `renderLoop.beam` supply them through `gpu.RefreshParameters`.
// run: reviewed
//   `fph_slew = 0.001` is the default; it affects whole-number ratios such as
//   240/120. The dim-grey seam was the recorded comparison.
// check: draft
//   `clock/slew_test.go`: `TestSlewOnlyMovesIntegerRatios` and
//   `TestSlewMovesSeamAcrossCycles`. The recorded line rolls rather than staying fixed.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/clock -run '^(TestSlewOnlyMovesIntegerRatios|TestSlewMovesSeamAcrossCycles)$'
//   ```
// unknown: reviewed
//   It moves the symptom without establishing its cause. Fractional fph also
//   repeats fixed hand-off positions; the old claim that it simply rolls was
//   corrected in the decay review and `clock/slew.go`.
// stage: none
// order: 0
// entries:
// borrowed:
// reference: clock:Slew
// test: clock:TestSlewOnlyMovesIntegerRatios
// exception:
// end-beamplay-feature
