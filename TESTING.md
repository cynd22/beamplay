# Testing

Start with [automated tests](#automated-coordinate-machine-load-first)
or [checks for a change](#checks-for-a-change). For playback problems,
try [existing timing logs](#misses-from-ordinary-timing-logs) first.

**Playback can start flashing without a keypress, including from the library.**
For every on-screen command below, follow [Display runs](AGENTS.md#display-runs).
Show nothing unless the person watching has agreed to that run.

## Automated (coordinate machine load first)

For [listed prose-only changes](#checks-for-a-change), use the scoped check.
Otherwise the worker who edits a change runs the quick check and the host
who merges runs the full check once on a machine with the GPU.

Offscreen checks still occupy the CPU and GPU. Follow the one-heavy-job rule
in [AGENTS.md](AGENTS.md), and any task-specific read/write-only restriction.

```sh
cd beamplay && . ./scripts/env.sh
sh scripts/check.sh --cpu-only    # build, vet, GPU-free Go + race suite
go test ./internal/gpu            # offscreen GPU: shader vs CPU references, energy, ceiling
```

For the offscreen Qt suite, build a fresh player from `beamplay/` with
`go build -o beamplay ./cmd/beamplay` so the CLI tests use your change.
Choose one command below. The gate uses three isolated processes, about
75 s on an idle host.

```sh
python3 -I tools/ui_suite.py              # --shards N, or name modules: test_bar test_source
cd ui && python3 -I -m unittest discover -s tests -t tests   # one process, about 3.5 min
```

- Two tiers: the worker `--cpu-only` check takes about one minute with warm
  build caches; the host `--full` gate takes about five and a half minutes
  (336 s median of eight runs; 632 s one process at a time, both measured
  on 2026-11-25). Cold builds, fixture
  generation and machine load take longer. Run the host gate once before
  merge, not alongside playback.
- How `--full` spends its time, in two stages
  (measurements (not published)):
  1. **busy:** every package except the quiet ones, plain and race side by
     side, with `internal/picture`'s slowest tests in a second process
     (`PICTURE_SPLIT` in `check.sh`: skipped in one process, run in the
     other, so every picture test runs once), and the interface suite as
     three processes (`tools/ui_suite.py`: each has its own home, temporary,
     XDG and runtime folders and dead-end session bus; the run fails unless
     every process exits 0 and every loaded test finishes);
  2. **quiet:** the packages listed in `internal/testenv/quiet_packages.txt`
     (player, audio, kmshost: they run real time), plain and race side by side with nothing GPU-heavy beside them,
     plus every test elsewhere that calls `testenv.QuietMachine(t)`.
  **A test that waits on wall time** (a deadline, timeout, sleep, ticker or
  elapsed-time comparison) outside those packages must call
  `testenv.QuietMachine(t)` first; `TestWallTimeTestsAreMarked` in
  `internal/testenv` fails otherwise (or list it in that test's `busyOK` with
  the reason it is safe under load). In the busy stage the gate sets
  `BEAMPLAY_QUIET_LATER=1`, so marked tests skip themselves;
  `tools/quiet_tests.py` reads those skips from the busy logs, reruns them in
  the quiet stage and fails the gate if any did not run. Outside the gate the
  mark does nothing. A new timing-heavy package goes in `quiet_packages.txt`.
  Every process's exit status is checked and printed (`stage ...` lines).
  Running everything at once was faster (about 265 s) but timing tests
  failed in three of eight such runs, so it is not done.
  `BEAMPLAY_CHECK_KEEP=DIR` keeps the raw logs (Go JSON, shard logs, test ids).
- Beam/timing maths: `internal/beamref` (CPU reference), `internal/clock`
  (exact rationals, planner, slew), `internal/player/plan` (cadence selection,
  tube geometry and picture settings), `internal/player` (`FrameTarget`, model).
- Planning alone: `go test ./internal/player/plan` and
  `go test -race ./internal/player/plan`. These need no cgo, decoder, GPU or
  display; Go caches them independently of changes to the native player.
  Fifteen moved tests and a 440-case baseline recorded before the move pin
  the planning results and exact `event=plan` lines, including 239.998 Hz
  and unusual source rates. Decoder/worker integration checks stay in
  `internal/player`; rendered-picture numerical tests live in `internal/picture`.
  Run both after changing the planning adapter.
- Picture filters: with `scripts/env.sh` sourced, run
  `python3 -I scripts/picture-test-inputs.py` then `go test ./internal/picture`
  (and `go test -race ./internal/picture`). This tests the same single-frame
  draw the player calls; control-loop-only edits no longer rebuild these tests.
  Whole-picture fingerprints, startup, fake-display and worker-lifetime tests
  stay in player. Rotation's subtitle startup/live-switch integration stays
  there too; independent rotation drawing is in picture.
- Refresh the picture input manifest before trusting cached picture results.
  Go cannot track native FFmpeg reads or clips outside the module; the script
  hashes the local clip files and records FFmpeg/library versions, Vulkan
  driver bytes and native environment overrides. `TestPictureTestInputs` reads that
  stable manifest inside the module during test execution; the gate refreshes it automatically.
  Picture test fixtures use a test-only temporary directory outside the module,
  so cleanup does not make the Go build-work directory an ever-changing input.
  An unchanged manifest is not rewritten. Missing clips still fail their tests.
  After native C library changes run `go test -a -count=1` for both packages;
  after GPU/hardware changes or other unrecorded native inputs use `-count=1`.
  Calling `go test` without refreshing the manifest cannot detect external
  clip/tool/driver changes. The full gate remains explicitly uncached.
- GPU tests compare the real shaders against the CPU reference on the RX
  9060 XT with Vulkan validation; any new shader knob gets one.
- `check.sh` regenerates the synthetic clips in `phase0/clips/` if missing
  and fails on any tracked `.go` file `gofmt` would change.
  Direct player tests fail before starting a GPU or worker if a required
  Phase 0 clip is missing, naming its path and the generation command:
  `sh ../tools/phase0/make_patterns.sh ../phase0/clips` from `beamplay/`.
- All tiers check the three formatted native C files with clang-format 23
  (`--dry-run --Werror`); a missing or different major version warns and skips
  that format check. The searchable-string check always runs, preserving its
  one required TTY Escape-plus-b exception. Run just these checks with
  `cd beamplay && sh scripts/check-c-format.sh`.
- `sh scripts/check.sh --full` is the pre-merge entry point: formatting,
  build, vet, all Go tests and race checks (including offscreen GPU), and
  the offscreen UI suite with a freshly built player for its CLI tests.
  The one exception is a change made only of prose (below, "Checks for a
  change"): `--changed` runs its documentation checks and that is enough.
  With no arguments the script runs the preflight and Go checks (including
  offscreen GPU tests) and skips the UI suite. Both Go passes use
  `-count=1` because native libraries and external clips
  can change without invalidating Go's test-result cache.
- The worker check `sh scripts/check.sh --cpu-only` sets
  `BEAMPLAY_NO_GPU=1` and runs all
  Go packages plain and with race, skipping device and local-socket tests
  through `internal/testenv`. Native build libraries, FFmpeg and synthetic
  clips are still needed. Missing CPU fixtures are generated on the first run;
  cold compilation and fixture generation can take longer than the warm check.
  Its summary counts leaf tests/subtests (parent containers excluded), with
  GPU and local-socket skip counts per pass and total elapsed seconds.
- Console service checks run the install/remove scripts on a temporary root
  with a simulated seat. Run them alone with
  `python3 -I beamplay/system/test_console_service.py -v`. The rule is
  evaluated offline when Node is available. Unit verification needs a host
  where `systemd-analyze` can create its internal sockets. The Go host tests
  model a Plasma sender with no login of its own, decode logind signals and
  send SIGTERM to a helper with a real child and a simulated console. The
  host socket test checks the kernel-provided peer process descriptor.
- CPU mode runs no UI tests: the Qt suite depends on local sockets, private
  D-Bus services and host integration, takes several minutes, and belongs in
  `--full`. Local-socket Go tests likewise stay in the host plain/race passes.
- Deterministic numerical picture comparisons and synchronous audio drift
  simulations skip only under race through `testenv.SkipNumericRace`; the
  plain host pass still runs them unchanged. Goroutine ownership, render loops,
  picture workers/slot rings, audio owner/restart and socket tests retain their
  existing race coverage, including the three deliberately paced race skips.
  The helper is checked in both builds so it cannot skip a plain test.
- Without the explicit switch, GPU construction errors are hard failures.
  Both host modes (no arguments or `--full`) clear `BEAMPLAY_NO_GPU` so an
  inherited worker environment cannot quietly reduce the host gate.
- `sh beamplay/scripts/install-hooks.sh` from the repo root opts in to a
  pre-push `--cpu-only` check. It preserves existing hooks; linked worktrees
  share the installed hook. It does not replace the full pre-merge run.
- Audio and player packages force `SDL_AUDIO_DRIVER=dummy` in their
  test-only `TestMain`, including direct or filtered `go test` runs.
  `scripts/env.sh` leaves runtime audio alone.
- The UI tests (anything importing `tests/helpers.py`, the `render_*.py`
  scripts too) send Qt's warnings to their own stderr instead of the journal,
  enable Python crash stacks and set their own core-size limit to zero, and
  at exit delete the QML windows before the objects they bind to
  (`app.close_engine`). A
  `Cannot read property 'x' of null` in the output is therefore a real
  ordering bug, not shutdown noise. `test_qml_teardown.py` checks
  stderr through child-process exit and checks that unexpected Qt warnings
  remain visible. A zero core-size limit does not prevent a piped core
  handler such as systemd-coredump from logging a crash; no test changes
  the user's core handler or journal settings.
- The fake player's `FAKE_MODE=crash` returns code 3; notification cleanup
  tests use SIGKILL; the Go host's `TestHostChildCrashes` supplies a fake exit
  code of 139. None deliberately generates a core dump. If a new test needs
  a core-generating signal, disable cores in that child only. Unexpected
  native crashes are failures to investigate, not warnings to filter out.

The dated [test-time audit](reviews/2026-11-13-test-time.md) measured the
suite before the worker exclusions and race-policy changes; its old timings
are evidence for that work, not the current worker budget. The
[picture-test cache review](reviews/2026-11-13-picture-test-cache.md) proposes
a separate cache; it is not implemented. The host gate remains uncached.

## Checks for a change

Use `sh scripts/check.sh --changed [<base>]` from `beamplay/` while editing
or reviewing a feature. The base defaults to `master`, or `main` where there is no `master`; selection uses its
merge base with HEAD, including committed, staged, unstaged and untracked
files. Renames check both old and new owners. An invalid base or a failed
map stops the command rather than reporting success.

Add `--cpu-only` for a worker without GPU or local sockets:

```sh
sh scripts/check.sh --changed --cpu-only
sh scripts/check.sh --cpu-only --changed main
sh scripts/check.sh --changed HEAD --cpu-only  # only the working-tree changes
```

The command prints file-to-test reasons before running, then the omitted
packages/modules and total elapsed seconds. It builds and vets selected Go
packages and runs their tests plain and under race, uncached. It keeps the
usual dependency preflight, fixture refresh and format checks when Go is
selected. Selector regressions always run (`python3 -I tools/test_scoped_check.py`
also runs them alone without a GPU). This is a scoped check, even when it
falls back to all packages; it never substitutes for `--full` before merge,
except on the prose fast path below.

Selection follows these rules:

- Go files, native inputs and package test data select their package and
  all transitive dependents, including test imports from `go list -deps -json`.
- Embedded shader/feature inputs select `shaders`, their file readers in
  CRT/calibration and the GPU/picture/player render tests, plus dependents.
  Presets/config examples select config, planning, picture and player readers
  plus dependents and the interface suite. The source links are recorded in
  `tools/scoped_check.py`; update them when adding tests that read files by path.
- Python changes select test modules through a static, transitive import scan,
  including test-to-test imports and known source-reading protocol guards.
  Shared test helpers and protocol boundaries select the whole interface suite.
  QML/data changes and Python modules with no known consumers also select the
  whole interface suite: runtime loading cannot be safely isolated by imports.
  Config and Go protocol changes select the interface suite too.
- **Prose-only changes take a fast path**, decided before the Go import graph
  loads (so it works where modules or native libraries are missing): when
  every changed file is Markdown on the prose list (`PROSE_GLOBS` in
  `tools/scoped_check.py`, including Markdown at the repository root except
  `CHANGELOG.md`, which a test reads,
  guides under `docs/`, reviews under `reviews/`, `beamplay/README.md`, `beamplay/ui/README.md`,
  `beamplay/ui/PROTOCOL.md`, `beamplay/internal/player/control/README.md`),
  the check runs the selector regressions and `doc_checks()` in
  `tools/scoped_check.py` and nothing else. Both this function and the
  regular check run `python3 -I tools/test_docs_map.py` from `beamplay/`
  for public page reachability, links and headings. Outside dated reviews
  the function also checks cited source line ranges. It cannot tell whether
  a line still contains the right function.
  The [install guide](docs/install.md) has a separate
  dependency list test and is excluded from the fast path. Generated
  documents (`docs/settings.md`, `docs/features.md`,
  `docs/shader-features.md`), anything under `testdata/`, `presets/` (tests
  hash every file there) and `shaders/` are not on the list.
  `test_scoped_check.py` fails if any code file names a listed file in a
  string literal or embeds Markdown, so a new reader cannot slip past it. A
  prose-only change needs no `--full` before merge; anything else still does.
  Measured: about 1 s.
- Generated document edits select just the settings/feature document
  freshness tests. Any change that includes Markdown also runs `doc_checks()`.
- Module files, scripts, tools and unmapped inputs fall back to all Go packages
  and interface tests. `--cpu-only` still excludes GPU-device/socket Go tests
  and all interface tests, and reports those omissions explicitly.

Keep using the complete `--cpu-only` worker check before reporting and the
complete `--full` host gate once before merge (a prose-only change excepted).
A non-CPU scoped run may include long GPU work or the whole interface suite;
ask the person using the machine first, as [AGENTS.md](AGENTS.md#build-and-test) says.
None of these checks opens a display window.

## Optional native memory checks

Run `cd beamplay && sh scripts/check.sh --sanitize` for address (ASan),
undefined-behaviour (UBSan) and leak checks of the cgo code. This opt-in
mode is separate from `--full`; it runs no UI and opens no window. It uses
the usual dependency/format preflight and synthetic fixture generation,
then all Go packages with `go test -asan -p 1 -count=1`, UBSan native
compiler/linker flags and a 20-minute per-package timeout. Debug symbols
are retained so native reports name functions and source lines.

A warm run takes about four minutes on this machine; cold compilation and
missing fixtures take longer. GPU-device and local-socket tests use the
same explicit exclusions as `--cpu-only`. Allocation-count tests and the
long synchronous audio drift/timeline simulations explicitly skip through
`testenv.SkipUnderSanitizer(t, reason)`: instrumentation changes allocation
counts and makes the simulations prohibitively slow. The ordinary CPU
plain pass still covers them. The summary prints every skipped test with
its reason, leaf-test counts and elapsed time. Ordinary child-process
tests inherit the checker environment; the subtitle fault-injection child
preloads ASan before its FFmpeg interposition library.

Leak checking stays enabled. `beamplay/scripts/lsan.supp` suppresses only
Fontconfig's system-library font-cache leaks; project-owned leaks still
fail. Address/undefined-behaviour reports stop the affected process and
print their trace. The summary also fails on a checker report captured by
a test that otherwise expected its child to fail. System libraries are
not rebuilt with instrumentation, so this is coverage of our compiled
code, not a check of every instruction in FFmpeg or the graphics driver.

LeakSanitizer needs permission to inspect process threads. A sandbox that
blocks this may report “LeakSanitizer has encountered a fatal error”; run
the same command on the host with those permissions rather than disabling
leak checking. This is a tooling failure, not evidence of a memory bug.

## Optional GPU cost measurements

The spot/halo, damper/SVM and DVD tube cost tests only print timings; normal
checks skip them. To measure them on an otherwise idle machine, from `beamplay/`
with `scripts/env.sh` sourced:

```sh
BEAMPLAY_COST_TESTS=1 go test -count=1 -v ./internal/gpu -run '^(TestSpotAndHaloCost4K|TestDamperSVMCost4K)$'
BEAMPLAY_COST_TESTS=1 go test -count=1 -v ./internal/player -run '^TestDVDTubeCost4K$'
```

If the synthetic clips are missing, run `sh ../tools/phase0/make_patterns.sh
../phase0/clips` first. These measurements have no timing budget: shared-machine
load makes wall times too noisy to assert. `-short` still skips them even with
the environment variable set. `TestDebandTileCost` always runs and logs its
figures, but its 0.4 ms per-tile bound is enforced only with
`BEAMPLAY_COST_BOUNDS=1`: the GPU is shared with the desktop, and the bound
failed full checks at random when anything else was drawing. Run it that way
on an idle machine when deband tiling changes.

Per-refresh CPU benchmarks and shader-specialization/black-bar experiments:

```sh
go test ./internal/gpu -run '^$' -bench 'Benchmark(TextureRebind|RefreshSetup)$' -benchtime=1s
go test ./internal/present -run '^$' -bench '^BenchmarkNativeBeginBoundary$' -benchtime=1s
go test ./internal/player -run '^$' -bench '^BenchmarkPresentHiddenOverlay$' -benchtime=1s
BEAMPLAY_COST_TESTS=1 go test ./internal/gpu -run '^TestRefreshBarsCost4K$' -count=1 -v
BEAMPLAY_COST_TESTS=1 go test ./internal/gpu -run '^TestDefaultSpecializationExperiment$/^production$' -count=1 -v
BEAMPLAY_COST_TESTS=1 go test ./internal/gpu -run '^TestCommonBeam(CPU|Warmup)Cost$' -count=1 -v
BEAMPLAY_COST_TESTS=1 go test ./internal/gpu -run '^TestBeamPass(CPUCost|WarmupCost)$' -count=1 -v
BEAMPLAY_COST_TESTS=1 BEAMPLAY_COST_ORIGINAL_WARM=1 go test ./internal/gpu -run '^TestBeamWarmOnlyRequestedCost$' -count=1 -v
BEAMPLAY_COST_TESTS=1 BEAMPLAY_COST_TARGET=rgb10a2 BEAMPLAY_COST_SCANLINES=1 go test -tags perfprobe ./internal/gpu -run '^TestBeamPassGPUCost$' -count=1 -v
```

Only the native-boundary benchmark needs no GPU: it returns through a closed
display fixture before acquiring an image. Its remaining allocations build
the error, not a successful frame. The tiny-target GPU/player benchmarks
measure dispatch setup, including render-thread CPU time, rather than 4K
pixel throughput. The generic-shader black-bar experiment stays measurement-only;
production uses the validated exit in specialized encoded programs. The
experiment prints five interleaved pairs with wall time and GPU timer medians on
float16 4K targets. Compare before/after binaries in at least five alternating
pairs; see the speed-up log (not published) for results and limits. The specialization
experiment compares the production selection against a generic borrowed context
on the same GPU. Drop its `/^production$` subtest filter to also measure
hand-specialized branches, grille constants and numeric light constants. The
numeric variant changes output and is never used by the player. The CPU and
warmup tests separately report render-thread cost, allocations and startup
compilation overhead (20 branch-only versus 30 including the exact
default grille, with both counter modes). Normal native startup now needs
only 15 uncounted combinations; `TestBeamWarmOnlyRequestedCost` compares
that selection with all 30 or, with `BEAMPLAY_COST_ORIGINAL_WARM=1`, the
original generic ten-program setup. Use `/^production-grille$` to measure
that incremental grille selection, `/^production-bars$` for encoded bars,
and `/^production-halo$` for impossible halo flashes.

For output precision like the native swapchain, add `-tags perfprobe` and
`BEAMPLAY_COST_TARGET=rgb10a2`. Add `BEAMPLAY_COST_SCANLINES=1` to prepare
scanlined, diffused fields with ring/spill halo before timing. These are
offscreen targets; the tests do not open a window. `BEAMPLAY_COST_NO_BARS=1`
fills the full output width for a no-bars control, and
`BEAMPLAY_COST_HISTORY=shared` selects a single history pattern.
`TestBeamPassCPUCost` and
`TestBeamPassGPUCost` compare the compiled pass against `pl_dispatch` using
the same shader. The warmup counterpart runs once per invocation so saved
before/after binaries can be alternated without mixing cold and warm work.

The `TestBeamPassHostProfile` probe (`-tags perfprobe`, `BEAMPLAY_COST_TESTS=1`)
attributes cached-pass recording and flush wall time on tiny and paced 4K
targets. It adds clock reads only in the tagged build.

The optional object-lock probe measures the real render/picture threads at
transitions, with paced offscreen feedback and no Submit readback:

```sh
BEAMPLAY_COST_TESTS=1 go test -tags perfprobe ./internal/player -run '^TestRefreshHoldCost$' -count=5 -v -timeout 2m
```

Use `BEAMPLAY_HOLD_DUMP=DIR` with `-count=1` to save all wait/hold samples as
TSV. The report includes wall-clock percentiles, maxima and counts over the
4.17 ms refresh interval. Its `span/` rows are portions of the picture-render
hold, not extra acquisitions. Normal builds omit the probe entirely. The
fixture cannot measure native swapchain or Wayland/KMS feedback-lock waits.

### Offscreen 4K timing soak

From `beamplay/` with `scripts/env.sh` sourced, run the production SD 480
picture and beam paths at paced 240 Hz and 480 Hz:

```sh
BEAMPLAY_COST_TESTS=1 go test -count=1 -timeout=5m -v ./internal/player -run '^TestDVDTubeSoak4K$'
```

The test uses the synthetic scrolling clip and defaults to one minute per
rate. Add `-short` for three seconds per rate, or set
`BEAMPLAY_SOAK_DURATION` to a duration from 1 s to 1 h. The test logs the
starting machine load, whether its render-priority request succeeded, and
completion times measured from the scheduled tick and from actual wake-up.
It drains the whole GPU device each refresh. The one- and three-period
overruns describe this workload. The test has no display or audio device
and cannot measure physical missed refreshes.
[Measured results](reviews/2026-11-25-window-vs-direct-timing-slack.md)

## Whole-picture goldens (offscreen)

For the separate shader fixtures, read about
[token and feature checks](beamplay/internal/crt/testdata/README.md) and
[the recorded flash shapes](beamplay/internal/gpu/testdata/flash-shapes.md).

From `beamplay/`, with `scripts/env.sh` sourced:

```sh
go test ./internal/player -run '^TestGoldenRenders$' -count=1
BEAMPLAY_GOLDEN_FULL=1 go test ./internal/player -run '^TestGoldenRenders$' -count=1
```

The default tier pins six looks (SD/PAL/WEGA 480/576, Comfort SD and HD
everything), rendering twice to prove repeatability (~11 s on this machine).
The full tier covers the 47 recorded look presets (~44 s). The SD 480 QD-OLED
preset has separate emitter readback tests. Run the full tier before
and after every shader reorganisation step. Both use the real preset, picture
and brightness-budget path at 768 × 576, two generated 4:3 charts with three
distinct history fields, beam off, all phases of 2, 5/2 and 12/5, and 16 fixed
phases of 2001/1000 spanning the repeat and hand-offs. The test comment documents
inputs, phase selection and nearest-10-bit conversion of float PQ readback.
It pins every RGBA code value for those cases; it does not cover every
resolution, source encoding or phase of the long repeat.

Tables in `internal/player/testdata/golden-renders-*.sha256` identify the
AMD GPU and RADV driver. Prefix either command with
`BEAMPLAY_UPDATE_GOLDEN=1` to replace that tier's table; update both tiers
when regenerating. Updating is legitimate for an approved picture/input
change, or a GPU/driver change baselined on **`main` before** the shader
change under test. Never update to hide a reorganisation's pixel changes.

For exact difference counts, use fresh dump directories: run the full
command on `main` with `BEAMPLAY_GOLDEN_DUMP=/tmp/bp-golden-master`, then
on the branch with `BEAMPLAY_GOLDEN_DUMP=/tmp/bp-golden-branch` (a hash
failure still writes its dump). Compare from `beamplay/`:

```sh
go run ./tools/golden-compare /tmp/bp-golden-master /tmp/bp-golden-branch
```

The helper reports differing component counts and largest code difference
per case, and missing cases. Exit status is 0 for identical, 1 for changed
or missing, 2 for invalid input. Dumps are gzip-compressed little-endian
uint16 RGBA codes; keep them local. Dumping/comparing adds disk and CPU time.

## Real render-loop coverage

`go test ./internal/player -run '^TestNativeRun'` uses offscreen GPU images
and scripted `present.Display` feedback to exercise the real render loop,
picture worker, seek/load, missed-refresh handling, beam gates, brightness
ceiling and Esc retirement. It covers Wayland- and KMS-shaped feedback;
it does not emulate native window/terminal hooks, real input or scanout.
`go test ./internal/present -run TestDisplayDispatch` checks that the
interface calls allocate no Go objects.

Editable `beamplay/shaders/*.glsl` and `*.feature` metadata own picture-feature
descriptions and named shader values; `beamplay/internal/crt/features.go`
exposes that embedded table. `beamplay/internal/config/keys.go` owns settings
metadata. Regenerate derived files with
`(cd beamplay && go generate ./internal/crt ./internal/config)`; their package
tests check generated files for staleness. Whole
picture fingerprints above and independent references in `internal/beamref`
check numerical behaviour; they do not prove display comfort or sound sync.

### Even motion

A steady refresh clock can hide uneven motion. When playback ends the player
prints one line saying how many beam sweeps each source picture stayed up:

```text
event=picture_cadence planned=4 pictures=598 uneven=1 sweeps_4=597 sweeps_5=1 interrupted=1 skipped=0 mean_late_ms=3.22
```

`uneven` should be zero, or one or two from start-up. The line covers the whole
run: after a change of file or look with another plan it says `planned=mixed`, and
only `uneven` is meaningful. The picture on screen at the end is not counted.
`interrupted` counts pictures with a missed sweep or a pause inside them.
`mean_late_ms` is media time from a picture's timestamp to its first sweep.
Pulldown and variable frame rates are not counted. To measure a rate offscreen:
`BEAMPLAY_CADENCE=25/1@239.998 go test ./internal/player -run TestMeasurePictureCadence -v`.

## A/V drift from normal player logs

From the repo root (Python stdlib only):

```sh
python3 -I tools/test_av_drift.py
python3 -I tools/av_drift.py ~/.local/state/beamplay/logs/player-*.log
```

Player stderr includes JSON `event=av_sync` records every 30 seconds while
audio is playing (about 240 extra lines for two hours), plus boundaries at
seek/load, pause/resume, audio track/device/offset changes and unavailable
audio. Each records `wall_utc`, monotonic `elapsed_s`, `media_s`, `offset_s`,
device, beam state and segment. `valid=false` marks a boundary with no usable
offset; paused/stale/error/EOF samples are excluded. `offset_s` is video minus
estimated audible audio, including the configured device offset; it is a
queue-based estimate, not an acoustic measurement. Rows also carry the
drift correction: `ratio`, `rate_correction_ppm` and `drift_error_s` (the
offset change since the anchor that it is working off). Whole-Hz truncation
in SDL was the main measured slow-drift cause;
nearest-Hz requests reduce that bias. With correction on, a session's slope
should approach 0 ms/h. Restart alignment separately prepares sound
while paused and trims it to a fresh clock before resuming; listen after
seeks as well as measuring drift over a film.

The tool prints each segment's drift and a per-session least-squares slope
in **ms per wall-clock hour**, with a separate intercept per segment so seeks
and pauses cannot look like drift. Positive means video gains on audio.
Segments with fewer than two samples report `n/a`; the session fit uses only
segments with enough samples. Older logs cannot provide this measurement.

## Misses from ordinary timing logs

From the repo root (Python stdlib only; tests use temporary synthetic logs):

```sh
python3 -I beamplay/tools/test_misses_per_min.py
python3 -I beamplay/tools/misses_per_min.py
python3 -I beamplay/tools/misses_per_min.py --since 2026-11-10 --until 2026-11-12 --json beamplay/logs/
```

The default folder is `$XDG_STATE_HOME/beamplay/logs` (normally
`~/.local/state/beamplay/logs`). Accepts folders or individual files; folders
select `timing-*.jsonl` (window) and `kms-*.jsonl` (direct). Direct feedback
is sampled after present completion and can invent or hide a miss; these
figures count detected misses, not an independent scanout measurement
([direct-mode limits](docs/kms.md#how-the-code-does-it)). Dates include
both endpoints, using the local session-start timestamp in the filename.
Files stream in two passes. Rows and totals give **beam-on minutes, pauses
included**, raw missed refreshes/min and episodes/min. The A/B tool's 100 ms
episode rule groups increments: one missed refresh is a single, two or more
are a burst. Only present rows advance the cumulative counter. Beam-off
startup, intervening beam-off stretches, and the final beam-off tail or
post-hide shutdown misses are separate; there is no fixed 10-second cut.

New `display_state` rows carry `Paused` and `StateTimestampNS` on state
changes only, so pause-excluded active minutes and paused misses use the
presentation clock. Older logs use a unique companion in the same folder:
first an absolute `--timing-log` path in a `player-*.log` argv header;
otherwise exact `NAME.stderr`, `NAME.log`, or `player-SUFFIX.log` for
`timing-SUFFIX.jsonl`. Conflicting/relative argv paths are not filename
fallbacks. Multiple matches at either priority are ambiguous: no companion
is chosen. Missing/ambiguous/unusable companions show **pause data: none**.

Companion `av_sync` pause transitions align the first `reason=start` sample
to the first present. All dependent figures are labelled **estimated**,
including mixed totals and JSON `*_estimated` flags. The unknown offset is
the initial rendering/warmup delay (potentially seconds); old logs cannot
bound it. Native pause data takes precedence. Missing native coverage or
dropped native log rows makes pause figures unavailable. Totals with any
session lacking full pause data show active/paused figures as `n/a` (`null`
in JSON). Misses use their increment row's timestamp; batched/dropped rows
cannot locate every missed refresh within an interval more precisely.

New window logs record `window_focus` and `window_fullscreen` changes with
wall time and a `Window.monotonic_ns` timestamp. The extra column counts
beam-on missed refreshes within one second before or after either change,
once even when the intervals overlap. It is a subset of the existing total,
not a claim that switching windows caused the miss. Older logs without these
events, or logs with dropped rows/events, show `n/a` (`null` in JSON).

Native playback now keeps beam readiness false until one steady second of
hardware feedback after the first decoded picture, restarting that interval
on a skip, discard, discontinuity or timing loss. This affects both B and
auto-beam. It never enables the beam itself. In new present rows,
`HardwareTimingReady` is the display's rate qualification; `TimingReady` is
the player's readiness including this startup gate. Media time continues
using hardware targets while the gate is closed.

`--auto-beam` also leaves the beam off after missed-present withdrawal until
the viewer presses B; it no longer retries that withdrawal after two seconds.
At audio restarts, SDL first plays silence until queue consumption is observed,
then the existing fresh-clock alignment prepares real PCM. The one-off
`audio_device_warmup work_ms=...` line measures that wait. It is repeated at
restarts only, so a long pause can safely leave the device cold again; the
steady audio stream is untouched.

An optional silent retained-file audio probe compares real track-2 AAC packets
at 0 and 600 seconds with independent sample consumption (no audio device):

```sh
(cd beamplay && . ./scripts/env.sh && BEAMPLAY_START_OFFSET_FILE=/path/to/file.mkv go test ./internal/audio -run TestStartOffsetRetainedAACPackets -v -count=1)
```

## Measure playback timing slack

This deliberately delays frames with the beam on. Get the viewer's
[agreement](AGENTS.md#display-runs) before either run.

The sweep works with single-file `play`. Use the same file and look for
both runs. Pick a moving clip with at least 30 seconds left. From the
directory containing the built player, run this in the desktop session:

```sh
mkdir -p logs
./beamplay play --slack-sweep --auto-beam --fullscreen --output DP-1 --look presets/sd480.toml --timing-log ./logs/slack-window.jsonl FILE
```

From a logged-in text console, run the launcher from the same build:

```sh
./scripts/kms-play.sh --slack-sweep --auto-beam FILE
```

The playback bar can be shown during a single-film sweep. Its rendering is
part of the workload while visible. For a film-only comparison, pass
`--playback-bar=false` to the console launcher and leave the window bar off.

`--slack-sweep-for 5m` (30 s to 1 h; it implies `--slack-sweep`) runs
longer: the whole coarse-then-fine search repeats in cycles of about 27 s
until the time is used, each cycle starting with its own stretch at normal
timing. After a burst of ordinary misses cuts the beam, the sweep waits for
a new cycle before it can re-arm at any queue depth. Use a clip at least
as long as the run. For comparing the two modes, run both with the same
length, for example
`./beamplay play --slack-sweep-for 5m --auto-beam --fullscreen --output DP-1 --look presets/sd480.toml --timing-log ./logs/slack-window-5m.jsonl FILE`
and `./scripts/kms-play.sh --slack-sweep-for 5m --auto-beam FILE`.

### Compare short present queues

The [frame hand-over guide](TIMING.md#frame-hand-over) explains queue
depth and its audio adjustment. From the built player’s directory, use
the same film with at least four minutes left for each run. Run one command
at a time. The beam starts off and arms after timing qualifies. The sweep
deliberately makes flashes near the deadline. At depth 1 the desktop may miss repeatedly even at normal
timing, in which case the beam can stay off. Esc ends a run early.

Desktop session:

```sh
mkdir -p logs
./beamplay play --present-queue 1 --slack-sweep-for 4m --auto-beam --fullscreen --output DP-1 --look presets/sd480.toml --timing-log ./logs/slack-window-q1.jsonl FILE
./beamplay play --present-queue 2 --slack-sweep-for 4m --auto-beam --fullscreen --output DP-1 --look presets/sd480.toml --timing-log ./logs/slack-window-q2.jsonl FILE
```

Text console, from the same build:

```sh
./scripts/kms-play.sh --present-queue 1 --slack-sweep-for 4m --auto-beam --timing-log ./logs/slack-direct-q1.jsonl FILE
./scripts/kms-play.sh --present-queue 2 --slack-sweep-for 4m --auto-beam --timing-log ./logs/slack-direct-q2.jsonl FILE
```

In each log's `slack_sweep` result, check `present_queue`, `beam` and
`normal_timing_missed_refreshes`. For a steady run at 240 Hz,
`normal_lead_ms` should be close to 4.2 or 8.3 respectively. A run with
no steady baseline reports the misses and gives no estimate of spare time.

### Reading the sweep

The beam behaves as in normal playback: it starts off, and `--auto-beam`
(or pressing B) turns it on once timing qualifies. Each run shows a short
notice that it will flash on purpose near the limit, plays for about 30
seconds at 240 Hz, then quits. Esc stops the test early. A refresh that
misses its deadline with the beam on is a visible flash. If the beam is
still off when the notice ends, the notice stays up to 3 seconds longer,
then the run measures with the beam off and says so.

While the sweep is deliberately delaying a block of frames, the misses of
that block (and of the few frames queued right behind it) go to a
separate burst counter so they can be measured with the beam on. Each
time that cut-off would have fired, stderr gets an
`event=slack_sweep_burst_suspended` line and the result counts it. Ordinary
misses still feed the normal burst cut-off, even when the same hardware
poll reports delayed frames. Misses whose feedback is incomplete also
feed the normal cut-off. If a normal-timing burst cuts the beam, stderr
gets `event=slack_sweep_normal_burst`. The sweep can turn the beam back on
through the usual B gate (`event=slack_sweep_beam_rearmed`). Any blocks
measured while the beam was off are marked accordingly. This re-arm
exists only in the measuring mode. The usual brightness ceiling and
media-error beam cut-off apply throughout the sweep.

With `BEAMPLAY_TIMING_LOG=1` the direct launcher saves its timing log as `logs/kms-*.jsonl.gz`. Without a
`--timing-log` argument, the bare player saves to
`logs/slack-window.jsonl` or `logs/slack-direct.jsonl`.

The terminal line and the single `slack_sweep` log event give the mode,
whether the beam was on for every measured block, the refresh period, the
average normal hand-over lead, and the average lead at the largest tested
delay that passed every refresh in at least three blocks. Hand-over is
measured from the driver's present call to the reported scanout.
Subtracting those leads gives the spare time. The line also gives that
largest clean delay and the smallest delay that missed at least once.
Subtract the window run's spare time from the direct run's to compare the
two. With several cycles these figures are given as minimum / median /
maximum over the clean cycles (a cycle is clean when some delay passed all
its repeated blocks), and the log event lists every cycle in `per_cycle`
with its own lead, spare time, largest clean delay, first missed delay and
tested delays. The line ends with the misses at normal timing: refreshes
missed outside the deliberately delayed blocks (baselines, recovery
pauses and zero-delay blocks), their refresh total and the beam cut-offs
they caused. A recovery pause can still reflect delays carried forward
from the preceding block. A run with too little usable feedback reports
no measurement. An early exit reports any completed cycles.

Usable feedback is the same evidence the miss counter uses: a hardware
presentation timestamp with vsync, and the refresh index derived from it.
A compositor window reports no refresh sequence number (MSC 0) and no
verified output, so the sweep does not ask for either.

This measures the current display path and load. Background work can
change the result, and direct mode samples the kernel sequence after
present completion, so a late sample can hide or invent a miss.
[Measured comparison](reviews/2026-11-25-window-vs-direct-timing-slack.md)

## Watched runs

After [agreeing the run with the viewer](AGENTS.md#display-runs),
keep it short and read the timing log straight afterwards.

```sh
./beamplay play --config presets/hd.toml --no-audio --timing-log ./logs/NAME.jsonl FILE
```

The log has one row per present (beam state, plan, missed vblanks, latency).
For UI-launched sessions, `BEAMPLAY_TIMING_LOG=1` writes `timing-*.jsonl.gz` (`=plain`: `.jsonl`, for `tools/miss_watch.py`)
alongside the normal player logs. At player start and exit the UI prunes
oldest timing files to 20 files and 8 GiB; the running file is protected and
may exceed the cap until exit. Copy evidence elsewhere to keep it longer.
This retention does not apply to explicit CLI `--timing-log` paths above.
The target is one present per refresh (about 239.998/s on this panel), no
steady-state misses and a beam that stays on until B or Esc. Startup and
shutdown are counted separately by the miss-rate tool; a short clean run
does not establish a long-session miss rate.

Environment A/Bs (KWin or PowerDevil variables in `~/.config/environment.d/`):
with `Linger=yes` a change applies only after a reboot, so check KWin's
"environment variables" journal line before trusting the result.

Timing diagnostics on stderr: `event=beam_blocked` reports a feedback failure
when it first blocks the beam; `event=timing_blocked` reports a clock's restart-only refusal, including
a zero feedback refresh interval. The beam-off reason carries the refusal;
both refusals require restarting the player, including after an in-place
file load. Loading media keeps the native display and its failed feedback
state; it cannot establish recovery from a connection or presentation failure.
These logs do not change when a block latches or clears.

Tools that worked well:
- **Flat grey clips** (`phase0/clips/grey_flat_{40,90,160}.mkv`, made with
  ffmpeg's `color` source) to isolate brightness-dependent artefacts.
- **Phone long exposure** (≥ 1/15 s) of a paused frame can reveal a steady
  light error. A clean photo cannot rule out refresh-dependent panel effects
  or explain a line visible only to the eye; the seam cause is unestablished.
- **`pattern t4m`** forced-choice match (← / → brighter, Space same) for
  pulsed-vs-steady linearity; writes a JSON result. Needs the display
  values as flags (example in `beamplay/README.md`).
- **Decay calibration** (`pattern ... decay`) compares dim fields, pans
  and a silent clip at 96/120 Hz; [commands and limits](docs/decay-calibration.md).
- **Telecine detector** (`beamplay/tools/telecine_scan.py`) samples cadence
  without playback; [usage](beamplay/README.md#telecine-scan). It still uses
  FFmpeg/CPU and needs an idle-machine slot for a large survey.

The [real-source clip manifest](testclips/MANIFEST.md) describes the
local fixtures. The clip-cutting script is private to the owner’s checkout.

## Other local diagnostic tools

Paths below start at the repository root. Inspect each tool's help/header
before use; none is required for ordinary playback.

| Tool | Purpose and limits |
|---|---|
| [Find a test scene](docs/finding-test-scenes.md) | Search for a short passage with the picture or sound you need, offscreen. |
| `beamplay/tools/miss_watch.py` | Collect KWin flip gaps and nearby journal evidence; optional `beamplay/tools/systemd/beamplay-miss-watch.service` has a checkout-specific path. |
| `beamplay/tools/track_switch_probe.py` | Send timed track switches to a running control socket, then quit it; watched playback only, no UI overlay. |
| `beamplay/tools/shader_set.py` | Show or edit one key across custom shaders; `--dry-run` previews writes, base presets refused unless explicitly allowed. |
| `beamplay/tools/crt_geometry.py` | Compare simulated tube sizes with the local 27-inch 4K panel. |
| `beamplay/tools/gpu_sampler.py` | Sample amdgpu clock/load counters; `frame_suite.sh` uses it, with GPU selection assumptions. |
| `tools/characterise.sh` | FFmpeg stream and interlace summary; its printed 72 Hz film advice is stale. Film defaults to 96 Hz; prefer the telecine detector for sampled cadence evidence. |

The optional offscreen switch harness in
`beamplay/internal/player/switch_timing_test.go` takes `BEAMPLAY_SWITCH_*`
variables: FILE selects the clip, PLAN the steps, START the seconds, SUB the
initial track, LOOK the shader, COLD=1 evicts cached input and SDL_DUMMY=1
uses SDL's dummy backend instead of the null test device. These belong to
that harness, not runtime settings.
