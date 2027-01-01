# Phosphor decay: three independent reviews — 2026-11-12

Scope: film at 120 Hz in direct display mode.

`phosphor_decay` was added as
"a less clinical CRT look". It cites no source and the upstream Blur Busters
shader has nothing like it. It then turned out to fix most of what was wrong
with the picture, including the fixed seam at a 120 Hz tube rate.
The review checks a design that was invented rather than derived.

Three reviews, none of which saw the others' conclusions while working:

1. **Code, blind**: read only the decay path, not told what it
   fixed. [2026-11-12-phosphor-decay-code.md](2026-11-12-phosphor-decay-code.md)
2. **Research, no code**: public sources and first principles,
   given the recorded display observations.
   [2026-11-12-phosphor-decay-research.md](2026-11-12-phosphor-decay-research.md)
3. **Synthesis**: read both, re-ran their numbers
   against the real code, and checked them against the repo's history. Its
   report is the rest of this file, lightly edited.

Probes the synthesis used, and their output, are in
[2026-11-12-phosphor-decay-probes/](2026-11-12-phosphor-decay-probes/). The
Go files are stored as `.go.txt` so they are not built here; they were
compiled into the real packages with `go test -overlay`. To rerun, create a
Go overlay mapping package test paths to these saved probe files; the original
machine-specific overlay is not distributed.

Nothing was run on the display for any of this.

**Read this with its counter-review.** A fourth, adversarial review
([2026-11-12-seam-adversary.md](2026-11-12-seam-adversary.md)) tried to
break the five main claims below. Result: the software sums for dim fields
and the equal brightness at 96 and 120 Hz stand. The "about 65% eye
movement, about 25% panel" ranking does **not**: it is unsupported by
evidence, and the cause of the visible line is not established. The
"10 rows per nit" and "270 rows" widths need the corrections given there.
Keep decay for its observed picture benefit; do not calibrate it around
a theory of the cause.

## Summary

- **Keep phosphor decay as written.** It works for a reason that is now
  understood, and its costs are small.
- **Why it works:** without decay, the zone where one refresh hands a row to
  the next is about 10 rows tall per nit of picture brightness, so in dark
  scenes it is nearly a line. Decay makes every dark pixel hand off as widely
  as a 27-nit area already did (about 270 rows).
- **What the seam most likely is:** not a light error. The shader's output
  adds up to within 0.05% on every row. Rows above the line flash one refresh
  (4.17 ms) before rows below it; a small eye movement in that time shifts
  the two halves apart on the retina. About 65% confidence. A real panel
  error near black is second, about 25%.
- **120 Hz is not brighter in the code.** SD 480 delivers 220.02 nits of
  white at 96 and at 120. If it looked brighter, the cause is the panel or
  perception; one fixed-exposure photo per rate decides.
- **Missing observation:** the decay-off 120 Hz run did not record
  whether the line was still or creeping slowly upward. The ratio was 2.001,
  so it should have crept up at about 130 rows a second.
