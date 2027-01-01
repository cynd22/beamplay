# phosphor_decay: what the code does (blind code review)

Scope: `phosphor_decay` (shader uniform p4.z) only. Nothing in the repository was edited. No player, UI or GPU test was run. The reviewer was not told what the feature fixed or what anyone believes about why.

## How the numbers were obtained

- Read: `beamplay/shaders/beam.glsl`, `output.glsl`, `halo.glsl`; `internal/beamref/beam.go` and `phosphor_test.go`; `internal/gpu/gpu.go:398-515`, `soft_test.go`, `beam_fetch_test.go`, `halo_strobe_test.go`; `internal/player/native_run.go:666-727`; `internal/budget/budget.go`, `dither.go`, `strobe_test.go`; `internal/clock/rational.go`, `slew.go`; `TIMING.md`; `BUILD_SPEC.md` section 4.
- Ran: `go test -count=1 ./internal/beamref` (passes). A throwaway Go probe that drives an unmodified copy of `beamref/beam.go`: `(scratch, not kept) probe/main.go`, `.../probe/rows/main.go`, output `.../probe/out.txt`.
- Not run: the offscreen GPU parity test. Shader/CPU agreement rests on reading both.
- All numbers are from the CPU reference in float64. "Slot" is the light of one full refresh (`SlotNits`).

## 1. What the decay path computes

Common to both modes (`beam.glsl:52-89`, `beam.go:68-97`):

- A pixel on row y has tube time T = y x fph.
- Each of the three history fields gives it a flash of energy e = clamp(b x fph x gain, 0, fph) slot-refreshes, starting at T - fph, T and T + fph.
- A refresh shows the integral of those flashes over its window [s, s+1], with s = phase x fph.

Decay 0 (`beam.glsl:49-50`): the flash is a box of height 1 slot and length e. The refresh gets the overlap of [T, T+e] with [s, s+1].

Decay tau > 0 (`beam.glsl:44-48`):

- e >= tau: a box of length e - tau, then an exponential of amplitude 1 and time constant tau.
- e < tau: only an exponential, of amplitude e/tau.
- Either way the total is e if the tail runs out completely.
- Windows are hard. `min_flash` and `seam_soften` are bypassed.
- The sum over the three fields is clamped to 1 slot (`beam.glsl:86`).

The panel shows only window integrals, so "hold then fade over about 1 ms" never reaches the screen as such. What reaches it is a different split of each flash's energy across consecutive refreshes.

Closed form for a dim pixel (e < tau). Let d be the time from the flash start to the end of its window, 0 < d <= 1. The shares of e are:

- first refresh: 1 - exp(-d/tau)
- next refresh: exp(-d/tau) x (1 - exp(-1/tau))
- each later refresh: the previous one x exp(-1/tau)

At tau = 0.25, exp(-1/tau) = 0.018. The shares do not depend on brightness, so below e = tau each refresh's picture is exactly linear in the source (b < 0.125 at fph 2 and b < 0.1 at fph 2.5, gain 1). With decay 0 the split depends on e.

### Worked example, fph = 2 exactly

Windows are s = 0 and s = 1; the boundary between bands is at y = 0.5. One field's flash alone, as a share of its energy. A0 and A1 are the two refreshes of its cycle, B0 and B1 the next cycle's.

| b (e) | y | decay 0: A0 / A1 / B0 | decay 0.25: A0 / A1 / B0 / B1 |
|---|---|---|---|
| 0.05 (0.1) | 0.25 | 1 / 0 / 0 | 0.865 / 0.133 / 0.0024 / 0.00004 |
| 0.05 | 0.45 | 1 / 0 / 0 | 0.330 / 0.658 / 0.012 / 0.0002 |
| 0.05 | 0.499 | 0.02 / 0.98 / 0 | 0.008 / 0.974 / 0.018 / 0.0003 |
| 0.05 | 0.501 | 0 / 1 / 0 | 0 / 0.982 / 0.018 / 0.0003 |
| 0.05 | 0.75 | 0 / 1 / 0 | 0 / 0.865 / 0.133 / 0.0024 |
| 0.5 (1.0) | 0.25 | 0.5 / 0.5 / 0 | 0.5 / 0.488 / 0.012 / 0.0002 |
| 0.5 | 0.499 | 0.002 / 0.998 / 0 | 0.002 / 0.907 / 0.090 / 0.0016 |
| 0.5 | 0.501 | 0 / 0.998 / 0.002 | 0 / 0.907 / 0.091 / 0.0017 |
| 1 (2.0) | 0.25 | 0.25 / 0.5 / 0.25 | 0.25 / 0.5 / 0.244 / 0.006 |

