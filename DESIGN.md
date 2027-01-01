# Design and measurements

How beamplay puts a rolling beam on video, why it is built this way, and what
has been measured. "Reference setup" means a 27-inch 3840 × 2160 QD-OLED at
239.998 Hz in HDR, a Radeon RX 9060 XT with Mesa RADV, and KDE Plasma on
Wayland. Every measured number here comes from that one setup.

## 1. Signal path

```text
file -> FFmpeg decode -> optional deband -> colour and scaling
     -> optional deflicker -> subtitles -> tube and glow textures   per source frame
     -> beam, grille, glow, black lift, HDR10 (PQ)       every panel refresh
```

The player reuses processed pictures between source frames. Each refresh
combines up to three sweeps of picture history and maps the result to HDR.

### Tube raster

SD 480 and PAL 576 use 720 samples across and 480 or 576 lines. Once per
source frame libplacebo fits the image inside a 4:3 or 16:9 tube, adding bars
where needed. The table assumes a source that fills the tube, with room
for 720 samples across. Narrower output rectangles limit that width.

| Source | On a 480-line look | On a 576-line look |
|---|---|---|
| 720 × 480 | lines kept 1:1 | resampled up |
| 1440 × 1080 or 1920 × 1080 | resampled down | resampled down |
| 3840 × 2160 | resampled down | resampled down |

The renderer uses Mitchell for downscaling and Spline36 for upscaling.
At full height on a 2160-row panel, 480 lines get 4.5 rows each, 576 get
3.75 and 1080 get two. HD looks follow the source line count. The renderer
skips scanlines above 576 lines.

## 2. The beam

