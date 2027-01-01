// Deband
// Idea: Smooth gradient steps and compression blocks, with optional fine noise.
// Why: Black lift made dark banding and blocks easier to see.
// Settings: `deband` and its iterations, threshold, radius and grain keys control smoothing.
// Turn it on: Choose Source menu → Deband → Normal for the default enabled settings.
// Proof: GPU tests check banding, detail, subtitles and agreement with libplacebo deband.
// Not known: Fine original grain can be removed along with unwanted banding.

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 25
// part: 1
// keys: deband deband_iterations deband_threshold deband_radius deband_grain
// uses:
// precedence:
// idea: draft
//   Smooth the steps in gradients and compression blocks in flat areas.
//   Optional fine noise hides remaining steps; stronger settings can erase detail.
// why: draft
//   Dark banding and blocks became easier to see with black lift, including in
//   a film-scan Blu-ray ([preset notes](../beamplay/presets/README.md), Deband).
// where: draft
//   No local GLSL implementation: `gpu/shim.c`: `bp_deband_hook` calls libplacebo's
//   `pl_shader_deband` on source planes. Keys `deband`, `deband_iterations`,
//   `deband_threshold`, `deband_radius`, `deband_grain`; `player.debandParams`
//   converts mpv-compatible slider numbers to libplacebo's normalized units
//   (threshold ÷ 16.384, grain ÷ 8.192); `gpu` passes them to the C picture render.
// run: draft
//   Source menu → Deband → Normal; defaults when enabled are 2 passes,
//   threshold 48, radius 16, grain 32. The notes name dark skies and blocky gradients.
// check: draft
//   `picture/deband_test.go`: `TestDebandBandingAllPaths`, `TestDebandKeepsDetail`,
//   `TestDebandLeavesSubtitles`; `gpu/deband_test.go`: `TestDebandTilesAreLibplacebosDeband`.
//   The recorded target is smoother flats while lines and text retain contrast.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/player -run '^(TestDebandBandingAllPaths|TestDebandKeepsDetail|TestDebandLeavesSubtitles)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestDebandTilesAreLibplacebosDeband)$'
//   ```
// unknown: draft
//   It removes sufficiently fine original grain along with banding; coarse
//   compression may need higher thresholds (preset notes).
//   Failures remain off until a look/load reset, and are logged (`player/deband.go`).
// stage: none
// order: 0
// entries:
// borrowed:
// reference: player:debandParams
// test: gpu:TestDebandTilesAreLibplacebosDeband
// exception:
// end-beamplay-feature
