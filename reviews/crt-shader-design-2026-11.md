# CRT shader design: what to take from Royale, guest and Lottes (2026-11)

Research and design only. No code was changed. Sources: libretro/slang-shaders
`crt/shaders/crt-royale/user-settings.h` and `src/crt-royale-brightpass.slang`
(read on the web), tuned mpv ports of guest-advanced-NTSC, and the
`beamplay/` code: `shaders/*.glsl`, `internal/signal/signal.go`,
`internal/budget/budget.go`, `internal/player/native.go` (picture worker and
per-refresh budget), `internal/gpu/shim.c` `bp_dispatch`. Royale and guest are
GPL. This doc describes their algorithms in original terms and copies no code.

Target look: an honest 90s Sony KV Trinitron
TV, a coarse grille (`mask_size 3`), and 480-line
anime and film.

## 0. Existing pipeline, and three facts that shape every item

**Pipeline today.** Per source frame: libplacebo renders the picture at
*picture width × tube lines*, horizontally upscaled with **spline36** (sharp),
in linear BT.2020. Then `scanline.glsl` draws an area-integrated Gaussian
(fixed σ = 0.32 line, peak-normalised, two nearest lines) into a
full-surface fp16 field. Per refresh: `beam.glsl` reads three fields (the
Blur Busters rolling scan), `mask.glsl` applies a magenta/green grille, and
`output.glsl` adds a steady `black_lift`, applies the 0.95 × peak ceiling and
encodes PQ.

**Fact 1: the per-refresh pass is bandwidth-bound.** It already reads three
4K fp16 RGBA fields per refresh, about 200 MB, which is roughly 0.6 ms at
the RX 9060 XT's ~320 GB/s. That matches the measured 0.6 ms. Each extra
full-resolution texture read per refresh therefore costs about 0.2 ms.
Per-refresh additions must be ALU-only or read **low-resolution** textures
(a 480×270 halo costs almost nothing). Anything spatial belongs in the
per-source-frame stage.

**Fact 2: the budget is per-pixel peak, not average power.** The slot
(`S`, at most 0.95 × peak) is the brightest flash any pixel may get. White =
`S × gain × mask_T × scanline_T`. Two consequences follow:
- Light that *fills dark gaps* (a wider beam on bright lines, a weaker mask
  on bright pixels) **raises** white. It brings back nits the gaps cost us.
- Light that *adds on top of* a full-slot pixel (bloom, halation) must be
  paid for with headroom: either lower `S` or emit it as **steady** light.
  Steady light (like `black_lift`) is about `fph`× (2.5× at 96 Hz) cheaper
  per average nit than strobed light, because it is not compressed into a
  slot. Its only cost is that it stacks on the flash, so it needs a
  reserved margin under the ceiling.

**Fact 3: geometry and pitch facts.** The panel is 27", 3840 px across
≈ 597 mm, so 0.155 mm per pixel. Today's `mask_size 3` magenta/green grille
repeats every 6 px ≈ **0.93 mm**. On `trinitron-tv`'s 4:3 window (~2432 px)
that is ~405 triads across, which is the right scale for a ~20" consumer
tube. This is a physically plausible pitch. A real grille
*samples* the beam: a 405-stripe-pair screen cannot show 720 independent
horizontal pixels. Today's spline36 picture is sharper horizontally than the
tube could be, and that mismatch is where mask moiré and "too digital"
edges come from. Softening `SHARPNESS_DEFINITION` in the mpv comparison
reduced the cel-weave beat.

Comparison mpv settings: halation 0.12, glow 0.02, raster
bloom 2%, grain 0.04, P22 colour plus the NTSC LUT, output gamma 2.25,
scanlines **on**, interlacing **off** (it made subtitles jitter), no
curvature.

## 1. Ranked roadmap (biggest visual win per effort first)