The beam is a port of the [Blur Busters CRT Beam Simulator](https://github.com/blurbusters/crt-beam-simulator)
by Mark Rejhon and Timothy Lottes. A lit region moves down the screen and each
panel refresh shows the part of the sweep that falls inside it. Brighter
channels stay lit for longer, because a pixel cannot exceed the panel's peak.

What beamplay adds is what continuous video needs: a cadence chosen per file,
beam phase taken from the display refresh each frame is predicted to reach, a light
budget in nits, and a cut-off when refreshes are missed. The simulator already
has a phosphor-fade effect, from how long each brightness stays lit; beamplay adds an
adjustable exponential tail.

### Why repeat the sweep

One sweep per picture avoids multiple flashes of the same image. The default
planner targets this for 50 and 60 fps video. For 24 fps film a single sweep
would flash just 24 times a second. Repeating each picture raises the flash
rate, like a multi-blade projector shutter. An eye tracking motion can see
several edges. The player does not interpolate new frames.

### Cadence planner

For fixed-rate playback, the planner looks for a whole number of sweeps per
picture. Each sweep must last at least two panel refreshes. The initial
ratio of refreshes to sweeps has a denominator of at most five. At the
nominal mode rate, the speed change must stay within ±0.5%.

The closest available sweep rate to the target wins. The targets are 96 Hz
for 24 fps, 100 for 25, 120 for 30 and the nominal source rate above that.
`crt_hz` requests a different target. A small optional adjustment then
moves stationary seams. Measured display timing adjusts playback speed.
[Timing](TIMING.md) covers mixed rates and pulldown.

Planned sweeps per second for SD 480, rounded to the nearest Hz, from
`clock.Plan` and `plan.BuildVariant` in `beamplay/internal/`.

| Panel | 23.976 / 24 fps | 25 | 29.97 / 30 | 50 | 59.94 / 60 |
|---|---|---|---|---|---|
| 60 Hz | 24 † | 25 † | 30 † | – | – |
| 120 Hz | 48 † | 50 | 60 | 50 | 60 |
| 144 Hz | 72 | 25 † | 60 | – | 60 |
| 165 Hz | – | 75 | 60 | – | 60 |
| 240 Hz | 96 | 100 | 120 | 50 | 60 |
| 360 Hz | 96 | 100 | 120 | 50 | 60 |
| 480 Hz | 96 | 100 | 120 | 50 | 60 |

† Below the 49.5 Hz automatic start threshold. Press <kbd>B</kbd> once timing
qualifies to start manually. A dash means no compatible beam cadence. Only
the 240 Hz row has been tested with the beam on a real display.

Each picture then has to get exactly its planned number of sweeps. Timestamps alone
do not achieve that: pictures fall due beside a sweep boundary, and Matroska rounds
their times to a millisecond. So the player counts sweeps and lets the clock correct
only a picture that is nearly a sweep out. Measured in the real player, offscreen, 25
seconds per start at 239.998 Hz:

| Source | Starts with uneven pictures, by timestamp | By count |
|---|---|---|
| 25 fps | 7 of 7 (40 to 80 % of pictures got 3 or 5 sweeps, not 4) | 0 of 6 |
| 23.976 fps | 1 of 7 | 0 of 6 |

On the real display, a 23.976 fps clip then gave 6,020 of 6,021 pictures their four
sweeps in direct mode, and 2,989 of 2,989 in a window.

"Uneven" allows the one picture that can settle at start-up. No refresh was missed in
the uneven runs, so a count of missed refreshes cannot show this fault. The player now
prints how many sweeps its pictures got when it exits.

A faster display can allow more sweeps per picture or more steps per sweep.
For 24 fps the planner selects 2.5 refreshes per sweep at 240 Hz and 5 at
480 Hz, before the optional seam adjustment.

### Light budget

Short flashes leave less time to deliver light. The renderer budgets for
the mask, scanlines, glow and black lift. With a 400-nit peak at 3840 × 2160,
SD 480 asks for 230 nits and the model allows about 220. The video shader
limits each channel to 95% of the peak supplied to the player before output
mapping. Player settings can override the reported desktop peak. Direct mode also
bounds it by the display's own report. Panel light can differ.

### Phosphor decay

`phosphor_decay` spreads light into later refreshes. SD 480 uses a time
constant of 0.25 refreshes, about 1.04 ms at 240 Hz. At zero, the ordinary
pulse can still be shaped by `min_flash` and `seam_soften`. With decay on,
both are bypassed.

## 3. Timing

The beam needs a new step every refresh, or every 4.17 ms at 240 Hz.
Repeating a step can leave a dark or bright band.

- The last display feedback and outstanding submissions predict the target
  refresh. The player uses that refresh number to calculate beam phase.
- The default queue holds up to three submissions. `present_queue` can shorten that in
  exchange for less slack.
- Four separate miss episodes, or more than 24 missed refreshes, within a second
  turn the beam off in normal playback. Misses up to 100 ms apart form one
  episode. The library can retry once after startup or a playback change,
  including a seek, if automatic activation is enabled and timing recovers.

**Why it stops instead of carrying on.** A beam that misses refreshes is no longer
the beam: measurements taken from it mean nothing, and the fault is nearly impossible
to debug. Nobody should think their machine can run the beam when it cannot. Stopping,
with the reason on the bar, says that something is in the way: processor time, graphics
time, or something stranger. It is also easier on the eyes, but it is a fault light and
not a medical safety feature.

**What it costs.** A short disturbance ends the beam for the rest of the film unless the
one retry applies or you press <kbd>B</kbd>.

**Where this may be wrong.** The limits are judgement. No record compares them with other
limits. They count refreshes, so 24 is a tenth of a second at 240 Hz and a fifth at 120 Hz.

### Window mode and direct display

In a window the desktop compositor receives each frame and decides when it is
shown. Direct display mode takes the monitor from a text console and queues
frames through the graphics driver with no compositor between.

*Slack* is the extra delay tolerated before a missed refresh. This is a stress
test: it pushes the beam past breaking, then backs off and repeats. It
delayed handover in short blocks with the beam on, using 24 fps film and
SD 480 for about four minutes per mode. Miss counts below cover only the
blocks without deliberate delay. Lead is relative to the predicted refresh.

| Three-refresh queue, 239.998 Hz | Window (KWin) | Direct |
|---|---|---|
| Normal handover lead | 12.60 ms | 12.59 ms |
| Smallest successful lead, median | 5.79 ms | 0.79 ms |
| **Slack, median (min to max)** | **6.80 ms** (5.80 to 7.05) | **11.80 ms** (11.55 to 12.05) |
| Refreshes missed at normal timing | 2 of 16,230 | 0 of 13,759 |

Direct mode had about 5 ms more median slack in these runs, or 1.2 refreshes.
The direct-mode results include shorter queues.

| Direct mode queue | Handed over early by | Slack, median | Missed at normal timing |
|---|---|---|---|
| 3 refreshes (default) | 12.59 ms | 11.80 ms | 0 of 13,759 |
| 2 refreshes | 8.43 ms | 7.55 ms | 0 of 16,524 |
| 1 refresh | 4.26 ms | 3.30 ms | 84 of 18,843 |

An ordinary direct run of a 1080p film clip with the default queue missed none of its
60,226 refreshes, 4.2 minutes of them with the beam on (libplacebo 7.387, Mesa 26.3.1).

### Long playback in a window

Missed refreshes with the beam on, counted by `beamplay/tools/misses_per_min.py`
from ordinary viewing. All sources are 23.976 fps with a nominal 96 sweeps per second.

| Source | Beam-on time | Missed refreshes | Per minute |
|---|---|---|---|
| 1920 × 1036, H.264 8-bit | 68.8 min | 62 | 0.90 |
| 1440 × 1080, HEVC 8-bit | 24.9 min | 22 | 0.88 |
| 1920 × 1040, HEVC 10-bit | 81.1 min | 3 | 0.04 |

These are whole films and episodes watched normally. Several background programs had
been closed before the last run. The source also changed, so the measurements cannot
isolate a cause. In direct mode the longest logged run is about four minutes; the
stress runs above are the harder test, at the edge of what the display path tolerates.

### GPU cost

Per-refresh work, rendered offscreen at 3840 × 2160 with SD 480 and the beam on,
paced for one minute at each rate:

| Paced at | Time available | Median | 99th percentile | Longer than one refresh |
|---|---|---|---|---|
| 240 Hz | 4.17 ms | 0.87 ms | 0.97 ms | 0 of 14,400 |
| 480 Hz | 2.08 ms | 0.86 ms | 1.88 ms | 28 of 28,800 |

No measured job exceeded three refresh periods. `TestDVDTubeSoak4K` reused
a decoded picture and waited for GPU completion each refresh. Sustained
decoding, presentation and physical scanout at 480 Hz remain untested.

### How far to trust these

- Direct mode reads a kernel refresh counter after each present completes. A late
  read can invent or hide a miss, so zero reported misses is not proof of perfect scanout.
- Light was not measured with a photometer. Nit figures are what the renderer
  asks for.
- Audio offset is the player's own estimate. It has not been checked acoustically
  over a long film.

## 4. Design choices

| Choice | Reason |
|---|---|
| Standalone player | The player controls the refresh queue, beam phase and light budget together. |
| Go with C at the edges | FFmpeg, libplacebo, SDL3 and Vulkan are C libraries. Scheduling, state and tests are simpler in Go. |
| HDR only, no SDR fallback | The lit fraction needs peak brightness to spare. |
| Optional direct display switch | A text console takes over the monitor. Window playback leaves the desktop available. |
| Beam off at player startup | Activation requires qualified timing and one steady second after the first picture. A file change in the same player can retain the beam. |
| Automatic start from 49.5 Hz | This leaves slower plans to an explicit press of <kbd>B</kbd>, which approves that rate for that file only, while allowing small deviations around 50 Hz. |
| Tube lines chosen by the look | It is a viewing choice. An automatic detector exists for diagnosis and playback does not use it. |
| Black borders | The video shader keeps bars at PQ zero and applies black lift within the picture. |
| 23.976 fps near 24 at 240 Hz | The 5/2 ratio gives a short repeating pattern. Audio is resampled to follow playback speed. |
| Software video decoding | The player supplies no shared Vulkan decoder device. Native HEVC and FFV1 paths are gated pending validation. |
| Library in Qt, player in its own process | Putting the video inside a toolkit window would add another layer to the timing path. |

### Chosen defaults

These are the SD 480 settings in `beamplay/presets/sd480.toml` and the
planner defaults. Other looks can change them.

| Default | Effect |
|---|---|
| 96, 100 and 120 sweeps/s for 24, 25 and 30 fps at 240 Hz | Four planned sweeps per picture, rounded rates. |
| `fph_slew` 0.001 | Moves the handover by nudging whole-number ratios where speed permits. |
| Gain 1 | Lower gain shortens the flash and reduces available light. |
| Decay 0.25 | Spreads the pulse over time in units of one panel refresh. |
| 720 × 480, RGB video link | Models a DVD raster. S-video and composite are optional. |
| Ring halation 0.025, flashing with the beam | The halo mask setting is 0.4. |
| Black lift 0.2 nits | Raises black within the picture. |
| Damper wires off | No simulated wire shadows on the grille. |
| Absolute PQ mapping | Encodes the modelled luminance directly. |

### Open questions

- How closely measured light follows the budget near peak white.
- Whether `min_flash` and `seam_soften` stay. Phosphor decay overrides both.
- Whether older looks with halation of 0.1 to 0.15 should come down to 0.025.
- What makes the compositor miss refreshes when windows are switched.

## 5. Not done

- No interpolation, by design.
- No bitmap subtitles (PGS, VobSub).
- No Dolby Vision handling.
- No SDR output, variable refresh rate, Windows or macOS support.
- No physical test on LCDs, Nvidia or Intel GPUs, or panels other than 240 Hz.
