# Adversarial review of the seam explanation — 2026-11-12

The dim, uniform-field arithmetic holds up. The claimed cause does not yet
have the evidence needed to call it understood. Keep decay on the strength
of its observed picture benefit; do not calibrate it around the claimed
65% eye-motion explanation or treat 270 rows as a measured visibility threshold.

| Claim | Verdict | Confidence in this verdict |
|---|---|---|
| 1. Every row sums correctly within 0.05%, excluding software | **WEAKENED**: good evidence for dim static fields; the universal claim is false | High |
| 2. Eye movement across a one-refresh timing jump is the most likely cause, about 65% | **WEAKENED**: plausible, with major predictions unchecked | High that 65% is unjustified; low about the actual cause |
| 3. A near-black panel error is second, about 25% | **WEAKENED**: still a serious candidate; its rank and percentage are unsupported | High about the evidence gap |
| 4. Decay widens a roughly 10-rows-per-nit hand-off to 270 rows | **WEAKENED**: mechanism stands; width definitions and preset conversion need correction | High |
| 5. The light budget does not make 120 Hz brighter than 96 Hz | **STANDS**: 220.024795 nits at both; decay makes actual white slightly dimmer at 120 | High for software, no claim about panel light |

No player, UI, audio or display-setting change was made. No commits were
made. Sources include the complete three decay
reviews and saved probes, current source, TIMING/DESIGN.md, earlier grey-field
observations, commit messages, archived A12/A14 evidence and October decisions. The review also used
[the second forum pass](2026-11-12-forum-deep.md).
Its outside sources were not re-fetched for this review.

## 1. The software sum: WEAKENED

**The narrow result stands.** With decay off, my independent calls to the
actual `beamref.Emit` give mean/b = 1.000000000 on all 2160 rows for b =
0.005, 0.8 and 1, at ratios 2, 2.5 and 2.001. I summed every phase in each
rational period, including all 2001 refreshes for 2.001. This was not a copy
of the synthesis probe. The reason is that adjacent integration windows
partition the flash interval (`beamplay/internal/beamref/beam.go:14,20,102`).
There is no lost light at a hard-window boundary.

With decay 0.25, however, the actual CPU reference gives these values
relative to the no-decay target:

| Ratio | Input b | Lowest row | Mean over rows |
|---|---:|---:|---:|
| 2 | 0.005 | 0.999665158 | 0.999958081 |
| 2.5 | 0.005 | 0.999974288 | 0.999997423 |
| 2 | 0.8 | 0.988416225 | 0.997325013 |
| 2.5 | 0.8 | 0.996475355 | 0.998470516 |
| 2 | 1 | 0.954100148 | 0.985027987 |
| 2.5 | 1 | 0.979164960 | 0.987923893 |

The bright loss is already acknowledged elsewhere in the synthesis. It is
incompatible with its unqualified “every row within 0.05%” conclusion.
`beam.go:83-94` includes only three histories and caps their combined light
at one slot: tail truncation and overlapping-flash clipping are real
software brightness errors. They do **not** explain the original seam with
decay off. Do not confuse that distinction.

### Output stage, independently recomputed

I modeled the absolute-PQ path in `shaders/output.glsl:22-48`: add lift and
halo, clamp in nits, PQ encode, apply the exact unsigned dither hash, apply
the conservative code ceiling, round to a 10-bit level, then PQ decode
before summing. The CPU flat-field run used zero halo, slot 372.05, lift
0.2, all 2160 rows, 64 columns and 60 cycles, matching the old probe's
sampling rather than assuming its answer.

