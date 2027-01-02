# Working on beamplay

**Playback can start flashing without a keypress, including from the library.**
The beam flashes for as long as it is on. Show nothing on a screen unless
the person watching has agreed to that run. In ordinary playback the beam
switches off by itself if, within one second, four separate stalls start
or more than 24 refreshes are missed. **That is a fault light, not a medical
safety feature:** it shows that the machine cannot keep up.
Do not rely on it to protect anyone.

**Being asked to play a film is not agreement to flashing.** First say that it
flashes, and ask whether anyone who can see the screen has photosensitive
epilepsy or reacts badly to flashing light. To check playback alone, use plain
`beamplay play` without `--auto-beam`, and do not press B.

Keep tests offscreen. Read the [player warning](README.md) and
[Display runs](#display-runs) before any playback.

Read this file in full at the start of every session, then the
[README](README.md) for the player and any local agent instructions for
this machine. Read [design choices](DESIGN.md) before changing behaviour or
a default. The [guide index](docs/README.md)
covers watching, troubleshooting and development.

- **Could a defect harm someone or expose private information?** Follow
  [Security](SECURITY.md) first. No issue, pull request, pushed commit, test
  or public report may show the details.
- **Contributing on GitHub?** Follow [Contributing](CONTRIBUTING.md#with-code)
  through a pull request against `main`. Disclose AI help and review the change
  yourself. Tracking, merging and cleanup belong to the host.
- **Working with the maintainers?** A worker edits a change. The host merges
  on a machine with the GPU (graphics card). You are the host only if the
  maintainer said so. Otherwise stop at the pull request, even if you could
  merge. Follow the local branch rules and
  [working practices](docs/working-practices.md) for your assigned role.

## Where to start

The [code map](docs/how-a-picture-gets-to-the-screen.md#map-of-the-code)
shows how the packages fit together. Code and test paths below start in
`beamplay/`. A test filename without a path is beside the code.

| Changing | Read | Start in | Check |
|---|---|---|---|
| A CRT look | [Presets](beamplay/presets/README.md) and [shader rules](docs/shader-features.md) | `presets/`, `shaders/`, `internal/player/plan/` | `plan_test.go`, [picture goldens](TESTING.md#whole-picture-goldens-offscreen) |
| Beam activation or cut-off | [Timing](DESIGN.md#3-timing), [safety choices](DESIGN.md#4-design-choices), [automatic start](beamplay/ui/README.md#beam-on-automatically) | `internal/player/startup_beam.go`, `internal/pipeline/safety.go`, `ui/beamplay_ui/autobeam.py` | `startup_test.go`, `safety_test.go`, `ui/tests/test_autobeam_intent.py` |
| Missed refreshes | [Timing](TIMING.md), [ordinary logs](TESTING.md#misses-from-ordinary-timing-logs), [experimental pacing](docs/pacing.md) | `internal/present/clock.go`, `internal/pacer/` | `clock_test.go`, `pacer_test.go` |
| A setting | [Generated files](#layout-and-documentation), [UI metadata](beamplay/ui/README.md#for-agents) | `internal/config/keys.go` | `keys_test.go`, `presets_snapshot_test.go`, `settings_test.go`, `ui/tests/test_config_metadata.py` |
| A key | [Desktop bindings](beamplay/ui/README.md#keys), [controls](docs/controls.md) | Library: `keys.default.toml`, `keymap.py`, `hotkeys.py` and `overlay_input.py` in `ui/beamplay_ui/`. Plain player: `internal/player/keys.go` | `ui/tests/test_keymap.py`, `keys_test.go` |
| Sound or sync | [Drift from logs](TESTING.md#av-drift-from-normal-player-logs) | `internal/audio/` | `drift_test.go`, `timeline_test.go` |
| Subtitles | [Picture path](docs/how-a-picture-gets-to-the-screen.md) | `internal/subs/`, `internal/picture/draw.go` | `internal/subs/ass_test.go`, `internal/subs/select_test.go` |
| Direct display | [KMS](docs/kms.md), [console service](docs/console-service.md) | `internal/present/native_kms_lifetime.c`, `internal/kmshost/` | `kms_startup_test.go`, `host_test.go` |
| Library UI or player messages | [UI rules](beamplay/ui/README.md#for-agents), [protocol](beamplay/ui/PROTOCOL.md) | `ui/beamplay_ui/qml/`, `ui/beamplay_ui/player_client.py` | `ui/tests/test_qml_smoke.py`, `ui/tests/test_player_client.py` |
| A display port | [Windows and Mac](README.md#windows-and-mac), [output contract](beamplay/README.md#layout) | `internal/present/interface.go` | `internal/player/native_run_test.go` (simulated feedback) |
| A guide | [Guide index](docs/README.md), [generated files](#layout-and-documentation) | Link the page from its reader's guide | `python3 -I tools/test_docs_map.py` |
| A release number | [CHANGELOG.md](CHANGELOG.md) | Match its newest entry to `releaseVersion` in [report.go](beamplay/cmd/beamplay/report.go) and the version in [nix/package.nix](nix/package.nix) | `TestReleaseVersionAgrees` in `cmd/beamplay/version_test.go` |

## Before you touch anything

1. **Stay inside your scope.** If the task needs a file outside it, or cannot
   be done as stated, stop and report. Someone else may be editing that file.
2. **Know [when a person is needed](#when-a-person-is-needed).** For
   everything else, decide, do it, and say what you decided.
3. **Keep known apart from guessed.** A cause is a hypothesis until a test
   that could have failed has run. Until then do not name it as the cause,
   in writing or in conversation.
4. **Write down what you find.** A defect that lives only in a chat reply is
   lost. Put it in your report; the host files it. See [Issues and small work](#issues-and-small-work).
5. **Say what you did not do.** Report a check not run as not run. Name any
   skipped step.

## Build and test

A task-specific read-only or write-only restriction takes precedence.
**One heavy job at a time** on a playback machine. A busy CPU or GPU makes the
flashing uneven, and that hurts whoever is watching. Before the full check, the
whole UI suite or long GPU runs, ask the person using that machine when it is
free. If you cannot reach them, leave the run to the host and say so. Even a
scoped check can select these. The worker check is light.
None of the checks below opens a window or flashes the screen.

For a change entirely on the [prose list](TESTING.md#checks-for-a-change),
use the scoped check below. Otherwise build and run the worker check
before reporting. Start at the repository root.

```sh
cd beamplay && . ./scripts/env.sh
go build -o beamplay ./cmd/beamplay
sh scripts/check.sh --cpu-only
```

From `beamplay/`, choose the check for the job.

- **While editing**, test the affected package. A test waiting on wall time
  outside the [quiet packages](beamplay/internal/testenv/quiet_packages.txt)
  calls `testenv.QuietMachine(t)` unless the [guard](TESTING.md#automated-coordinate-machine-load-first)
  records why it is safe under load.
- **Scope a change** with `sh scripts/check.sh --changed [<base>]`.
  Add `--cpu-only` to exclude GPU-device, local-socket and UI tests.
  Only the prose fast path replaces both the worker and full checks.
- **For library (Qt UI) code changes**, also run `python3 -I tools/ui_suite.py` with a
  fresh player binary. Reviewers rerun only what the change touches.
- **Host** runs `sh scripts/check.sh --full` once right before merge,
  except on the prose fast path. Put the full result in the PR.

Report how many tests ran, how many skipped and why. "Passed" alone hides
a suite that skipped everything.
[Testing](TESTING.md) covers fixtures, GPU and sanitizer commands, the
optional pre-push hook and limits of the evidence. See
[build requirements](docs/install.md) and [libplacebo versions used for real films](beamplay/scripts/played-versions).
Passing tests alone never add a version.

## Display runs

Only run a display test when a person requested it and the person watching
agreed. Prefer arithmetic, frame readbacks or camera measurements when they
can answer the question. Explain what the viewer will see before running it.
Ask one question in the shortest, dimmest form. Do not change desktop HDR,
refresh or brightness settings to make a test pass. Direct mode needs a real
text console and exclusive control of the display.

The player starts with the beam off. B needs qualified hardware timing.
The library requests activation by default. `compare`, `ab` and
`play --auto-beam` can also turn it on. See the [startup rules](DESIGN.md#4-design-choices)
and [library retries](beamplay/ui/README.md#beam-on-automatically).
Media errors also switch the beam off.
The [slack sweep](TESTING.md#reading-the-sweep) counts deliberately delayed
misses separately. Output never exceeds 0.95 × the reported peak.

Esc closes an open menu first. Leaving playback with Esc quits the plain
player or returns to the library, where Esc asks "Quit beamplay?".
Changes to these invariants or chosen defaults need maintainer approval.

## When a person is needed

Before you write "needs a person", ask **what observation would settle
this, and can an instrument make it?** Consider a test, picture hashes
and `golden-compare`, the timing log, a frame readback or a camera.
If one can, use it and report.

A person is needed in these cases.

1. **Only a person can judge** whether an intentional change looks right,
   feels comfortable or sounds in sync. Matching a reference cannot prove
   that a change looks better.
2. **The owner decides** invariants, [chosen defaults](DESIGN.md#chosen-defaults),
   the licence, names, privacy and design choices the viewer would experience.
3. **It cannot be undone or it faces outward.** Ask before publishing,
   deleting or rewriting history.
4. **You lack the authority or the hands** to install software, work on
   hardware or use a screen someone is using.
5. **The purpose is unclear** and the repository cannot tell you what is
   wanted. Ask one question, not a list.

When you do need a person, finish what you can first, then ask plainly for
one thing. Say what you need their eyes or their machine for and how long
it will take. For a reversible choice within your authority,
say "I will do X unless you say otherwise" and carry on. Never infer display
consent from silence.

Within your role, you can proceed without asking about a fix whose test
failed before and whose expected result is written down, a move proved
by identity tests, docs, tracker upkeep or a merge that passes the gate
and leaves pictures, timing choices and defaults unchanged. Say what you did.

"A viewer would see it" does not mean "only a person can verify it". The host
merges a tested fix to visible behaviour. The PR tells the owner and asks
for no test session. For timing changes that preserve behaviour, the host
merges after review, then compares missed refreshes per minute in
[ordinary playback logs](TESTING.md#misses-from-ordinary-timing-logs).
A dedicated interleaved comparison is for added per-refresh work only.

## How to explain anything

Use the [six-part explanation](docs/working-practices.md#the-six-part-shape)
for features, fixes, research, PRs and docs. Give the idea, the user's
problem, files and functions, how to run it, what verifies it and what
remains unknown. A line each can be enough. Shader features open with
the compact form. [Separate evidence from guesses](docs/working-practices.md#known-versus-guessed).
Name a test, command, measurement, `file:line` or commit for every important
claim. [Leave out the session history](docs/working-practices.md#how-much-to-write).

Use short sentences and ordinary words. Explain unfamiliar terms. Give
units and where you measured. Use absolute dates and read the clock before
writing a time. Keep personal names, private issue numbers and branch names
out of code comments, commit messages and docs. Say the reason in words.

## Layout and documentation

- Update the affected guide. Keep long reasoning and dated evidence in
  [reviews](reviews/README.md) or the commit message. Preserve measurements
  and reasons. Test an old diagnosis before trusting it.
- State each fact once. Generate or test agreement where two files must match.
  **Do not edit generated pages by hand.** From `beamplay/`, run
  `go generate ./internal/config` for [settings](docs/settings.md).
  For a key change, rebuild and [refresh the UI snapshot and fixtures](beamplay/ui/README.md#for-agents).
- Run `go generate ./internal/crt` for [features](docs/features.md) from
  shader metadata and the [shader standard](docs/shader-features.md) from
  `internal/crt/shader_docs.go`. Tests check freshness.
- Pinned hashes catch accidents. Explain an intended change and update its
  guard in the same commit.

## Editing, fixes and review

- Code, tests and docs are all fair game inside your scope. Use short-lived
  `fix/`, `feat/`, `docs/` or `refactor/` branches.
- **Commit message:** what was wrong, as a user would meet it, and what is
  right now. One cause per commit, so each can be reviewed and reverted alone.
- **A fix carries a test** named for the behaviour, which failed before and
  passes after; say so in the PR. If no test could have failed (a look
  judgement, a doc fix), say that and name the evidence that stands in.
- **Before writing a test, say what someone would notice if it failed.** If
  you cannot, do not write it. See [what makes a good test](docs/working-practices.md#what-makes-a-good-test).
- **A change a viewer would notice is its own commit**, listed in the PR
  with "Only a person can verify? yes / no: what verified it".
- **Move first, change later.** A move that also changes behaviour cannot be
  reviewed. Prove the move changed nothing, merge it, then change behaviour.
- **Picture output has three guards:** shader token identity (comments
  ignored), golden picture hashes, and CPU mirrors of shader arithmetic. A
  refactor keeps all three unchanged. A behaviour change says which moved
  and why. Never regenerate a [golden](TESTING.md#whole-picture-goldens-offscreen)
  on the change under test to make a failure go away. The one exception is a
  picture change the owner has approved: update it in that change's own commit
  and say which cases moved.
- A bound that depends on machine load is a measurement, run on purpose on
  an idle machine, and not part of the gate: it would fail at random there.
- Real clips stay local in `testclips/real/` (ignored). Session logs go in
  `beamplay/logs/` (ignored); UI player logs are in
  `~/.local/state/beamplay/logs/`. Commit only small, summarised evidence.
- If you noticed defects outside your scope, end your report with
  **"Seen, not fixed"** and exact `file:line` entries, so they are recorded
  without widening the change. Do not invent or pad this section when
  there are none.

More: [Writing up a fix](docs/working-practices.md#writing-up-a-fix),
[What the reorganisation taught us](docs/working-practices.md#what-the-reorganisation-taught-us).

## Issues and small work

Follow the private reporting rule above. For ordinary problems, check
[known issues](KNOWN-ISSUES.md) and search existing issues before using
the [reporting guide](docs/reporting.md). Keep one issue per root cause.
The host keeps [issues and PRs](docs/working-practices.md#issues-and-pull-requests)
current and [tracks follow-ups](docs/working-practices.md#tracking-work).
Without access to the work list, put follow-ups in your report.

A decision needing a person belongs in the tracker. A finished change
waiting on someone stays in an open, **held** PR saying why and what
would release it.

## Working with other agents

- [Assign separate paths and explain the brief](docs/working-practices.md#the-brief).
  Workers leave shared test helpers and the progress log to the host.
  Merge one change at a time against the current base. The host resolves
  mechanical conflicts and sends logic conflicts back to a builder.
- [Supervise the work](docs/working-practices.md#working-with-many-agents).
  Notice a stalled worker or an early stop and step in. For an open search,
  look again until a fresh pass finds nothing worth reporting. Never pad.
- Use the [report files and headings](docs/working-practices.md#reports)
  for assigned team work. In a defect review, separate finder, judge and
  fixer. Each finding needs executed evidence and a reason the result is wrong.

## What "done" means

Build, check at the right tier with numbers, explain in six parts and
leave nothing only in someone's head. The host closes or comments on the
issue, runs the full gate once unless the prose exception applies, writes
the progress entry and removes the merged branch and its worktree.
If a step was skipped, say which.