- **Costs of decay:** a faint trailing copy one refresh late (about a quarter
  of a dark pixel's light on average, on about a third of rows), and bright
  pixels lose a little light (0.4% on SD 480 white at 96 Hz, 0.55% at 120).
- **Comfort rule:** screen tests use tube rates of at least 96 Hz unless
  a lower rate is explicitly requested. A longer decay at 48 Hz (two flashes per
  film frame, a projector-like cadence) remains an untested hypothesis. The setting stops at 0.5 refresh. The design target
  is comfortable full-length viewing at 96 Hz.

## Terms

- **fph**: panel refreshes per simulated CRT cycle (2 at 120 Hz, 2.5 at 96 Hz).
- **b**: a pixel's linear value (0 to 1) going into the beam.
- **slot**: the light of one panel refresh at full strength, in nits.
- **hand-off**: the rows where a pixel's light is shared between two
  consecutive refreshes.
- **tau**: the decay setting, in refreshes (0.25 is about 1.04 ms at 240 Hz).

## Conclusions

1. **The code does not make 120 Hz brighter than 96 Hz.** The budget has no
   rate term and the shader's average light is the same at both rates
   (section 2a).
2. **The measured 120 Hz runs were at fph 2.001, not 2.** The logs say
   `fph=2001/1000`. The hand-off rows therefore moved upward at about 130
   rows per second. "Fixed in place even with the slew" cannot be the
   hand-off. During the 5 seconds of beam in the short 120 Hz run (assumed
   to be decay 0; the log does not record decay), the line
   should have drifted from about 46% to 16% of the height, and a second line
   from 96% to 66%. If it sat still, the model is wrong and one camera clip
   will show it.
3. **The software is not the source of the seam.** The real shader output was
   read back through PQ, dither and 10-bit rounding. Each row's time-averaged
   light is within 0.05% of target, in the hand-off rows and away from them,
   with decay 0 and 0.25.
4. **The most likely seam mechanism is the one-refresh timing jump seen
   through eye movement, not a light error.** The repo already records
   in an earlier grey-field check
   that the seam was visible by eye on flat grey but absent from long-exposure
   photos. Neither of the first two reports had this. A near-black panel
   error is not excluded for dark scenes, because that photo was of mid grey.
5. **The code review's energy findings are correct but small at the
   presets.** Reproduced. On full white through the SD 480 scanlines the loss
   averages 0.4% at 96 Hz and 0.55% at 120 Hz.
6. **The decay design is acceptable as written.** It works because it gives
   every dark pixel a hand-off as wide as a 12.5%-grey pixel already had.
   Keep it and fix the small things in section 4.

## 1. Where the two reports agree

Checked and consistent:

- **Hand-off height without decay.** The research report's "value × GAIN" of
  screen height is the code's `e = clamp(b × fph × gain, 0, fph)` divided by
  fph. The code review's 9, 35 and 172 rows (10 to 90%) equal
  0.8 × b × 2160. Measured again: the same.
- **Hand-off with decay.** Research: 10 to 40% of the height at fph 2. Code
  review: 553 to 594 rows (26 to 27%). Measured again: 553 and 594.
- **Flicker components.** These look a factor of two apart (0.62 against 0.30
  for the 48 Hz component at 96 Hz) only because the research report quotes
  peak amplitude and the code review half of it. They agree.
- **Trailing copy.** The research report's "2% to 70% depending on row"
  averages to the code review's 24.5%.

Only apparent agreement:

- **What happens at 96 Hz.** The research report says the boundary "moves"
  between 0.4 and 0.8. That is wrong. The code review is right: there are
  four fixed positions (20, 40, 60, 80% of the height), each used every other
  cycle, and nothing rolls. So "whole fph pins the line, fractional fph moves
  it" is not the reason 96 Hz looks clean. The real difference is one line
  used every cycle against four lines used half as often.
- **"Brightness-independent hand-off".** True only below
  b = tau / (fph × gain): 0.125 at 120 Hz, 0.1 at 96 Hz. Above that the width
  grows with brightness as before. At b = 0.1 decay barely changes the
  steepest row-to-row step (0.46% to 0.37% per row); at b = 0.005 it cuts it
  from 9.3% to 0.37%.
- **Energy.** The research report assumes the tail conserves energy. The code
  does not for bright pixels.
- **Seam cause.** Both lean toward the panel being non-additive near black.
  Neither knew about the 2026-11-04 long-exposure result, and the research
  report ranks the timing explanation low.

## 2. Conflicts and gaps

### a. Brightness at 120 Hz against 96 Hz

Verified by running `planVariant` and `budget.Compute` for SD 480 at `crt_hz`
72, 96 and 120:

| | 96 Hz | 120 Hz |
|---|---|---|
| white delivered (asks 230) | 220.02 nits | 220.02 nits |
| slot | 372.05 nits | 372.05 nits |
| ceiling (0.95 × 400) | 380 | 380 |

- The slot plus the 0.2 lift plus the 7.75 halo peak equals the 380 ceiling
  at every rate.
- The shader's clamp caps a flash at fph refreshes, so full white at gain 1
  is lit in every refresh at both rates. There is no "one refresh per cycle"
  cap, which is what a 1.25 ratio would need.
- With decay 0 the time-averaged light equals b exactly at fph 2, 2.001, 2.5,
  2.4 and 3.33, for every row.
- With decay 0.25, 120 Hz is 0.3% dimmer than 96 Hz at full white and equal
  below b = 0.5.

So neither reading holds in the code: not a higher achievable white, and not
a brighter picture at the same setting.

If the impression is real, the cause is outside the arithmetic. Candidates:

- **Tall pulses come out short.** Evidence a14 (by eye, 2026-11-03) found
  pulses of 285 to 361 nits about 9 to 14% dim. A given tone's pulse is 25%
  taller at 96 Hz. With a simple model of a14 at slot 372, 120 Hz comes out
  at most 3.6% brighter (around b = 0.3 on the full grille stripes), about 1%
  from b = 0.4 to 0.7, and equal at white and in shadows. A model, not a
  measurement, and too small to notice from memory.
- **Flicker comfort.** A higher rate lets a bright picture sit further from
  visible flicker. That is "more usable brightness", not more nits.
- **Sequential impression.** The two runs were nine minutes apart,
  both direct, with the same clip and white 230. So the direct-display mode
  is not a confound between them.

Undecided between these. One fixed-exposure photo per rate decides
(section 5).

### b. Energy loss with decay (code review findings 1 and 2)

Reproduced against the real `internal/beamref` package (flat field, gain 1,
tau 0.25, light relative to decay 0):

| fph | b = 0.8 mean / worst row | b = 0.9 | b = 1.0 |
|---|---|---|---|
| 2 exact | 0.997 / 0.988 | 0.994 / 0.977 | 0.985 / 0.954 |
| 2.001 (slew) | 0.997 uniform | 0.994 uniform | 0.985 uniform |
| 2.5 | 0.998 / 0.996 | 0.996 / 0.991 | 0.988 / 0.979 |

- The finding is right. The cause is the clamp at `beam.glsl:86` cutting a
  tail that lands in a refresh the next flash already fills.
- The single-field loss of 4.6% on bottom rows also checks by hand:
  0.25 × e^-1 / 2.
- At the presets' settings it is small. Through the SD 480 scanline profile
  only scanline-centre rows reach b near 1.

| picture level (linear) | 96 Hz static ripple | 120 Hz dip at the hand-off |
|---|---|---|
| 1.0 | 0.60% | 1.96% |
| 0.9 | 0.29% | 1.04% |
| 0.8 | 0.13% | 0.57% |
| 0.6 | 0.03% | 0.18% |

- At 96 Hz the ripple is five broad fixed bands. At 120 Hz the dip rolls with
  the slew.
- Judgement (inferred, fairly confident): not visible in film. It matters
  because the comment, the commit message, `BUILD_SPEC.md:93` and the test
  all claim conservation.

### c. What makes the seam visible

A narrow hand-off is not sufficient by itself. The per-refresh sums are
exact, so a fixed camera integrating over time sees a uniform field, and that
is what the 2026-11-04 photos showed. Something non-additive is needed. The
hand-off width only sets how concentrated the effect is.

Useful scale: in SD 480 a region averaging L nits has a hand-off about 10
rows tall per nit without decay. With decay 0.25 every dark pixel behaves
like a 27-nit region did (about 270 rows).

Observations to fit:

- A: fixed at exact fph 2, drifts with slew.
- B: strongest in dark scenes; on flat grey visible at 40 and 90 nits, not 160.
- C: absent at 96 Hz without decay.
- D: gone with decay.
- E: absent from long exposures (2026-11-04, grey).
- F: seen through KWin and direct.

| Rank | Candidate | Fits | Fails or leaves open |
|---|---|---|---|
| 1 | One-refresh timing jump across the hand-off, seen through eye movement | A, B, D, E, F | C only partly: predicts four lines at about half strength at 96 Hz; none reported |
| 2 | Panel non-additive near black | A, D, F, dark part of B | E on grey; the 40/90 grey part of B; C partly, same as above. Untested near black |
| 3 | Panel processing locked to frame parity | A, C | D (decay leaves most dim light in one parity), E; predicts a step between halves, not a line |
| 4 | An 8-bit stage after the 10-bit swapchain | dark part of B | E; the grey part of B; D only partly. Link depth not verified |
| 5 | PQ quantisation and dither in `output.glsl` | none | Excluded by readback (0.05%) |
| 6 | Panel brightness limiting | none | Would be worst in bright scenes |

How candidate 1 works: rows above the boundary flash one refresh (4.17 ms)
before rows below it. If the eye moves vertically in that time, the two
halves land shifted on the retina, leaving a thin gap or overlap at the
boundary. The contrast is the shift divided by the hand-off height. A small
involuntary eye jump shifts the image by several rows per refresh (textbook
eye-movement speeds, from memory, not looked up). That is most of a 10-row
hand-off and about 3% of a 270-row one.

Confidence: about 65% that candidate 1 is the main cause, about 25% that
candidate 2 contributes in dark scenes, the rest together under 10%.

For rank 4, a simulated 8-bit rounding of the same readback gave about a 2%
line at 1.5 nits with decay 0. (The direct-mode probe on 2026-11-12 read
`max bpc=16` on the connector, which makes an 8-bit link unlikely there; the
actual output depth was not read.)

Observation C is the weakest point for every candidate except 3. It rests on
one viewing. Dark-scene seam visibility at 96 Hz is still unverified.

### d. Differences from upstream that bear on this

- **Scanlines are applied before the beam.** Upstream says to apply them
  after. So flash length follows the scanline profile row by row, and in dark
  areas the hand-off is serrated at the scanline pitch. The sum is
  unaffected. Whether it adds to the visible texture is a guess.
- **Output is HDR PQ with a steady lift and halo added before encoding.**
  Upstream recommends SDR and warns that HDR adds banding. The lift keeps
  picture pixels off PQ code 0.
- **The slew.** Upstream applies it only to even whole numbers, for LCD
  inversion, and says OLEDs do not need it. `clock/slew.go:8-10` attributes
  the seam-rolling purpose to upstream. That is beamplay's own use.
- **The clamp to one slot with decay on** is beamplay's, and is the source of
  2b.
- **GPU and CPU agree.** With three different fields, gain 0.85 and tau 0.25
  at fph 2, 2.001, 2.5 and 2.4, the worst difference is 4e-7 slot. That
  closes the code review's finding 3 as a risk; the test gap remains.

## 3. What a slow-motion camera should show

Assumptions, not verified for this monitor or any particular phone: the panel
repaints rows top to bottom during each refresh, and the phone has a rolling
shutter. Hold the phone landscape. Film a dark or mid scene: areas brighter
than about 50% (120 Hz) or 40% (96 Hz) never go dark, and full white does not
strobe at all.

**240 fps (about one camera frame per panel refresh)**

| | decay 0 | decay 0.25 |
|---|---|---|
| 120 Hz | Two alternating half-screen bands. In dark areas the edge is a knife edge, about 10 rows per nit. The edge creeps upward about 130 rows per real second. | Same alternation. Both edges are soft over roughly a quarter of the screen, with a faint glow trailing above the lit band. |
| 96 Hz | A band 40% of the height stepping down through five positions (0-40, 40-80, 80-100 plus 0-20, 20-60, 60-100%). Knife edges in dark areas. | Same five steps, edges soft over roughly a fifth of the screen, glow trailing above. |

- If the edges are knife-sharp in dark areas with decay on, decay is not
  active.
- For stretches the camera will catch two refreshes in one frame and the beam
  will look off; wait for it to drift.
- The phone's tone curve will exaggerate the faint tail.

**960 fps (about four frames per refresh)**

The camera shows the panel's own top-to-bottom repaint.

- At 120 Hz the screen passes through moments of fully lit and fully dark
  with wipes between, which reads as whole-screen strobing, not a beam.
- At 96 Hz there is always a lit band with moving edges.
- Decay softens the edges the same way.

**Why 96 Hz looks more obviously "working"**

- Five band positions read as a bar rolling down. Two positions read as
  halves blinking.
- In ordinary 30 or 60 fps video, 120 Hz is an exact multiple, so bands
  freeze or vanish. 96 Hz beats at 6 Hz against 30 fps and rolls. This
  matches the 2026-11-03 note that at 120 Hz the beam seemed to be off.
- The lit band is narrower (40% against 50%).

## 4. Design verdict

What it is: each flash holds at full strength, then fades with a fixed time
constant, with total energy kept. That reads as "a phosphor that saturates at
the slot". It follows upstream's own rule of emitting as early as possible,
then adds a fixed tail.

What reaches the screen is not a 1 ms fade. The panel shows whole refreshes,
so decay only changes how each row's light is split between consecutive
4.17 ms refreshes.

Why it works:

- The tail has fixed energy (tau), so it is all of a dark pixel's light and a
  small part of a bright one's. Dark pixels get a wide,
  brightness-independent hand-off; bright ones are left almost alone.
- On average 24.5% of a dark pixel's light lands one refresh late. That is
  the cost, as a faint trailing copy in motion.
- It is in the same family as `min_flash` and `seam_soften`, which also hid
  the seam on 2026-11-04. Decay concentrates the double exposure on fewer
  rows than a ramped window does: about 35% of rows carry a noticeable second
  copy, against about 60% for `seam_soften` 1 at the same average displaced
  light.

What to change:

- **Stop the tail overlapping the pixel's own next flash.** Use
  `tau_eff = min(tau, (fph - e) / 4)`. It affects only pixels above b = 0.5
  at 120 Hz and 0.6 at 96 Hz, whose hand-off is already wide. It removes the
  losses in 2b and lets the test assert conservation everywhere. Risk: a
  slight change to bright tones in the approved look; it needs the CPU
  reference, shader and tests changed together. Benefit is correctness, not a
  visible gain. The alternative is to leave the code and correct the claims.
- **Fetch only the fields that can contribute** (finding 2 below).
- **Log the decay value** (finding 4 below).

What not to change:

- **Tau in milliseconds.** The job decay does here is smoothing the panel's
  one-refresh time step, which scales with the refresh. Keep refreshes and
  say so in the docs. Revisit only if a panel of another rate appears.
- **Per-channel time constants.** Real phosphors differ, but this would add
  colour fringes at every hand-off and per-channel clamping, for authenticity
  nobody asked for.
- **A hand-off without the trailing copy.** Not possible on this panel: a
  hand-off wider than the flash means some rows' light is in two refreshes.
  `seam_soften` only moves half of it earlier.
- **A true linear filter (convolution).** It would conserve energy with no
  clamp, but it lowers the mid-tone peak (0.76 against 0.91 slot at b = 0.5,
  120 Hz) and changes the approved look.

One caveat: 0.25 was never swept. It leaves dark pixels handing off like a
27-nit region. A 40-nit flat grey still showed the line on 2026-11-04, though
that test's slot and gain are not recorded, so the comparison is loose. A
faint broad band may remain on a flat dark field at exact fph 2. In film it
is masked.

## 5. Shortest set of tests

Comfort rule: display checks use static, dim content for a few seconds;
prefer measurements that need no screen.

1. **One question, no display.** Was the decay 0 line on 2026-11-12 drifting
   slowly upward or still?
2. **Long exposure of a dark frame (decides candidate 1 against 2).** 120 Hz,
   `--phosphor-decay 0 --fph-slew 0`, paused on a dark frame, phone on a
   stand, 1 second exposure, fixed ISO. A line in the photo means a real
   panel error near black; no line means timing. (That the beam keeps
   strobing while paused was read in the code, not confirmed.)
3. **Same frame, 240 fps for 5 seconds with the slew on.** Confirms knife
   edges, the upward creep, and whether the camera's edge sits where the eye
   puts the seam.
4. **Brightness.** Same paused mid-tone frame at 96 and 120 Hz, same fixed
   exposure, compare mean pixel values. Within 3% means the impression is
   perceptual; 120 Hz more than 5% brighter means the panel under-delivers
   tall pulses more than a14 suggests.
5. **Only if test 2 shows a line.** Read the link depth in both modes
   (`output_bpc` under `/sys/kernel/debug/dri/`, needs root).
6. **Only if 120 Hz is wanted for film.** A tau sweep (0.1, 0.15, 0.25) on
   one dark scene.
7. **Optional, 10 seconds.** A dark scene at 96 Hz with decay 0. Faint lines
   at 20, 40, 60, 80% support candidates 1 and 2; none supports 3.

## 6. Candidate issues

| # | Title | Where | Known | Guessed | Severity |
|---|---|---|---|---|---|
| 1 | Decay loses light on bright pixels; docs and test claim it does not | `beamplay/shaders/beam.glsl:40-43,86`; `internal/beamref/beam.go:64-67,94`; `internal/beamref/phosphor_test.go:26-33`; `BUILD_SPEC.md:93-95` | Up to 4.6% on fixed rows at b = 1; 0.4 to 0.55% on SD 480 white; ripple 0.6% (96 Hz), dip 2% (120 Hz). `BUILD_SPEC.md:94-95` omits `phosphor_decay`, which 45 of 47 presets enable. | Not visible in film | low |
| 2 | With decay on, every row reads all three fields | `beamplay/shaders/beam.glsl:67-70` | By reading: the newest field gives exactly 0 unless `tube + fph < start + 1`, and the middle one unless `tube < start + 1`. At 96 Hz about 1.8 reads are needed, not 3. | Saving of roughly 0.2 ms per refresh (from `reviews/crt-shader-design-2026-11.md:30`); not measured | normal |
| 3 | Decay parity test covers one texture, gain 1, tau 0.1 and 0.4 only | `beamplay/internal/gpu/soft_test.go:93-123` | The synthesis overlay test with distinct fields, gain 0.85, tau 0.25 passes at 4e-7 and could be adopted. `EmitPhosphor` returns black at tau 0 while the shader falls back (`beam.go:70`). | none | low |
| 4 | Logs do not record decay, lift or the look | `beamplay/cmd/beamplay/play.go:426`; `cmd/beamplay/present_log.go` | The 2026-11-12 A/B cannot be rebuilt from the logs | none | normal |
| 5 | Docs describe decay as a 1 ms fade and the slew as upstream's seam fix | `DESIGN.md`; `beamplay/internal/clock/slew.go:8-10`; `beamplay/shaders/beam.glsl:26-31` (comment block out of order) | By reading, against the upstream copy | none | low |
| 6 | Decay silently turns off `min_flash` and `seam_soften` | `beamplay/shaders/beam.glsl:45-48`; `internal/config/config.go:250-260` | Documented in `presets/README.md`; no validation warning | none | low |
| 7 | Seam cause in dark scenes is unconfirmed | tests 1 to 3 above | Timing explanation fits grey; software excluded | Near-black panel error | low unless 120 Hz film is wanted |

The halo strobe test allows 3% error with decay against 1.5% without
(`internal/gpu/halo_strobe_test.go:39`). Confirmed by reading; why was not
investigated.

## 2026-11-13: fewer history reads

Confirmed against the code of that date: positive decay still requests all three
beam-history textures for every pixel. What would be visible after
the change: nothing in the picture; a possible speed-up remains unmeasured.
The optimization keeps the oldest read and adds the existing flash-start bound
to the two newer reads even with decay. An exponential tail reaches later
refreshes, never earlier ones: `tail_light` returns zero when the window
ends before the flash starts. The softening margin is kept conservatively;
decay-off conditions and all light calculations have the same result.

At a 240 Hz panel / 96 Hz tube, with decay on and `seam_soften = 0`, this
changes the requested beam-history texture reads from 3 per pixel per refresh
to 1.8 averaged across the five-refresh cadence. Counting the predicates at
2160 rows, phases 0, 0.4, 0.8, 0.2, 0.6 request respectively 3024, 3888,
4752, 3456, 4320 reads per column, including the always-read oldest field.
At 3840 × 2160 that is 24,883,200 before and 14,929,920 after on average,
40% fewer beam-history requests. This excludes halo and other texture reads;
history aliases and driver compilation can also affect actual GPU work.
No frame-time gain was measured. A real saving on the reference display can
only be confirmed by comparing miss rates from ordinary watching after merge.

Offscreen on the RX 9060 XT / RADV, the changed shader matches the all-reads
variant in 5,880 refreshes, bit for bit (as before, signed zeros compare equal).
This covers decay 0, 0.10, 0.18, 0.20, 0.25, 0.35 and 0.50, five cadences,
seven phases, distinct and aliased histories, saturation, softening, minimum
flash, colour balance, mask, PQ and dither. Every decay value actually skips
reads. All 8,257,536 retained flash codes match exactly. Both unchanged picture
fingerprint tiers pass: 432 fast cases (rendered twice) and 3,384 full cases
across all 47 presets. The assembled-token test restores just the two named
fetch predicates before checking the original hashes, so all other shader
tokens remain pinned. Pixel and flash fixtures must not be regenerated for
this optimization.

Evidence: three local direct-display stderr and timing logs (not distributed).
