// Source colour interpretation
// Idea: Fill in missing source colour tags before making the CRT picture.
// Why: Untagged DVD material needs a colour assumption independent of tube line count.
// Settings: `color_profile` selects the fallback and `gamut` accepts only accurate colour.
// Turn it on: For untagged PAL SD, set `color_profile = "pal"` and restart.
// Proof: Metadata tests and GPU colour comparisons check the fallback path.
// Not known: A fallback cannot establish an untagged file's actual mastering colour.

// Details (beamplay-feature: 2)
// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.
// feature-order: 20
// part: 1
// keys: color_profile gamut
// uses:
// precedence:
// idea: draft
//   Fill in missing file colour tags before making the CRT picture.
//   This describes the source; the tube-colour settings describe the simulated TV.
// why: draft
//   Untagged Japanese DVD material needs an explicit colour assumption even in a
//   576-line file ([BUILD_SPEC §4.1](../BUILD_SPEC.md)).
// where: draft
//   No dedicated GLSL function: `media/probe.go`: `Decoder.configureColor` feeds
//   libplacebo in `gpu/shim.c`; the look preparation shaders then receive linear BT.2020.
//   Keys `color_profile` (`auto`, `ntsc`, `pal`, `bt709`), `gamut` (only `accurate`).
// run: draft
//   Set `color_profile = "pal"` for untagged PAL SD material and restart.
//   Existing explicit tags win; a tube-line shader is not a source-colour override.
// check: draft
//   `media/rates_test.go`: `TestUntaggedSDSeriesOverride`;
//   `gpu/color_test.go`: `TestAVFrameSMPTEColorAgainstFFmpegLibplacebo`.
//   Read the logged colour reason; no universal eye reference is recorded.
//
//   CPU; no GPU required:
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/media -run '^(TestUntaggedSDSeriesOverride)$'
//   ```
//
//   GPU required (offscreen):
//
//   ```sh
//   cd beamplay && . ./scripts/env.sh && go test ./internal/gpu -run '^(TestAVFrameSMPTEColorAgainstFFmpegLibplacebo)$'
//   ```
// unknown: draft
//   An untagged file's actual mastering colour cannot be established by this
//   fallback. `gamut = "vivid"` is not implemented (`config.Config.Validate`).
// stage: none
// order: 0
// entries:
// borrowed:
// reference: look:SourcePrimaries
// test: media:TestUntaggedSDSeriesOverride
// exception:
// end-beamplay-feature