### Worked example, fph = 2.5

s runs 0, 1, 2, 0.5, 1.5 and repeats every 2 cycles (5 refreshes). The picture is cut at y = 0.4 and 0.8 in one cycle and at y = 0.2 and 0.6 in the next. Refreshes are numbered by MSC: r7 has s = 2, r8 s = 0.5, r9 s = 1.5, r10 s = 0, r11 s = 1, r12 s = 2. b = 0.05 (e = 0.125).

| y | cycle | decay 0 | decay 0.25 |
|---|---|---|---|
| 0.1 | r7.. | r7 1 | r7 0.632, r8 0.361, r9 0.0066, r10 0.0001 |
| 0.1 | r10.. | r10 1 | r10 0.950, r11 0.049, r12 0.0009 |
| 0.199 | r7.. | r7 0.02, r8 0.98 | r7 0.010, r8 0.972, r9 0.018 |
| 0.199 | r10.. | r10 1 | r10 0.866, r11 0.132, r12 0.0024 |
| 0.201 | r8.. | r8 1 | r8 0.982, r9 0.018 |
| 0.201 | r10.. | r10 1 | r10 0.863, r11 0.134, r12 0.0025 |
| 0.399 | r8.. | r8 1 | r8 0.866, r9 0.132 |
| 0.399 | r10.. | r10 0.02, r11 0.98 | r10 0.010, r11 0.972, r12 0.018 |
| 0.7 | r9.. | r9 1 | r9 0.950, r10 0.049 |
| 0.7 | r11.. | r11 1 | r11 0.632, r12 0.361, r13 0.0066 |

For b = 0.5 (e = 1.25) at y = 0.1: decay 0 gives r7 0.2, r8 0.8; decay 0.25 gives r7 0.2, r8 0.726, r9 0.072, r10 0.0013.

## 2. Decay 0 versus 0.25

Total energy per cycle.

- Equal for dim and mid pixels (within 0.03%).
- Not equal for bright ones: where a tail lands in a refresh that the next flash already fills, the clamp at `beam.glsl:86` removes it.
- Steady flat field, gain 1, energy relative to decay 0:

| fph | b = 0.8 | b = 0.9 | b = 1.0 |
|---|---|---|---|
| 2 exact, mean over rows | 0.997 | 0.994 | 0.985 |
| 2 exact, worst row | 0.988 | 0.977 | 0.954 |
| 2.5, mean | 0.9985 | 0.996 | 0.988 |
| 2.5, worst row | 0.9965 | 0.9915 | 0.979 |

- The loss is row-dependent: largest on rows whose next flash starts right after a window boundary.
- At exact fph 2 on full white this is a static V-shaped dip of about 4.5% centred on y = 0 and y = 0.5.
- At fph 2.5 it is a static dip of about 2.1% at y = 0, 0.2, 0.4, 0.6, 0.8 against 0.8% elsewhere.
- With the default `fph_slew` (fph 2.001) it averages to a uniform 1.5% over time.
- Decay 0 is exactly uniform in all of these.
- A second, smaller loss: a field's tail is cut when the field leaves the three-field history. For a single white field followed by black, bottom rows lose up to 4.6% at fph 2; for b = 0.5 the loss is 0.17%, for dim pixels 0.03%.

Peak per-refresh level.

- Dim pixels: 0.982 x e instead of e.
- Around e = 1 the drop is largest: 0.909 slot instead of 1.0 (b = 0.5 at fph 2; b = 0.4 at fph 2.5).
- From about e >= 1 + tau both reach 1 slot.
- It never exceeds 1 slot in either mode.

Refreshes lit per flash.

