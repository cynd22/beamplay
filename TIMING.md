# Timing and cadence

Cadence is the pattern of sweeps and repeated pictures. See the
[planner table](DESIGN.md#cadence-planner) for different display rates.
The examples here use the reference display at nominal 240 Hz. Run
`kscreen-doctor -o` in the desktop session to find your own mode.

## The model

- **Panel Hz** is the refresh rate. The player plans for the opened mode
  and uses presentation feedback to estimate the actual rate.
- **CRT Hz** is the sweep rate. Divide panel Hz by `fph`, the number of
  refreshes per sweep. At 239.998 Hz, `fph = 5/2` gives 95.9992 sweeps/s.
- **Fixed-rate video.** The planner seeks a whole number of sweeps per
  picture. The initial `fph` must be at least two and have a denominator
  no greater than five. For example, 5/2 repeats its phase every two
  sweeps. The planned speed must stay within ±0.5% of normal.
- **Seam movement.** With a whole number of refreshes per sweep, the
  handover between refreshes stays in one place. By default `fph_slew`
  adds 0.001 to these ratios when speed permits. At 240 Hz a 30 fps
  source then gets 240 ÷ 2.001 ≈ 119.94 sweeps/s, or about 29.985
  pictures/s. Audio follows playback speed.
- **Mixed rates.** True variable frame rate (VFR) keeps the original
  timestamps at normal speed. The player looks for a grid within ±0.5%
  of the requested rate, normally 60 Hz. For fixed-rate video with
  pulldown, the player rounds a positive target to whole Hz before
  searching. Both modes can repeat individual pictures unevenly.

## Frame hand-over

The default queue holds up to three display submissions. At 240 Hz a
refresh takes 4.17 ms, so three frames give about 12.5 ms of lead, two give
8.3 ms and one gives 4.2 ms when every frame arrives on time. Set
`present_queue` in the config or pass `--present-queue N` to `play`.

Each frame occupies one slot until the desktop reports it shown or discarded,
or until the direct driver reports its flip. When the slots are full the
player waits before drawing another frame. Vulkan may allocate extra images
for the driver and the picture currently on screen. Those images can sit
idle. If the display cannot report frame completion, startup refuses a
one- or two-slot queue.

If you are changing when window playback draws, or want to try `pacing = "compositor"`, read
[compositor pacing](docs/pacing.md). It is an experiment and off by default.

Beam phase follows the last observed refresh and the number of frames already
submitted since it. The miss counter uses gaps in reported refresh numbers
or timestamps. In direct mode a late counter sample can hide or invent a
miss. Audio takes its cue from the frame being
drawn. With a short queue the audio worker advances that cue by the one or
two refreshes removed, at the current playback speed, so the saved device
offset still refers to the usual three-frame calibration. The physical
sound-to-picture alignment at these depths still needs measurement.

## What "flashes per frame" means for your eyes

One sweep per picture avoids repeated flashes of that picture. Several
sweeps raise the flash rate without adding new motion. An eye following
a moving object can see repeated edges. At 96 sweeps/s, the plan for
24 fps film repeats each picture four times. Animation can also reuse
the same drawing across successive pictures. Actual picture changes
depend on timestamps and readiness.

The beam starts off in each player. Folders requests automatic activation
by default after timing qualifies at a planned rate of at least 49.5 Hz.
Slower rates require manual activation with **B**. A change of more than
1% into a rate below that threshold switches off an active beam. A beam
already enabled can otherwise carry over between files in the same player.
See [controls](docs/controls.md) for the automatic start setting.

## Which sweep a picture starts with

At a fixed frame rate each picture gets its planned number of sweeps by count
(`renderLoop.pictureDue`). Timestamps alone gave some pictures one sweep more
and their neighbours one fewer, because they fall due next to a sweep boundary
and Matroska rounds them to a millisecond. The clock still corrects a picture
that is nearly a sweep early or late. Pulldown and variable frame rates use
timestamps.

## Defaults for 240 Hz

| Source | Nominal sweeps/s | Planned repeats before seam adjustment |
|---|---|---|
| 59.94/60p, 50p | 60 / 50 | One per picture |
| 480i/576i TV deinterlaced to field rate | 60 / 50 | One per field |
| 29.97/30p | 120 | Four per picture, fph 2 |
| 25p | 100 | Four per picture, fph 12/5 |
| Mixed rates (true VFR) | 60 | By timestamp |
| 23.976/24p | 96 | Four per picture, fph 5/2 |

With other settings fixed, the model gives 120 and 96 Hz the same light
budget. The actual average light depends on pulse shape, clipping and
the display. [Decay calibration](docs/decay-calibration.md) compares pulse
settings on a panel near 240 Hz.

## Candidates at 240 Hz

These nominal examples follow `TableCadences` in
`beamplay/internal/clock/planner.go`, before seam adjustment. The table
starts at 45 sweeps/s. The runtime planner can choose lower rates.
The speed column assumes the nominal panel rate.

| content | played as (speed) | CRT Hz | flashes/frame | fph = panel/CRT | fph kind |
|---|---|---|---|---|---|
| 23.976 | 24 (1.0010) | 48 | 2 | 5 | integer |
| 23.976 | 24 (1.0010) | 72 | 3 | 3.333 | rational (10/3, repeats every 3 cycles) |
| 23.976 | 24 (1.0010) | 96 | 4 | 2.5 | rational (5/2, repeats every 2 cycles) |
| 23.976 | 24 (1.0010) | 120 | 5 | 2 | integer |
| 24 | 24 (1.000) | 48 | 2 | 5 | integer |
| 24 | 24 (1.000) | 72 | 3 | 3.333 | rational (10/3, repeats every 3 cycles) |
| 24 | 24 (1.000) | 96 | 4 | 2.5 | rational (5/2, repeats every 2 cycles) |
| 24 | 24 (1.000) | 120 | 5 | 2 | integer |
| 25 | 25 (1.000) | 50 | 2 | 4.8 | rational (24/5, repeats every 5 cycles) |
| 25 | 25 (1.000) | 75 | 3 | 3.2 | rational (16/5, repeats every 5 cycles) |
| 25 | 25 (1.000) | 100 | 4 | 2.4 | rational (12/5, repeats every 5 cycles) |
| 29.97 | 30 (1.0010) | 60 | 2 | 4 | integer |
| 29.97 | 30 (1.0010) | 90 | 3 | 2.667 | rational (8/3, repeats every 3 cycles) |
| 29.97 | 30 (1.0010) | 120 | 4 | 2 | integer |
| 30 | 30 (1.000) | 60 | 2 | 4 | integer |
| 30 | 30 (1.000) | 90 | 3 | 2.667 | rational (8/3, repeats every 3 cycles) |
| 30 | 30 (1.000) | 120 | 4 | 2 | integer |
| 50 | 50 (1.000) | 50 | 1 | 4.8 | rational (24/5, repeats every 5 cycles) |
| 50 | 50 (1.000) | 100 | 2 | 2.4 | rational (12/5, repeats every 5 cycles) |
| 59.94 | 60 (1.0010) | 60 | 1 | 4 | integer |
| 59.94 | 60 (1.0010) | 120 | 2 | 2 | integer |
| 60 | 60 (1.000) | 60 | 1 | 4 | integer |
| 60 | 60 (1.000) | 120 | 2 | 2 | integer |
| 119.88 | 120 (1.0010) | 120 | 1 | 2 | integer |
| 120 | 120 (1.000) | 120 | 1 | 2 | integer |