| # | item | pass | GPU cost at 4K | budget effect |
|---|---|---|---|---|
| 1 | Brightness-dependent beam spot (vertical) + `beam_sigma` focus knob | per source frame (scanline) | +0.1–0.3 ms / frame | **raises** white ~20% |
| 2 | Horizontal beam spot / video bandwidth | per source frame (new H pass) | +0.3 ms / frame | none (energy-preserving) |
| 3 | Glass diffusion + halation | per frame (low-res blur) + steady add per refresh | ~0.3 ms / frame; <0.05 ms / refresh | diffusion free; halation needs a reserve |
| 4 | Tube colour: P22 primaries, white point (D65/9300 K), tube gamma | per source frame (picture) | ~0 | white luminance re-derived |
| 5 | Mask family: true RGB grille, separate `mask_cut`, slot/dot masks, integer tiles only | per refresh (ALU) | ~0 | RGB lowers white; `mask_cut` raises it |
| 6 | S-video / composite chroma (Y/C bandwidth, opt-in dot crawl) | per source frame, tube resolution | <0.1 ms / frame | none |
| 7 | Per-channel phosphor decay (red tail) | per refresh (beam) | ~0 | none (already clamped to one slot) |
| 8 | Static convergence error, growing toward the edges | per source frame (scanline) | ~0 | none |
| 9 | Cylindrical (Trinitron) curvature, rounded corners, vignette | per source frame | ~0.1 ms | darkens only |
| 10 | Raster bloom + ABL (slow, frame-average) + grain | per frame (CPU average) | ~0 | ABL lowers bright scenes |

Each item below gives what it looks like, the algorithm in implementation terms, the
interaction with the beam and the budget, and an A/B test. **A/B mechanics
that apply to every item:** each new key must be added to `abLiveKeys`
(`cmd/beamplay/ab.go`; `compare` uses the same list). Per-source-frame keys
also need the picture worker to re-render fields for the preset on screen.
`compare` re-seeks on switch, so this mostly works already: the
setups/natives arrays in `native.go` are per preset. Per-refresh keys need
room in the uniform block: `p0`–`p5` (24 floats) are all used, so add `p6`/`p7`
in `bp_dispatch`, plus one more descriptor slot (`desc[4]` already holds
3 fields + the clamp counter) for item 3's halo texture.

---

### 1. Brightness-dependent beam spot + focus knob ("spot bloom")

**Looks like:** dark lines are thin, with clear black gaps. Bright lines
swell and nearly close the gaps, so scanlines all but vanish in highlights
and skies, which is how consumer TVs looked. Flat-topped bright lines give a
slightly "glowing" solidity to cels. One `beam_sigma` knob separates the
soft consumer set (lines blend), the sharp PVM and the thick arcade set.
This is the single feature that most separates Royale/guest from a
"scanline overlay".

**How they do it.**
- Royale: per-channel beam width `σ(c) = σmin + (σmax − σmin)·c^spot_power`
  (defaults 0.02 → 0.3 line, power 1/3) and a *generalized* Gaussian
  `exp(−|x/α|^shape)` with `shape(c)` going from 2 (Gaussian) to 4 (flat-top)
  with power 1/4. It integrates the profile over the output pixel
  (anti-aliasing), samples enough neighbour lines for the widest beam, and
  normalises **energy**: a line's total light ∝ its intensity, so widening
  lowers the peak.
- guest: amplitude-1 profile `2^(−k·(x·mix(beam_min,beam_max,c))²)`, with
  width from the max channel and a `beam_size` mix toward neighbours. It does
  **not** conserve energy: the tone curve bends, and `brightboost` patches
  the result.

**Ours** (`scanline.glsl`, per source frame):
1. Per line (sample both neighbour lines, as now), per channel `c`:
   `σ(c) = σd + (σw − σd)·c^p`, with `p ≈ 1/3`, `σd` the dark width
   (~0.18–0.22) and `σw` the white width (~0.42–0.48). The preset knob is
   `beam_sigma` = σw, plus `beam_bloom` = σw − σd (0 gives today's fixed
   beam).
2. Energy-conserving amplitude: `A(c) = c · T(σw) / T(σ(c))`, where `T(σ)`
   is the white periodic transmission `signal.Transmission` already
   computes. Total light per line ∝ c, so the tone curve is unchanged. With
   p < 1, `A ≤ 1` for all c, so the field never asks for more than a slot.
   Keep a clamp and count clamps anyway.
3. Profile integration: keep `erf` for shape 2. For flat-top shapes, build a
   small 2D LUT in Go (CDF of the generalized Gaussian over offset × shape,
   e.g. 512×16 fp32) and take `w = CDF(hi) − CDF(lo)`. That costs one fetch,
   with no per-pixel incomplete-gamma maths.
