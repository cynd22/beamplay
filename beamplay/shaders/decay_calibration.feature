// Decay calibration
// Idea: Compare six decay values continuously on dim fields, slow pans or a clip.
// Why: The viewer needs a comparison before explicitly choosing and saving an amount.
// Settings: The calibration mode accepts only 96 or 120 Hz and starts at decay 0.25 with the beam off.
// Turn it on: Follow the decay-calibration guide and use the step keys without restarting playback.
// Proof: CPU and GPU checks cover scenes, history, gates, steps, logs and the ceiling.
// Not known: Seam visibility, trails and comfort still need judgement, and queued display changes follow input logs.

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 31
// part: 1
// keys:
// uniform: name=DecayPanPosition glsl=U_DECAY_PAN_POSITION pass=decay slot=8 width=1 host_only=false
// uniform: name=DecayPanStep glsl=U_DECAY_PAN_STEP pass=decay slot=9 width=1 host_only=false
// uses: DecayTau BeamFPH BeamPhase BeamGain BeamEnabled SlotNits BlackLift
// precedence:
// idea: reviewed
//   Compare six decay values on dim fields, slow pans or a chosen clip without restarting the beam.
// why: reviewed
//   The goal is a continuous comparison before choosing and explicitly saving a decay amount.
// where: reviewed
//   `calibration/decay.go` supplies scenes and the pan header; `player/decay.go`, `player/pattern.go` and `cmd/beamplay/decay.go` wire input, rendering and launch. The decay logical mode reuses the match-position slots while the mask is off.
// run: reviewed
//   Follow [Decay calibration](decay-calibration.md); only 96 or 120 Hz is accepted. Synthetic pictures bypass the look; clip mode keeps its brightness and is silent. Every mode starts beam off at decay 0.25 and disables phase slew, minimum flash and seam softening.
// check: reviewed
//   CPU: `cd beamplay && . ./scripts/env.sh && go test ./internal/calibration ./internal/player ./cmd/beamplay -run '^Test(Decay|PrepareDecay)'`. GPU required: `go test ./internal/gpu -run '^TestDecayScenesMatchCPU$'` from that directory. These check history, gating, steps, ceiling and log records.
// unknown: reviewed
//   Physical seam visibility, trails and comfort need a viewing judgement. Logged input times precede visible changes by the presentation queue; clip frame repeats can be uneven when its rate does not divide the tube rate.
// stage: none
// order: 0
// entries:
// borrowed:
// reference: calibration:DecayScene.History
// test: calibration:TestDecayPanHistoryMovesBothDirectionsAndWraps
// exception:
// end-beamplay-feature
