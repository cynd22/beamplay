# Working practices

Sending a patch on GitHub? Start with [Contributing](../CONTRIBUTING.md).
This guide explains the maintainers' work. Read [AGENTS.md](../AGENTS.md)
in full every session, then use the section you need here.

See [Testing](../TESTING.md) for checks, fixtures and golden pictures,
[Design](../DESIGN.md) for the reasons behind the player's behaviour and
[Shader feature files](shader-features.md) for the feature standard.

Terms: a **worker** edits a change; the **host** merges it and runs the
full check; the **owner** decides what the player should look like and
reads everything, so write for a reader who need not be a programmer. An **agent** is an
automated worker. A **brief** is the written task given to one.

## How much to write

**The rule:** write enough that a competent reader who was not there can
see what caused what, and can check it, without replaying the
investigation. Do not keep every thought along the way.

Four ways to miss it:

| Failure | What it looks like | Do this |
|---|---|---|
| The transcript | "First I tried… then I noticed…" | Give the result, then the evidence. |
| Every rejected idea | A list of all the wrong turns | Keep one only if the next reader would walk into it again: one line, with what refuted it. |
| No handle | A clean account with nothing to check it by | Name the test, command, measurement, `file:line` or commit for each claim that matters. |
| Duplicate truth | The same fact written by hand in two places | State it once, where it is made true. Link to it or generate from it. |

