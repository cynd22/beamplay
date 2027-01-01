# Presets

The reference setup uses 270-nit SDR white and a 400-nit peak from KDE System Settings →
Display & Monitor → HDR settings; use your output’s SDR brightness and peak brightness
values, and check what the player reads with `beamplay probe --no-gpu`.

`DP-1` is the reference setup’s output name; run `kscreen-doctor -o` in your desktop
session to list your outputs and use the matching name.

The library layers a preset over `~/.config/beamplay/config.toml` and adds
`--output` when config.toml sets none; from the CLI that is `./beamplay
play --look presets/NAME.toml --output DP-1 FILE` (drop `--output` once
config.toml has `output`). `--config presets/NAME.toml` uses the file
alone: add `--output DP-1` for `sd480`, `pal576` and the WEGA shaders,
which leave the user keys (output, audio, display) to config.toml; the
older presets still set `output = "DP-1"`.
Each file's header says what it imitates and how it differs from
`sd480`/`hd`; its first line, `# why: …`, is the one-line description the
UI's Shaders menus show. All use absolute PQ and accurate gamut.

**White levels.** The tables give requested → budgeted white in nits, or
the request followed by the maximum when there is spare capacity. These are
model calculations for a 3840 × 2160 fullscreen output, beam on, peak 400
nits, 240 Hz and 24 fps unless indicated. The SD examples use a 480-line
file and the HD examples use 1080 lines. A 576-line look scales a 480-line
file up to the PAL raster.

`internal/budget` accounts for scanlines and the mask. With halation it
also reserves room for the halo and black lift. The video shader caps each
channel at 95% of the configured or detected peak before output mapping.
Decay, clipping and panel behaviour affect actual light. Run
`go test ./internal/player -run TestWegaAndDefaultsBudget -v` to check the
four default SD looks.

| preset | imitates | source | white | Hz | decay / lift | notable |
|---|---|---|---|---|---|---|
| `sd480` | the default: every source as a 720x480 DVD on a 4:3/16:9 tube | 480-line SD | 230 → 220 | 96 | 0.25 / 0.2 | fill, grille size 3 at 0.5, strobed ring halation |
| `pal576` | `sd480` with PAL's 576 lines | 576-line PAL, HD, or 480 resampled to 576 | 230 → 220 | 96 | 0.25 / 0.2 | as `sd480` |
| `wega480` | Sony FD Trinitron WEGA (US/JP) | 480-line SD | 230 → 220 | 96 | 0.25 / 0.2 | `sd480` + fine grille (mg size 2, ~720 across 4:3), Trinitron colour (D65), scan velocity modulation 0.3 |
| `wega576` | PAL FD Trinitron WEGA | 576-line PAL, HD, or 480 resampled | 230 → 220 | 96 | 0.25 / 0.2 | `wega480` with 576 lines |
| `hd` | HD with glass and tube colour | true HD | 247 → 190 | 96 | 0.25 / 0.5 | RGB grille size 3, Trinitron colour (D65), diffusion, halation 0.1. See also `look/hd-plain` |
| `trinitron-tv` | 90s living-room Sony KV Trinitron | 480-line SD (DVD/LD anime, SD film) | 180 (max 195) | 96 | 0.3 / 1.0 | overscan in whole steps, ~10% vertically at 2160 rows |
| `pvm-studio` | Sony PVM/BVM broadcast monitor, dim suite | 480-line SD | 100 (max 166) | 96 | 0.15 / 0.1 | underscan (integer), gain 0.85 |
| `late-night` | bedroom CRT, lights off | 480-line SD anime | 90 (max 195) | 72 | 0.25 / 0.2 | fullscreen; 3 flashes/frame |
| `comfort-sd` | wider minimum pulse | 480-line SD | 140 (max 195) | 96 | 0 / 1.0 | min_flash 1.5, seam_soften 0.5 |
| `comfort-hd` | wider minimum pulse | true HD | 170 (max 247) | 96 | 0 / 1.0 | min_flash 1.5, seam_soften 0.5 |
| `wega-hd` | 2000s Sony HD CRT (FD Trinitron WEGA) | true HD film/anime | 210 (max 247) | 96 | 0.3 / 0.8 | fullscreen |
| `beam-only` | nothing: just the rolling beam | any, at its own resolution | 230 | 96 | 0 / 0 | no scanlines, grille, glow or tube colour; gain 0.7, the simulator's own default |
| `arcade-240` | 15 kHz arcade monitor | 240p sources (stylised on DVDs) | 190 (max 195) | 60 (60p) / 120 (30p) / 96 | 0.2 / 0.3 | tube 240, integer, 9 rows/line at 2160 rows |
| `pal-100hz` | late-90s European 100 Hz PAL Trinitron | 576-line PAL DVDs (480 resampled) | 180 (max 195) | 100 (25p) / 96 (24p) | 0.25 / 0.8 | PAL colour |

