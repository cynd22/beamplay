# How to report a problem

In this repository go to **Issues → New issue** and choose "Something went wrong" or "I
tried it on my hardware".

**Please send details, I can't fix it without them.** This page is how to get them: it is one
command. Issues without details get closed, and reopened when you add them.

Say what you saw, what you expected, and attach a problem report. You do not need to
know the cause. "It works here, on this hardware" is just as useful, because most
hardware is untested.

## Make the report

In the library: **View → Make a problem report**, straight after the problem. It saves
a text file and opens it. Without the library, run this from the repository root:

```sh
beamplay/beamplay report > report.txt
```

It holds the version, your system, graphics card and monitors, and the newest log from
the library, `kms-play.sh` or `kms-list.sh`. The library prefers its own session log when
available and skips the graphics card check during playback. The report says which
log it used and how old it is.
Check that it is the run you mean. Names of films, folders, sound devices and people are
left out. **Read it through before you post it:** no filter is perfect.

`beamplay play` run by hand keeps no log. Save one yourself and name it:

```sh
beamplay/beamplay play --output DP-1 FILE 2> mine.log
beamplay/beamplay report mine.log > report.txt
```

If one film shows the problem, add `--film FILE` to include its size, rate, colours
and tracks. Share only the reviewed report file. Diagnostics printed to the terminal
can include private metadata.

Do not post these files themselves. They name what you watched:

- the raw player log (**View → Open player log**)
- the logs of `kms-play.sh` and `kms-list.sh` in `beamplay/logs/` (under
  `$XDG_STATE_HOME/beamplay/logs/` or `~/.local/state/beamplay/logs/` with Nix)
- timing logs (`timing-*.jsonl.gz`, `kms-*.jsonl.gz`), unless someone asks for one
- what `beamplay inspect` prints: it can name the film and its subtitle file

To report on an older log, name it: `beamplay/beamplay report LOG > report.txt`.

## Where the logs are

| Played from | Log |
|---|---|
| The library | `~/.local/state/beamplay/logs/player-*.log`. The newest 20 are kept |
| `kms-play.sh`, `kms-list.sh` | `beamplay/logs/kms-*.stderr`, where you built it. Installed with Nix: `~/.local/state/beamplay/logs/` |
| The console helper | `~/.local/state/beamplay/logs/kms-host.log` |

Include the log, through `beamplay report`, which finds the newest one for you.

The ordinary log is small, a couple of megabytes for a long film, and a report made from it is
a few dozen kilobytes. It is all we need to start.
It has a line for each time refreshes were missed, and one a minute:

```text
event=missed_refresh at_s=90.0 missed=2 total=2 beam=true lead_ms=2.08 draw_ms=0.20
event=minute n=2 refreshes=14401 missed=2 beam=true usual_lead_ms=12.50 shortest_lead_ms=2.08 ...
```

*Lead* is how long before it was shown a picture was ready. When it shrinks, something is
holding the player up, even before anything is missed.

### If logs fill your drive

Only **timing logs** get big. They hold a line for every refresh, and beamplay writes them
only when you start it with `BEAMPLAY_TIMING_LOG=1`. They are compressed: about 120 MB an hour
at 240 Hz. With `BEAMPLAY_TIMING_LOG=plain` they are not, and take ten times that. The library
keeps at most 20, and 8 GiB in all. The console scripts never delete theirs.

See what they take, then delete them. Nothing needs them except you:

```sh
du -ch ~/.local/state/beamplay/logs beamplay/logs
rm ~/.local/state/beamplay/logs/timing-*.jsonl*
rm beamplay/logs/*.jsonl*
```

If they come back, `BEAMPLAY_TIMING_LOG` is set somewhere, such as your shell's start-up
file. Take it out.

### It did not build, or did not start

Then there is no report to make. Attach these instead:

```sh
sh beamplay/scripts/check-deps.sh
```

and the error you got, copied as text. Take your name out of any folder in it.

## What to write

1. **In short:** one sentence.
2. **What you saw**, when in the film, and whether it happens again at the same spot.
   The same spot points to the file, a random moment to timing.
3. **What you expected.**
4. **How you played it:** in a window or in direct display, which look, beam on or off.
5. **What you already tried**, if anything.

## What helps for each kind of problem

| What you see | Please add | Why |
|---|---|---|
| A dark or bright band, flicker, uneven motion | The `miss` number on the bar, what else was running, and whether [direct display](kms.md) does it too | Most bands so far were single missed refreshes, and other programs caused many of them: monitors that read sensors, backups, anything that redraws |
| The beam turns off or will not start | The reason shown on the bar | It names the check that stopped it |
| Sound out of step | How far into the film, whether it grows, and the kind of output (HDMI, USB, Bluetooth) | A drift that grows and a fixed delay have different causes |
| Wrong colours, shape or size, or the file will not play | A report made with `--film FILE`, and whether another player shows it correctly | Such faults usually follow one format or flag, which may be rare |
| It will not start, or uses the wrong screen | The message with names removed, and the output of `beamplay/beamplay monitors` | Direct display needs a monitor that reports HDR |
| Stuck in direct display | How you got out, and whether <kbd>Esc</kbd> did anything | See [if the player hangs](kms.md#if-the-player-hangs) |

**You never have to make the screen flash again to report something.** If the beam makes
you feel unwell, stop, and describe what you remember.

While you watch, <kbd>/</kbd> opens the [details page](controls.md#details), with recent
misses and how even the motion is. A photo or the numbers from it help a lot with timing
problems. Mind that it shows the film's file name.

Do not attach films. If one file shows the problem, say what kind of file it is.
