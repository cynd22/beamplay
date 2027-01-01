# Is the beam doing the right thing? (13 November 2026)

Written by a Claude agent. The question was whether
real CRTs had properties that made pans look smoother, what those
properties were, and whether our beam is "doing the correct thing rather
than just existing as a flickering thing".

Every claim is labelled:
**[probe]** measured by the probes in
`2026-11-13-beam-correctness-probes/` (with the number);
**[code]** read in our code (file and function);
**[src]** from a cited source;
**[inf]** my inference.

## In short

- **The scan is right.** Each row gets its light when a 96 Hz raster
  would reach it, give or take half a panel refresh (2 ms). The sweep is
  continuous across tube refreshes, including the 2.5 ratio, and every
  row gets the same total light. The GPU shader matches the CPU model to
  about 3e-7. A tracked vertical edge leans by the same amount as on a
  real 96 Hz tube (18.1 px against 18.0 px at 1920 px/s). **[probe]**
- **Repeated images on film pans are correct.** A 96 Hz tube showing
  24 fps film gives four images per film frame, and so does ours. Real
  CRT televisions also showed repeated images on film pans: two per
  frame on PAL, and an uneven two/three on NTSC (judder). The smooth pans
  people remember came mostly from video shot at 50 or 60 fields a second,
  not from the tube. **[src + probe]**
- **Where we differ from a tube, by design:**
  1. **Each image is wider.** The panel can only hold light for whole
     4.17 ms refreshes, so each image is spread over 4 to 8 ms. A tube
     lights each point for about 0.5 to 2 ms. **[probe]**
  2. **Brightness is shown as flash length.** On a tube a brighter
     pixel is a stronger flash with the same short fade. Here it is a
     longer flash. At our default `gain = 1`, a white scanline centre is
     lit for the whole tube cycle, so bright parts of a pan blur like a
     plain 24 fps hold. Dark and mid parts do not.
  3. **Colours are timed differently.** In a saturated colour, each
     channel's flash lasts as long as that channel is bright, so a
     channel can arrive several ms after the others.

  Points 2 and 3 come from the Blur Busters / Lottes algorithm, not
  from tube physics. Our gain 1 is the upstream setting it describes as
  "no blur reduction for brightest pixels". **[code + src + probe]**
- **Defects:** I found no timing or light-accounting bug. Light losses
  are the documented ones: up to 1.2% on average and 2.1% on the worst
  row for full white, with decay on. Brightness as flash length is the
  one real departure from a tube that you could see. In bright pans it
  costs sharpness and shifts colour edges, but it buys brightness. It is
  a trade you could revisit (options below), not a bug. **[probe]**

- **The pan test, in one line.** For dark and mid tones, our beam's
  retinal image matches an ideal 96 Hz tube shown on this panel. Both
  give four copies per film frame, 4.1 to 8.3 ms wide each, lit 25 to 44%
  of the span. A real tube gives four 1.4 ms copies, and a 24 fps hold
  gives one 41.6 ms smear. For bright tones (v ≥ 0.7) at gain 1, ours is
  one continuous smear lit 55 to 91% of the span, close to the hold.
  **[probe 2]**

## What made CRT pans look the way they did

**The raster scan.** The electron beam draws the picture one line at a
time, top to bottom, once per field. So each line is lit at a different
moment: the bottom of a 60 Hz field is lit about 16 ms after the top.
**[src: standard raster TV; e.g. Garcia-Perez & Peli 2001, below]**
When your eye follows a sideways pan, every line is seen at a slightly
different moment, so a vertical edge looks slightly slanted ("scan
skew"). Each line is still sharp: this is a slant, not a smear. Blur
Busters say the same: "Scanout velocity has no effect on stutter… It only
affects motion geometry (e.g. scanskew effect)" (Rejhon, Blur Busters
forum t=11883, 2023-04-27, as quoted in `2026-11-12-forum-deep.md` F9).
**[src]**