- Rates are rounded plans. At 239.998 Hz, 5/2 refreshes per sweep gives
  95.9992 sweeps/s. With other settings equal, 96 and 120 sweeps/s have the
  same model budget. See [rates on other displays](../../DESIGN.md#cadence-planner).
- The default decay of 0.25 refreshes corresponds to about 1.04 ms at 240 Hz.
  [Decay calibration](../../docs/decay-calibration.md) compares settings on
  displays near 240 Hz.
- `phosphor_decay > 0` replaces `min_flash` and `seam_soften` in the beam
  shader, so the comfort presets turn decay off to use them.
- `flash_balance` (0-1, experimental) is in no preset. At 1 the three
  colour channels of a pixel flash together, timed by the brightest one, so
  channel timing aligns; the intended reduction in coloured motion fringes
  still needs a viewing judgement; it works with decay,
  `min_flash` and `seam_soften`. Try it in tune mode (X/Z) or with
  `--flash-balance 1`; [review](../../reviews/2026-11-12-colour-balanced-flash.md).
- `trinitron-tv`'s overscan in a window (CLI) depends on the desktop scale
  (1.45 on the reference setup; find yours in System Settings → Display & Monitor → Scale): at a different scale the crop may jump to ~20% (pitch
  steps of one row per line). Re-pick `height` so that physical height / 480
  sits just under a whole number. Fullscreen (the UI) it is 5 rows per line
  on 2160, a ~10% crop.
- An HD look (`tube_lines = 0`) on a source of 576 lines or fewer draws that
  source's own scanlines and gets the SD budget (`hd` on a DVD: ~150).
- `late-night` requests 72 Hz and `pal-100hz` requests 100 Hz. The planner
  chooses an available cadence for the file and display. For example,
  `pal-100hz` plans 96 Hz for 24 fps film on a 240 Hz display.

## Look presets (`presets/look/`)

Each is the `sd480` of 2026-11-07 (white 194, mg grille size 3 at 0.7,
black lift 0.5, no glass) plus one change (header says which); items refer
to `reviews/crt-shader-design-2026-11.md`. Their halation takes today's
defaults: gauss kernel, strobed, spill-only, 0.4 masked. Whites as above
(peak 400, fullscreen). The base budget is about 195 nits.

| preset | change | white |
|---|---|---|
| `glass-diffuse` | diffusion 0.07 (item 3) | 194 (max 195) |
| `glass-halo` | halation 0.1 | 194 → 181 |
| `glass-diffuse-halo` | diffusion 0.07 + halation 0.1 | 194 → 181 |
| `glass-halo-wide` | halation 0.15, radius 0.1 | 194 → 175 |
| `color-trinitron` | Trinitron phosphors, D65, gamma 2.5 (item 4) | 194 (max 195; D65 keeps Y = 1) |
| `color-p22` | P22 phosphors, D65, gamma 2.4 | 194 (max 195) |
| `mask-rgb` | true RGB grille, 2 px stripes / 6 px triads (item 5) | 194 → 160 |
| `mask-rgb-cut` | RGB, strength 0.5, cut 0.9 | 194 (max 200) |
| `mask-slot` | slot mask | 194 → 148 |
| `mask-dot` | dot mask | 194 → 142 |
| `trinitron-all` | RGB + Trinitron colour + diffusion + halation 0.1 | 194 → 150 |
| `trinitron-all-nohalo` | the same without halation | 194 → 160 |
| `trinitron-all-gain07` | `trinitron-all` at the old default gain 0.7, for an A/B | 194 → 105 |
| `everything` | `trinitron-all` + brightness beam spot (0.45/0.20) + horizontal beam 0.6 | 194 → 183 |
| `everything-nohalo` | the same without halation | 194 (max 195) |
| `hd-everything` | `hd-plain` + RGB grille 3, Trinitron colour, diffusion, halation 0.1 (= today's `hd`) | 247 → 190 |
| `hd-everything-nohalo` | the same without halation | 247 → 203 |
| `hd-plain` | `hd` before 2026-11-07 (mg grille size 2, no glass or tube colour) | 247 |

`hd-*` start from `hd`, not `sd480`; scanlines and beam spot don't apply
above 576 lines.

[SD 480 QD-OLED](look/sd480-qd-oled.toml) starts from today's SD 480 and
adds emitter offsets for a triangular panel pixel. Find it under **Shaders
→ All**. Copy the preset to your custom shader folder and edit its six
offsets in TOML to tune it for your screen. The offset values came from a
different panel. See [Panel emitter offsets](../../docs/features.md#panel-emitter-offsets).

Some older looks use halation of 0.1 or 0.15, four to six times SD 480's
0.025. The [design notes](../../DESIGN.md#open-questions) leave that choice open.

All bundled presets use the RGB video link. S-video and composite are
available through `video_link`.

Every scanline look defaults to SD's horizontal resolution:
`tube_samples` auto (720 samples per line, limited by output width) and `beam_h_sigma` auto
(a round spot). Presets that set `beam_h_sigma` keep their number (source px);
`tube_samples = 0` plus `beam_h_sigma = 0` is the old panel-sharp picture.

`compare` and `ab` request the flashing beam automatically at planned
rates of at least 49.5 Hz. For a comparison of up to nine looks, try
`./beamplay compare --fullscreen --output DP-1 --timing-log ./logs/looks.jsonl presets/sd480.toml presets/wega480.toml FILE`.
Choose explicit files: wildcard groups can expand past the nine-preset limit.

## Test sets

The beam and grille sets isolate adjustments to an older SD look. The
surprise set combines several changes. See the preset headers for details.

- `beam/` (items 1-2): `1-fixed` (reference), `2-spot-soft`, `3-spot-sharp`
  (brightness beam spot: `beam_sigma` + `beam_bloom`), `4-h-035`, `5-h-060`
  (`beam_h_sigma`), `6-tv` (spot + horizontal 0.45), `7-tv-bright` (6-tv at
  the ~238 nits the wider beam allows).
- `grille/`: `fine`, `current`, `coarse` (`mask_size` 1/2/3 at strength 0.7),
  `fine-soft`, `current-soft` (strength 0.5), `off`.
- `surprise/`: `1-living-room-kv` (KV Trinitron with the beam spot, ~238
  nits), `2-season-binge` (longest decay, more lift, gentle beam, for long
  sessions), `3-showroom-cranked` (widest beam and bloom, asks 260, gets 215).

Damper wires (`damper_wires`, `damper_strength`): the Trinitron grille's
horizontal steadying wires, faint ~1.2 px lines at 1/3 and 2/3 of the tube
on the tube. They are most apparent in bright flat areas. All bundled presets
leave them off.
Scan velocity modulation (`svm`, `svm_width`): late-90s Sony/Panasonic edge
punch, light moved along the line toward the bright side of edges (never
added); it needs the horizontal beam pre-pass (scanlines, `beam_h_sigma`
auto or > 0).

Deflicker (`deflicker` 0-1, `deflicker_window` seconds): evens out film-scan
exposure flicker, the whole picture pumping a few percent several times a
second (worst in dark rooms; it's in the source, so the beam doesn't change
it). Off in every preset, and presets never
set it: it is normally set from the Source menu (right-click while playing,
or Settings → Source), remembered per folder, which the player lays over the
shader (`play --source`, the `source` command; a shader that still sets the
key keeps working where the Source menu sets nothing). Per source frame, never
per refresh: the GPU measures a 16 × 16 grid of the rendered picture's
mean light, the frame's exposure step is the light-weighted median of the
cells' changes (motion and burned-in text move only some cells), a 3-frame
base that cancels frame-to-frame flicker and follows ramps without lag, plus
a `deflicker_window` smoother (swings faster than the window are evened out,
slower ones followed) gives the level. How far the smoother and the gain may
reach is the flicker the footage has shown (at most 4 % and ±10 %; learnt
within about 8 frames, fading over ~0.5 s, forgotten when another file
loads): on clean footage it closes, so fades and exposure steps pass within
~1 %, also a file opening on a fade from black; on flickering footage a fade
lags by about the flicker removed, and clean footage right after a cut from
flickering footage is treated as flickering for about half a second. In-scene
flashes under the cut threshold (~16 %) on flickering footage are partly
evened out too. The gain is applied in linear light before the
signal, scanline and glass passes. The subtitles beamplay draws are added
after the gain: they are neither measured nor gained, so they stay as steady
as in the file. Cuts (the picture changes shape, or the exposure jumps more
than ~16 %) and seeks reset it (gain 1); a paused redraw of the frame on
screen (a subtitle, look or A/B switch) keeps that frame's gain. A gain above
1 lifts pixels below video white but never past it (or past their own value
if already above). Heavy motion in dark scenes can reset the correction
often enough that it has little effect.
Costs per source frame at 4K (RX 9060 XT, `TestDVDTubeCost4K`): ~0.2 ms with
scanlines; ~0.55-0.65 ms on the plain HD path (no scanlines: the picture is
rendered into its own texture, measured, then gained into the field), mostly
the readback round trip. Nothing per refresh.

Deband (`deband` true/false, `deband_iterations`, `deband_threshold`,
`deband_radius`, `deband_grain`): smooths banding and compression blocking
in flat areas such as dark skies. A raised black level can make bands
easier to see. Deband is off in
every preset, and presets never set it: like deflicker it is normally set
from the Source menu (Light / Normal / Strong / Custom), remembered per
folder, on top of the shader. It is libplacebo's deband shader (`pl_shader_deband`), the
one mpv's `--deband` runs, and the keys use mpv's scales and defaults
(threshold 48, range 16, grain 32), converted as mpv's `vo_gpu_next` does
(libplacebo gets threshold / 16.384 and grain / 8.192), except 2 passes
instead of mpv's 1. It runs inside the picture render, once per source
frame, on the file's own planes in their own encoding (YCbCr, BT.1886 or
PQ), before scaling, colour conversion and every look pass, so the HDR
output path and all four picture paths get the same deband. Order:
decode → deband → deflicker measurement and gain → signal, scanline,
glass and beam passes: the deband needs the file's code values (banding is
a step of one or a few codes there), and the deflicker then measures the
picture that is shown. The subtitles beamplay draws come after it and are
never debanded. Its grain (and its random sampling) is drawn anew per
render, so it changes at the film's rate (24 times a second for film at
96 Hz), never per refresh; a paused redraw draws it once more.
Measured on synthetic 8-bit clips (`internal/player/deband_test.go`):
a 24-step dark ramp's banding drops to ~33 % on every picture path; 8x8
MPEG-2 block edges vanish (and its banding drops to ~46 %); x264 CRF 40
macroblock bands lose their block edges but its coarser one-code steps only
drop to ~81 % at threshold 48 (~52 % at 96, ~37 % at
`deband_threshold = 128`: raise it for very compressed sources, at some
cost to faint detail). Edges, 1-pixel lines and small text keep their
contrast within 0.3 %, film grain of ~1.6 codes within ~2.5 %; grain finer
than the threshold (mostly 1-code dither, std ~0.5 codes) is smoothed
away, as in mpv. Grain can lift video white a little in the field, but the
beam saturates at the slot and the halation reads a clipped field: the
output max is unchanged and at most 0.95 × the model peak before output mapping.

Cost, per source frame and never per refresh, grows with the source's size
and with passes × radius (each pass samples farther out:
`internal/gpu/deband_test.go` TestDebandTileCost, RX 9060 XT, GPU time):

| source → 4K | 1 pass | defaults (2, r16) | 4 passes, r16 | 2 passes, r64 | 4 passes, r64 |
|---|---|---|---|---|---|
| 1080p 8-bit | 0.10 ms | 0.19 ms | 0.40 ms | 0.35 ms | 1.2 ms |
| UHD 10-bit HDR10 | 0.43 ms | 0.83 ms | 1.9 ms | 2.5 ms | 7.3 ms |

For UHD input, more passes or a wider radius can cost several milliseconds
per source frame. Splitting each plane into separately submitted row tiles
reduces the risk of delaying the desktop compositor. The longest measured
tile took about 0.3 ms on the test GPU. Other workloads can vary.
If the deband cannot run (its shader fails, or the GPU lacks the format it
needs), the picture is shown without it, the player log says
`event=deband-failed reason=...` and status `source.deband_error` carries
the reason (the UI toasts it and the bar shows `db!`); it tries again when
a look is applied or another file loads.
An empty or wholly offscreen picture rectangle is a no-op, not a deband
failure; the next visible picture still uses deband.

## Removing config keys

When removing a config key, add its exact spelling to `retiredKeys` in
`internal/config/retired.go`, and remove its descriptor from the key table
in `internal/config/keys.go` and any UI editor entry. The table drives parsing, defaults and `Values`;
regenerate the settings reference when that metadata changes. The list is
currently empty: `gamut`, `min_flash`
and `seam_soften` still work as before. The older bring-up gates retain
their existing bool validation separately.

A retired key in an old config or saved shader is ignored. Each file load
prints one warning to stderr naming the file and all retired keys it sets,
even if a key occurs repeatedly. Text-only validation stays quiet. Saving
through the player or editing through the UI drops those assignment lines;
other unknown keys still fail, so spelling mistakes remain visible. UI
duplicate/rename operations preserve the text until the next player save.

## Suggested (`suggested.toml`)

The bundled list has 14 suggestions. See [the file format](SUGGESTED.md).

A shader is a named look: a file of picture settings (a preset) laid over
your config. The first nine have the number keys while playing:

| Key | Shader | What it is |
|---|---|---|
| <kbd>1</kbd> | SD 480 (NTSC) | The default. Every video as a 720 × 480 DVD on a 4:3 or 16:9 tube, with a light grille and a faint ring of glow around bright things that flashes with the beam. |
| <kbd>2</kbd> | PAL 576 | SD 480 with PAL's 576 lines: the European TV picture. A 480-line NTSC file is resampled to 576 lines, like a DVD player set to PAL. |
| <kbd>3</kbd> | WEGA 480 (US/JP) | A Sony FD Trinitron WEGA: SD 480 with a finer grille, Trinitron colour and a little edge punch (scan velocity modulation). |
| <kbd>4</kbd> | WEGA 576 (PAL) | WEGA 480 with PAL's 576 lines. Like PAL 576, it plays a 480-line file resampled to 576. |
| <kbd>5</kbd> | Trinitron (all on) | An RGB aperture grille, Trinitron phosphors, light spread in the glass and a stronger glow. Dimmer. |
| <kbd>6</kbd> | Trinitron (all on), gain 0.7 | The same with a shorter, dimmer beam flash, to compare against 5. |
| <kbd>7</kbd> | Comfort SD | Lower requested white, a 1.5-refresh minimum flash and a softened handover. The sweep rate is unchanged. |
| <kbd>8</kbd> | Trinitron, soft beam | Trinitron (all on) with a softer, consumer-TV beam. |
| <kbd>9</kbd> | Trinitron TV (4:3) | A 1990s living-room look with overscan. The tube can be 4:3 or 16:9 depending on the source. |
| <kbd>0</kbd> | Back | Back to the folder's shader if another one is showing; else to your default shader (and the folder forgets its own). |

- The Shaders menu (right-click → Shaders, or View → Shaders) lists every
  suggestion: 1 to 9 inline, the rest under **More suggested**. `,` and `.`
  step through all of them. Every preset, including the HD ones (which keep
  the source's own lines instead of a DVD tube), is also under **All**, with
  a one-line description.
- Settings → Hotkeys → Keys for one shader puts any shader on a key of your
  choice (none by default).
- A user list in `~/.config/beamplay/suggested.toml` replaces the supplied
  order and number keys. Move it aside to restore the defaults.
- To change a look, View → Shaders → Edit Shader… opens the shader editor:
  it edits your custom shaders and My config, and makes an editable copy of
  any other shader ("Duplicate as custom…"). See
  [the shader editor](../ui/README.md#shader-editor).
- Keys for adjusting a look while watching: [tune mode](../../docs/controls.md#tune-mode).

### SD 480 and WEGA 480, up close

The main difference is the grille. SD 480 repeats every six panel pixels
and WEGA 480 every four. At full height on a 2160-row panel, that gives
WEGA 480 about 720 repeats across a 4:3 tube. WEGA 480 also adds Trinitron colour and scan velocity modulation,
which moves a little light toward the bright side of edges.

## Looks we can't do yet

- **Composite artefacts** — `video_link = "composite"` gives composite's
  softer luma and wider chroma bleed; its artefacts (dot crawl, rainbowing on
  fine diagonal line art) are not done: they need subcarrier crosstalk with a
  per-frame phase on top of the S-video pass.
- **Per-channel phosphor decay** would let red, green and blue fade at
  different rates. Today all three share `phosphor_decay`.
- **Automatic brightness limiting** would model a display that dims large
  bright areas based on average picture light.
- **Curvature, corner falloff and bezel** would need a geometry warp and
  shading while keeping the mask aligned to the surface.
- **Interlace (480i fields)** — a real TV drew 240-line fields alternately,
  with line twitter on fine vertical detail. Field-alternating scanline
  offset at the CRT rate (needs care: it halves per-line refresh).
- **Overscan as a percentage** — `overscan` crops by whole rows per line, so
  the crop jumps in big steps; a fractional overscan (e.g. 5%) with fractional
  pitch would make the consumer-TV crop independent of window size.