| b | Decay | Target nits including lift | Lowest / highest averaged row, relative to target |
|---:|---:|---:|---|
| 0.0005 | 0 | 0.386025 | 0.999672820 / 1.000517698 |
| 0.0005 | 0.25 | 0.386025 | 0.999624495 / 1.000453504 |
| 0.0036 | 0 | 1.539380 | 0.999648355 / 1.000398073 |
| 0.0036 | 0.25 | 1.539380 | 0.999556130 / 1.000385288 |
| 0.02 | 0 | 7.641000 | 0.999722411 / 1.000331952 |
| 0.02 | 0.25 | 7.641000 | 0.999593562 / 1.000283157 |

Thus “about 0.05%” is reproducible for these averages; 0.05% is not a strict
bound. For one pixel over just the first two refreshes the worst error was
2.10%; for a 64-pixel row over those refreshes it was 0.40%. Those are
sampling/quantisation errors, not evidence of a coherent horizontal seam.
Dither is unbiased in code space, not exactly in decoded light.

The saved `synth_gpu_test.go.txt:60-108` tested only three flat inputs at
ratio 2. Its output test used no mask, scanlines, halo or diffusion and
printed selected row ranges, not a worst-case bound for the whole player.
Its GPU-to-CPU distinct-history check is useful but tests raw emission,
not the full picture pipeline or a running history ring.

I went further with **real offscreen shader execution**: a 96 × 2160 strip,
720 × 480 constant source, the actual scanline pass at pitch 4.5 and sigma
0.32, FP16 field/glass textures, diffusion 0.05, ring halation at radius
0.05 with spill, grille size 3/strength 0.5, halation mask 0.4, lift 0.2,
PQ, dither and modeled nearest 10-bit rounding. The horizontal pre-blur is
irrelevant for this horizontally uniform input. Both rates used eight full
phase periods and identical fields.

| Source level | Ratio | Decay off, mean nits | Decay 0.25, mean nits |
|---:|---:|---:|---:|
| 0.005 | 2 | 1.298713 | 1.298663 |
| 0.005 | 2.5 | 1.298713 | 1.298706 |
| 1 | 2 | 220.064770 | 219.092127 |
| 1 | 2.5 | 220.065046 | 219.400298 |

For dark input the largest row discrepancy from the CPU beam expectation,
including any halo contribution, was 0.089%; eight periods provide less
dither averaging than the old test. For white with decay, the lowest row
was 0.966353 of the local no-decay beam target at ratio 2, and 0.985882 at
2.5. Including the CPU reference's decay losses in the expected value reduced
that discrepancy: maximum difference including halo was 0.051%. This
supports the implementation, not the universal conservation claim.

Limitations: this is a strip of synthetic static content, not a full-width
film, source decoding, actual 10-bit swapchain storage, compositor, cable,
monitor transfer function or physical scan-out. Rounding after float
readback models that storage conversion. Bright surroundings can supply a
halo that these flat fields do not exercise. No actual output bit depth or
physical panel response was measured.

### Are the two refreshes treated identically?

- **Dither: no.** `native_run.go:725` seeds it with MSC, and
  `gpu.go:505` passes the low 16 bits. Consecutive refreshes therefore get
  different noise and rounding (`output.glsl:38-40`). It repeats after
  65536 refreshes; that is a possible interaction with panel processing,
  not evidence of one. There is no explicit even/odd brightness multiplier.
- **Beam: the same formulas.** Each age calls the same `flash_light`
  (`beam.glsl:74-86`). Decay's cap and finite history are the asymmetries
  that lose light; fetch skipping in the no-decay path cannot remove an
  interval that contributes. Static histories do not test moving-content
  selection by the player, so that broader path is not “excluded”.
- **Scanlines/diffusion: precomputed per source picture**, not alternated
  per refresh (`native.go:750-829`). They change b row by row, which changes
  flash width, but introduce no parity switch.
- **Grille: one potential content asymmetry.** `beam.glsl:117` uses tex1's
  brightness for the mask even when tex2 contributes. For SD 480,
  `mask_cut` inherits strength 0.5 (`config.go:527`), so the two arguments
  of the brightness mix are identical (`mask.glsl:47-49`): it cannot cause
  a brightness seam in this preset. Other mask-cut settings and changing
  histories are not covered by that assurance.
