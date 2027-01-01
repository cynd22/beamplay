// Video-link softness
// Idea: Model analogue colour softness while keeping the chosen RGB link clean.
// Why: The design retained analogue bleed options, though best-quality RGB was chosen.
// Settings: `video_link` chooses RGB, S-video or composite softness.
// Turn it on: Set `video_link = "svideo"` or `"composite"` to try the retained alternatives.
// Proof: CPU width checks and GPU signal tests check horizontal softness.
// Not known: The composite model implements neither dot crawl nor rainbows.

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 21
// part: 1
// keys: video_link
// uniform: name=SignalSigmaI glsl=U_SIGNAL_SIGMA_I pass=signal slot=13 width=1 host_only=false
// uniform: name=SignalSigmaQ glsl=U_SIGNAL_SIGMA_Q pass=signal slot=14 width=1 host_only=false
// uniform: name=SignalSVideo glsl=U_SIGNAL_SVIDEO pass=signal slot=15 width=1 host_only=false
// uniform: name=SignalSigmaY glsl=U_SIGNAL_SIGMA_Y pass=signal slot=29 width=1 host_only=false
// uses: SignalEncode0 SignalEncode1 SignalEncode2 SignalOffset
// precedence:
// idea: draft
//   RGB keeps the signal clean. S-video spreads colour sideways; composite
//   spreads brightness too. These are softness models, without dot crawl.
// why: reviewed
//   The design review sought analogue colour bleed ([§6](../reviews/crt-shader-design-2026-11.md)).
//   Best-quality RGB was later chosen everywhere ([design notes](../DESIGN.md));
//   the other modes remain available.
// where: draft
//   [tube_colour.glsl](../beamplay/shaders/tube_colour.glsl): `look_yiq`, `look_signal`.
//   Key `video_link`; `look.NewSignalLink` defines widths relative to 720 tube samples;
//   `plan.planLook`, `gpu.LookSignal` and C `bp_look_pass` feed/run it.
// run: draft
//   `video_link = "svideo"` or `"composite"`; restore `"rgb"` for the chosen look.
//   The review names red title cards and saturated cel edges.
// check: draft
//   `gpu/look_test.go`: `TestSignalPass`;
//   `player/plan/plan_test.go`: `TestSignalBlurPerPictureWidth`.
//   Colour should spread horizontally; composite also softens brightness edges.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestSignalPass)$'
//   ```
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/player -run '^(TestSignalBlurPerPictureWidth)$'
//   ```
// unknown: draft
//   The original roadmap proposed dot crawl and rainbows; the implemented
//   composite mode does neither (`look/look.go`).
// stage: none
// order: 0
// entries:
// borrowed:
// reference: look:NewSignalLink
// test: gpu:TestSignalPass
// exception:
// end-beamplay-feature