- Decay 0: one refresh for most dim rows, two on the rows within e of a boundary, up to floor(e) + 2 for bright pixels.
- Decay 0.25: every row is split over at least two refreshes. The shader output is non-zero until the field leaves the history (3 to 6 refreshes).
- Above 1% of e it is 2 or 3 refreshes; the fourth holds at most 0.03%.
- Averaged over rows, 24.5% of a dim flash's energy moves to later refreshes.

Hand-off in space. Neither mode has a step in the per-refresh picture; the difference is the width of the edge.

- Decay 0: each band's top and bottom edges are linear ramps e/fph of the picture height tall, so the edge sharpens as the pixel darkens. The row-to-row change is a constant fph/H slots whatever the brightness.
- Decay 0.25: for e < tau both edges are exponentials with length tau/fph of the height (12.5% at fph 2, 10% at fph 2.5), independent of brightness. There is a kink but no step at the boundary row.
- Measured 10% to 90% edge height on 2160 rows:

| b | fph 2, decay 0 | fph 2, decay 0.25 | fph 2.5, decay 0 | fph 2.5, decay 0.25 |
|---|---|---|---|---|
| 0.005 | 9 rows | 553-594 | 9 | 442-474 |
| 0.02 | 35 | 553-594 | 35 | 442-474 |
| 0.1 | 172 | 553-594 | 172 | 442-474 |

- Largest row-to-row step relative to the band's peak, b = 0.005: 9.3% with decay 0, 0.4% with decay 0.25.
- With decay 0 the edge position (T = s + 1 - e) also depends on each pixel's brightness; with decay it does not for e < tau.

Where the boundaries are, and whether they move. Decay does not change this.

- Exact fph 2: y = 0.5 (and the screen edge), the same rows every cycle.
- Default `fph_slew = 0.001` turns 2 into 2.001 (`clock/slew.go:15-24`, called at `player/native.go:324`): the boundary drifts about 1.08 rows of 2160 per cycle, half the picture height in about 8 s.
- fph 2.5: y = 0.4, 0.8 in one cycle and 0.2, 0.6 in the next, alternating at 48 Hz, never rolling.

In time at fractional fph.

- With decay 0 a dim row's flashes land 2 and 3 refreshes apart alternately.
- With decay the split differs between the two cycle types (for y = 0.1: 63/36 then 95/5), which moves the light's centroid toward the true 2.5-refresh spacing.
- Per-row 48 Hz component relative to the mean, flat field at fph 2.5 (mean over rows):

| b | decay 0 | decay 0.25 |
|---|---|---|
| 0.02 | 0.30 | 0.155 |
| 0.1 | 0.25 | 0.155 |
| 0.3 | 0.12 | 0.10 |
| 0.6 | 0.038 | 0.027 |

- The row maximum at b = 0.3 is slightly worse with decay (0.144 against 0.137).
- At fph 2.4 the 20 Hz component for b = 0.02 falls from 0.048 to 0.012.
- The component at the tube rate itself falls from 0.80 to 0.64 (96 Hz, fph 2.5) and from 0.98 to 0.66 (120 Hz, fph 2) for dim pixels.
- The whole-screen sum of these components is zero in both modes for a flat field.

Inferred, not verified: whether any of this is visible. The arithmetic says decay mainly (a) makes band edges in dark content wide and brightness-independent, (b) halves the sub-tube-rate component at fractional fph for dark and mid tones, and (c) lowers strobe depth by about a fifth to a third for dark tones. It also adds a faint second exposure one refresh later (24.5% on average for dim pixels), which on tracked motion should read as a short trail.

## 3. Shader versus CPU reference, and weak spots

Agreement (read, high confidence). `flash_light` and `tail_light` (`beam.glsl:32-48`) and `EmitPhosphor` (`beam.go:68-97`) are the same formulas, with the same branch at e >= tau, the same field start times and the same clamp to 1. `TestOffscreenPhosphorDecayMatchesCPU` (`gpu/soft_test.go:93-123`) compares them to 1e-5 at fph 5/2 and 2, tau = 0.1 and 0.4.

Findings.