- **Halo: separately strobed, not steady.** Its three ages use the same
  `flash_light`, but flash length follows scattered-source brightness,
  rather than the local dark pixel. It skips contributions below 0.001 nit
  and has its own peak cap (`halo.glsl:31-47,73-76`). Those are additional
  nonlinearities, including with decay. Their effect is content-dependent.
- **Slew: changes phase positions**, not gain or slot. At 2.001 the
  boundary family travels upward at H × 240 × 0.001 / 2.001² ≈ 129.5
  rows/s for H = 2160; the exact phase period is 2001 refreshes, 8.3375 s.
  The hand-off width must not be confused with that drift.

No software cause for a substantial dark, static, decay-off seam was found.
That is a supported negative finding with a defined scope, not proof that
every possible software-side seam is impossible.

## 2. Eye movement as the primary cause: WEAKENED

The time jump is real: for a short flash at ratio 2, neighbouring rows on
opposite sides of the hand-off put most light in refreshes 4.167 ms apart.
Eye motion can turn that into a gap, overlap or displaced detail. The shader
does not output a continuous millisecond fade; it outputs refresh integrals.

The strong evidence is the reported grey-field seam visible by eye and
absent from long exposures (an earlier grey-field check, summarised in
a commit message). The weakness is that these
are summaries of the **same session**, with the same causal interpretation.
I did not find a retained photo, exposure metadata, quantitative row
profile or detection limit that independently establishes the null. A
camera failing to show a narrow low-contrast line does not prove that its
light was correct.

The explanation has not passed these predictions:

| Prediction | What is missing; what would count against it |
|---|---|
| Effect depends on relative eye/image motion | No controlled record of its appearance during fixation versus eye movement. Persistence without that relative motion would weaken the simple gap/overlap model. A stationary camera recording an integrated brightness defect would refute a purely eye-motion cause. |
| Direction matters | Vertical eye motion can make a horizontal luminance gap on flat grey; reversing it should exchange gap and overlap. Horizontal motion mainly offsets detail sideways; a horizontally uniform grey field cannot reveal that sideways shift as a luminance line. Neither direction nor sign was checked. |
| Displacement follows speed × 4.167 ms | No pursuit image or eye-motion measurement establishes this scale. Several rows per refresh was recalled, not measured. |
| Distance and gaze matter | For equal angular eye velocity, pixel displacement grows with viewing distance; peripheral/foveal sensitivity can also differ. No distance, fixation-position or angular-size comparison was recorded. These need controlled motion to interpret. |
| Ratio 2.5 has four internal hand-off heights | 20/40/60/80% are predicted, each used on alternate tube cycles. No detection threshold or convincing explanation for their complete disappearance has been measured. “Half strength” is not a derived perceptual threshold. |
| Slew moves the seam | At 2.001 it should drift about 130 rows/s. A line fixed at screen centre while that phase evolves contradicts this hand-off model, including most panel-additivity variants. The old logs do not record decay, so the synthesis's assignment of the short run to decay zero remains an assumption. |
| Picture boundaries behave consistently | The wrap is also at the picture's outer support: eye motion can displace/strobe the top and bottom borders. They are not adjacent rows on the physical screen, so a second internal seam at each edge is not required. Border behaviour has not been checked; bars and picture clipping complicate it. |

**Dark-scene strength is only partly explained.** Low b gives a narrower
hand-off, so the same retinal displacement is a larger fraction of its
width. That explains visibility *where hand-off is narrow*. It does not
independently predict “darkness makes it easier to see”: the steady lift
reduces modulation near black, and visual sensitivity and texture also
matter. At exactly b = 0, without incoming halo, there is only steady lift
and no beam timing seam at all. The 40/90/160-nit grey observations support
a width effect, not uniquely eye motion.