**A tube does not hold the picture.** Each spot of phosphor glows for a
moment after the beam passes and is then nearly dark until the next
field. When your eye follows something moving, it smears whatever light
the screen gives during the time the eye moves past. A screen that holds
the picture for the whole frame (an LCD, or an OLED without strobing)
smears a moving edge across the distance the eye travels in one frame. A
flash 1 ms long smears it across only 1 ms of eye travel. This is why CRT
motion looks sharp. **[src: Blur Busters "persistence"; the
temporal-aperture model in e.g. https://arxiv.org/pdf/1602.07573]**

**How fast the phosphor fades.** The colour TV phosphor set is P22. Its
red is Y2O2S:Eu, its green ZnS:Cu,Al and its blue ZnS:Ag (Jüstel, *CRT
Phosphors*, FH Münster lecture notes). The quoted fade times disagree:
- Sherr (1993), as cited by Garcia-Perez & Peli (2001, "Luminance
  artifacts of cathode-ray tube displays for vision research"): R, G and
  B fall to 10% of peak in 1.5, 6 and 4.8 ms. **[src]**
- A phosphor vendor table (Applied Scintillation Technologies) gives
  Y2O2S:Eu 850 µs and ZnS:Cu,Al,Au 35 µs to 10%. **[src]**
- Elze (2010, *J. Neurosci. Methods* 191:171) cites Sherr's 1.5 to 6 ms
  range and notes that the three colours of one monitor fade at
  different rates. **[src]**

My reading **[inf]**: the zinc-sulphide greens and blues drop very fast
at first (tens of µs), then fade with a long, faint tail that is not one
exponential. Hence the disagreement: 10% of peak is reached quickly,
while the faint tail lasts milliseconds. The europium red is closer to a
single exponential of about 0.4 to 0.7 ms (850 µs to 1.5 ms to 10%,
divided by ln 10). In every case most of the light comes out within
about 1 ms, and the three colours do not fade together: red lingers
longest in the first millisecond. Rise is essentially instant, because
the beam crosses a spot in well under a microsecond. **[inf from the
sources above]**

**Interlacing and fields.** Broadcast TV sends 50 (PAL) or 60 (NTSC)
fields a second. Each field holds alternate lines and, for material
shot on a video camera, shows a different moment in time. So sport, news,
soaps and live studio shows had 50 or 60 distinct motion samples a
second, and each was flashed once. That gives no repeated images and very
smooth pans. **[src: interlaced video, e.g. Wikipedia "Interlaced video";
tvtechnology.com "'Fake' vs. 'True' Progressive"]**

**Film on a CRT television.** Film has 24 pictures a second. On a 50 Hz
PAL set, film was run 4% fast at 25 fps and each picture filled two
fields (2:2). On a 60 Hz NTSC set, each picture filled two or three fields
in turn (3:2 pulldown, 23.976 fps). **[src: Wikipedia "Three-two
pull down"; forasoft pulldown glossary]**

On a tube, each field is a separate flash. So on a film pan your eye saw
two copies of every picture on PAL (20 ms apart), and alternately two
and three on NTSC. NTSC's uneven cadence is the well-known 3:2 judder.
**[src for the cadence; the double image is inference from flash-per-field,
confirmed in probe 2 cases (e) and (f)]**

So **CRTs did show repeated, juddering images on film pans.** The "CRT
pans were smooth" memory has two sources:
- **video-originated material:** 50 or 60 distinct moments, one flash each;
- **the sharpness of each copy:** low persistence. **[inf]**

A 96 Hz tube with four flashes per film frame is not something TV ever
did. The nearest film-world equivalent is the cinema projector's two-
or three-blade shutter (48 or 72 Hz), which also flashes each frame
two or three times. **[inf]**

## What our beam computes

Read in `beamplay/shaders/beam.glsl` (`beam_emission`), `flash.glsl`
(`flash_light`), `decay.glsl` (`decay_light`, `tail_light`),
`pulse_overlap.glsl`, `handoff.glsl`, `min_flash.glsl`, `flash_balance.glsl`;
CPU mirror `beamplay/internal/beamref/beam.go` (`Emit`, `EmitPhosphor`,
`EmitShaped`, `EmitBalanced`); phase in `internal/clock/rational.go`
(`Phase`, `Cycle`); history rotation in `internal/player/native_run.go`
(`renderLoop.rotate`). **[code]**

In words: time is counted in panel refreshes, so one refresh is 1 unit
and lasts 4.167 ms at 239.998 Hz. A tube refresh lasts `fph` units, 2.5
at 96 Hz.

- **When a row lights.** In each tube refresh, a row at height y
  (0 = top, 1 = bottom) starts its flash y × fph after the tube refresh
  begins.
- **How long it lights.** The flash is a block of full-strength light
  ("one slot") whose length is the pixel's value × fph × gain, capped at
  fph. Brighter means longer, not stronger.
- **What the panel shows.** The panel cannot switch light within a
  refresh. So each refresh shows, as a steady level, the amount of the
  flash that falls inside that refresh's 1-unit window.
- **History.** The shader keeps three tube pictures (current, previous,
  two ago), so a flash that runs past the end of a tube refresh carries
  into the next one.

With decay on (default `phosphor_decay = 0.25` refreshes = 1.04 ms):

- A flash of length e ≥ τ holds at full strength for e − τ, then fades
  exponentially with time constant τ (total light still e).
- A dim flash (e < τ) is just a fainter exponential fade, of height e/τ.
- Each refresh's sum is capped at one slot.

As formulas, for one colour channel of the pixel at row y and panel
refresh n:

```
fph   = 5/2 (96 Hz), phase_n = frac(n·2/5)   (exact integers, clock.Phase)
s     = phase_n · fph                        window [s, s+1] in tube-local units
k     = floor(n·2/5)                         tube cycle; history F[k], F[k-1], F[k-2]
t_age = (y + 1 − age)·fph                    flash start for field F[k-age], age 0,1,2
e     = min(v · fph · gain, fph)             "photon budget": v = linear field value
                                             (1 = white at a scanline centre, before the grille)

decay 0:   L_n = Σ_age  overlap([t_age, t_age + e], [s, s+1])
decay τ:   L_n = min(1, Σ_age  D(t_age, e, s)),
           D = overlap([t, t+e−τ],[s,s+1]) + ∫_[s,s+1] exp(−(u−(t+e−τ))/τ) du     (e ≥ τ)
           D = (e/τ) ∫_[s,s+1] exp(−(u−t)/τ) du                                     (e < τ)
nits_n = L_n × grille × slot_nits + halo + black lift, then clamp ≤ 0.95 × peak
```

`slot_nits` is `white_nits / (gain × mask × scanline × white luminance)`,
capped at 0.95 × peak (`internal/budget/budget.go`, `Compute`). With the
default SD 480 look at peak 400, the slot is the full ceiling and white
comes out about 220 nits (`presets/sd480.toml` comment). **[code]**

Absolute time: field j is first shown at (j + 1 + y) × fph refreshes,
which is one tube cycle (10.4 ms) after it enters the history. **[code,
probe 1]**

## Our beam next to a real tube

| Property | Real CRT | Our simulation | What you could see | Trade or defect? |
|---|---|---|---|---|
| Raster timing | Row y lit at y × field period **[src]** | Row y lit at y × 10.42 ms, rounded to whole 4.17 ms refreshes; centroid within ±0.5 refresh (±2.0 ms) for dim flashes, ±0.3 ms for v = 0.5 **[probe 1]** | Nothing beyond the slant below | Panel limit; correct |
| Scan direction and phase across refreshes | Continuous | Continuous; exact integer phase; 2.5 pattern repeats every 5 refreshes **[code, probe 1]** | Nothing | Correct |
| Light per row per tube refresh | Same for every row | Same to 5e-5 (decay on) and exactly (decay off) for v ≤ 0.5 **[probe 1]** | Nothing | Correct |
| Scan skew on a pan | Edge leans by v × field period **[src F9]** | Same: 18.1 px against 18.0 px over 0.9 of the height at 1920 px/s **[probe 2s]** | A slight lean on fast pans, as on a tube | Correct |
| Vertical blanking | About 8% of each field is spent returning the beam to the top (NTSC: about 483 of 525 lines are picture) **[src: NTSC line counts; inf for the figure]** | None: the sweep uses the whole tube cycle **[code: `tube = y·fph`]** | About 8% less skew than a tube, and no gap | Small simplification; harmless **[inf]** |
| Persistence per image | 0.04 to 2 ms (P22 phosphors), the same at every brightness **[src]** | At least one 4.17 ms refresh. Mean effective duration 6.0 ms dim and 6.1 ms mid (decay on), 9.4 ms at v = 0.7, 12.3 ms at v = 1 **[probe 3]** | Each repeated image on a pan is softer than on a tube | Panel limit for the 4.17 ms part; the rest is decay and flash length |
| Brightness | Stronger flash, same short fade **[src, inf]** | Longer flash at full strength (Lottes "variable MPRT"); upstream: "Spreads brighter pixels over more refresh cycles", "real CRT tubes behave roughly similar too (overexcited phosphor take longer to decay)" **[code: upstream reference `crt-simulator.reference.glsl:52,261-266`]** | Bright parts of a pan are blurrier than dark parts; at gain 1 the brightest are as blurred as a plain hold | Deliberate upstream design, for brightness. The upstream claim that tubes do the same is only loosely true **[inf]** |
| Where bright light sits in time | At the scan moment | Later for brighter pixels: the light's centre moves back by up to about half a tube cycle (5 ms) **[probe 3c, probe 2]** | Bright detail trails dark detail by v × a few ms on fast pans | Side effect of the above |
| Phosphor fade | Fast drop, long faint tail; per colour; not one exponential **[src, inf]** | One exponential, τ = 1.04 ms, the same for all colours, after a full-strength hold **[code]** | Mostly a softer hand-over between refreshes; dim light spreads over 2 to 3 refreshes **[probe 3]** | Named after phosphor, and shaped like one in continuous time (a fade at the same position). What you see is mostly its effect on how light is shared between refreshes. See "Decay" below |
| Repeated images on 24 fps film | 4 per frame on a 96 Hz tube; 2 (PAL) or 2/3 (NTSC) on a TV **[src, probe 2]** | 4 per frame, unevenly spaced by row: 8.3/12.5 ms with decay off, 9.8/11.0 ms with decay on, against 10.4 ms on a tube **[probe 2]** | Repeated images, slightly uneven | Correct count. The unevenness comes from the 240 Hz panel: an ideal tube shown on the same panel is just as uneven **[probe 2 (c')]** |
| Colour timing | Three guns hit together; the phosphors fade at different rates, red last **[src]** | Each channel's flash length follows that channel, so in saturated colours the channels' centres are up to 4.7 ms apart (orange 1/.5/.1: G is 2.6 ms and B 4.7 ms ahead of R) **[probe 3c]**; `flash_balance = 1` aligns them (0 ms) at the cost of longer flashes for the weaker channels **[probe 3c]** | Coloured fringes on moving saturated edges (upstream issue #17 "red ghosting on bright oranges" **[src via `blur-busters-gaps`]**) | Upstream trade; the balance option is the fix; off by default |
| Light accounting | — | Conserved with decay off; with decay on, losses of 0.003% (v = 0.18), 0.15% (v = 0.8) and 1.2% (v = 1, worst row 2.1%) **[probe 1b]** | A small dimming of whites with decay on | Documented, decided (#149 option a) |
| Ceiling | Tube brightness limit | 0.95 × reported peak; the slot is capped, so white is lowered **[code]** | Whites at about 220 nits | Safety choice |
| Interlace | Alternate lines in alternate fields | Progressive 96 Hz; every line every refresh **[code]** | No line twitter or interlace combing | Fine for film; a TV would show twitter **[inf]** |
| Seam between refreshes | None | The hand-over of light between panel refreshes; decay widens it (earlier reviews) | A line in dark scenes, mostly hidden by decay | No CRT counterpart; covered in `2026-11-12-phosphor-decay.md` |

## Probe results

All probes use the production CPU reference (`beamref.Emit`,
`EmitPhosphor`, `EmitBalanced`) and the production cadence arithmetic
(`clock.Phase`, `clock.Cycle`). Settings: fph 5/2, panel 239.998 Hz, so
the tube runs at 95.9992 Hz and film at 23.9998 fps; gain 1 unless stated;
decay 0.25 or 0.

**GPU check first.** `beamprobe_gpu_test.go` drives the real shader
offscreen for 40 refreshes over 2160 rows and 3 channels. It uses three
different fields, rotated as `renderLoop.rotate` does, at values .02,
.18, .7 and .95, with decay 0 and 0.25. The largest difference between
GPU and `beamref` is 3.3e-7 of a slot. So the CPU numbers below are the
shader's numbers. **[probe, gpu-output.txt]**

### 1. Light over time, row by row (`cpu-output.txt`, `probe1_rows.csv.gz`)

Fields 2 to 13 were checked over 40 refreshes on all 2160 rows. Each
field's light is attributed exactly by lighting only that field.

| decay | value | light per field per row / ideal | light centre minus raster time |
|---|---|---|---|
| 0.25 | 0.02 | 0.99996 to 1.00000 | −0.62 to +1.12 ms |
| 0.25 | 0.18 | 0.99994 to 1.00000 | −0.58 to +0.95 ms |
| 0.25 | 0.5 | 0.99951 to 1.00000 | −0.12 to +0.22 ms |
| 0 | 0.02 | 1.000000 exactly | −1.98 to +1.98 ms |
| 0 | 0.18 | 1.000000 | −1.14 to +1.14 ms |
| 0 | 0.5 | 1.000000 | −0.31 to +0.31 ms |

- Every row gets the same light for the same value. Where the 2.5 lands
  makes no row brighter or dimmer.
- Timing errors stay inside ±half a refresh (±2.08 ms), which is the
  panel's rounding. They are symmetric, so the lit band moves at a
  constant speed with no drift.
- With decay on, the tiny losses are tails cut off when a field leaves
  the three-picture history.

**Flat field, every field equal, five refreshes (two tube cycles) /
ideal:**
- Decay 0: exactly 1 at every value, including white.
- Decay 0.25: 1.00000 (v ≤ 0.18), 0.99997 (0.5), 0.99847 (0.8, worst row
  0.99648) and 0.98792 (1.0, worst row 0.97916).

This is the documented loss from the one-slot cap when a tail overlaps
the next flash. Nothing else loses or gains light. **[probe]**

### 2. Eye tracking a pan (`probe2-output.txt`, `retina-summary.txt`, `probe2_retina_*.csv.gz`)

**Method.** A rightward pan at 480 px/s (slow: 2 px per refresh, 20 px
per film frame) and at 1920 px/s (fast). The eye follows the pan
exactly. The retinal image is the light integrated along the eye's path
over two film frames in steady state. A 0.25 px line gives the line
image, a step edge gives the edge profile.

**Measures.**
- "Copies": runs of light above 5% of the peak.
- Width: each copy's own blur, in ms of eye travel.
- "Lit": the share of the whole span that is at least half the peak.
  0 means separate sharp copies; 1 means one flat smear.

The edge 10–90% width came out about 30 to 34 ms for every 96 Hz model
and for the hold alike. The repeated images span most of a film frame,
so that number cannot tell a strobed picture from a hold. The copy
structure is what tells them apart.

Mid-height row, level 0.18 (the 0.05 results are the same apart from the
lit share at 1920 px/s), from `probe2-output.txt` and `retina-summary.txt`:

| model | copies per frame | copy times (ms) | width of each copy | lit share 480 / 1920 px/s |
|---|---|---|---|---|
| (a) ours, decay .25 | 4 | 0, 10.6–11.0, 20.8, 31.5–31.8 | 8.3 / 4.1 ms alternating | 0.40 / 0.25 |
| (b) ours, decay 0 | 4 | 0, 10.6–12.5, 20.8, 31.5–33.3 | 4.1 to 8.3 ms | 0.44 / 0.28 |
| (c) ideal CRT 96 Hz, τ 0.5 ms | 4 | 0, 10.4, 20.8, 31.2 | 1.4–1.5 ms | 0.10 / 0.04 |
| (c') same CRT, averaged per panel refresh | 4 | 0, 8.8, 20.8, 29.7 | 4.1 / 8.0–8.3 ms | 0.44 / 0.44 |
| (c'') CRT 96 Hz, τ 2 ms | 4 | 0, 10.4, 20.8, 31.2 | 5.5–5.8 ms | 0.22 / 0.12 |
| (d) 24 fps sample-and-hold | 1 | — | 41.6 ms | 0.99 / 1.00 |
| (e) NTSC TV, 60 Hz 3:2 | 5 per 2 frames | 0, 8.3, 16.7, 25.0, 33.3 | 1.4–1.5 ms | 0.06 / 0.05 |
| (f) PAL TV, 50 Hz 2:2 | 2 | 0, 20.0 | 1.4–1.6 ms | 0.08 / 0.06 |

Bright tones, same row (`retina-summary.txt`):

| model | v = 0.7: copies, lit share 480 / 1920 | v = 1.0: copies, lit share 480 / 1920 |
|---|---|---|
| (a) ours, decay .25, gain 1 | 1 merged smear, 45.4–45.7 ms; 0.56 / 0.55 | 1 smear, 45.7–45.8 ms; 0.90 / 0.91 |
| (b) ours, decay 0, gain 1 | 1 smear, 41.6 ms; 0.79 / 0.65 | 1 smear, 45.7–45.8 ms; 0.90 / 0.91 |
| (a') ours, decay .25, gain .7 | 1 smear, 41.6 ms; 0.57 / 0.49 | 1 smear, 45.4–45.7 ms; 0.56 / 0.55 |
| (c), (c'), (d) | as above; no change with brightness | as above |

**What this says** **[probe, with inference where noted]**:

- **Dark and mid tones are as right as this panel allows.** Our copies
  have the same count and nearly the same width and lit share as an ideal
  tube averaged into 4.17 ms refreshes (c'). The extra width over a real
  tube (c) is the panel's whole-refresh limit, not the simulation.
- **Decay evens out the 2.5 cadence.** At the mid-height row, the gap
  between successive copies is 10.6–12.5 ms then 8.3–10.2 ms with decay
  off. With decay on it is 10.6–11.0 then 9.8–10.2 ms. A tube gives an
  even 10.4 ms. Rows alternate between two patterns, because y × 2.5
  lands on a quarter or a three-quarter of a refresh (seen at
  y = .1/.5/.9 and y = .3/.7). The ideal tube on the same panel (c') is as
  uneven (8.8/12.0 ms), so this comes from the panel.
- **Bright tones are where we stop looking like a tube.** At v ≥ 0.7 and
  gain 1, the four copies merge into one smear the length of the film
  frame. At v = 1 it is lit 90% of the time and is a little longer than
  a plain hold (45.8 ms against 41.6 ms), because the flash plus its tail
  runs past the tube cycle. At gain 0.7 it is still one smear, but lit
  only 49–57% of the time. Any real tube keeps four sharp copies at every
  brightness.
- **Real TVs showed film pans as repeated images too.** NTSC shows five
  copies over two frames whose gaps alternate 2 and 3 fields (the 3:2
  judder). PAL shows two copies 20 ms apart. Our four even copies fall
  between these two. There are more copies than on PAL, but they sit
  closer together, so they are less visibly separate when your eye
  follows the motion. **[probe; the visibility part is inference]**
- **Scan skew is correct.** The retinal position of a tracked bar moves
  0, −4.0, −8.8, −14.1 and −18.1 px from the top to the bottom row, at
  y = .05 to .95 and 1920 px/s. On an ideal 96 Hz tube it moves 0, −4.0,
  −9.0, −14.0 and −18.0 px. **[probe 2s]**

### 3. Persistence and colour (`cpu-output.txt`)

**Persistence of one flash, gain 1, in ms.** "Nominal" is the
shader's ideal shape (10–90% of its energy). "On panel" is the effective
duration (ΣL)²/ΣL² × 4.167 ms, as min / mean / max over rows.

| value v | decay 0.25: nominal | decay 0.25: on panel | decay 0: nominal | decay 0: on panel |
|---|---|---|---|---|
| 0.005–0.05 | 2.3 | 4.3 / 6.0 / 8.5 | 0.04–0.42 | 4.2 / 4.2–4.5 / 8.3 |
| 0.18 | 2.4 | 4.4 / 6.1 / 8.5 | 1.5 | 4.2 / 5.5 / 8.3 |
| 0.4 | 3.7 | 5.0 / 7.0 / 8.6 | 3.3 | 4.2 / 6.6 / 8.3 |
| 0.7 | 5.9 | 8.4 / 9.4 / 10.0 | 5.8 | 8.2 / 9.1 / 10.0 |
| 1.0 | 8.3 | 11.5 / 12.3 / 12.6 | 8.3 | 11.6 / 12.0 / 12.3 |

- The tube cycle is 10.4 ms. So at v = 1 one flash fills the whole cycle,
  and the four flashes of a film frame touch each other.
- Below about v = 0.4, persistence is set by the panel (one or two
  refreshes) and not by brightness. Above that, brightness sets it.
- The "brightness as flash length" design shows up only in the upper
  half of the range. This is the upstream design (Lottes' variable MPRT).
  At gain 1 it is pushed to its limit; upstream recommends gain 0.7 for
  240 Hz (`crt-simulator.reference.glsl:136-141`). **[code]**

**Colour timing, decay .25, gain 1, mid-height row.** The figures are
the time centre of each channel's light relative to red, and each
channel's on-panel duration.
- Orange (1, .5, .1): G is 2.6 ms and B 4.7 ms ahead of R. Durations are
  R 12.3, G 7.3 and B 7.9 ms.
- Green (.2, .8, .05): G is 3.2 ms behind R.
- Blue (.3, .3, .9): B is 2.9 ms behind R and G.
- With `flash_balance = 1`, every offset is 0.00 ms, and every channel
  takes the duration of the strongest one (12.3 / 10.6 / 11.1 ms).

So, on a pan, a saturated colour's strongest channel trails its weaker
ones by up to about 5 ms of eye travel: about 9 px at 1920 px/s.
**[probe; the pixel figure is arithmetic]** (For (1, .2, 0) the B entry
shows −83 ms only because blue has no light; ignore it.)

The same mechanism also works between pixels. Bright pixels emit their
light later on average than dark ones (up to about 5 ms at v = 1 against
v = 0.02), so bright detail trails dark detail by v × a few ms on a pan.
A tube has no such brightness-dependent delay. **[inf from the flash
shape; consistent with the colour figures]**

## Decay: is it a phosphor tail?

**Partly.** In continuous time, `decay_light` is a real tail: the light
fades exponentially at the same place after the flash. **[code]**

For dim pixels (e < τ, about v < 0.1), it is even shaped like a tube:
- the flash is an exponential fade whose height is proportional to
  brightness;
- its fade time is fixed and does not depend on brightness. **[code,
  `decay_light` second branch]**

Brighter pixels still get the full-strength hold first, with the tail
added after it.

Three things differ from a real tube:
- τ is 1.04 ms, the same for all colours, with one exponential;
- a real P22 fade is per colour and partly a power-law tail;
- the panel turns any sub-refresh shape into steady 4.17 ms levels.

So what you see is mainly that some of each flash is moved into the next
refresh. Dim light that would sit in one or two refreshes sits in two or
three (mean effective duration 4.3 → 6.0 ms at v = 0.02). **[probe 3]**
It also evens out the 2.5 cadence: copy spacing becomes 9.8/11.0 ms
instead of 8.3/12.5 ms. **[probe 2]**

A physically shaped decay (per colour, fast first drop, faint
millisecond tail) would change little on this panel. Nearly all of its
light lands in the refresh where the flash starts. So it would behave
almost like decay 0, plus a faint low-level copy one refresh later. It
would give up the seam-hiding that the present decay provides. **[inf
from probe 3 and the panel's 4.17 ms quantum]**

## If we wanted it closer to a real tube

These are options, not recommendations to merge.

1. **Lower gain for film (0.7, or per scene).** This exists already;
   a 0.7 preset is kept for comparison (DESIGN.md, 2026-11-08).
   - *On screen:* bright parts lit about 55% of the span instead of 90%
     (probe 2, v = 1). Bright pans become sharper copies rather than a
     hold-like smear. It is still not four separate copies at v ≥ 0.7.
   - *Cost:* about 30% less light at the same peak (upstream's stated
     trade), and stronger flicker in bright areas.
   - *Complexity:* none.
2. **Brightness as intensity (a tube-like flash).** Give every pixel
   the same short flash (for example one panel refresh, or the decay
   shape), with intensity proportional to value.
   - *On screen:* every tone gets the dark-tone result: four distinct
     copies 4 to 8 ms wide. It is the closest this panel can get to a
     tube (probe 2 (c')).
   - *Cost:* the brightness ceiling drops hard. A one-refresh flash
     can carry at most one slot per 2.5 refreshes, so white averages at
     most 40% of today's value: about 90 nits instead of 220 at peak 400.
     A two-refresh flash would give about 175 nits, but with 8.3 ms
     copies. Bright areas would also flicker at 96 Hz with full
     contrast. **[arithmetic from `budget.Compute`]**
   - *Complexity:* small in the shader, but it changes the budget and
     all calibration.
   - *Note:* this undoes the upstream's central trick. The default
     favours brightness (gain 1).
3. **A hybrid knee.** Keep flash length for the top of the range only
   above some value, and use intensity below it. The present code already
   behaves like this below v ≈ 0.1 with decay on (`decay_light` second
   branch).
   - *On screen:* sharper copies for mid-bright tones.
   - *Cost:* a little light; a new knob to tune.
   - *Complexity:* moderate (a new flash shape, with CPU, GPU and golden
     coverage).
4. **Colour-balanced flash on by default for film** (`flash_balance = 1`;
   it exists).
   - *On screen:* no coloured fringes on saturated moving edges (offsets
     0 ms in probe 3c).
   - *Cost:* the weaker channels get the longest channel's long flash, so
     saturated colours become softer on pans, never sharper. No light
     cost.
   - *Complexity:* none.
   - *Note:* not judged on a display.
5. **Per-colour, tube-shaped decay** (red slower, green and blue with a
   fast drop and a faint tail).
   - *On screen:* almost nothing. Nearly all of the light still lands in
     the first refresh (see "Decay" above), and the seam-hiding of 0.25
     would weaken.
   - *Cost:* complexity, and it would need a new decay calibration.
   - *Note:* this would be closer to physics on paper, without a visible
     gain on this panel **[inf]**.
6. **Vertical blanking** (sweep the picture in about 92% of the tube
   cycle).
   - *On screen:* about 8% less skew and a short dark interval per cycle
     on every row.
   - *Cost:* light peaks slightly higher for the same average.
   - *Note:* not worth doing for its own sake **[inf]**.
7. **Fewer flashes per film frame** (48 Hz, like a projector).
   - *On screen:* two copies instead of four.
   - *Note:* 48 Hz is a visible flicker. It is listed for completeness.

## Not known

- **How visible these are on the real monitor.** All of this is
  arithmetic on the shader's output. It assumes the panel shows each
  refresh as an ideal 4.17 ms block. The QD-OLED's own rise and fall
  (sub-ms, but not measured here at low drive), its near-black
  behaviour, and any ABL are not included.
- **Whether the bright-tone smear is noticeable on pans.** I
  have not shown anything on screen, and I would not. A tripod pursuit
  photo (`docs/measuring-with-a-camera.md`) would tell, or a simple
  question: do bright pans look blurrier than dark ones?
- **What fraction of a typical anime frame is above v ≈ 0.5 linear.**
  At gamma 2.4 that is about 75% of the code range. Bright skies and skin
  would be in it **[inf]**. A histogram of a few real clips through the
  look would put a number on it.
- **Real P22 decay curves.** The sources disagree by a factor of up to
  100 on green and blue 10% times (35 µs against 6 ms). I did not find a
  measured luminance-against-time curve for a specific TV tube. The τ
  of 0.5 and 2 ms in the comparison models bracket the plausible range.
- **Halo strobe.** The strobed halation (`halation_strobe = true`)
  flashes with its own energy-weighted length. I did not probe it here.
- **Rows.** Only five rows (0.1 to 0.9) went through the pursuit probe.
  Probe 1 covers all 2160 rows for timing and light.

## How to rerun

Offscreen only; nothing is shown. Do not run while the display is being
measured: CPU load spoils refresh timing.

```sh
# from the repository root
sh reviews/2026-11-13-beam-correctness-probes/run.sh cpu       # probes 1, 3, 2s: about 1 s
sh reviews/2026-11-13-beam-correctness-probes/run.sh pursuit   # probe 2: 8 runs, each well under a minute
sh reviews/2026-11-13-beam-correctness-probes/run.sh gpu       # shader against CPU model, needs the GPU (offscreen)
python3 -I reviews/2026-11-13-beam-correctness-probes/retina_summary.py \
  reviews/2026-11-13-beam-correctness-probes/probe2_retina_*.csv.gz   # copy separation table (gzip the CSVs after a rerun)
```

`run.sh` compiles `beamprobe_test.go` into package `beamref` and
`beamprobe_gpu_test.go` into package `gpu` through a `go test -overlay`
map. No file under `beamplay/` is changed. Each run is capped at
`GOMAXPROCS=4`. The outputs are `cpu-output.txt`, `probe2-output.txt`
and `gpu-output.txt`, plus CSVs: per-row light over time
(`probe1_rows.csv.gz`) and retinal profiles (`probe2_retina_*.csv.gz`, mid-height row, every 0.2 px).

## Sources

- Garcia-Perez & Peli (2001), "Luminance artifacts of cathode-ray tube displays for vision research", citing Sherr (1993) for P22 decay: https://pelilab.partners.org/papers/monitor/artifacts_cathode.pdf
- Elze (2010), "Achieving precise display timing in visual neuroscience experiments", J. Neurosci. Methods 191:171–179 (preprint): https://www.psy.gla.ac.uk/~martinl/HolidaySnaps/Elze10.pdf
- Jüstel, *CRT Phosphors* (P22 compositions): https://en.fh-muenster.de/ciw/downloads/personal/juestel/juestel/CRT-Phosphors.pdf
- Applied Scintillation Technologies phosphor table (P22R 850 µs, P22G 35 µs to 10%): https://www-group.slac.stanford.edu/tf/nlcta/PEP-LER/AST%20-%20Phosphors.htm
- Blur Busters CRT simulator page (variable MPRT; brightness/blur trade): https://blurbusters.com/crt ; upstream source copy `beamplay/testdata/upstream/crt-simulator.reference.glsl`
- Hold-type blur as a temporal aperture under eye tracking: https://arxiv.org/pdf/1602.07573
- Pulldown and PAL speed-up: https://www.wikipedia.org/wiki/3:2_pulldown ; https://www.forasoft.com/learn/video-quality/glossary/terms-vqm/pulldown
- Interlaced fields as distinct moments: https://tvtechnology.com/news/fake-vs-true-progressive-scanned-video ; https://www.doc.surf/wiki/interlaced-video
- NTSC blanking (active picture from line 22, about 21 of 262.5 lines per field): https://Www.wikipedia.org/wiki/Talk:NTSC
- Earlier project notes: `2026-11-12-phosphor-decay-research.md`, `-forum-deep.md` (F9), `-blur-busters-gaps.md` (A2), `-lottes-fade.md`.
