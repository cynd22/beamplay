# Picture-test caching needs a shared picture implementation — 2026-11-13

Nothing would change while watching. The expensive tests cannot be moved away
from `internal/player` with a small export while keeping their present coverage
and making their cache independent of that package. They test picture production
that still lives inside the player. The useful next step is to extract that
production code first, then move its numerical tests alongside it.

This follows the picture-package extraction proposal. The required production extraction exceeds a tiny test hook,
so this report stops at a design proposal: **no tests moved, no hooks added,
no test selectors changed**. Fingerprints and the flash grid are untouched.
The slow checks still run in the plain host pass. This review does not shorten
the gate; the production extraction below is a proposal, not completed work.

## What the measurements establish

The supplied
[test-time review](2026-11-13-test-time.md) has 41 offscreen GPU test rows.
Its 12 deflicker and seven deband rows total **288.73 seconds** of plain test
time. These are supplied host measurements, including clip generation, decoding,
rendering and readback, on a loaded machine. They are not new GPU measurements.
The latest supplied totals are a 614-second full check and 302-second plain player run;
the older per-test rows do not explain that newer run exactly.

The private production boundary is substantial. In the inspected code, just these five
functions in `beamplay/internal/player/native.go` total **246 source lines**:

| Function | Starts at line | Lines |
|---|---:|---:|
| `newPictureTextures` | 461 | 40 |
| `drawPicture` | 534 | 81 |
| `renderAV` | 624 | 18 |
| `waitPicture` | 652 | 32 |
| `newLookTextures` | 791 | 75 |

That excludes their types, cleanup methods, sizing helpers, planning conversion,
and the 147-line `deflicker.go` implementation. A small public wrapper in player
would still make the new test package depend on player. Copying these functions
into tests would test a copy rather than the implementation used for playback.
Replacing them with lower-level GPU calls would lose their ordering, allocation,
history and completion checks. Neither is a sound way to meet this task.

## Where each group belongs

This accounts for all 41 offscreen rows in the supplied review. Counts refer to
top-level tests, not their subtests.

| Tests | Count | Dependency and disposition |
|---|---:|---|
| `TestDeflickerSyntheticClip`, `TestDeflickerLeavesSubtitlesSteady`, and all ten GPU cases in `deflicker_cases_test.go` | 12 | `deflickerRunFiles` (`deflicker_test.go:44`) plans through the player adapter, allocates private picture textures, calls `drawPicture`, reads the private filter gain, and clears history across seeks/files. Move only with the shared production picture implementation. |
| `TestDebandBandingAllPaths`, `TestDebandLeavesSubtitles`, `TestDebandKeepsCeiling`, `TestDebandWithDeflicker` | 4 | Use the same picture helper or `dbSlots` (`deband_test.go:539`), including field/halo textures and ceiling inputs. Move with that implementation. |
| `TestDebandBlockyDarkSky`, `TestDebandKeepsDetail`, `TestDebandGrainPerSourceFrame` | 3 | `dbRender` (`deband_test.go:66`) calls private `renderAV`; this is the production frame-lease completion/cancellation path, not simply `gpu.RenderAVFrame`. Extract it and its wait policy first. |
| `TestDrawPictureClears`, `TestDrawPictureClampsTunedHorizontalSigma`, `TestPALTubeResamplesNTSCFrame`, `TestDVDTubeLetterboxIsBlack`, `TestDVDTubeBarsArePQZero`, `TestRotationPicture`, `TestPictureTexturesSkipUnusedNative` | 7 | Exercise the private picture setup, allocations and drawing; some inspect intermediate textures. Move after the shared picture implementation exists. |
| `TestRotationScale` | 1 | Already uses only GPU, media and generated media fixtures. It could move to a separate picture-test package now, with its small pixel-comparison helpers. Its measured 1.97 seconds would leave the 288.73-second problem intact. No move made under the task's stop-and-propose instruction for the main extraction. |
| `TestGoldenRenders` | 1 | `goldenPictures` (`golden_render_test.go:273`) constructs a real `renderLoop`, calls `init`/`useVariant`, and supplies real picture slots; the test calls the real refresh/brightness path. Keep in player, preserving this integration proof and its tables. |
| `TestNativeRunSteady`, `TestNativeRunFeedback`, `TestNativeRunSeekAndLoad` | 3 | Actual render loop, scripted display feedback, worker ownership and seek/load coordination. Keep in player. |
| `TestPictureWorkerReportsNaturalEOF`, `TestPictureWorkerPausedEOF`, `TestPictureWorkerSeekToEndKeepsAPicture`, `TestPausedSubtitleSwitchRedrawsStill`, `TestPictureWorkerLoad`, `TestPictureWorkerLook` | 6 | Worker lifetime, publication and live changes. Keep in player with existing race coverage. |
| `TestWarmLook` | 1 | Player startup shader warm-up (`native.go:876`), which also builds private look textures. Keep its startup coverage in player. |
| `TestRenderStartupAbortFailureRetainsGPU`, `TestRenderStartupFailuresReleaseGPU`, `TestRenderStartupSuccessKeepsResourcesUntilClose` | 3 | Renderer startup resource ownership and cleanup. Keep in player. |

