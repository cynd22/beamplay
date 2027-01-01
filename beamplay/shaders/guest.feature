// Optional guest shader path
// Idea: Run an optional external guest picture shader before the beam.
// Why: The design retained this alternative path, with explicit errors for missing dependencies.
// Settings: `--guest` names the preset and `--guest-lut` supplies its colour lookup sidecar.
// Turn it on: Supply both the guest preset and its required sidecar.
// Proof: Loader tests reject missing dependencies and a GPU comparison checks that the guest changes the picture.
// Not known: Native tube-line tests do not establish the same look for the guest shader.

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 29
// part: 1
// keys:
// uses:
// precedence:
// idea: draft
//   Run a guest-advanced picture shader with its required lookup-table sidecar
//   before beamplay's beam. A lookup table stores precomputed colour values.
// why: draft
//   BUILD_SPEC §4.2 retains it as an optional path. The record does not say which
//   picture fault prompted keeping this path alongside the native look.
//   The loader does record silent preset skipping when the sidecar was missing
//   [guest-loader dependency check, T5; `signal/signal.go`, `LoadGuest`].
// where: draft
//   External preset plus [reference texture sidecar](../beamplay/shaders/reference/crt-guest-advanced-ntsc-textures.glsl),
//   not a function in the native feature shaders. CLI `--guest`, `--guest-lut`;
//   `signal.LoadGuest`, `player.pictureWorker.loadGuest`, `gpu.LoadGuest` feed
//   libplacebo hooks in `gpu/shim.c`.
// run: draft
//   Supply both `--guest PRESET --guest-lut SIDECAR` as documented in the player
//   README. The existing GPU test uses a synthetic picture to establish a change.
// check: draft
//   `gpu/guest_test.go`: `TestActualGuestPresetWithLUTDiffersFromBaseline`;
//   `signal/signal_test.go`: `TestGuestMissingLUTIsLoudAndUnsafePassesDisabled`.
//   Missing dependencies must produce an error, not a silently skipped look.
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestActualGuestPresetWithLUTDiffersFromBaseline)$'
//   ```
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/signal -run '^(TestGuestMissingLUTIsLoudAndUnsafePassesDisabled)$'
//   ```
// unknown: draft
//   The guest shader draws its own scanlines; the native tube-line
//   pipeline's coverage does not establish that this path has the same look.
// stage: none
// order: 0
// entries:
// borrowed:
// reference: signal:LoadGuest
// test: signal:TestGuestMissingLUTIsLoudAndUnsafePassesDisabled
// exception:
// end-beamplay-feature
