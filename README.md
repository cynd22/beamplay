# beamplay

A Linux video player that draws film and TV with a rolling CRT beam on high-refresh HDR OLED
displays.

**This is heavily AI assisted. I could not have done it without AI assistance.** This is far
too complicated for a single dev, and it touches too many parts of the Linux stack. My first
version used mpv as a dependency. My newer one doesn't. But even then, this would not exist
without AI.

**So don't take its word for it, or mine.** [Find the right guide](docs/README.md) for what you want
to do. [Timing](TIMING.md) explains how each film frame gets its flashes, and
[the measurements](DESIGN.md#3-timing) say what was tested and
[how far to trust it](DESIGN.md#how-far-to-trust-these). If you find something wrong, please say so.

**I am not scared of scope expansion.** Games, consoles, Windows, your weird monitor: if it sounds
like too much for a video player, [tell me anyway](https://github.com/cynd22/beamplay/issues/new/choose).
[Here is where I want help](#help).

A band of light moves down the picture, one step per refresh, the way a tube did it. That cuts
the blur you get from a display that holds every frame still.

> **This player flashes the screen. If your CPU or GPU is occupied, the flashing turns uneven
> and it hurts everyone's eyes. DO NOT OCCUPY THE CPU OR GPU.**
>
> It can be uncomfortable if it flashes and skips frames. Don't burn your eyes: stop the film,
> and [look for issues on your machine](#are-you-having-issues). Press <kbd>/</kbd> to see the
> [missed refreshes](docs/controls.md#details), close what is busy, and use
> [direct KMS](docs/kms.md) if you can.
>
> Don't use this player if you or anyone who can see the screen has photosensitive epilepsy,
> or has reacted badly to flashing light.

**[Build it from source](docs/install.md)** ·
[Choose your monitor](docs/kms.md#choose-the-monitor) ·
[Watch in direct KMS](docs/kms.md) ·
[Controls](docs/controls.md) ·
[Fix a problem](docs/troubleshooting.md) ·
[Report a problem](docs/reporting.md)

This is a source preview. It was made and watched on one machine.
[Known issues](KNOWN-ISSUES.md) lists what is wrong.

## What it needs

- **Linux.** Direct KMS needs no desktop. A window needs KDE Plasma 6 on Wayland.
- **An HDR monitor.** For a window, HDR must be switched on. There is no SDR mode: without HDR it
  does not start.
- **240 Hz.** It [plans for 120 to 480 Hz](#sweeps-per-second). 240 is what has been watched.
- **An AMD card with Mesa.**
- **Nvidia is a different situation. I need help making it work on Nvidia, Intel and other
  systems.** [Where Nvidia stands](#nvidia).

## Build it from source

**[How to build it, step by step](docs/install.md).** One install command, one build command.

| System | Status on 31 December 2026 | How |
|---|---|---|
| Arch and relatives | Builds, passes every test, plays films | [Arch](docs/install.md#arch) |
| Fedora 45 | Builds, passes the offscreen tests | [Fedora](docs/install.md#fedora), then [codecs](docs/install.md#fedora-and-opensuse-video-codecs) |
| Ubuntu 26.10, Debian testing | Builds, passes the offscreen tests | [Debian and Ubuntu](docs/install.md#debian-testing-and-ubuntu) |
| openSUSE Tumbleweed | Builds, passes the offscreen tests | [openSUSE](docs/install.md#opensuse-tumbleweed), then [codecs](docs/install.md#fedora-and-opensuse-video-codecs) |
| Nix | Built, the library opens. Packaging has changed since | [Nix](docs/install.md#nix) |
| Debian 13 | Does not build: its libraries are too old | |
| Other Linux | Not tried | [What to install](docs/install.md#any-other-linux) |

Films have been played on a display on Arch only.

## Watch something

1. Open the library: `beamplay/ui/beamplay-ui`
2. Choose your screen in **Settings → Display → Output**. If you don't, it uses the one screen
   with HDR on, and DP-1 when it cannot tell.
3. Press <kbd>Ctrl</kbd>+<kbd>O</kbd> and pick a film.

The beam starts by itself after a steady second of fullscreen playback, at 49.5 sweeps a
second or more. To stop it doing that, switch off **Settings → Playback → Beam on
automatically** before you open a film.

| Key | |
|---|---|
| <kbd>B</kbd> | Beam on or off. It can start slower flashing too, so don't press it to be safe |
| <kbd>1</kbd> to <kbd>9</kbd> | Looks |
| <kbd>/</kbd> | [Details](docs/controls.md#details): missed refreshes, and whether motion is even |
| <kbd>Space</kbd>, <kbd>←</kbd> <kbd>→</kbd> | Pause, seek |
| <kbd>T</kbd> | Tune the look |
| <kbd>Esc</kbd> | Close the menu or go back to the library |

One file, without the library, beam off until you press <kbd>B</kbd>:

```sh
beamplay/beamplay monitors          # the names for --output
cd beamplay && ./beamplay play --fullscreen --output DP-1 --look presets/sd480.toml FILE
```

## Are you having issues?

- **Do you have Firefox entirely loaded into RAM?** Close it. The system lets 15 programs go
  ahead of the others, and a browser can take most of those places. Then the beam has to wait
  its turn.
  I did exactly this, testing on New Year's Day, like an idiot.
- **Is something using your CPU or GPU?** A game, a render, a build, a backup. Stop it.
  [Small things count too](#how-much-shit-fucks-with-things).
- **Are you in a window? KWin lets this happen.** KWin draws your whole desktop, on every
  monitor. When anything on it is slow to draw, KWin makes the film wait. beamplay cannot stop
  it from inside a window. **[Direct KMS](#use-direct-kms) is what you want.**
- **Is variable refresh rate (VRR) on?** Turn it off. The beam needs a fixed rate.
- **Is your drive full of logs?** [Here is where they are and how to clear them](docs/reporting.md#if-logs-fill-your-drive).

Press <kbd>/</kbd> while a film plays. If **System priority** says refused, it's the browser
one. **Missed, last minute** tells you whether what you just closed helped.

**Please send details, I can't fix it without them.** One command gets them:
`beamplay/beamplay report > report.txt`. Attach that file and say what you saw. Issues without
details get closed, and reopened when you add them.

Still broken? [Troubleshooting](docs/troubleshooting.md), then [report it](docs/reporting.md).

## How much shit fucks with things

A lot. All of this was measured on one machine, a Ryzen 5 5600X and an RX 9060 XT at 240 Hz.
The player has 4.17 ms for each refresh.

**Leaving Firefox open.** Same film, same minute, direct KMS, browser idle in the background:

| | Firefox open | Firefox closed |
|---|---|---|
| The system gives the player priority | **Refused** | Given |
| Refreshes that were slow to draw | 35, then 265 when run again | **1** |
| Time it ran with less to spare than it should | 5 s, then 12 s | None after start-up |

Nothing was missed in any of the three. It was just closer to the edge, for nothing.

**Small things in the background, in a window.** Before: about 9 missed refreshes every 10
minutes. After switching these off: **3 in 81 minutes.**

- A network monitor that listed every connection, every 10 seconds. The misses came on that
  same 10-second beat, and the beat went away with it.
- A desktop widget that read the graphics card's temperature every second.
- A mouse utility in the tray that woke up every second.
- Backups that started during a film.

They were switched off together, so only the first is proven by itself.

**Notifications.** Two of the misses left after that came within 40 ms of a message popping up.

**Anything that takes 5 ms to draw, on any monitor.** In a window, KWin skips a refresh for it.
That happened in 15 of 25 one-minute tests, on a quiet machine.

None of these looks heavy. That's the point: **it doesn't have to be a game to fuck with it.**

## Use direct KMS

**This is the recommended way to watch with the beam on.** The beam needs a new step every
refresh, and at 240 Hz that is every **4.17 ms**. Miss one and you see it.

### Why it beats a compositor

A compositor is the program that draws your desktop. On Plasma that is KWin. In a window,
beamplay never touches the monitor: it hands each picture to the compositor, which mixes it
with everything else on the desktop and then decides when to show it.

So every refresh has one more program in the way, and **it has its own work to finish inside
the same 4.17 ms**:

| At 240 Hz, 24 fps film | In a window, through KWin | Direct KMS |
|---|---|---|
| KWin's own drawing, each refresh | 1.3 ms usually, 5 ms on a bad one | None |
| What a 5 ms draw on any monitor does | **The film misses a refresh** | KWin is not drawing |
| Extra delay beamplay can take before it misses | 6.8 ms | **11.8 ms** |
| Missed while that was measured | 2 of 16,230 | **0 of 13,759** |

That is not a bug in beamplay, and it cannot be fixed from inside a window. The compositor
always goes last. **KWin lets this happen. Direct KMS is how you stop it.**

**We doubt any compositor gets out of this.** Drawing everything together is their job, so they
all need a slice of every refresh. We have only measured KWin. If yours does better, send the
numbers. (Unless you're running GNOME 2. If so, get help.)

### How it works

**In direct KMS,** beamplay owns the monitor. KMS is the part of Linux that puts pictures on
a screen, and it lets only one program do that at a time. beamplay switches to another text
console, like pressing <kbd>Ctrl</kbd>+<kbd>Alt</kbd>+<kbd>F3</kbd>. KWin lets go of the
monitor, beamplay takes it, and its pictures go from the graphics driver to the screen.

```text
Window:      beamplay → graphics driver → compositor → KMS → monitor
Direct KMS:  beamplay → graphics driver ─────────────→ KMS → monitor
```

**Direct KMS does not need Plasma.** It asks the kernel and the monitor for everything, so it
is built to run beside any desktop, or with none. It has been watched next to Plasma only.

Plasma is not closed while you watch. It waits on its own console with your programs still open, and comes
back when you press <kbd>Esc</kbd>. Those programs can still keep the CPU and GPU busy, so
close the heavy ones here too. [The whole story, layer by layer](docs/kms.md#the-layers-top-to-bottom).

- [Play one film from a text console](docs/kms.md#how-to-run-it)
- [Start the helper by hand](docs/kms.md#starting-the-host-by-hand), then turn on **Direct
  display** in the library's toolbar
- [Install the console service](docs/console-service.md), so the library starts it for you
  (Arch and relatives). It lets your account onto that console without a password:
  [what it grants](docs/console-service.md#what-installing-grants)
- [Get out if it hangs](docs/kms.md#if-the-player-hangs). Read this first: the keyboard
  cannot do it

## What has been tested

One machine: Radeon RX 9060 XT, 4K 240 Hz QD-OLED on DisplayPort, 24 fps film, beam on. It
runs Mesa 26.3 and KWin 6.8 now.

| | Window | Direct KMS |
|---|---|---|
| Protocols | Wayland `wp_presentation` 2, colour management 3, HDR10 | `VK_KHR_display`, `VK_KHR_present_wait`, HDR10 |
| Longest logged run | 81 minutes, 3 missed refreshes | 4 minutes, 0 missed refreshes |
| Extra delay it tolerates, median | 6.8 ms | 11.8 ms |
| Missed in the delay test, without added delay | 2 of 16,230 | 0 of 13,759 |

[How it was measured](DESIGN.md#window-mode-and-direct-display). Intel cards, LCDs and other
desktops are untested.

### Nvidia

**Nvidia is a different situation, and I need help making it work.** It has only run on AMD so far.

- beamplay has not been started on an Nvidia card. It has no code for one make of card, so it
  should build. It needs a Vulkan driver that offers HDR10.
- **If you have one, this is where you can help most:** build it,
  [run the tests](CONTRIBUTING.md#run-the-tests-on-your-machine), and send the file. A refusal to
  start is a real result.
- [The old Nvidia player](contrib/nvidia-2070-super/README.md) is here too, **purely
  experimental**. I ran it on an RTX 2070 Super in July 2026 and haven't in fucking ages. It was
  repaired in January 2027 without the card. It is a separate, smaller player: SDR, no sound.

## Sweeps per second

Planned sweeps per second for constant-rate video with SD 480, rounded to the
nearest Hz. The film, 30 and 60 columns also cover 23.976, 29.97 and 59.94 fps.

| Panel | 24 fps film | 25 fps | 30 fps | 50 fps | 60 fps |
|---|---|---|---|---|---|
| 120 Hz | 48 † | 50 | 60 | 50 | 60 |
| 144 Hz | 72 | 25 † | 60 | – | 60 |
| 240 Hz | 96 | 100 | 120 | 50 | 60 |
| 360 Hz | 96 | 100 | 120 | 50 | 60 |
| 480 Hz | 96 | 100 | 120 | 50 | 60 |

† Manual start with <kbd>B</kbd> once ready. A dash means no compatible cadence.
Only the 240 Hz row has been tested with the beam on a real display.

What counts as a burst of misses, which turns the beam off: four stalls starting, or more
than 24 refreshes missed, within one second. Misses up to 100 ms apart are one stall.

At 240 Hz the player plans four sweeps per 24 fps picture. It does not invent
new frames, so fast pans can show repeated edges.

## What it does

- **Rolling beam**, timed from what the display reports it showed. Each colour channel stays
  under 95% of the monitor's reported peak.
- **CRT looks:** scanlines, masks, tube colour, phosphor decay and glow. SD 480 and PAL 576
  turn the picture into 720 × 480 or 720 × 576 video first, so 720p, 1080p and 4K sources are
  downsampled. HD looks keep the source's lines.
- **Beam only:** no CRT texture, just the beam.
- **Library:** folders, playlists, resume, tracks and looks per folder, chapters, media keys.
- **Source repair:** debanding, and deflicker for unsteady film scans.

Video is decoded on the
processor, and only text subtitles are drawn.

## Help

**We are looking for maintainers.** One person makes this, on one machine. If you know Linux
graphics, KWin, Wayland, Go, colour, or you just have another monitor and patience, you are
wanted. [Say hello in an issue](CONTRIBUTING.md).

### If you make it work on your machine, make a PR

**Especially if you did it with agents.** Get them to explain it properly, and give the data
from the logs we already write: `beamplay/beamplay report > report.txt`.
[What to put in it](CONTRIBUTING.md#you-made-it-work-on-your-machine).

**Ask your agent to run the tests too.** They take 10 to 15 minutes, nothing flashes, and they
help me heavily: I know my machine, I need details on yours.

1. **Run my tests unchanged first.** That gives a result we can compare with mine.
2. **Then have your agent add a test for the thing that broke on your machine.** If my tests all
   passed while your picture was wrong, yours is the one that finally caught it, and we keep it.

```sh
sh beamplay/scripts/test-my-machine.sh
```

It leaves one file to attach. [What to expect from it](CONTRIBUTING.md#run-the-tests-on-your-machine).

### The big one: keep the other monitors alive

Direct KMS takes the whole desktop away, second and third monitors too. **I want beamplay to
own the film's monitor while the desktop keeps running on the others, without touching
beamplay's timing.**

**No patched kernel. No patched KWin.** It has to work on a normal system. That leaves:

- **KWin offering it itself.** Linux can already lend one monitor to one program: a **DRM
  lease**, which VR headsets use. The kernel allows it for any monitor. **KWin is what says no:**
  it only lends headsets. [A change that adds a setting for it](https://invent.kde.org/plasma/kwin/-/merge_requests/8787)
  has been open since February 2026 and needs someone to pick it up.
- **Desktops that already have the setting.** GNOME 48 and niri 26.12 can lend a normal monitor.
  beamplay cannot borrow one yet, and we have not tried either.
- **A small compositor** that looks after the other monitors while beamplay has the film's.

**Nobody knows whether borrowing saves the timing.** All monitors on one card still share one
driver, and it may make them wait for each other. Measure that first.
[What we checked, and how](reviews/2027-01-01-drm-lease.md).

### Windows and Mac

Neither is started. **Help wanted.**

- **Windows may be easier than Linux was.** It can show a fullscreen program almost directly on
  one monitor while the others carry on. Nobody has tried it with this beam. The beam, the looks
  and the sweep planner should carry over. [The display and timing part](beamplay/internal/present)
  is written for Wayland and KMS, and needs writing again.
- **Start small:** a test program that only draws a beam step every refresh and counts the misses.
  If it holds for ten minutes at 240 Hz in HDR, the rest is worth doing.
- **It needs PowerShell scripts** to install it, build it, run the tests and make the
  [problem report](docs/reporting.md), so sending one is as easy as it is on Linux.
- **Mac is the odd one.** Vulkan runs there through a layer on top of Apple's Metal, and HDR and
  display timing work Apple's way. If you know Metal, say hello.

### Everything else

- **[Try it on your hardware and say how it went](docs/reporting.md).** A refusal to start counts.
- **[Send a change](CONTRIBUTING.md).** AI-written ones are welcome and get tested properly.
- **Window timing:** KWin and Wayland presentation knowledge.
- **Games:** planned. gamescope runs the game, beamplay draws the beam over it in direct KMS.
  Only the timing has been tested: Celeste at 240 Hz in HDR for 67 seconds, 141 of about
  16,080 refreshes missed. No beam has been drawn on a game yet.
- **The console service** on Fedora, Debian and openSUSE.

## Read more

- [All the guides, by what you want to do](docs/README.md)
- [Design and measurements](DESIGN.md) and [how a picture gets to the screen](docs/how-a-picture-gets-to-the-screen.md)
- [Looks](beamplay/presets/README.md), [picture features](docs/features.md) and [settings](docs/settings.md)
- [Library](beamplay/ui/README.md), [command line](beamplay/README.md) and [direct playlists](docs/console-playlist.md)
- [Timing](TIMING.md), [testing](TESTING.md) and [sources](SOURCES.md)
- [Changelog](CHANGELOG.md) and [security](SECURITY.md)

## Licence and credits

Copyright the beamplay authors. Free software under the GNU General Public License,
version 3 or later. See [LICENSE](LICENSE) and [THIRD-PARTY.md](THIRD-PARTY.md).

The beam is based on the MIT-licensed CRT Beam Simulator by Mark Rejhon (Blur
Busters) and Timothy Lottes. The default grille adapts CRT Guest Advanced by guest(r)
and Dr. Venom, through mpv-retro-shaders (GPL-2.0-or-later). beamplay is not
affiliated with or endorsed by Blur Busters.