Outside those 41 rows, the three paced `TestNativeRun…` audio tests also stay
with the player, as do `TestRenderAVMatchesCompatAndHonoursCancel`,
`TestWaitPictureFenceAndCancel`, the optional `TestDVDTubeCost4K` and
`TestTrackSwitchTiming`. They exercise completion deadlines, ownership or player
integration. Preserve their existing race/opt-in policies. The fast
`TestDeflickerRedrawKeepsGain`, plan/layout and deband-reporting tests are not
part of the measured slow GPU group.

## Cache validity is a separate requirement

The installed Go implementation is the primary reference here:
`/usr/lib/go/src/cmd/go/internal/test/test.go`, `computeTestInputsID`,
`hashOpen`, and `hashWriteStat` (lines 2018–2150).

- Go hashes build inputs, including compiled Go/C sources and embedded shaders.
  `beamplay/shaders/embed.go:11` embeds the GLSL and feature files, so shader
  edits already enter a dependent package's build key.
- Runtime Go `os.Getenv`/`LookupEnv` calls enter the test-input log. Keeping
  `BEAMPLAY_NO_GPU`, `PATH`, `TMPDIR` and other read environment values stable
  permits reuse; changing the worker GPU switch must select a different result.
  A cached worker skip is not evidence of a passing GPU comparison.
- Runtime file tracking is **not a general content hash**. For ordinary files
  Go records size, mode and modification time; an opened regular file younger
  than two seconds prevents caching. It ignores runtime opens/stats outside the
  module root. Here that root is `beamplay/`, while `phase0/clips/` is its sibling.
  `phase0Clip`'s Go `os.Stat` therefore does not make clip changes invalidate a
  cached result.
- `media.OpenWithOptions` (`media/media.go:169`) passes the filename directly to
  `C.bp_media_open`. Native FFmpeg opens and native environment reads do not go
  through Go's test-input logger. Stable Phase 0 clips do not themselves prevent
  a cache hit; replacing one can instead leave a stale hit. Generated clips use
  `t.TempDir` and FFmpeg; temporary paths and native file reads need a host
  cache check after a real GPU pass, not only after worker skips.
- Shared libraries, Vulkan drivers, native environment settings and the FFmpeg
  executable's contents are not automatically all represented by those Go
  reads. In particular, a driver's change can otherwise reuse a cached result
  without re-running the golden's GPU/driver header check. Use `-count=1` after
  driver/tool/native-environment changes. After external C libraries change,
  also force rebuilding with `-a` (`go test -a -count=1 …`), as described by
  `go help cache`; bypassing just the test-result cache is insufficient.

A future extraction should explicitly give runtime fixtures a cache dependency
inside `beamplay/`: for example, a deterministic manifest of clip content hashes,
read by Go before decoding and refreshed by the gate before invoking `go test`.
The manifest's directory and contents must be stable between unchanged runs;
writing it on every invocation would defeat reuse. Track native dependency/tool
versions and relevant native environment values there too, or require an
  uncached run whenever those change. Do not claim sound caching from a moved test
whose actual input clips are invisible to the cache.