For example, tests check that the [generated guides](../AGENTS.md#layout-and-documentation)
match their sources. For prose, link to the page that owns the detail.

## The six-part shape

**The idea.** One order of explanation for everything: a feature, a fix, a
research note, a pull request, a doc page.

1. The idea.
2. Why it exists.
3. Where it lives.
4. How to run it.
5. How to tell whether it worked.
6. What we still do not know.

**Why it exists.** Readers arrive without the writer's context, and a fixed
order lets them find the part they came for. Part six is there because
writers skip it: an unverified claim left unmarked reads as a verified one.

**Where it lives.** Feature files in `beamplay/shaders/` open with the
compact form (Idea / Why / Settings / Turn it on / Proof / Not known), and
`docs/features.md` is generated from them. Pull requests and research notes
in `reviews/` use the full form.

**How to use it.** Scale it to the change. One line per part is fine. "How
to run it: nothing to run" is a valid answer. A commit message for a small
fix needs only what was wrong and what is right now. See the
[worked pull request](#issues-and-pull-requests).

**How to tell it worked.** A reader who did not write the change can say
what it does, find it, run it, and name what is still open, from the
write-up alone.

**Not known.** Whether six parts are too heavy for outside contributors.
For now this is the standard maintainers apply when they write a change
up; a stranger's small patch needs only a plain description and what was
tested.

## Known versus guessed

- **Mark what was verified and how.** The handle is a command, a test or a
  measurement. In a long review, `[V]` (verified) and `[I]` (inference) on
  individual claims work well. They are too heavy for a short note; there,
  one sentence saying what was checked is enough.
- **Part six collects what is open** for the whole piece; the marks apply
  to single claims inside it.
- **A diagnosis is a hypothesis until a test that could have failed did
  not.** Write "hypothesis" and say what would confirm or refute it.
- **Do not name a cause until that test has run.** This applies to issues,
  docs and conversation with the owner alike. A cause said aloud is
  remembered as a fact.
- **Withdraw a wrong hypothesis where it was stated**, in the same issue or
  doc, in one line with what refuted it. Do not just stop mentioning it:
  the next reader will find the old claim and believe it.
- **Measure, then claim.** Say a change will make something faster only
  after timing it.

Three cases from this project, each a claim made before the measurement:

| Claim | What the measurement showed |
|---|---|
| Splitting the large package will speed up the tests. | The GPU tests dominated the time; the split did not help. Record: [test-time review](../reviews/2026-11-13-test-time.md). |
| A suspected lock stall may explain missed refreshes. | The compositor's own per-frame log refuted it. |
| A result from a desktop-only settings test is striking. | It did not carry over when repeated with the player running. |

In the cases that went well, the player's log had been joined to the
compositor's log before anything was said.

## Writing up a fix

**Commit message.** What was wrong, as a user would meet it, and what is
right now. No issue numbers, personal names or trailers: the message must
read correctly on its own, in any copy of the repository.

**One cause per commit.** A review that finds many defects produces about
as many commits. Duplicates of one cause share a commit.

**The test.** Named for the behaviour, not the bug. It failed before the
fix and passes after, and the pull request says so ("failed before: yes,
replayed"). If no automatic test could have failed, as with a look
judgement, a timing feel or a doc fix, say that plainly and name what
stands in its place: a measurement, a frame readback, a person's look. Do
not write a test that cannot fail in order to satisfy the rule.

**Changes a viewer would notice.** A fix that changes the picture, timing
as the viewer experiences it, sound or a default is its own commit. The
pull request lists it under "Changes a viewer would notice", and each line
answers one question: **Only a person can verify? yes / no.** If no, it
names what verified it (a test, a hash comparison, a log). If yes, it says
what to look at, in a line. Most fixes to visible behaviour are "no": both
captions showing, seeks adding up, sound realigning after a stall all have
tests. "Yes" is for a changed default picture, a changed choice of flash
rate, or anything whose only oracle is someone's opinion of how it looks.
The list tells the owner what is different. It is not a request for a
test session, and only the "yes" lines hold a merge. The test to apply is
in [AGENTS.md](../AGENTS.md#when-a-person-is-needed).

**Golden pictures and pinned fixtures.** Never regenerate them on the
change under test, because that hides the very difference they exist to
catch. The procedure is in `TESTING.md`, "Whole-picture goldens". The
common honest case is a graphics driver update: regenerate on the unchanged
base, and show that only the driver line of the table differs and every
picture hash is the same. A picture change the owner has approved updates them
in its own commit, which says which cases moved and why.

**The progress log.** The maintainers keep a short log of merged changes
(not published with this repository). One short entry per merged change,
written by the host at merge. Workers do not edit it. When workers were not told this,
every one of nine added an entry and every merge conflicted there.

**Seen, not fixed.** If you notice defects outside your scope, end the
report with those defects and their `file:line`. The host records them
on the work list. Omit the section when there are none.

**How much detail.** Apply [How much to write](#how-much-to-write). The
reader should learn what the user met, what caused it, where the change
is, and which test shows it. They do not need the order in which you found
these out.

### What makes a good test

Start with what someone would notice if it failed: a wrong picture, a missed
refresh, a lost setting, a crash, a file another program cannot read.

- **Work the answer out another way.** Use arithmetic, a published formula, a
  recorded picture or an edge case. Copying the code's own sum into the test
  only proves that it was copied.
- **Test both sides of a limit,** and that a wrong value is refused.
- **Do not test that a value is what someone typed:** a default, a label or a
  heading, unless a file format, another program or the owner's choice depends
  on it. Then say which.
- **Reading source code as text is for guarding a boundary only,** such as
  "only this module talks to the player". Say why in the test. It cannot show
  that anything works.
- **A measurement is not a test.** If it depends on the machine, run it on
  purpose and keep it out of the gate.
- **Delete a test** whose failure would tell nobody anything. Say so in the
  commit, with what still covers the behaviour.

## Issues and pull requests

For a problem that could harm someone or reveal private information,
follow [Security](../SECURITY.md) before posting anything. For ordinary
work, maintainers open each issue, pull request and substantial comment
with the plain block. Detail follows under a heading.

```
**In short:** one or two sentences a non-specialist can follow.
**What you'd notice:** the symptom while watching, or "nothing: internal".
**Needs the owner?** No / Yes: the one thing, in a line.
**State:** not started / being worked on / fixed, waiting to merge /
merged, waiting for a look / held (why) / parked (why).
```

- **Title:** the symptom or the goal in plain words, not the fix
  ("Sidecar subtitle can't be reselected", not "Fix subtitles.go").
- **Detail for an issue:** what happens, how to reproduce or where in the
  code, what is known and what is guessed, and when it counts as done.
- **Detail for a pull request:** the six parts, the checks run with their
  counts, checks not run, changes a viewer would notice (each with
  "only a person can verify? yes / no: what verified it"), and seen, not
  fixed.
- **Comments** give the outcome in the first sentence, then the evidence.
  In a substantial comment, put that sentence under **In short**.
- **Keep State true in the body.** A reader should not have to read every
  comment to learn where things stand.
- **Closing:** say which change did it and where any remainder went. Work
  fixed on an unmerged branch stays open until it reaches the integration branch.
- **Links run one way.** The tracker points at commits. Commit messages
  and docs do not carry issue numbers, since those mean nothing in a copy
  of the repository without the tracker.

This example records an issue as it stood when filed. The bound is now
[an opt-in measurement](../TESTING.md#optional-gpu-cost-measurements).

```
Title: A GPU time-budget test fails when other programs use the graphics card

**In short:** One automatic test measures how long a picture step takes and
fails if it is too slow. It sometimes fails when the machine is busy, though
nothing is wrong with the player.
**What you'd notice:** Nothing while watching. A merge check fails at random.
**Needs the owner?** No.
**State:** not started.

## Detail
- Where: `TestDebandTileCost` in beamplay/internal/gpu.
- Known: it failed once in three runs of `scripts/check.sh --full` while
  other programs were using the GPU, and passed three times on an idle
  machine. Same code each time.
- Guessed: the bound is tight enough that sharing the GPU exceeds it. Not
  yet checked by loading the GPU on purpose and rerunning.
- Done when: the bound is taken out of the merge check and kept as a
  measurement run on an idle machine, like the cost tests in TESTING.md,
  "Optional GPU cost measurements".
```

A filled-in pull request description for a small fix:

```
**In short:** A broken pixel value is now drawn black, not at full brightness.
**What you'd notice:** A rare bright dot no longer appears.
**Needs the owner?** No.
**State:** fixed, waiting to merge.

## Detail
Idea: non-finite light (not a number, or infinite) becomes zero light.
Why: it was treated as a ceiling violation and drawn at the ceiling.
Where: physical_nits in beamplay/shaders/black_lift.glsl; CPU mirror
  Output.Code in beamplay/internal/beamref/output.go.
Run: nothing to turn on.
Worked? TestOutputNonfiniteBlack (internal/gpu, internal/beamref).
  Failed before: yes, replayed. Worker check: <N> tests, <M> skipped
  (GPU device, local socket). Full check: not run; the host runs it.
Not known: whether any real file produces such values.

Picture guards: CPU mirror changed (new policy). Token identity: one
  statement differs, and the test restores it before comparing; all other
  arithmetic stays pinned. Golden hashes: <unchanged, or which cases moved>.
Changes a viewer would notice: a broken pixel is black, not bright.
  Only a person can verify? No: TestOutputNonfiniteBlack reads the pixels back.
```

## Tests and checks

Choose a check in [AGENTS.md](../AGENTS.md#build-and-test).
[Testing](../TESTING.md) explains what each suite covers.

- **Report numbers.** How many tests ran, how many skipped and why. A check
  that was not run is reported as not run.
- **Skips are explicit and counted.** `internal/testenv` names the reason
  (no GPU, no local socket, numeric test under the race detector), and
  `check.sh` prints the counts. A test must not skip itself quietly.
- **Load-sensitive bounds are measurements, not gates.** A time bound that
  depends on what else the machine is doing fails at random in a shared
  check. Keep it as a measurement run on purpose on an idle machine.
- **Local media.** A test that needs a real clip skips cleanly when it is
  missing and says what kind of clip is wanted.
- **Picture output is guarded three ways.** Shader token identity (the
  shader text with comments and spacing ignored), golden picture hashes,
  and CPU mirrors (the same arithmetic written in Go and compared). A
  refactor keeps all three unchanged. A behaviour change says which moved
  and why.
- **Splitting code does not make tests faster.** What helped was knowing
  which tests need the GPU, having tiers, and running only what a change
  can affect.

## What the reorganisation taught us

On 2026-11-13 the player was split into packages. See the
[current code map](how-a-picture-gets-to-the-screen.md#map-of-the-code).
These are the lessons, with what was measured.

**Move first, change later.** A move that also changes behaviour cannot be
reviewed, because every line differs. Prove the move with identity tests
(token-identical shaders, fixtures recorded from the old layout), merge it,
then change behaviour in a separate change.

**One home per concern.** Key maps in one place, control actions named in
one table, each picture feature in one file with its header. Where two
places must agree, generate one from the other or test the agreement.

**Generated documents are not edited by hand.** Their text is guarded by a
hash so that accidental drift fails a test. The guard is there to catch
accidents. An intended change updates the hash in the same commit and says
why. A brief that said only "do not touch hash-guarded files" made a
worker leave every shader comment alone, which cost an extra pass.

**Passing tests after a move do not mean nothing is broken.** A defect
review after the reorganisation produced 58 findings, each with a failing
test; five were duplicates and 53 were confirmed. Reviewers
checked each against the tag before the move: 52 were older than the
reorganisation and 6 came from it. So there are two lessons:

- Mostly, the code had never been looked at this hard. Examples: state not
  reset between files, a seek losing key presses, sound staying late after
  an interruption, tools reporting success on failure.
- In a small way, identity tests cannot see behaviour between the moved
  parts. Six behaviours moved wrongly and no identity test noticed.

Schedule a defect review after any large move, and expect it to find old
defects too.

**Parallel work collides in shared files.** Nine branches merged cleanly
where their paths were separate. Every collision was in a shared file: the
progress log or a shared test helper. Hence the rules: shared files belong
to the host, and merges happen one at a time.

**Held work is labelled as held**, with the reason and what would release
it, in the pull request description.

**Not known.** Whether a defect review finds as much on a second pass.
Whether the six defects from the move share a pattern that a better
identity test could catch.

## Working with many agents

### The brief

A brief states:

- the purpose, and who will read the result;
- the exact scope, as paths;
- what must not change, **and why**;
- how to check the work;
- a time budget;
- what to write at the end, and where.

Reasons matter more than rules, because an agent follows a bare constraint
literally. Three briefs that went wrong, and what was missing:

| What the brief said | What happened | What was missing |
|---|---|---|
| A file name was listed as private. | Workers changed three tools' defaults. It was the name another program writes by itself. | The difference between a private fact and a fact about the product. |
| "Do not touch hash-guarded files." | A worker left every shader comment alone; an extra pass was needed. | That the guard catches accidents, and how to update it on purpose. |
| Nothing about the progress log. | Nine workers each added an entry; every merge conflicted. | Which files belong to the host. |

**Time budgets.** Budgets of 30 to 60 minutes, checked about every ten
minutes, worked. Agents did not overrun. The real problem was the
opposite: reviewers given 50 minutes stopped after 5 to 10 with two to
four findings each. Told to use the full time, the next round ran 30
minutes and found more. So a budget is a ceiling, and a search task also
needs a floor: keep looking until the time is used, or list the ideas you
did not try. At the ceiling, stop and report what is done, what is not,
and why.

**When the brief is wrong.** If the task needs a file outside the scope,
or cannot be done as stated, the worker stops and reports it under "for
other workers". The host sends a follow-up. A brief may grant a wide scope
on purpose (renaming something everywhere); then it says so.

**Wording.** Describe a review of the project's own code as a
quality-assurance review. Adversarial wording can be refused by an agent's
content filter and adds nothing.

### Reports

Reports are files at the top of the worktree, not chat, so the next agent
can read them. The headings are fixed:

| File | Written by | Headings |
|---|---|---|
| `REPORT.md` | A worker | What changed; Decisions and uncertainties; Validation (commands, counts, skips); For other workers; What is left |
| `FINDINGS.md` | A reviewer | Per finding: title; severity; where; what a user would see; oracle; evidence; replay command; since the reorganisation?; suggested fix; confidence. Then: Unproven; Ideas not tried |
| `VERDICTS.md` | A judge | Per finding: verdict; why; fix (commit, files); regression test; only a person can verify? (yes: what to look at / no: what verified it). Then: Changes a viewer would notice; Seen, not fixed; Left |

Reports are working papers and are not merged. When a result is worth
keeping for readers, the host writes one dated note in `reviews/`.

### Finder, judge, fixer

In a defect review these are different agents, so that nobody marks their
own work.

- A **finding** needs executed evidence (a failing test, or a command and
  its output) and a stated **oracle**: the reason the observed result is
  wrong, such as a documented rule or a reference calculation.
- The **judge** replays the evidence and tries to refute the finding
  before anything is fixed. A refuted finding is a good outcome.
- The **fixer** writes the fix and its test, one cause per commit.

A defect met in the course of other work does not need three agents: the
failing test and the oracle are enough.

*What is known about this practice:* in the one large review so far, every
piece of evidence replayed as failing; across two rounds the judges confirmed 102
findings and marked 8 as duplicates. They refuted none. The nearest cases were a
"crash" narrowed to an internal check that no current caller can reach,
and a second reader finding a hole in a fix. So the judge step has not yet
shown its worth by refusing a finding; that is an open question, not a
result.

### A second read

A word-list check, for leaks or for style, finds only what someone thought
to list. Follow it with a read by someone who has not seen the list or the
first reader's reasoning. A different kind of reader helps further.

### Merging

- Many builders, one merge at a time, each onto the base as it is then.
- The host runs the full check once, right before the merge, except for
  [changes entirely on the prose fast path](../TESTING.md#checks-for-a-change).
- The host resolves mechanical conflicts, such as two entries added to a
  log. A conflict in logic goes back to a builder, usually a fresh one
  given both sides, because the host wrote neither.
- If a worker cannot push or reach the tracker, it commits locally
  and writes its report unless the brief says otherwise. The host fetches,
  merges, pushes and files the issues.
- Check on delegated agents at intervals; a stuck one can run for hours.
  Stop an agent properly before removing its terminal, or it may keep
  running.
- After a merge the host removes the branch and its worktree. If a merged
  change proves wrong on a screen, it is backed out by a revert through a
  pull request. *Not yet kept:* cleanup has lagged and old branches pile
  up; no back-out has been needed so far, so that path is untested.

### When a person is needed

The test is in [AGENTS.md](../AGENTS.md#when-a-person-is-needed). What
lay behind it: in one review, about half of some fifty fixes were first sorted
into a pile for the owner to look at, from habit. Most were ordinary
behaviour defects with tests. The judges' "screen check needed: yes" lines
had named something a viewer would see, which is a different thing from
something only a person can verify. Hence the reworded field, and the
question to ask first: what observation would settle this, and can an
instrument make it?

The same question applies to facts. If a claim about the repository can be
checked with a command, run the command before stating it; do not leave
the check to the reader.

## Tracking work

Two places, split by who needs to read them.

| The repository's issue tracker | The local work list |
|---|---|
| "What is wrong or wanted, and must a person act?" | "Who does what next, and what waits on what?" |
| Anything a person would see, hear or decide | The steps of carrying out a tracker issue |
| Anything that needs a look at a real screen | Order and dependencies between steps; who has claimed what |
| A change to an invariant or a chosen default | "Seen, not fixed" items; tests and comments to add |
| Anything a newcomer might search for | Held work: the reason and what releases it |
| A defect review, as one issue with its totals | Each finding of that review, from found to fixed |

- **The test:** would the owner want to be told, or would a stranger look
  for this? Then it belongs in the tracker.
- **One direction.** A work-list item may point at a tracker issue. A
  tracker issue never needs the work list to be understood, because its
  readers may not have it.
- **Promotion.** An item that turns out to need a person becomes a tracker
  issue and is closed with a pointer to it.
- **No duplicates.** The same item is not open in both.
- **Closing the last item does not close the issue.** The issue closes
  when the change is merged and, where needed, looked at.

The work list is also the host's working memory: the small things to do
or check later ("write the progress entry", "remove this branch after the
merge") that are otherwise held in one head and lost when attention moves
on. It only has to be cheaper to write down than to remember.

The maintainers keep the work list in beads (`bd`), a small issue database
stored beside the code. It is not published, so a reader of the public
repository will not find it; the commands are in the maintainers' local
file. Agents working in the maintainers' checkout can claim and close
items directly. Anyone else lists items in their report and the host
files them.

## Kept least well

Named so that reviewers know where to look first.

- Naming a cause before the measurement.
- Agents stopping early on search tasks.
- Writing the progress entry at merge, not batches later.
- Removing merged branches and worktrees.
- Keeping load-sensitive bounds out of the merge check.