Confidence: eye motion remains plausible; **65% has no defensible numerical
basis in this evidence**. Nor does “decay works” identify the cause: it
softens the temporal transition for both perceptual and physical mechanisms.

## 3. Panel non-additivity as second choice: WEAKENED

The new forum evidence makes this hypothesis more concrete, but does not
measure this MO27U2. F3 of the supplied report describes refresh-synchronous
OLED dips of different depths on different panels. If the dip merely
multiplies each refresh's light by the same factor q, then
qA + qB = q(A+B): **splitting is still additive**. It takes a level-dependent
factor, an absolute energy cost, a transition-history effect, or differing
refresh phases to make the proposed seam. “2% to 10% dip” alone establishes
none of these; dip depth is not integrated lost energy either.

Thus panel error near black is still a serious contender, especially since
the photo null was reported for grey, not the offending dark content. The
forum pass correctly separates its measurement reports from its inference
about dim transitions. The old A14 evidence is also weaker than an optical
measurement: the retained tall-pulse comparison records **perceived** brightness
matching, noisy low levels, and a first staircase bug. It cannot supply a measured near-black EOTF or prove a fixed
13% physical pulse loss.

F2's even-divisor/FRC observation was on TN panels. It raises a concrete
parity hypothesis for testing; it does not establish FRC on this QD-OLED.
A parity effect can survive zero-mean software dither. A simple even/odd
gain difference predicts a broad difference between halves; nonlinear
level-dependent processing could also concentrate an error in the split
zone. Decay suppressing the line therefore does not rule all parity
mechanisms out.

The proposed 120-versus-80-Hz comparison is **not decisive**: it changes
frequency, pulse heights, duty, number and location of boundaries as well
as parity; slew must also be zero to preserve an exact even/odd test. Loss
of the seam at 80 would implicate parity but would not isolate it. I would
not choose that lower-rate display test first. The author's caution about
small fractional ratios is a useful limit on upstream endorsement, not
evidence against comfortable viewing at 96 Hz.

Confidence: no defensible 25% estimate or second-place ranking. The supplied
research strengthens the reason to measure the panel; it does not overturn
the software calculations or establish a different winner.

## 4. “10 rows per nit” and “270 rows”: WEAKENED

**The important mechanism stands:** below e = tau, the exponential split
has the same normalised shape at every brightness.

Use H = 2160, ratio r, gain 1 and local beam input b. Without decay, the
full interval over which a flash changes refresh assignment is
W = Hb; its 10–90% width is 0.8Hb. With tau = 0.25 in the dim regime:

| Width definition | r = 2 | r = 2.5 |
|---|---:|---:|
| Exponential scale length H tau/r | 270 rows | 216 rows |
| 10–90% width H tau ln(9)/r | 593.25 rows | 474.60 rows |

The exponential has no finite full width. These formulas refer to a flash's
split near a boundary; periodic tails and discrete row centres perturb
measurements slightly. The saved probe reports about 553 rows for one
falling edge and 594 for the other at ratio 2, consistent with that caveat.
Calling 270 “the hand-off width” mixes definitions with the no-decay full
width. It is a useful scale length, not a visibility calibration result.

The preset conversion also omitted factors. My `budget.Compute` gives
slot S = 372.048972 and scanline transmission T = 0.788515533; the grille
passes M = 0.75. For a flat neutral source level c, beam light averaged over
scanlines and grille is L = SMTc = 220.024795c nits, excluding lift/halo.
The local scanline value is b(y) = c p(y), **not c**.

Using the actual area-integrated, two-tap scanline formula
(`signal/signal.go:128-145,192`; `scanline.glsl:119-134`), the periodic
interior profile ranges 0.597677 to 0.966403 with mean T. Therefore:

- W(y)/L = H p(y)/220.024795 ranges **5.87–9.49 rows/nit**, mean **7.74**,
  before diffusion; the 10–90% values are 0.8 times these.