4. Sum **three** nearest lines once σw > 0.4: at pitch 4.5 the third line
   contributes visibly at σ ≥ 0.45.

**Cost:** 3 lines × 3 channels × 2 erf (or LUT) per output pixel, in a pass
that is memory-bound anyway. About +0.1–0.3 ms per source frame at 24 fps.
The per-refresh pass is untouched.

**Budget/beam:** `scanline_T` must be computed at **white** (σw), not at a
fixed 0.32. Measured on beamplay's transmission formula at pitch 4.5:
σ 0.32 → T 0.79 (today: 194 vs 247 nits HD), σ 0.40 → 0.92, σ 0.45 → 0.965.
So spot bloom with σw = 0.45 lifts SD white from **~194 to ~238 nits**, and
dark scenes still show strong lines. The beam is unaffected because the
field is still ≤ 1 per channel. Mask strength still follows the field.

**Test:** `presets/beam/{fixed,bloom-soft,bloom-sharp}.toml`
(σ 0.32 fixed; σd 0.2/σw 0.45; σd 0.15/σw 0.38 with shape 3) through
`beamplay compare --fullscreen --start S presets/sd480.toml presets/beam/*.toml FILE`
on a bright-sky shot and a night shot. Then compare the preferred pair with `beamplay ab`. Check that the OSD white rises in the bloom presets.

### 2. Horizontal beam spot / video bandwidth

**Looks like:** the soft, rounded horizontal edges of a TV picture.
Thin-line art stops "fizzing" against the grille, the cel-weave and mask
moiré go away, and text and line art look drawn by a beam rather than a
pixel grid. Today the picture is spline36-sharp horizontally, so the grille
and the content beat against each other.

**How they do it:** Royale resamples horizontally with a Gaussian of
σ = 0.35 *source* pixels (or Lanczos2 for sharp), optionally in linear
light. guest blurs horizontally with σ ≈ 0.85 over a few taps, then adds a
small subtractive sharpen (the comparison used almost no sharpening). That
matches physics: NTSC luma bandwidth of ~4.2 MHz at DVD's 13.5 MHz sampling
gives a Gaussian σ ≈ 0.4 source px, and a cheaper set's comb-filtered
~3 MHz gives ≈ 0.6.

**Proposed beamplay design:** a separable horizontal pass at *native* resolution (picture
width × tube lines, ~2432×480, about 1.2 Mpx), between libplacebo's render
and `scanline.glsl`. Use a 1D Gaussian with σ given in source pixels
(`beam_h_sigma`, default 0.45 SD, 0 = off). Optionally widen it with
brightness like item 1 (bright = slightly wider: the same spot grows in
both axes), at the cost of turning a linear filter into a per-pixel
variable-width one. Two rules make it honest:
- σ in *panel* pixels must reach at least about the grille's stripe width,
  so the grille samples rather than aliases. At 3.4 panel px per source
  pixel and a 3 px stripe, 0.45 source px ≈ 1.5 panel px, which is enough.
- Filter in linear light (the current pipeline already is), which is Royale's default.

**Cost:** 9–13 taps on 1.2 Mpx, well under 0.1 ms. It could even run on the
narrower decoded width before libplacebo's upscale if the native texture
were made at source width (720) and the scanline pass did the horizontal
interpolation. That also removes one sharp resample.

**Budget/beam:** none. A normalised blur preserves energy, and flat white
stays white.

**Test:** compare `h-off`, `h-0.35`, `h-0.6` on line-art anime with a slow
pan with crowds and fine line art. The moiré beat is easiest to see in
motion. The mpv comparison also benefited from this experiment.

### 3. Glass diffusion and halation

**Looks like:** diffusion is the faint softening around every bright edge
from light refracting in the faceplate. Halation is the wide, dim glow
around highlights (credits on black, a lamp in a night scene, subtitle
glow) that lifts nearby blacks. It gives a CRT its "lit from inside the
glass" feel. The comparison mpv halation value was 0.12.

