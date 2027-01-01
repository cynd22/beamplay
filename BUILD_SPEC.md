# beamplay: spec

Sections 4.3, 4.5 and 4.6 are numbered to match references in the code.
See [design and measurements](DESIGN.md) for the evidence and limits.

## 1. What it's for

Beamplay draws film and TV with a simulated CRT beam on a fixed-refresh
Linux HDR display. The reference setup uses a Gigabyte MO27U2 240 Hz
QD-OLED. The goals are to reproduce the tube's spatial detail, reduce
hold blur by timing a rolling beam to hardware refreshes and report
when playback cannot sustain it. Repeated sweeps can produce multiple
edges. Flicker and seams can be visible. See [planned rates](DESIGN.md#cadence-planner).

Non-goals: frame interpolation, SDR desktops, other OSes and variable
refresh rate (VRR). Other setups remain unproven.
HDR *sources* should play (tone-mapped) but get no
beam guarantees. Only the MO27U2 is tested, but display facts are probed
rather than identified by a monitor-brand allowlist. Local assumptions and
fixed diagnostic sizes/rates remain; see [machine assumptions](docs/machine-assumptions.md).

## 2. Probed, not assumed

In window mode the player reads the output mode, KWin's SDR reference and peak
luminance, HDR state and Night Light, and qualifies hardware vblank timing
from presentation feedback. Probed values are used for the run and never
saved. Overrides exist as flags/config keys for when a probe is wrong. Direct mode
(`play --kms`) skips KWin and requires configured reference/peak light;
the peak is bounded by the monitor’s EDID and startup refuses a missing EDID peak.
The software ceiling uses that bounded peak. Its sampled kernel feedback can
invent or hide misses; see [direct mode](docs/kms.md).

## 3. Shape

```
per source frame   software decode → optional deband → colour/scale
                   → optional deflicker → subtitles → tube colour/spot
                   → scanlines, diffusion and separate halo → prepared picture
per CRT cycle      rotate a 3-deep history of prepared pictures
per panel refresh  beam → grille → halo + black lift → ceiling → PQ + dither
                   → present through Wayland/KWin, or direct mode
```

The player prepares each source frame once and reuses it across sweeps. The refresh pass still runs at
panel rate; optional effects and GPU load determine its actual cost. The
renderer uses `present.Display` for either native backend; scripted
end-to-end tests supply offscreen images and feedback through that interface.
Commands explicitly wire renderer/window capabilities; the input/control
loops do not discover them by probing concrete renderer types.

## 4. Stages

### 4.1 Media
FFmpeg demux/decode uses software in normal playback. Shared-device GPU
decode exists in diagnostic tests, but is not requested by the player. It
handles arbitrary-byte paths, bogus header rates (e.g. 500/21 snapped to the
measured rate), interlaced sources (deinterlace to field rate), and VFR
(see §4.6). Untagged colour gets an explicit, logged guess (e.g. NTSC
primaries for Japanese DVD sources even at 576 lines); `color_profile`
overrides it.

### 4.2 Picture and signal
- **SD raster.** SD 480 and PAL 576 set `tube_lines` to 480 or 576
  whatever the file, with up to 720 samples per line
  (`tube_samples` auto), on a 4:3 tube for pictures up to ~1.54:1 and a
  16:9 tube for wider ones; scope films are letterboxed in lines, narrower
  pictures pillarboxed in samples, and the bars are PQ code 0. A shader
  whose picture window needs more lines than the file has resamples the
  file up to them: a 576-line shader plays a 480-line NTSC file on 576
  lines, like a DVD player set to PAL output.
- Order for the line count: config/flag `tube_lines` → file height
  (`tube_lines = 0`, the HD looks). Detection of an upscale's real lines
  (`internal/tubedetect`; a DVD upscale is 480 real lines in a 576 file) exists
  but is **parked**: the viewer picks 480 or 576 by shader.
- Resample vertically to the tube count (down from a taller file, up from
  a shorter one; libplacebo, once per source frame), then draw one
  scanline per tube line, area-integrated, at the pitch `scanline_fit` picks: `integer` (the config default; may border), `fill`
  (fractional pitch, fills the height; the SD shaders) or `overscan` (crops).
- More than 576 lines: no scanlines.
- Optional: guest preset path (`--guest` + mandatory LUT). Deband and
  deflicker are source fixes layered over the shader, both off by default.
  Deband runs on source planes before scaling/colour conversion; deflicker
  measures and adjusts the film before subtitles. See [presets](beamplay/presets/README.md).
- **Subtitles** (ASS/SSA, libass) are part of the picture, like burned-in
  subs on a TV: libplacebo blends them (as a `pl_overlay`) onto the picture
  render, so they go through scanlines, beam, mask and the output ceiling.
  libass's frame is the picture as rendered (width × tube lines when
  scanlines are on). Startup ASS/SSA events normally arrive from the main
  demuxer. Explicit embedded SRT, WebVTT and mov_text use a separate
  reader and FFmpeg conversion to ASS, as do text track switches that
  need conversion. Optional `subtitle_style = "fansub90s"` uses pale yellow outlined system-font
  dialogue; positioned signs and inline tags have documented exceptions
  ([fansub style](beamplay/README.md#fansub-subtitle-style)). File styling is
  the default. Bitmap subs (PGS) are not rendered yet.

### 4.3 Beam
The plain pulse adapts the [Blur Busters CRT Beam Simulator](beamplay/testdata/upstream/crt-simulator.reference.glsl).
It uses three cycles of history, a per-channel photon budget
`min(b·fph·gain, fph)`, emission as early as possible, hard-edged one-refresh
windows. The CPU reference `internal/beamref` and the GPU shader must agree
(tests check this). The plain pulse conserves each row's energy per cycle.
Softened windows also tile mathematically, but the three-cycle history drops
some near-white light on bottom rows: at fph 2, gain 1 and soften 0.4, white
at row 99.9% loses 2.45025%; the comfort presets' soften 0.5 loses 3.0752%
there. `beamref.TestSoftHistoryLoss` pins the loss; arithmetic is unchanged
pending the decision on keeping softening.
Beam variations: `fph_slew` (on by default at 0.001, only for whole-number
ratios: moves the refresh hand-off), `seam_soften`, `min_flash`, and `phosphor_decay`.
The last three default off in config. The main SD and WEGA presets enable
decay at 0.25 refreshes. Decay replaces `seam_soften` and `min_flash`.
Each flash holds, then fades exponentially. The shader integrates the
light over each refresh. Finite history
truncates the tail; if it overlaps the next flash, the one-slot clamp also
discards light. At gain 1 and decay 0.25, flat white loses about 1.5% at fph 2
and 1.2% at fph 2.5 averaged over rows (worst row 4.6% and 2.1%).
These are model calculations for a uniform field.
See [the decay review, §2b](reviews/2026-11-12-phosphor-decay.md#b-energy-loss-with-decay-code-review-findings-1-and-2).

`flash_balance` is experimental, defaults off and is in no preset: each
channel takes the flash timing of the pixel's brightest channel at a
proportionally lower level, intended to reduce coloured fringes on motion.
It has not yet been judged on a display.
The plain pulse keeps each channel's energy; dimmer channels inherit the
longer profile's decay/soften losses. Grey is unchanged. See
`reviews/2026-11-12-colour-balanced-flash.md`.

### 4.4 Mask
The grille stays aligned with panel pixels. When mask strength varies with
brightness, the renderer can apply it separately to each contributing sweep.

### 4.5 Output and brightness
- The video shader caps each linear channel at 0.95 × the peak supplied
  to the player. Desktop overrides can replace probed values. The shader
  scales relative PQ by 203 divided by reference white, encodes PQ,
  applies temporal dither and enforces the corresponding 10-bit code cap.
  These limits describe video values. Physical light requires measurement.
- Budget: `W = S × gain × mask_transmission × scanline_transmission × Y`
  (Y the tube white's luminance). You choose W (`white_nits`); if the slot S
  (plus, for a look with halation, the black lift and the halo's peak,
  strobed and 0.4 masked by default) would exceed the ceiling, W is
  lowered. Computed maxima at peak 400: ~247 nits HD (mg grille at 0.7, no halation), ~195 SD with scanlines and that
  grille, 220 for the SD default shaders (grille 0.5, halation 0.025); per
  preset in `beamplay/presets/README.md`.
- A visual T4 match on the reference setup suggested about 10% less
  brightness than expected for pulses above roughly 280 nits. This
  remains unverified by a light meter.

### 4.6 Timing
- Beam phase comes from an integer hardware vblank index: kernel DRM
  timestamps matched to presentation feedback, else timestamp-derived
  indices with measured-period regression. KWin reports no MSC; that's fine.
- The planner chooses a rational number of panel refreshes per sweep
  (`fph`). Fixed-rate plans target whole repeats at a nominal speed
  change within ±0.5%. The initial grid requires fph ≥ 2 and denominator
  ≤ 5. The optional seam nudge comes afterwards. Actual speed follows
  measured refresh. VFR and pulldown keep timestamps at speed 1.
- At 240 Hz the default targets are 96, 100 and 120 sweeps/s for 24, 25
  and 30 fps respectively, then nominal source rate above 30 fps. True
  VFR targets 60 Hz. `crt_hz` requests a target. See [timing](TIMING.md)
  for the difference between a plan and actual picture changes.
- Three frames in flight by default (`present_queue`, 1–6). Each frame
  targets the refresh it will land on. See [frame hand-over timing](TIMING.md#frame-hand-over).
- **B** only enables the beam with qualified timing. In ordinary playback a burst of
  missed presents turns it off: 4 miss episodes (misses more than 100 ms
  apart) within 1 s, or more than 24 raw misses within 1 s
  (`pipeline.Safety.Missed`). A change of the fullscreen output (another
  display, pixel size or properties) hides the window and ends the player; a
  restart re-probes. Only a windowed player may sit on another monitor.
  Native startup also requires one uninterrupted second of qualified picture
  presents after the first decoded picture; black startup frames do not count.
  Skips, discards, discontinuities and timing loss restart that wait. This
  gate never enables the beam by itself (`player/startup_beam.go`).

### 4.7 Audio
SDL3 output with per-device latency offsets (`audio_device_offset`), volume
and live track switching. Audio free-runs at the planned speed: no
pause/clear/re-seek on a stale video clock, no trimming of blocks that
overlap by under 10 ms; pause and seek still apply. The only correction is
slow drift correction (`audio_drift_correction`, on by default): the ratio
bends by at most ±200 ppm, at most 6 ppm per 30 s, toward the offset taken
after each anchor, so the device-vs-panel clock mismatch does not build up
on long films (`internal/audio/drift.go`). It never removes the
offset an anchor leaves. Whole-Hz truncation in SDL was the main measured
slow-drift cause; nearest-Hz requests now reduce that bias, and latency
estimates use the applied rate. A separate restart-alignment path prepares
sound while paused, trims it against a fresh clock, then resumes. A cold
SDL device first consumes startup silence; alignment follows once its queue
starts draining (no consumption for two seconds becomes an audio error). This check repeats at
restarts, including after a long pause, and logs `audio_device_warmup`
(`internal/audio/startup.go`). After ten
failed alignment checks it resumes with the offset logged rather than
staying silent. Seek alignment and long-film sync still need listening;
latency is not measured acoustically on real Bluetooth/wired devices.

### 4.8 Control
Esc closes an open menu or settings panel before leaving playback. The
standalone player quits. Under the library, leaving playback returns to
the library. Console handovers use the player's own controls. See
[controls](docs/controls.md) and the [protocol](beamplay/ui/PROTOCOL.md).

Each player starts with the beam off. An enabled beam can carry across
files in the same process. Folders normally requests automatic start once
timing qualifies, subject to a 49.5 Hz threshold on the planned sweep
rate. **B** also allows slower compatible rates. Media errors withdraw
the beam.

## 5. Knobs

Every key and default is in [settings](docs/settings.md), generated from
`beamplay/internal/config/keys.go`; `beamplay/config.example.toml` is a
commented example, not an exhaustive table: user keys
(output, audio, display overrides) and look keys (brightness, cadence,
scanlines, mask, beam spot, CRT look). Constants: emission window shape (by
default) and the 0.95 × peak ceiling.

## 6. Where it's going

Open questions include sustained direct playback, physical sound alignment
after seeks and over a full film, colour-balanced flash, decay settings
and subtitle readability. Timing logs and render-loop tests do not measure
physical scanout or acoustic sync.

Parked: wiring tube detection into play. The default SD/WEGA shaders fix
`tube_lines` at 480 or 576 and the viewer picks which per file.