- Approximating diffusion as 95% of that profile plus 5% of its mean gives
  **5.96–9.40**, still mean 7.74. The real GPU pass was tested separately;
  this mean-blur approximation is not claimed to reproduce its block ripple.
- For a local row's own beam luminance, averaged across the grille, the
  conversion is simply H/(SM) = **7.740916 rows/nit**. On individual grille
  channels, open versus attenuated stripes change this conversion again.
- At ratio 2 the dim-regime limit is b < 0.125. Its equivalent local
  grille-averaged beam light is **34.88 nits**, rather than 27.5. Expressed
  as average source-picture brightness L, different scanline rows cross
  this limit around **28.5–46.0 nits** before diffusion. The often-quoted
  27 nits is 0.125 × budget white, treating the input as if it were uniform
  after scanlines. It is not the universal threshold of the actual preset.

**Black lift does not widen the beam hand-off.** It is added after emission
and mask (`output.glsl:11,23`). It adds 0.2 steady nits to every picture
refresh. For a beam mean L, the fraction of total light carrying beam
modulation is L/(L+0.2), before halo: 83% at L=1, 50% at L=0.2, 9% at
L=0.02. It also keeps the panel away from code zero. The shorthand
“rows per nit” must subtract this floor; treating a total 0.2-nit black as
a strobing 0.2-nit pixel is wrong. Bars stay code zero, outside the picture.

Halation further prevents a single brightness-to-width formula in film.
A dark pixel near a bright object can receive a wide, strobed halo whose
length comes from that object's brightness (`halo.glsl:26-38`). The
spill-only preset suppresses halo on uniform areas; scanline/block ripple
can still leave small spill, as my GPU readback confirms. The dim flat
probe's halo was below the shader's 0.001-nit cutoff.

## 5. Rate and brightness: STANDS, for the stated budget claim

The budget really is rate-independent. My independent calculation returns:

```
scanT      0.788515533
white    220.024795030
slot     372.048971999
reserve    5.500619876
haloPeak   7.751028001
ceiling  380.000000000
```

`budget.go:85-108` has no rate input. `native.go:307-330` plans/slews the
rate; `:347-369` derives geometry/transmission independently of it;
`:451-484` derives the look independently too. The refresh budget uses gain,
white, transmission, peak, lift and halation (`native_run.go:670-719`),
without multiplying gain, slot or ceiling by rate. Halo peak reservation is
1/(T × gain), not ratio-dependent (`budget.go:49-58`). In the ordinary
unclipped halo formula, r cancels between height and flash length
(`halo.glsl:36-38`). There is no hidden “one refresh maximum per cycle” cap:
the ordinary beam may emit for up to an entire tube cycle.

There **are** small rate-dependent output effects: decay truncation and
clipping, the halo's analogous cap, finite dither/quantisation averages,
and extreme halo lengths hitting the 0.001-refresh minimum. A lower gain
or different preset also changes brightness, but rate alone does not select
one here. The real offscreen preset test gives 219.092 versus 219.400 nits
with decay: ratio 2 is about **0.14% dimmer**, not brighter. These figures
include lift, halo, finite image edges and texture precision; 220.024795 is
the budget's beam-white figure, not an optical measurement of all that.

No software path found here explains a substantial 120-Hz brightness gain.
An observed gain could still be panel behaviour or perception. A14's
perceived matching data cannot turn a fitted model into measured panel light.

## What the reviews did not independently establish

The first two reviews were independent of each other, but the synthesis is
not a third independent observation of the seam. They initially preferred
a panel explanation; the synthesis promoted eye motion after reading a
single historical photo summary. Repetition of that summary in a commit and
a session report does not add another experiment.

