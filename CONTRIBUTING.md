# Contributing

Help is welcome, and most of it needs no code.

If a problem could harm a user or expose private information, follow the
[private reporting instructions](SECURITY.md) before posting anything.

**We are looking for maintainers.** Open an issue, say what you know and what you would like
to look after: a distribution, a graphics card, KWin, the library, the docs. You do not need
to know all of it. Nobody does.

## Without code

- **Say how it went** on your hardware: use the "I tried it on my hardware" form. Working is news too.
- **Report a problem:** [what to include](docs/reporting.md). Issues without details are closed
  until they have them. See
  [known issues](KNOWN-ISSUES.md) first.
- **Ask for something:** use the "Idea or request" form and describe the situation.

## You made it work on your machine

**Playback can start flashing without a keypress, including from the library.**
The beam flashes for as long as it is on. Explain what the viewer will see
and show nothing on screen unless they agree to that run. See
[when the player switches the beam off](AGENTS.md). If you cannot make
a comparison, say what you skipped.

Please make a pull request, even if it is rough and only fits your hardware. Agents are fine.
Get them to explain it properly, and read the explanation yourself. It needs:

1. **What did not work,** and on what: graphics card, driver, monitor, refresh rate, desktop.
2. **What was really wrong.** Say how you know. If it is a guess, call it a guess.
3. **What you changed,** and why that fixes it.
4. **The data, before and after.** With that agreement, play the same film for
   at least a minute each time. Attach a report from each run.

   ```sh
   beamplay/beamplay report > before.txt     # then again after the change
   ```

   The lines that matter most are `event=missed_refresh` and `event=minute`: how many
   refreshes were missed, and how much time was left. The reports leave film names out.
   [How to read them](docs/reporting.md#where-the-logs-are).
5. **What you did not try.**

"It works now" without the data is hard to merge. A change that helps your card must not make
another one worse, and the numbers are how we tell.

## Run the tests on your machine

For a hardware report, agree a time on a shared playback machine first.
This runs the [full offscreen check](TESTING.md#automated-coordinate-machine-load-first).

```sh
sh beamplay/scripts/test-my-machine.sh
```

Useful on its own, with no change to send: attach the file it names to an "I tried it" issue.
It has your distribution, driver, graphics card and monitors, and what passed and failed.

- It takes about 10 to 15 minutes. Nothing is shown on a screen and nothing flashes.
- **Some picture tests will fail on any other graphics card or driver.** They compare with
  pictures recorded on one Radeon. That is expected, and which ones fail is what we want to see.
- **First, run them unchanged,** before you or your agent touch the code. Only then can your
  result be compared with the maintainer's. The file says "with local changes" if it was not.
- **Then add a test for what broke on your machine.** It should fail on the unchanged code and
  pass with your fix. [TESTING.md](TESTING.md) says what each part covers; start from the test
  nearest to your problem.
- **Everything passed, but the picture was wrong?** Say so loudly. That is a hole in these tests,
  and the test that finally catches it is worth as much as the fix.
- Do not record new reference pictures to make a failure go away.
- These tests cannot see your screen. For timing, only with the viewer's
  agreement, play a film and [send the report](docs/reporting.md) as well.

## With code

1. Fork the repository and branch from `main`. For anything large, open an issue first, so
   nobody does the work twice.
2. Build it and install the developer tools that
   [`check-deps.sh`](docs/install.md) lists separately.
3. Make one change at a time. A fix comes with a test that failed before it, where a test
   can show it.
4. For a [listed prose-only change](TESTING.md#checks-for-a-change),
   `cd beamplay && sh scripts/check.sh --changed --cpu-only` is enough.
   Otherwise run the worker check. It needs no graphics card and never flashes the screen.

   ```sh
   cd beamplay && sh scripts/check.sh --cpu-only
   ```

   If you changed library (Qt UI) code, run the whole UI suite too, when nobody is
   watching a film on that machine. From `beamplay/`, rebuild the player with
   `go build -o beamplay ./cmd/beamplay` and run `python3 -I tools/ui_suite.py`.
   Do not worry if the full check (`--full`) fails for you in the picture
   comparisons. They are recorded on one graphics card and driver, and
   the maintainer runs them.
5. Open a pull request against `main`. Say what was wrong, what is right now, what you ran,
   and on which display if it can be seen.

Changes to timing, to when the beam may come on, and to how a look looks cannot be judged
from tests alone. Expect questions, and some patience.

[AGENTS.md](AGENTS.md) has the longer rules on building, testing and layout, for people and
coding agents. [Working practices](docs/working-practices.md) is how the maintainer works;
you do not have to follow it to send a patch.

## Changes written with AI

They are welcome: much of beamplay was written with AI help. Say that you used it, read the
change yourself first, and be ready to answer questions about it. Every change is tested
properly before it goes in, whoever or whatever wrote it, and one that cannot say what was
tested will have to wait.

## Licence

beamplay is GPL-3.0-or-later ([LICENSE](LICENSE)). By sending a change you agree that it is
offered under the same licence. There is no separate agreement. If you bring in code from
another project, say so, keep its notice and add it to [THIRD-PARTY.md](THIRD-PARTY.md).
Only sources compatible with GPL-3.0.
