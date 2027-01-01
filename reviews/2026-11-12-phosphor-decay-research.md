# Phosphor decay and the N = 2 seam on a 240 Hz QD-OLED (web research, independent of the implementation)

Labels: [S] established in a cited source. [I] inference from first principles
(arithmetic used temporary helpers calc.py, calc2.py and calc3.py, with a downloaded
Blur Busters shader at dl/bb.glsl; these files were not kept). [Sp] speculation. N =
panel Hz / simulated CRT Hz (the repo calls it fph).

## 0. Short answer [I]

The Blur Busters (BB) algorithm budgets each pixel's light as an interval starting at `tubePos*N`, of length `L = value*N*GAIN`; each panel refresh shows the part of that interval overlapping it [S: https://github.com/blurbusters/crt-beam-simulator, `getPixelFromSimulatedCRT`].

So rows whose light is split across two refreshes form a zone of height `L/N = value*GAIN` on screen, proportional to the pixel's linear brightness: a broad ramp for bright content (35% of height at value 0.5, GAIN 0.7), nearly a hard edge for dark content (a few to a few dozen rows).

Anything that makes "two dim refreshes" emit a different total from "one brighter refresh" (non-additivity) is therefore concentrated in a thin line in dark scenes and smeared invisibly in bright ones. So is the one-refresh jump in emission time at the boundary. Integer N pins the line to the same rows every cycle (observation a). Most plausible sources of non-additivity are worst near black on an OLED (observation c): OLED behaviour at low drive, EOTF/PQ tracking errors near black, rounding, dithering.

An exponential tail with fixed tau = 0.25 refresh sets a minimum hand-off width independent of brightness, roughly (1-3) tau of start-time range, turning the line into a gradual ramp over a large fraction of the screen and making the emission centroid move continuously across the boundary (observation b).

At N = 2.5 the same smoothing reduces the 2/3-refresh cadence alternation (a 48 Hz sub-harmonic and its judder), which plausibly explains observation d.

Observation e (brighter at 120 Hz) follows from duty cycle, a factor 1.25, only if a pixel's flash is capped at about one refresh per tube cycle. Under the BB GAIN/spill model, time-averaged brightness does not depend on N until clipping, so the reason would lie elsewhere.

## 1. Why a hard hand-off shows as a seam at integer N, mostly in dark scenes

### 1.0 Geometry [I, from the BB source]

Row y has interval start s = y N (refresh units). Refresh k shows overlap([s, s+L], [k, k+1]). At N = 2 the boundary falls at y = 0.5 every cycle (fixed). At N = 2.5 it falls at y = 0.4 and 0.8 on alternate cycles (moving). Rows with s in (k - L, k) are split; that zone has height L/N = value GAIN.

- Dark pixel, linear 0.01 (about 4 nits of 400), GAIN 0.7: zone 0.7% of height, about 15 rows at 2160p.
- Bright pixel, linear 0.5: 35% of height.

The BB source comments: "Seamless; no banding*!" with footnote "*Monitor/OS configuration: SDR=on, HDR=off, ABL=off, APL=off, gamma=2.4"; "HDR boost adds banding (unless you can modify the firmware to make it linear brightness during a rolling scan)"; GAMMA is "Necessary to prevent horizontal-bands artifacts" [S]. So the authors report seams/bands when the display's light output is not the linear sum the shader assumes; the reference setup uses the untested configuration (HDR, PQ, 400 nits).

### 1.1 Candidate mechanisms

A. Arithmetic or encoding errors. FIXED at integer N, moving otherwise. Two refreshes' contributions not summing to target: splitting in PQ code space instead of linear light, floor instead of round, off-by-one in band index or row-centre convention, the top-edge wrap BB fixes with a third trailing frame ("Fix seam for top edge" [S]), decay normalisation not conserving energy across the boundary. Dark bias: yes for rounding/truncation.