The existing CPU check deliberately uses `-count=1` for both passes; host Go
checks omit it and can reuse results. A modification-time-only `touch` of a Go
file is not a meaningful invalidation test: build inputs are content-based.
Check both a touch and a real control-loop source change, then restore the file.

## Worker cache evidence

With `scripts/env.sh` sourced, the same command was run five times:

```sh
BEAMPLAY_NO_GPU=1 go test ./internal/player ./internal/gpu \
  -run '^Test(DeflickerHugeCaption|DebandTilesAreLibplacebosDeband)$'
```

| State | Player | GPU |
|---|---|---|
| First run | 0.051 s | 0.052 s |
| Identical second run | cached | cached |
| Only `touch internal/player/control_loop.go` | cached | cached |
| Change `seek needs to or by` error text to add `[cache probe]` | 0.097 s | cached |
| Restore the original source bytes | cached | cached |

Both selected tests skip through `BEAMPLAY_NO_GPU`; this measures cache keys,
not rendered pictures or savings from an extraction. The control-loop bytes
and original timestamps were restored in a `finally` block. There is no new
independent picture package to demonstrate in this review.

A separate scratch module also reproduced the external-file problem using
Go calls alone, so it does not depend on FFmpeg or GPU availability. Its test
does `os.Stat("../clips/input.txt")`, then `os.ReadFile` of that same path,
and asserts that the contents are `"before\n"`. The file is a sibling of the
module, matching the Phase 0 layout. With the fixture timestamp aged ten seconds:

| Operation | Result |
|---|---|
| First `go test ./...` | pass, 0.004 s |
| Second identical run | cached pass |
| Replace the fixture with `"after and a different size\n"`, age timestamp, repeat | **cached pass** |
| `go test -count=1 ./...` | expected failure: `changed input: "after and a different size\n"` |

The scratch failure is intentional evidence of a stale cache result; the repo
suite passed. The local reproduction script and output are not distributed. The worker CPU gate passed in 125 seconds,
including initial fixture generation and cold build: 2,040 leaf tests ran plain
and 2,002 under race, with the documented resource/numerical skips.

## Smallest useful follow-up

Extract one production package, tentatively `internal/picture`, below player.
It should own picture textures, the single-frame draw, deflicker history and
the cancellable decoder-frame lease wait. Reuse `plan.PictureSetup`; accept
field/halo textures and tuning values without importing `player`, `audio` or
`present`. Player keeps scheduling, slot-ring publication, seek/load coordination,
status, resource-owner goroutines and refresh planning. Tests and production
must call the same extracted functions; do not reconstruct a second pipeline.

Move the 26 drawing/numerical tests identified above, plus `TestRotationScale`,
only once that boundary is real. Keep all their assertions, paths, subtests and
plain-pass coverage, and retain integration tests and fingerprints in player.
This is more than a test-file relocation and should be reviewed as production
picture-path work. No change to defaults or safety rules is proposed.

Host validation commands before and after that follow-up, from `beamplay/`
with `scripts/env.sh` sourced and fixtures already generated:

```sh
unset BEAMPLAY_NO_GPU
/usr/bin/time -p go test -count=1 -json ./internal/player > /tmp/player-before.jsonl
# After extraction, capture both packages, including all moved tests:
/usr/bin/time -p go test -count=1 -json ./internal/player ./internal/picture > /tmp/player-picture-after.jsonl

# Measure real cached picture results, including the normal race policy:
/usr/bin/time -p go test ./internal/picture
/usr/bin/time -p go test ./internal/picture
/usr/bin/time -p go test -race ./internal/picture
/usr/bin/time -p go test -race ./internal/picture
# Repeat after a real control-loop edit, then a shared picture/shader edit.
# Only the latter should invalidate the picture result. Also replace a clip
# and refresh its manifest: that must invalidate it too.

go test -count=1 ./internal/player -run '^TestGoldenRenders$'
BEAMPLAY_GOLDEN_FULL=1 go test -count=1 ./internal/player -run '^TestGoldenRenders$'
go test -count=1 ./internal/gpu -run '^TestFlashShapeGolden$'
```

Use the unchanged full gate once before merge. Separate uncached durations from
cached reuse, use the same host and fixture/native-dependency state, and reserve
the host slot for these GPU runs. No GPU runs are needed to validate this
documentation-only review.