**How they do it.**
- Royale: `diffusion_weight` (0.075) is a **mix**,
  `out = (1−w)·sharp + w·blurred`, so it is energy-preserving.
  `halation_weight` is likewise a mix with a wide blur of the *unmasked*
  scanline image, physically "electrons bouncing under the glass". The
  blurs run on a ~320×240 "bloom approximation" with 9-tap separable
  Gaussians: cheap, because glow is low-frequency.
- guest: separable H+V Gaussian passes give "glow" (small radius) and
  "bloom/halation" (radius 3–6 source px). Halation is **added**, shaped by
  brightness (`Bloom² ` terms, so dark areas barely halate) and partly
  masked (`hmask1 0.5`).

**Proposed beamplay design (split by physics and budget):**
- **Diffusion = mix, inside the field, per source frame.** After
  `scanline.glsl`, produce a 1/8-resolution copy of the field (box
  downsample 3840×2160 → 480×270), blur it separably (σ ≈ 0.5–1 % of
  picture height), and write `field = (1−d)·field + d·upsample(blur)`.
  Energy is preserved and flat white stays exactly white, so there is
  **no budget cost** and the light correctly strobes with the beam (it is
  the same phosphor light, refracted). It is masked in the per-refresh pass
  (strictly, the diffused part would cross the grille; at d ≤ 0.1 that is
  invisible).
- **Halation = steady, unmasked light added in `output.glsl`.** Blur the
  same low-res copy wide (σ ≈ 5–10 % of picture height; two mip levels and
  a 9-tap blur each), keep it as its own 480×270 fp16 texture per field
  ring slot, and in the per-refresh pass add
  `halo_nits = h × W × shape(halo)` after the mask, next to `black_lift`.
  `shape` is guest's idea, made budget-clean: `halo·mix(halo, 1, k)`, which
  dims halation from mid-tones and keeps it around real highlights.
  - Why steady: (a) per average nit it costs `1/fph` of the ceiling that
    strobed light costs, (b) it lowers the strobe contrast around
    highlights, which may improve viewing comfort, (c) on the real tube
    the halo of row y lights when row y is scanned, i.e. it is smeared across the glass in time anyway.
  - Field choice: pick the halo of the field whose beam has already passed
    each row this cycle (the same test `beam.glsl` makes). The halo then
    updates in step with the rolling picture, not all at once. This is one
    comparison per pixel.
  - Budget: reserve `R = h × W_avg_max` nits. `budget.Compute` gets a
    `SteadyNits` term: `S ≤ 0.95·peak − R − black_lift`. At h = 0.1 and
    W = 194 that is ~20 nits of 380, so white drops ~5 %. Today
    `black_lift` is clamped into the ceiling rather than reserved, which is
    harmless at 0.5–1 nit and not at 20.

**Cost:** per source frame, a downsample, 4 small blur passes and a full-res
mix ≈ 0.3 ms. Per refresh, one bilinear fetch of a 0.5 MB texture
(cache-resident), < 0.05 ms. Do **not** put the halation blur in the
per-refresh pass.

**Test:** `halo-off`, `diffuse-0.07`, `diffuse-0.07+halo-0.08`,
`halo-0.15` in `compare` on white credits on black and on a dark interior
with a lamp. Watch the OSD white: it must drop by the reserve and no more.
A clamp-count run (`--count-clamps`) on a full-white pattern must stay at
zero.

### 4. Tube colour: phosphors, white point, gamma

**Looks like:** a 90s Japanese Trinitron is cool (9300 K mode measured
~7000–9000 K), with slightly different, punchier greens and reds from its
P22 phosphors and deep tube-gamma mid-tones. This is the "TV" colour that
guest's `CRT_PROFILE`/TNTC LUTs imitate. The Trinitron profile requires a wide-gamut output to reproduce its
primaries; the sRGB mpv comparison could not show that gamut. **beamplay outputs BT.2020 in HDR, so it can show P22
and Trinitron primaries exactly**, which guest-on-SDR never could.

**How they do it:** guest uses a 3×3 phosphor matrix (EBU, P22, SMPTE-C,
Trinitron), a white-point shift and an optional 3D LUT of measured TV
decoding, with separate input and output gamma (comparison output gamma 2.25). Royale
uses `crt_gamma` 2.5 against `lcd_gamma` 2.2 and leaves gamut alone.