B. EOTF mismatch and near-black tracking. FIXED. If the real panel PQ response differs from nominal, L(a)+L(b) != L(a+b) for split rows. QD-OLED monitors vary: some track PQ bright with raised blacks [S: https://rtings.com/monitor/reviews/dell/alienware-aw2725q], some crush near black [S: https://www.tomshardware.com/monitors/asus-proart-pa32ucdm-4k-240-hz-qd-oled-gaming-monitor-review/5]. Crush gives a dark line, lift a bright line. Dark bias: strong.

C. OLED pixel response at low drive. FIXED. Split rows drive black -> low -> lower -> black; unsplit rows black -> level -> black. At low current the OLED's parallel capacitance charges slowly, so luminance rise is slower at low drive [S: https://sturm.scholar.princeton.edu/document/1333]. A patent describes grey-level-dependent emission delay at frame start and flicker at low grey [S, search summary only]. Result: pulse energy non-additive and grey-level dependent. No measured QD-OLED data found.

D. OLED luminance depends on drive timing. RTINGS documents gamma shifting with frame duration with raised blacks [S: https://www.rtings.com/monitor/learn/gamma-shift-investigation, search summary]. With VRR off at fixed 240 Hz this should not vary between refreshes, but it shows near-black output depends on temporal drive conditions.

E. Monitor processing. Mostly [Sp]. At N = 2 the top half is always lit on even refreshes and the bottom half on odd ones. Any 2- or 4-frame-periodic processing (temporal dither/FRC, compensation, shadow boost, GPU dither) sees the halves at different phases: a FIXED difference at even N that drifts at N = 2.001. BB added its LCD slew for a parity interaction on LCDs (polarity inversion) and says the slew is "Not needed for OLEDs" [S]. ABL acting on a half-screen lit band would give a step between the two halves, worst in BRIGHT scenes [I]: opposite of observation c, a useful discriminator.

F. PQ quantisation. 10-bit full-range PQ step sizes [I, from ST 2084]: 400 nits about 0.9%; 1 nit 1.9%; 0.1 nit 3.7%; 0.01 nit 9%; 0.005 nit 13%. Independent rounding of the two parts gives a row-dependent bias: fixed fine stripes more than one line, only below about 0.1 nit per refresh.

G. Timing discontinuity. Location fixed, visibility motion-dependent. For dark content rows above the boundary emit in refresh k and rows below in k+1: emission time jumps one refresh (4.17 ms); on a CRT it is continuous. Invisible in static content with steady fixation. Visible through eye movement: pursuit of horizontal motion shows a shear of v x 4.17 ms (like a tear line); saccades show offset phantom arrays. Sharp only for dark content.

H. Vision near black. In the DeVries-Rose regime threshold contrast rises at low luminance [S: https://en.wikipedia.org/wiki/De_Vries%E2%80%93Rose_law]. Vision alone predicts the seam should be HARDER to see in dark scenes, so the dark bias must come from display or algorithm (A, B, C, E, F and the narrower split zone) [I].

I. Phantom array. Flicker is seen as a spatial pattern during saccades up to about 2 kHz [S: https://repository.essex.ac.uk/3842/; https://repository.essex.ac.uk/25735/]. A rolling scan is about 100% modulated, so phantom arrays are present everywhere; the seam is where their phase flips. No dark bias.

Why N = 2.001 did not help [I]: the slew moves the boundary about 6% of screen height per second; the same line, now moving, not a softer edge. BB's slew exists for LCD inversion polarity [S].

Ranking for a fixed, dark-scene, decay-curable seam [I]: (1) the narrow split zone combined with B and/or C; (2) A (check the code); (3) E. G and I would explain a seam seen mainly during motion or eye movement.

## 2. Why the tail removes it; real phosphor; other simulators

### 2.1 What the tail does [I]

Fraction of energy spilling into the next refresh is about exp(-(1-phi)/tau), phi the phase within the refresh at which the pulse starts: with tau 0.25 about 1.8% at phi 0, 13.5% at 0.5, 67% at 0.9.

- (i) Brightness-independent hand-off width: roughly 10-40% of screen height at N = 2. Non-additivity becomes a gentle low-spatial-frequency gradient.
- (ii) Continuous timing: reduces G.
- (iii) Reduced N = 2.5 cadence artefacts: with short pulses and no tail each row's flashes alternate 2 and 3 refreshes apart (8.3 / 12.5 ms), a 48 Hz component about 0.62 x mean against a 96 Hz fundamental about 1.6 x mean; with tau 0.25 the 48 Hz component falls to about 0.22-0.48 x mean depending on row (impulse approximation). The alternation also gives tracked-motion judder up to about v x 2 ms. Preferred explanation for observation d; expected larger in dark material.
- Alternative for d [I]: the tail's slight smear masks the 4-5x repeated-image strobing of 24 fps. Minor: at 1000 px/s gaps between repeats are about 10 px, the tail adds 1-2 px.

### 2.2 Real phosphor persistence

- P22: Y2O2S:Eu (red), ZnS:Cu,Al (green), ZnS:Ag (blue) [S: https://en.fh-muenster.de/ciw/downloads/personal/juestel/juestel/CRT-Phosphors.pdf].
- Sources disagree: Garcia-Perez & Peli 2001 citing Sherr 1993: R, G, B decay to 10% in 1.5, 6 and 4.8 ms [S: https://pelilab.partners.org/papers/monitor/artifacts_cathode.pdf]. Elze 2010: 1.5-6 ms [S]. Libretro forum posts: about 25 us (B), 60 us (G), 850 us (R) [S, low reliability]. Sony-type patent: green/blue afterglow at most 0.5% at 8 ms, red shorter [S].
- Reading [I]: disagreement is mostly tail shape. ZnS:Cu,Al decay is strongly non-exponential (stretched-exponential to power-law) with a fast us initial drop and long hyperbolic tail. Eu3+ red is roughly exponential, lifetime of order 1 ms (textbook; no direct source found).
- tau about 1 ms is realistic for P22 red and for the slower figures for green/blue. Real tails are per-channel and partly power-law [I].

### 2.3 Other simulators

- Blur Busters shader [S: source and HOWTO https://github.com/blurbusters/crt-beam-simulator/issues/4]: no explicit decay curve; "phosphor fade" comes from the interval-overlap budget ("emit as many photons as possible as early as possible ... continue emitting in the next refresh cycle ... (gamma-compensated)"). Linear-light arithmetic. Three trailing frames, the third to "Fix seam for top edge". GAIN_VS_BLUR about 0.5 for 120 Hz, 0.7 for 240 Hz+. Even-integer N gets +0.001 when LCD_ANTI_RETENTION is on. "Integer divisors are still better (just not mandatory)". HOWTO banding fixes: picture processing before the shader, don't clip blacks/whites, prefer SDR, lower GAIN_VS_BLUR, keep gamma preserved. [I] In BB the hand-off width depends on brightness; a fixed-tau tail adds the floor BB lacks.
- ShaderBeam [S: https://github.com/mausimus/ShaderBeam]: for "slowly moving horizontal banding", "Adjust Gamma until they become less visible"; "No Scan" removes bands but "will degrade visual quality slightly (especially on OLEDs)". Treating banding as a gamma problem supports mechanism B.
- MAME HLSL `phosphor_life`: per channel, per output frame ghosting; no formula in docs [S: https://docs.mamedev.org/advanced/hlsl.html].
- OLED rolling-scan BFI literature on seams between bands: nothing found.

## 3. Costs of the tail

- Motion blur [I]: 10-90% cumulative-energy width in a continuous-time model: hold 0.25 refresh 0.83 ms -> 2.5 ms with tail; 0.5 refresh 1.67 -> 3.0 ms; 1 refresh 3.33 -> 4.4 ms. On the real panel the spilled energy is not a smear but a full 4.17 ms low-level copy one refresh later: a faint trailing ghost at v x 4.17 ms (about 4 px at 1000 px/s), strength 2% to 70% of the pixel's energy depending on row phase.
- Peak headroom [I]: no loss below clipping if energy is conserved; pixels at peak for a full refresh spill anyway.
- Colour/gamma [I]: split must be in linear light. Equal tau per channel gives no hue error until a channel clips; clipped channels spill more (BB "chroma ghosting", reduced by lowering GAIN_VS_BLUR [S]). Near-black tails fall at the lowest PQ codes where the panel may crush or dither them.
- Flicker [I]: at N = 2 the tail lowers the 120 Hz fundamental in split rows (about 0.6-1.9 x mean against 2.0 x mean); at N = 2.5 it cuts the 48 Hz sub-harmonic; it does not change the tube frequency.

## 4. Observation e: brightness N = 2 versus 2.5

- If a pixel is lit at most about one refresh at peak per tube cycle, max average luminance is peak/N: 200 against 160 nits at 400 peak, ratio 1.25 (+0.32 stop). Perceived difference about 8-12% (Stevens exponent 0.33-0.5) [I].
- Under BB's GAIN/spill model the average is value GAIN peak, independent of N until L reaches N [I]. A difference then needs capped spill or per-N gain.
- Other contributors: monitor ABL (a per-frame ABL sees 50% against 40% lit windows, which would penalise N = 2 more: against observation e) [Sp]; a different gain or normalisation between the 96 and 120 Hz paths [Sp].
- Verification: time-average a mid-grey field with a colorimeter or photodiode at both N.

## 5. Observation f (72 Hz flicker) and tests

5.1 [I]: at N = 3.33 duty about 0.3, 72 Hz fundamental about 1.7 x mean; the 3/3/4 cadence adds 24 Hz (about 0.26 x mean) and 48 Hz (about 0.41 x mean) components for short pulses. CFF rises with log luminance (Ferry-Porter), about 90 Hz in the periphery at high luminance [S: https://www.ncbi.nlm.nih.gov/pmc/articles/PMC10057432/]. So 72 Hz at 250 nits over a large field is plausibly visible in the periphery; 96 Hz not. Integer N has no sub-harmonics.

5.2 Measurements (short, dim, instrument-first; patches at or below 5-10 nits average, runs of a few seconds):

1. Long-exposure tripod photo (1/15 s or longer), uniform dark grey, N = 2, no decay. Seam in the photo = physical luminance error (A, B, C, E, F). Seen by eye only = temporal/perceptual (G, I).
2. Seam profile against level (about 0.3, 1, 3, 10, 30 nits). Line height scaling with the linear value points to split-zone non-additivity. Dark line = crush or truncation; bright line = lift. A step between halves growing with brightness = ABL.
3. Software sum check (A): read back one full cycle of frames and sum each seam-column row's per-refresh output in linear light; should match target within one code value.
4. Display additivity (B, C): photodiode or integrating colorimeter on a small dim patch; compare (a) X on one refresh and black on the next, (b) the same total split across two refreshes, (c) the actual seam split fractions. They should integrate equal.
5. Parity and setting toggles (E): shift scan phase by one refresh; toggle OSD shadow boost / HDR mode; SDR against HDR; 8-bit against 10-bit output.
6. Pursuit test (G): move a dim vertical bar horizontally across the seam; a shear of about v x 4.17 ms confirms the timing step.
7. Tail cost: pursuit photo of a moving edge with decay off and on.
8. N = 2.5 cadence: photodiode spectrum on one row; compare the 48 Hz line with decay off and on.

5.3 No evidence found: measured QD-OLED rise/fall at very low drive; whether this monitor dithers temporally near black; literature on OLED rolling-scan BFI seams; a primary source for the libretro phosphor numbers; a direct source for the Eu3+ lifetime in Y2O2S.
