# Working in this repo (agents and people)

This is the entry point; read it in full at the start of every session.
Then read `README.md` for the program and `DESIGN.md` for design choices.
If `AGENTS.local.md` exists, read it too; it holds rules for the machine you
are on. Longer guidance and filled-in examples are in
[docs/working-practices.md](docs/working-practices.md).

## Before you touch anything

1. **No surprise flashing.** Tests run offscreen unless a person asked
   for a display run. See [Display runs](#display-runs).
2. **Stay inside your scope.** If the task needs a file outside it, or cannot
   be done as stated, stop and report: someone else may be editing that file.
3. **Know [when a person is needed](#when-a-person-is-needed).** For
   everything else: decide, do it, and say what you decided.
4. **Keep known apart from guessed.** A cause is a hypothesis until a test
   that could have failed has run. Until then do not name it as the cause,
   in writing or in conversation.
5. **Write down what you find.** A defect that lives only in a chat reply or
   an agent's report is lost. See [Issues and small work](#issues-and-small-work).
6. **Say what you did not do.** A check not run is reported as not run; a
   skipped step is named.

## Build and test

A **worker** is whoever edits a change, human or agent. The **host** is
whoever merges, on a machine with the GPU (graphics card).

```sh
cd beamplay && . ./scripts/env.sh
go build -o beamplay ./cmd/beamplay
sh scripts/check.sh --sanitize        # opt-in address/undefined-behaviour checks; no GPU or UI
sh scripts/check.sh --cpu-only        # worker check: build, vet, GPU-free Go + race suite
go test ./internal/gpu                # offscreen GPU suite (no window; duration varies)
sh scripts/check.sh --full            # host gate: adds gofmt, GPU tests and the UI suite
python3 -I tools/ui_suite.py          # UI suite alone (offscreen Qt, three processes, about 75 s idle)
```

| Tier | Who, when | Covers | Time |
|---|---|---|---|
| Focused tests | Worker, while editing | The package being changed | Seconds |
| `check.sh --cpu-only` | Worker, before reporting | Build, vet, Go tests plain and under race; skips GPU-device and local-socket tests; no UI suite | About 1 min, warm caches |
| `check.sh --full` | Host, **once**, right before merge | gofmt gate, build, vet, Go CPU/GPU tests with race, offscreen UI suite, all uncached (`-count=1`) | About 5.5 min (336 s median of eight runs on the reference machine, 2026-11-25) |

- Reviewers rerun only what the change touches. The full result goes in the PR.
- `sh scripts/check.sh --changed [<base>]` runs only what a change can affect (changed Go packages and what depends on them, affected interface modules) and prints what it did not run. It never replaces the worker check before reporting or `--full` before a merge, except that a change made only of listed prose files takes a docs-only path that is the whole check for it.
- A test that waits on wall time outside the packages in `internal/testenv/quiet_packages.txt` must call `testenv.QuietMachine(t)`; a guard test enforces it.
- **One heavy job at a time** on a machine used for playback: the full gate,
  the whole UI suite and long GPU runs disturb a film that is playing.
  Agree a slot first. The worker check is not heavy.
- Report a passing check with its numbers: how many tests ran, how many
  skipped and why. "Passed" alone hides a suite that skipped everything.
- A task-specific read-only or write-only restriction takes precedence over
  the usual checks.
- Optional pre-push hook for the worker check: `sh beamplay/scripts/install-hooks.sh`
  from the repo root (shared by worktrees; refuses to replace an existing hook).
- System libraries come from pkg-config (FFmpeg 9, libplacebo, SDL3,
  Vulkan/RADV). `beamplay/scripts/played-versions` lists the libplacebo versions a film
  has really played on; passing tests do not add one. Headless Vulkan works.

`TESTING.md` is the reference for what each suite covers, fixtures, skips and
the limits of the evidence. More: [Tests and checks](docs/working-practices.md#tests-and-checks).

## Display runs

The beam flashes the screen, so do not start an on-screen test that the person
watching has not agreed to. Prefer arithmetic, frame
readbacks or camera measurements when they can answer the question.
An on-screen test asks one question in its shortest, dimmest form; explain
what it will show before running it with the person watching.
Do not change desktop HDR, refresh or brightness settings to make a test pass.
Direct mode needs a real text console and exclusive control of the display.

The beam starts off; B enables it only with qualified hardware timing.
Esc leaves playback: the plain player quits, while the UI returns to the
library, where Esc asks "Quit beamplay?". Output never exceeds 0.95 × the
reported peak. Miss bursts and media errors withdraw the beam.
Changes to these invariants or chosen defaults need maintainer approval.

## When a person is needed

Asking costs the owner's attention and stalls the work; a list of twenty
"please check" items gets none of them checked. Before you write "needs a
person", ask: **what observation would settle this, and can an instrument
make it?** Instruments here: a test, the picture hashes and `golden-compare`,
the timing log, a frame readback, a camera. If one can, use it and report.

A person is needed when:

1. **Only a person can perceive it:** whether a picture changed on purpose
   looks right, is comfortable, or sounds in sync. An instrument can show
   "unchanged" or "matches the reference"; it cannot show "better".
2. **The choice is the owner's:** an invariant, a chosen default
   (`DESIGN.md`), the licence, a name, what is private, or a design
   choice the viewer would experience.
3. **It cannot be undone or it faces outward:** publishing, deleting,
   rewriting history.
4. **You lack the authority or the hands:** installing software, hardware,
   a screen someone is using.
5. **The purpose is unclear** and the repository cannot tell you what is
   wanted. Ask one question, not a list.

When you do need a person, finish what you can first, then ask plainly for
the one thing: their eyes or their machine, for what, and for how long.
That is a fine thing to ask. For a choice that can be undone, say "I will
do X unless you say otherwise" and carry on.

A person is not needed for a fix whose test failed before and whose oracle
is written down, a move proved by identity tests, docs, tracker upkeep, or
a merge that passes the gate and leaves pictures, timing choices and
defaults unchanged. Do it and say what you did.

"A viewer would see it" does not mean "only a person can verify it". A
tested fix to visible behaviour merges; the PR tells the owner and asks for
no test session. A timing-path change that keeps behaviour merges after
review; then compare missed refreshes per minute in ordinary playback logs.
A dedicated interleaved comparison is for added per-refresh work only.

## How to explain anything

One shape serves a feature, a fix, a research note, a PR and a doc page.
Scale it: one line per part is fine for a small change, and "nothing to run"
is a valid answer.

1. **The idea.** What it is, in a sentence or two.
2. **Why it exists.** The problem, as a user would meet it.
3. **Where it lives.** Files and functions.
4. **How to run it.** The setting, key or command.
5. **How to tell whether it worked.** The test, measurement or thing to look for.
6. **What we still do not know.** Unverified, untested, undecided. This is
   the part most often skipped; do not round it up to "done".

Feature files in `beamplay/shaders/` open with a compact form of this.
A fix, written this way:

> **Idea:** A broken pixel value (not a number, or infinite) is now drawn as
> black. **Why:** It used to be drawn at the brightest light allowed, so one
> bad value became a bright dot. **Where:** `physical_nits` in
> `beamplay/shaders/black_lift.glsl`; CPU mirror `Output.Code` in
> `internal/beamref/output.go`. **Run:** nothing to turn on. **Worked?**
> `TestOutputNonfiniteBlack` in `internal/gpu` and `internal/beamref` failed
> before and passes now. **Not known:** whether any real file produces such
> values; the test uses a synthetic 8×8 field.

**How much to write:** enough that a competent reader who was not there can
see what caused what, and can check it, without replaying the investigation.

- Too much: the story of the session, or every idea that was tried. Keep a
  rejected idea only if the next reader would walk into it again, in one
  line with what refuted it.
- Too little: a clean account with nothing to check it by. Every claim that
  matters names a test, command, measurement, `file:line` or commit.
- Too loose: the same fact written by hand in two places, which will drift
  apart. State it once, where it is made true, and link or generate from it.

Plain language: short sentences, ordinary words, a few words of explanation
for any term a newcomer would not know. Numbers carry units and where they
were measured ("on the reference setup" for a one-machine fact). Dates are
absolute (2026-11-13, not "yesterday"); read the clock, do not write a time
from memory. No personal names, private issue numbers or branch names in
code comments, commit messages or docs: they rot and they leak. Say the
reason in words. More: [How much to write](docs/working-practices.md#how-much-to-write),
[Known versus guessed](docs/working-practices.md#known-versus-guessed).

## Layout and documentation

- See the package map in `README.md`; player code is under `beamplay/`,
  picture-feature sources under `beamplay/shaders/`, and guides under `docs/`.
- Keep docs short and current; update the guide a change affects. Put long
  reasoning and dated research in `reviews/` or the commit message.
- Preserve measurements and reasons; test an old diagnosis before trusting it.
- One home per concern. If two places must agree (the settings table and
  its reference page, the interface and the player), generate one from the
  other or test that they agree.
- Do not edit generated documentation by hand. `docs/settings.md` comes from
  the config key table (`go generate ./internal/config`); `docs/features.md`
  comes from shader feature metadata (`go generate ./internal/crt`), both
  run from `beamplay/`. Tests fail when they are stale.
- A guard such as a pinned hash exists to catch accidents, not to forbid
  change. An intended change updates the guard in the same commit and says why.

## Editing, fixes and review

- Code, tests and docs are all fair game inside your scope. Use short-lived
  `fix/`, `feat/`, `docs/` or `refactor/` branches; target `main`.
- **Commit message:** what was wrong, as a user would meet it, and what is
  right now. One cause per commit, so each can be reviewed and reverted alone.
- **A fix carries a test** named for the behaviour, which failed before and
  passes after; say so in the PR. If no test could have failed (a look
  judgement, a doc fix), say that and name the evidence that stands in.
- **A change a viewer would notice is its own commit**, listed in the PR
  with "Only a person can verify? yes / no: what verified it".
- **Move first, change later.** A move that also changes behaviour cannot be
  reviewed. Prove the move changed nothing, merge it, then change behaviour.
- **Picture output has three guards:** shader token identity (comments
  ignored), golden picture hashes, and CPU mirrors of shader arithmetic. A
  refactor keeps all three unchanged; a behaviour change says which moved
  and why. Never regenerate a golden on the change under test (`TESTING.md`,
  "Whole-picture goldens").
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

- Search for an existing issue first. One issue per root cause. The title is
  the visible symptom or the goal, not the fix.
- Every issue, PR and substantial comment opens with a plain block, so a
  reader who is not a specialist can stop after four lines:
  **In short** (one or two sentences), **What you'd notice** (as a user, or
  "nothing: internal"), **Needs the owner?** (no, or yes and the one thing),
  **State**. Detail follows: where in the code, how to reproduce, known
  versus guessed. In a PR the detail takes the six-part shape and includes
  the tests run and any unresolved display judgement.
- Keep **State** true in the body, not only in a comment. Close or comment
  when the work lands, and say which change did it. Issues point at
  commits; commit messages do not carry issue numbers.
- **Two places, by who needs to read them.** The repository's issue tracker
  answers "what is wrong or wanted, and must a person act?" A local work
  list answers "who does what next, and what waits on what?": steps,
  follow-ups, "seen, not fixed" items, held work. The maintainers keep
  theirs in beads (`bd`); its database is not published. The test: would
  the owner want to be told, or a newcomer search for it? Then the tracker.
- A tracker issue must make sense without the work list. An item that needs
  a person becomes a tracker issue. No access to the list? Use your report.
- Finished work that waits on a person is **held**: an open PR that says
  why it is held and what would release it.

More: [Issues and pull requests](docs/working-practices.md#issues-and-pull-requests),
[Tracking work](docs/working-practices.md#tracking-work).

## Working with other agents

- **Many builders, one merge at a time**, each onto the base as it is then.
  Parallel work is safe when scopes are separate paths.
- **Shared files belong to the host:** the progress log and shared test
  helpers. Workers do not edit them. The host resolves mechanical conflicts
  only; a conflict in logic goes back to a builder.
- **A brief states** the purpose and reader, the scope (paths), what must
  not change and why, how to check, and what to write at the end. Give reasons: a bare rule is followed too literally.
- **Whoever directs other agents pays attention to them:** read what each
  is doing, notice one that is stuck or has stopped early with more to
  find, and step in. For open-ended searches, do not stop at the first few
  results: when your list runs dry, look again; stop when a fresh look
  finds nothing worth reporting. Never pad a report.
- **Reports are files** at the top of the worktree with fixed headings
  (`REPORT.md`, `FINDINGS.md`, `VERDICTS.md`), so the next reader can use them.
- In a defect review, finder, judge and fixer are different agents, and a
  finding needs executed evidence and an oracle (why the result is wrong).

More, including second reads, merging and agents that cannot push:
[Working with many agents](docs/working-practices.md#working-with-many-agents).

## What "done" means

Built; checked at the right tier, with numbers; explained in the six-part
shape; issue closed or commented; nothing left only in someone's head. For
the host, also: full gate run once, progress entry written, the merged
branch and its worktree removed. If a step was skipped, say which.