**Proposed beamplay design:** in the picture render (libplacebo `pl_color_space` for source
primaries, or one 3×3 in the beamplay pass), add:
- `tube_primaries = rec709 | p22 | trinitron`: the matrix from tube
  primaries to BT.2020, in linear light.
- `white_point_k`: a Bradford-adapted white (6500, 7500, 9300).
- `tube_gamma` with an optional BT.1886 black (`Lb`): decode the signal
  with the tube's EOTF instead of libplacebo's default SDR curve. The
  ~2.4 → 2.5 step is a visible "deeper mids" change.
- Optionally later, guest-style measured-decoder 3D LUTs (TNTC). These are
  data, not code; check their licence first.

**Cost:** about zero (folded into the existing render or one matrix).

**Budget:** a 9300 K white has blue at 1.0 and red/green below it, so its
luminance is ~10 % lower at the same slot. Budget code must use the new
white's luminance (`Y` of the white vector) when it reports and lowers
`white_nits`. The per-channel slot clamp already protects the ceiling.

**Test:** `color-709-d65`, `color-p22-d65`, `color-trin-9300`,
`gamma-2.5`. Note: `color_profile` is not live-switchable today, so these
must be new live keys, not `color_profile` values. Use skin tones and a
blue sky in high-detail animation.

### 5. Mask family

**Looks like:** today's magenta/green pair is guest's mask 5, a clever
2-phosphor stand-in. A **true RGB grille** shows actual red, green and blue
stripes up close, as a Trinitron does. Slot masks (staggered bricks) and
dot (shadow) masks are the look of non-Sony TVs and arcades.

**How they do it.**
- Royale **resamples** a high-resolution mask tile to any triad size
  (`mask_triad_size_desired` 3 px) with a windowed sinc (Lanczos, 3 lobes)
  in two passes, so the pitch is fractional and free.
- guest and Lottes **tile integer patterns** per output pixel
  (`mwidths`, `masksize`), with `maskstr` for highlights, `mcut` for darks,
  slot-mask overlays (`slotmask`, `slotwidth`, `double_slot`), and a
  `mask_gamma` so masking happens in a perceptual space.

**Proposed beamplay design:** keep **integer tiling, surface-locked** (see "do not"). Add to
`mask.glsl` (pure ALU, no texture):
- `mask_type = mg | rgb | slot | dot`.
  - rgb: R, G, B stripes `mask_size` px each. At 2 px the period is 6 px,
    the same pitch as today's `mg` at 3. The panel is QD-OLED (triangular
    subpixels, per the hardware notes), so a 1 px-per-phosphor RGB grille
    would fight the subpixel layout. Two whole pixels per stripe is the
    minimum that stays clean.
  - slot: the rgb grille plus a dark horizontal bar every N rows, offset
    by half a triad on alternate columns of triads (a brick pattern).
  - dot: a staggered 2D triad.
- **Expose `mask_cut` separately from `mask_strength`.** The shader already
  takes both (`p2.y`, `p2.z`), but `native.go` sets
  `MaskCut = MaskStrength`, so mask-vs-brightness is a dead knob today.

**Budget:** `mask_T` per type at strength s and highlight value:
mg `1 − s/2`; rgb `1 − 2s/3`; slot `rgb × (1 − bar fraction)`. With RGB at
s 0.7: 0.53 vs 0.65, so **white drops ~18 %**. Paired with item 1 (+20 %),
true RGB costs nothing net. `mask_cut` > `mask_strength` (stronger in the
darks, weaker in highlights) raises white, because the budget uses the
highlight strength. Brightness-dependent masking is
*not* physical (a real grille is always there). It is a brightness trade,
like guest's default `maskstr 0.3 / mcut 1.1`.

**Test:** `mask-mg3` (current), `mask-rgb2`, `mask-rgb2-cut` (strength 0.5,
cut 0.9), `mask-slot` in `compare` at viewing distance and then nose-close,
on a white-heavy scene. The grille presets already exist as a model
(`presets/grille/`).

### 6. S-video / composite chroma

**Looks like:** colour that bleeds a few pixels sideways (red titles and
saturated cels smear), and slightly softer colour detail than luma. With
composite there is also dot crawl and rainbowing on fine diagonal line
art. A 90s TV with a DVD player was usually on composite or S-video, never
RGB. The mpv comparison used stock guest-ntsc fringing and artifacting.