The “10 rows / 27 nits” conversion was not tested through actual preset
scanlines, mask and lift. The white-loss probe used a point-sampled periodic
Gaussian, rather than the area-integrated two-tap profile and actual
diffusion. My CPU no-diffusion white losses are 0.473% at ratio 2 and 0.329%
at 2.5; the GPU with the preset's glass gives about 0.442% and 0.302%.
The old 0.55%/0.4% estimates are reasonable approximations, not exact
preset results. Halo conservation and moving-film mask/history interactions
were not covered by the famous output-sum check. The 65%/25% split was a
judgement, not a measurement or agreement of three reviewers.

## The one measurement I would choose first

**A quantitative, stationary long-exposure RAW photo of the offending dark
flat field at exact ratio 2, decay zero, compared with its software-predicted
row profile.** This is the missing optical counterpart to the software sum.
Use the actual SD 480 lift/grille/glass, fixed exposure and focus, and enough
horizontal samples to resolve a narrow centre line without confusing it
with scanline texture. Keep the original image and exposure metadata. A
repeatable local deficit/excess beyond camera noise and the predicted
profile defeats a purely eye-motion explanation and directs calibration
toward physical additivity. A sufficiently sensitive null strengthens the
temporal/perceptual family; it still does not prove eye movement specifically.
A plain JPEG or an unquantified “can't see it in the photo” is insufficient.

Turn **slew off for this measurement**. At 2.001 a one-second photo spreads
a moving defect over about 130 rows; absence could simply be motion
averaging. At exact 120 Hz, a one-second exposure covers 120 complete tube
cycles. Camera rolling-shutter timing, clipping, spatial nonuniformity and
shot noise still need accounting; a baseline/reference capture may be needed
to claim a small defect. This describes one measurement, not an instruction
to run the player unattended: the viewer chooses and starts any display run,
with the usual timing log. It needs only a brief dim field for a camera;
no lower tube rate or visible on/off test is required.

The new refresh-dip/FRC evidence **does not change this first choice**; it
increases its value. Finding an integrated optical defect comes before
choosing between level-dependent dips, FRC or another panel nonlinearity.
A later photodiode waveform/additivity measurement would separate those
mechanisms better than an 80-Hz viewing comparison.

## Reproduction and hand-off

New evidence is kept in
[2026-11-12-seam-adversary-probes/](2026-11-12-seam-adversary-probes/):
two independent diagnostic Go probes stored as `.go.txt`, complete outputs,
and a script that generates an overlay with this checkout's paths. They do
not modify application code or install tests into its packages.

Commands actually run (from `beamplay`, with `scripts/env.sh` sourced):

```
go test -count=1 ./internal/beamref ./internal/budget
ok beamplay/internal/beamref 0.720s
ok beamplay/internal/budget  0.052s

go test -overlay /tmp/seam-adversary-probe/overlay.json -run TestAdversary -count=1 -v ./internal/beamref
PASS; ok beamplay/internal/beamref 12.691s

go test -overlay /tmp/seam-adversary-probe/overlay.json -run TestAdversaryPresetOutput -count=1 -v ./internal/gpu
PASS; ok beamplay/internal/gpu 23.266s
```

The first GPU attempt failed to initialise Vulkan in a restricted
environment; the same offscreen command passed with device access. The CPU output model is
float64; the separate GPU probe uses the real float32 shader and FP16 fields.
Full raw output is retained rather than inferred from a test's PASS label.
To reproduce with paths regenerated:

```
sh reviews/2026-11-12-seam-adversary-probes/run.sh
sh reviews/2026-11-12-seam-adversary-probes/run.sh gpu
```

The saved CPU reproduction script was also run successfully (probe package
9.738s); `sh -n` passed for the script.

Summary finding: “Adversarial seam review reproduces dim
software sums and equal rate budgets, corrects hand-off width definitions
and preset conversions, and leaves eye motion versus panel non-additivity
unresolved pending a quantitative dark-field optical profile.”

These evidence limits and corrections belong with the existing seam/decay
work; the causal ranking is not settled.