1. Energy claim is wrong for bright pixels (verified by run). `beam.glsl:42` and the commit message say "same energy (up to a negligible truncated tail)". Section 2 shows up to 4.6% row-local loss at b = 1, gain 1. `phosphor_test.go:26-33` only asserts conservation while e <= fph - 4 tau and otherwise only that no light is created. `BUILD_SPEC.md:92-93` says rows conserve energy per cycle and `:94-95` lists the opt-in variations without `phosphor_decay`, which 45 of the 47 preset files that set the key enable. Practical size depends on how often field values reach about 0.8 or more at gain 1; not measured.
2. Static dip pattern on bright flats at fph 5/2 (verified arithmetic, visibility unknown). The loss in finding 1 sits on fixed rows and does not roll at fractional fph: about 1.3% peak to peak at b = 1, 0.7% at b = 0.9. Decay 0 has none.
3. Parity test uses one texture for all three fields (`soft_test.go:105`), at gain 1, never at tau = 0.25. A wrong field-to-age mapping in the decay path would not be caught against the CPU. Low risk: `beam.glsl:84` calls `flash_light` identically for both paths, and `beam_fetch_test.go:55-62` runs distinct histories with decay 0.2, but only GPU against GPU.
4. `need0` over-fetches (`beam.glsl:67-70`, comment at `:61-62`; high confidence, performance only). tex0's flash starts at tube + fph and gives exactly 0 unless tube + fph < start + 1, as without decay. One of three fetches is wasted on most rows whenever decay is on.
5. `EmitPhosphor` returns black for tau <= 0 (`beam.go:70`) while the shader falls back to the square pulse. Only tests call it.
6. Comment block is garbled (`beam.glsl:26-31`).
7. `min_flash` and `seam_soften` are silently ignored when decay > 0 (`beam.glsl:45-48`). `presets/README.md:45-46` documents it; config validation does not warn.
8. The halo strobe inherits decay through `flash_light` (`halo.glsl:38`), capped at `halo.glsl:76`. Its test allows 3% average error with decay against 1.5% without (`halo_strobe_test.go:39`).

## 4. Ceiling, budget, PQ and dither

Ceiling and budget (read, high confidence).

- The budget has no decay term: `budget.Request` (`budget.go:11-36`) and its construction at `native_run.go:683-690` do not see `PhosphorDecay`.
- The ceiling still holds because emission is clamped to 1 slot (`beam.glsl:86`) before `physical_nits` and the code-domain cap (`output.glsl:22-30, 44-47`).
- The cost is finding 1: the budget's `WhiteNits` is the decay-0 figure, and real full white averages 1.2 to 1.5% lower at gain 1, while mid-greys are unchanged.
- At gain 0.7 or 0.85 (two presets) e stays below the overlap range and the loss is under 0.1%.
- `BUILD_SPEC.md:113` records that pulses above about 280 nits come out about 10% dim. Decay lowers the per-refresh peak by up to 9% around e = 1, so it changes which refreshes sit above that level. The code does not model this; inference only.

PQ and dither (read, plus computed levels).

- No decay-specific handling exists. Dither is uniform +/-0.5 code, added after PQ encode, reseeded every refresh, inside the picture only (`output.glsl:36-41`); it is always on in the player (`native_run.go:307`).
- Absolute PQ is fine near black: code 1 is 0.00004 nits, code 16 is 0.005, code 64 is 0.10.
- Example at an assumed slot of 350 nits, fph 2, b = 0.002 (1.4 nits per flash), y = 0.25: decay 0 gives one refresh at about code 171, the others at code 0 (or the lift's code); decay 0.25 gives codes 164, 82, 13, 1.3 in four consecutive refreshes.
- With the presets' black lift (0.2 nits is code 84.7) the same tails add about 24, 0.6 and 0.01 codes to the lift.
- For b = 0.05 the third refresh is +13 codes over the lift; for b = 0.5 it is +161 (4.3 nits).
- A black field pixel gives e = 0 and no tail (`beam.glsl:39`). Bars outside the picture stay code 0 (`output.glsl:32`).
- Inferred: decay keeps dark pixels above code 0 for 3 to 4 refreshes per cycle instead of one, and exercises codes roughly 1 to 30 when lift is 0. Whether the panel renders those codes accurately is not something the code shows.

## Candidate issues (not filed)

- Bright-pixel energy loss and the static dip at fph 5/2 (findings 1 and 2), with the doc and comment corrections.
- `need0` over-fetch with decay on (finding 4).
- Parity test with distinct fields, gain below 1 and tau = 0.25 (finding 3).