**How they do it:** guest-ntsc (from Themaister's NTSC) modulates YIQ onto a
subcarrier at 2–3 phases per pixel, demodulates, and low-passes with FIR
kernels over several passes. The phase changes per frame, which is where
dot crawl comes from. Its TNTC LUTs then model a TV's decoder colour.

**Proposed beamplay design:** a new per-source-frame pass at tube resolution (very cheap,
under 0.5 Mpx at 720×480), run **in gamma-encoded signal space**, before
linearisation. Either ask libplacebo for a non-linear output or apply
`pow(1/γ)` and back in the beamplay pass.
- `video_link = rgb | svideo | composite`.
- S-video: YIQ, then Gaussian low-pass of I (σ ≈ 1.4 source px for
  1.3 MHz) and Q (≈ 3 px for 0.5 MHz; many consumer sets decoded both
  at ~0.5–0.6 MHz), then back. No artifacts, just honest chroma softness.
- Composite: adds subcarrier crosstalk (luma to chroma: rainbows; chroma to
  luma: dot crawl), with phase advanced per source frame. Opt-in only:
  it is a strong look, and anime line art makes it loud.

**Budget:** none in theory, but YIQ round-trips overshoot; clamp to [0, 1]
before linearising.

**Test:** `link-rgb`, `link-svideo`, `link-composite` on red title cards and
saturated cel edges.

### 7. Per-channel phosphor decay

**Looks like:** faint red trails behind bright moving objects (P22 red
europium decays ~1 ms to 10 %, green and blue in tens of µs). guest models
this as source-rate afterglow (`PR/PG/PB`), and `LoadGuest` correctly
forces it to 0 because the beam owns time. Royale has nothing equivalent.

**Proposed beamplay design:** `phosphor_decay` becomes a vec3 τ in `beam.glsl`'s `flash_light`
(it is already per channel inside the loop). Per refresh, ALU only. The
`min(result, 1)` slot cap already bounds energy. Test: `decay-0.25` vs
`decay-rgb 0.6/0.2/0.15` on a bright pan. This is cheap and suits the beam design: only a beam simulator can do this physically.

### 8. Convergence error

**Looks like:** on an aging consumer set, red and blue sit a fraction of a
line or pixel off green, more toward the corners. Thin white text gets
coloured fringes. Subtle, and very "real TV".

**How they do it:** Royale has per-channel static offsets in scanline and
pixel units, applied while sampling. guest's deconvergence offsets each
channel's sample per pixel, scaled by `|pos|^k` toward the edges
(`dctypex/y`).

**Proposed beamplay design:** in `scanline.glsl`, sample R and B with their own `(dx, dy)`
(dy in line units, so the beam centre itself shifts; dx in source px),
scaled by `1 + edge_gain·r²`. Three fetches instead of one per line.
Cost about zero. No budget effect. Test: `conv-0`, `conv-0.15`
(≈0.15 line R up, B down at the edges). Keep it very small: the target is a well-kept set.

### 9. Trinitron geometry: cylinder, corners, vignette

**Looks like:** a pre-1998 KV Trinitron is curved **horizontally only**:
it is a cylinder, vertically flat. That is Royale's `geom_mode 3`. Corners
are rounded and slightly dim. FD Trinitron (WEGA, ~1998+) is flat.

**How they do it:** Royale ray-casts onto a sphere or cylinder with view
distance, tilt and AA supersampling, plus a rounded border with darkness
and compression. guest uses a cheap `x / sqrt(1 − k·y²)` warp, a
superellipse corner and vignette.

**Proposed beamplay design:** per source frame, warp the scanline pass's *sampling* coordinates
(cylinder: x-only warp as a function of x; y untouched, so the scanline
geometry stays exact) and multiply by a superellipse corner mask and a mild
vignette. The mask stays surface-locked (the grille is on the glass), and
the beam keeps using panel rows. Timing error is at most a few rows at the
edges, which is invisible, and energy is conserved per pixel anyway.
Darkening only, so no budget cost. Test: `trinitron-tv` vs
`trinitron-tv-curved`. Lower priority: the mpv comparison has curvature
off, and the 4:3 window already reads as "a TV in the room".

### 10. Raster bloom, ABL, grain

- **Raster bloom** (picture grows ~1–2 % on bright frames, HV sag; the mpv comparison
  used 2 %): a CPU-side frame-average luminance with a ~0.3 s time
  constant, scaling `pitch`/`top` per source frame. Works best with
  `scanline_fit = fill` (fractional pitch). In overscan/integer modes it
  would step whole rows.
- **ABL** (a large bright area is dimmer than a small highlight): the same
  average drives a gain < 1 on bright scenes. It only lowers light.
  Hypothesis worth testing first: the panel itself is an OLED with its own
  ABL, and the known ~10 % compression of 285–361-nit pulses (T4) may be
  the *panel's* ABL rather than PQ mapping. A small-window vs full-field
  T4 run would tell. If it is the panel, a simulated ABL is partly
  redundant.
- **Grain** (guest `addnoised`, comparison value 0.04): zero-mean noise per source
  frame in the field. Clamp at 1. It decorrelates moiré.

All three are cheap. Test each against its "off" twin.

## 2. What Royale does that beamplay should avoid

- **Lanczos-resampled masks at fractional pitch.** Royale needs this on
  SDR monitors with arbitrary scaling. On the reference 4K QD-OLED, a fractional
  pitch beats against the triangular subpixels and against the mask period
  itself (colour moiré). Integer, surface-locked tiles are both cheaper and
  cleaner. The design uses the coarse integer grille.
- **Brightpass "phosphor bloom" to win back mask losses.** Royale amplifies
  the masked image by 1/mask_T, and whatever exceeds 1.0 is blurred into
  neighbours, so average brightness looks unmasked at the cost of
  smearing highlights through the grille. It is a workaround for an 8-bit
  SDR ceiling. beamplay has a real nit budget: the honest ways to get light back
  are a wider beam on bright lines (item 1) and a `mask_cut` trade (item 5).
  Both are explicit in `budget.Compute`.
- **`levels_autodim` and gamma juggling between passes.** These exist to
  avoid clipping in 8-bit intermediates. The fields are fp16 linear, so
  this would add bugs, not quality.
- **Interlaced field bobbing.** At the proposed CRT rates (96 Hz for film) each line
  would refresh at 48 Hz, a heavy flicker on 1-line detail. Interlaced bobbing
  also causes subtitle jitter. The intended sources are
  progressive DVD/BD film and anime. Deinterlace in `media` and never bob.
- **Source-rate afterglow/persistence feedback** (guest's `PR/PG/PB`). The
  beam owns time. Keep `LoadGuest` forcing it off. Use item 7 instead.
- **Halation or bloom inside the per-refresh pass**, or any full-res blur
  there. It is bandwidth-bound: about 0.2 ms per extra 4K read.
- **"brightboost"-style gains > 1 that clip.** guest's `brightboost 1.3`
  hides lost light by pushing highlights into the clamp. The design forbids ceiling
  clamps. Every light-adding effect goes through
  `budget.Compute`.
- **12× geometry supersampling** (`aa_level 12`). The area-integrated
  scanlines already anti-alias vertically, and a cylinder warp is mild.
  Analytic edge AA on the corner mask is enough.
- **Bezel/reflection art (Mega Bezel).** It is impressive, but it is a
  frame around a picture shown in a window or fullscreen on a real
  monitor. It is out of scope for "honest TV" and costs a lot of light
  budget if lit.

## 3. Suggested order of work

1. Item 1 (with the transmission-at-white budget change) and item 5's
   `mask_cut` split. Largest picture change, and white goes *up*.
2. Item 2. Small, and fixes the grille moiré that a coarse grille makes
   more visible.
3. Item 3 diffusion first (free), then halation with the `SteadyNits`
   reserve.
4. Item 4 (colour), then 6 (S-video), 7, 8; 9/10 only by explicit request.

Open design questions: S-video or composite as the "honest" 90s link
(S-video is cleaner and was common on DVD players; composite is what most
living rooms had); 9300 K or D65 for anime; whether halation emitted as
steady light (non-strobed) improves viewing comfort, which is worth
testing directly with a large halo on dark scenes.
