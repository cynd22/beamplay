# Blur Busters, second pass: film, HDR/OLED, calibration — 2026-11-12

Research based on the first pass
(`reviews/2026-11-12-blur-busters-gaps.md`),
the phosphor decay reviews, and beamplay's own documents
(README, BUILD_SPEC, DESIGN.md, TIMING, presets/README). It did not
read source code. Every outside request used generic terms; nothing was
logged in to, posted or submitted. Nothing was run on the display.

This file does not repeat the first pass except to correct it (section
"Corrections to the first pass").

**Labels.** **[authors]** Mark Rejhon ("Chief Blur Buster", "mdrejhon") or
Timothy Lottes. **[dev]** another implementer: William Sokol Erhard (Vint),
the CRT-Dusha author, RealNC (forum admin, RetroArch contributor).
**[measured]** a reported measurement. **[user]** one person's impression.
**Inference** is mine.

Terms used below:
- **fph**: panel refreshes per simulated tube frame (240 ÷ 96 = 5/2).
- **duty**: the fraction of time a spot is lit. At 96 Hz on 240 Hz a dark
  pixel is lit in about one refresh out of 2.5, so roughly 40 %.
- **Talbot-Plateau**: the eye averages a fast flicker to its mean light; the
  authors' whole method rests on it.
- **ABL**: automatic brightness limiting; an OLED dims when a large part of
  the screen is bright.
- **FRC / temporal dithering**: a panel or GPU alternating between two
  neighbouring levels over frames to fake an in-between level.
- **pursuit camera**: a camera moved with the moving test image so that the
  photo shows what a tracking eye sees.

## Summary

1. **Brightness and duty qualify upstream's 48 Hz recommendation.**
   The upstream recommendation assumes cinema brightness (~50 nits), a
   dark environment and 50 % duty. The measured trial used ~220 nits and
   ~20 % duty. Rates below 96 Hz are ruled out for comfort here. F1.
2. **The authors do not actually endorse fractional ratios at low fph, and
   they say even whole ratios interact with panel processing.** Rejhon
   (2025-09) advises integer refresh divisors for smoothness; fractional
   ratios are "fine" only "at large native:simulated Hz ratios, like 4.5 or
   7.5"; and he says even ratios such as 2 or 4 interact with panel temporal
   dithering. The tested 5/2 ratio is retained, so nothing to change; but
   the "even ratio" point is a new, testable explanation for the 120 Hz
   seam. F2.
3. **OLEDs dim briefly at every refresh, and the dip depends on the panel.**
   Rejhon: "some has less than 2% and others have more than 10%"; TFTCentral
   and RTINGS show such dips on OLED monitors (not split by panel type). A light dip per lit refresh is a
   concrete way two dim refreshes can add up to less than one bright one,
   which is exactly what the near-black linearity test (first pass P4/A3)
   would show. F3.
4. **Tell ABL apart from tone mapping in the ~10 % top-end compression.**
   The authors say HDR "nits boosting" for strobing works on WOLED and
   QD-OLED up to a panel-specific limit, and that ABL "is still not really
   BFI-aware". Repeating `t4m` with a small window and a full field would
   show whether the compression is ABL (depends on lit area) or the panel's
   tone curve (does not). F4.
5. **Calibration that tests motion exists in pieces; beamplay has none of
   it.** Upstream and TestUFO have a split screen with brightness matching,
   a slow-motion mode that shows each refresh, and the pursuit-camera rules.
   beamplay's `pattern` has only still patterns (t1, t2, t4, t4m). F5 lists
   six motion checks, all doable with a phone.
6. **Wear: the author's "BFI reduces wear" comes with a caveat that applies
   to beamplay.** "As long as the pulses aren't brighter to compensate."
   beamplay's pulses are brighter by design. Probably not urgent; worth
   knowing. F6.

## Findings

### F1. 48 Hz double strobe is endorsed for dim, dark-room viewing at 50 % duty

- https://forums.blurbusters.com/viewtopic.php?t=10502, Chief Blur Buster,
  2023-02-11 [authors]: "A good compromise for some is double-strobe for
  movie material, as 48Hz flicker at 50% duty cycle is reasonably tolerable
  to most at standard cinematic brightness in a dark environment." Same post:
  low-rate BFI can worsen viewing comfort.
- https://forums.blurbusters.com/viewtopic.php?t=10577, 2022-10-18
  [authors]: for a projector feel on an LCD he suggested **72 Hz triple
  strobe at 40 % pulse width** ("for maximum brightness and less flicker"),
  not 48. "24Hz strobing is never used for film, even with decay."
- https://forums.blurbusters.com/viewtopic.php?t=12718, 2023-12-11
  [authors]: "It's true brighter flickers can be more visible" and "global
  flickers can be more visible than rolling flickers."
- https://forums.blurbusters.com/viewtopic.php?t=15075, 2025-12-19
  [authors], asked how to watch 24 fps films with the beam: "Currently, Vint
  seems to be the best software for watching movies with CRT simulator. Try
  48/72Hz double strobe mode."
- CRT-Dusha's author [dev] (https://forums.blurbusters.com/viewtopic.php?t=15068,
  2025-10-30) with an explicit decay tail: at 2 frames per decay "I wouldn't
  go lower than 80-90 fps, you will start noticing flickering."

Has beamplay it? The rate is configurable, but screen tests below 96 Hz
are ruled out for comfort. The trial did not use the upstream conditions.

Inference: two measured conditions differ from the endorsed case. Brightness: cinema
screens are about 48 nits (the SMPTE 14 fL reference; my knowledge, not from
the forum), beamplay ran ~220, about 4.5× brighter, and flicker sensitivity
rises with brightness (Ferry-Porter, already in TIMING.md). Duty: at 48 Hz on
240 Hz a pixel's light comes in about one refresh of five, ~20 %, against the
50 % of a 180° projector shutter; a shorter flash has a stronger 48 Hz
component. Ambient light can also affect the comparison with a dark cinema.
A longer decay increases duty. These differences matter to flicker visibility;
they do not establish a cause from a controlled comparison.

### F2. Integer versus fractional ratios: what the authors actually said, and the even-ratio problem

- https://github.com/blurbusters/crt-beam-simulator/issues/16, mdrejhon,
  2025-09-05 [authors], on reducing judder with the beam: "Preferably set
  your real display to an integer divisible Hz. If doing 144Hz, switch to
  120Hz (NTSC) or 100Hz (PAL)… If doing 240Hz, switch to 200Hz if doing
  PAL."
- https://forums.blurbusters.com/viewtopic.php?t=15068, Chief Blur Buster,
  2025-11-01 [authors]: "60Hz CRT simulation looks fine at large
  native:simulated Hz ratios, like 4.5 or 7.5. It's simply scaling in the
  temporal dimension." The CRT-Dusha author disagreed [dev]: "Uneven cycles
  will always look worse because of the neurological complexity of the
  visual system… I will stick to integers", and "Slow Slew/Offset/Slow Phase
  walk will not work with the multistage exponential phosphor decay
  approach."
- https://github.com/blurbusters/crt-beam-simulator/issues/10, mdrejhon,
  2025-12-30 [authors]: "TN is very bad with CRT simulator at integer
  divisors due to nasty interactions with FRC", and "use a 3:1 divisor
  instead of 4:1 (e.g. 180Hz instead of 240Hz) and you will have better
  quality with TN." 2025-01-07: "The band is worse at 120Hz and 144Hz than at
  240Hz."
- https://forums.blurbusters.com/viewtopic.php?t=14924, 2025-09-17
  [authors]: the LCD-saver slew "creates the rolling effect in even
  native:simulated Hz divisors" on "uncalibrated panels or bad panels"; it is
  "unnecessary for odd native:simulated Hz divisors".
- https://forums.blurbusters.com/viewtopic.php?t=4514, 2018-10-03
  [authors]: frame rate and refresh form "harmonics/beat frequency effects",
  some "low enough to perceive".

Has beamplay it? It uses 5/2 for film and 12/5 for 25p (TIMING.md),
with acceptable viewing results on the reference setup. It uses a slew on whole ratios (DESIGN.md). The
120 Hz (fph 2) seam remains unexplained.

Inference: the authors' tolerance for fractions is stated for ratios of 4.5
and up; 2.5 is outside what they vouch for, and the recorded viewing result is the
relevant evidence there. The new part is the even-divisor remark. At fph 2 the top
half is always lit on even refreshes and the bottom half on odd ones; any
panel process with a two-refresh period (FRC, a polarity-like scheme, a
two-frame overdrive or compensation cycle) then treats the halves
differently, which is the first pass's mechanism E, now with the author
saying he has seen it (on TN). Temporal dithering is thought unwise on
desktop OLED monitors (TFTCentral's view, F3) and whether this panel does it
is unknown, so this is a hypothesis, not a finding. A comparison of even
and odd ratios could help isolate parity: at 240 Hz, a 120 Hz tube gives
fph 2 (even), while an 80 Hz tube gives fph 3 (odd). A seam only in the even
case would implicate parity; a seam in both would point toward the hand-off.
This is a mathematical diagnostic example; screen tests below 96 Hz are
ruled out for comfort. Offscreen arithmetic or camera evidence should be
used where it can answer the question.

### F3. OLEDs dim at each refresh; the dip varies by panel

- https://forums.blurbusters.com/viewtopic.php?t=14240, Chief Blur Buster,
  2026-01-20 [authors]: "the higher the Hz of your OLED, the less disruptive
  the pixel-reset brightness dip of OLED is -- some has less than 2% and
  others have more than 10% (varies from OLED to OLED) and higher Hz has
  briefer brightness dip between refresh cycles."
- TFTCentral, "Does OLED Have a Black Crush Problem?", 2026-02-10
  [measured], https://tftcentral.co.uk/articles/does-oled-have-a-black-crush-problem-understanding-and-testing-oled-shadow-detail:
  "small dips you see in luminance that are in sync with the refresh rate on
  an OLED monitor" (their plots, citing RTINGS; not split by panel type);
  "QD-OLED panels don't suffer from this same variation and offer the same
  gamma performance at different refresh rates" (WOLED gamma does change
  with refresh rate); and their opinion that "temporal dithering would
  [not] be wise on a desktop monitor due to other artefacts".
- https://github.com/blurbusters/crt-beam-simulator/issues/10, 2025-01-29
  [authors]: on VA, "GtG asymmetry… 10x slower for dark colors than bright
  colors, so banding will be amplified." (VA LCD, not OLED: shown only as the
  author's view that slow dark transitions cause banding.)
- https://forums.blurbusters.com/viewtopic.php?t=14435, 2025-12-16: a user
  asked whether OLEDs keep "proper EOTF tracking… near-black" under the beam;
  the author answered only "Slow pixel response = interferes with
  software-based blur busting algorithms."

Has beamplay it? No. It has a top-end linearity match (`t4m`), not a dark-end
one; the first pass proposed one.

Inference: a per-refresh dip is a fixed cost per lit refresh. If its depth is
a constant fraction, splitting a row's light over two refreshes costs
nothing. If it is deeper at low drive (the slow-rise-near-black mechanism the
decay research listed as C), two dim refreshes deliver less than one bright
one, giving a dark line along the hand-off in dark scenes and nothing in
bright ones, which matches the 120 Hz seam's description. The decay feature
spreads the hand-off over hundreds of rows, which would hide it. This raises
the value of the first pass's near-black test (a steady patch against the
same mean as alternating 2×level/0 refreshes). It also removes one candidate:
the RTINGS refresh-dependent gamma shift the first pass cited is a WOLED
effect, not QD-OLED.

### F4. HDR headroom for strobing: works on both OLED types, up to a panel limit; ABL is the catch

- https://forums.blurbusters.com/viewtopic.php?t=11682, Chief Blur Buster,
  2023-06-15 [authors, own tests]: "using HDR brightnesses can create brighter
  software BFI that semi-compensates… This generally looks good on both WOLED
  and QD-OLED, to roughly at least double the brightness of software-based
  BFI. There are quirks once you try to use too much HDR brightness, as the
  ABL is still not really BFI-aware… make the multiplier adjustable. It looks
  good / linear(ish) until a certain monitor-specific / panel-specific
  threshold, then colors go to crap as brightness clips out. Some ABL in some
  firmwares seem to also even glitch with software BFI."
- Same thread, displaysguy [user, measured on an OLED PVM]: OLED ABL already
  responds to scanline shaders as a smaller lit area, but not to time duty.
- https://forums.blurbusters.com/viewtopic.php?t=12229, 2023-10-31
  [authors]: a CRT simulator in an external box is possible, "though ABL/APL
  and nonlinear HDR behaviors will create major problems."
- https://forums.blurbusters.com/viewtopic.php?t=11912, 2023-04-14
  [authors]: OLED SDR and HDR firmware are "like programming firmwares for
  two completely separate computer monitors", with APL-dependent code paths.
- https://forums.blurbusters.com/viewtopic.php?t=14994, 2025-09-18
  [authors]: "HDR brightness boosting is easier, but the curve is tough
  (e.g. tonemapping, pq2linear(), linear2pq()…). It's very hard to predict
  what a HDR display is doing sometimes."

Has beamplay it? Yes in principle: absolute PQ, slot capped at 0.95 × peak,
and a measured ~10 % compression above ~280-nit pulses (BUILD_SPEC §4.5).
Whether that compression is ABL or tone curve is not recorded.

Inference: the beam lights only part of the screen each refresh (one band),
so the panel's ABL sees a smaller and moving lit area than the eye's average
suggests. If the compression is ABL, it depends on how much of the screen is
bright, so it would differ between a small patch and a full field, and
between bright and dark scenes. If it is the panel's PQ tone curve, it would
not. What to do: run `t4m` twice, small window and near-full field (it
already takes `--width/--height`). The answer decides whether the open
DESIGN.md question ("correct the ~10 %?") can be a fixed table or would need
to follow picture content, which would not be worth it.

### F5. Motion-based calibration: what exists and what beamplay could copy

What the authors offer:

- **Split screen with brightness matching.** The upstream shader's TestUFO
  version, as quoted in an mpv port on the forum
  (https://forums.blurbusters.com/viewtopic.php?t=15169, 2025-12-20, the
  shader text is the authors'): `SPLITSCREEN_X`, `SPLITSCREEN_Y`,
  `SPLITSCREEN_MATCH_BRIGHTNESS` "1 to match brightness of CRT". TestUFO 3.0
  shows beam and no-beam side by side on the same moving picture
  (https://forums.blurbusters.com/viewtopic.php?t=15075, 2025-11-02).
- **Slow motion.** Same shader: `FPS_DIVISOR` "Reduced frame rate mode… This
  can be helpful to see individual CRT-simulated frames better (educational!)
  … 0.1 is framerate being 10% of real Hz." TestUFO 3.0 lists "realtime mode
  slomo mode" for its CRT demo.
- **Solid fields** at 25/50/75/100 IRE and R/G/B 100 IRE on
  https://testufo.com/crt, labelled "Gamma calibration screens to fix banding
  issues (Talbot-Plateau)" (the first pass has the method).
- **Pursuit camera rules.** https://forums.blurbusters.com/viewtopic.php?t=14096,
  2024-12-17 and 2025-11-02 [authors]: expose for 3 to 7 refreshes ("too fast
  exposure = doesn't simulate human vision averaging"), sweet spot 1/30 to
  1/60 s; TestUFO 3.0 has 3/4/6/8 tick sync tracks. The sync track is
  public domain (https://forums.blurbusters.com/viewtopic.php?t=9980,
  2022-05-07). Paper: https://blurbusters.com/motion-tests/pursuit-camera-paper/
- **High-speed video of scan-out.** https://forums.blurbusters.com/viewtopic.php?t=14185,
  2025-01-21 [authors]: phone cameras at ~960 fps work; the camera's own
  rolling shutter is the error, so "back away… so that height of two screens
  is only ~10%-25% of camera frame height", or oversample 10-20×.
- **Fine patterns, not white squares.** https://forums.blurbusters.com/viewtopic.php?t=4514,
  2018 [authors]: "detectability of stutter goes up with higher-resolution…
  The higher the resolution and the finer-detailed the pattern is, the
  easier to detect limitations."
- **A native Linux pursuit/crosstalk tool**: https://github.com/Slamy/motionTestSuite
  [dev] (UFO graphic removed at the author's request).

Has beamplay it? No. `pattern` has t1, t2, t4 and t4m, all still
(beamplay/README.md:14). `compare` and `ab` compare looks on real video.

Inference, a list of motion checks that each answer a question about the
beam, fade or hand-off:

1. **Split screen, beam vs no beam, brightness matched, on a slow pan.** Is
   the beam adding anything wrong (bands, colour fringes, a seam) that the
   plain picture lacks? Cheap to add to `pattern` or `compare`.
2. **Slow-motion beam (e.g. 1/10 speed).** Shows each refresh's band, where
   the hand-off sits and how the decay tail falls, by eye or with an
   ordinary phone photo. This is the most direct check that fph 5/2 places
   the hand-offs where TIMING.md says (four fixed positions at 20/40/60/80 %
   per the decay review).
3. **Pursuit photo of a horizontally moving fine pattern crossing the
   hand-off rows.** A one-refresh jump shows as a shear of speed × 4.17 ms
   (the decay review's eye-movement hypothesis). At fph 5/2 the beam pattern
   repeats every 5 refreshes, so exposures should be whole multiples of
   1/48 s (1/48 or 1/24 s) rather than the usual 4 refreshes; otherwise the
   photo catches part of a cycle (my arithmetic).
4. **960 fps phone video, panel small in frame.** Measures the band, decay
   and hand-off directly, including the panel's per-refresh dip (F3).
5. **A slow-moving dark gradient**, the test that exposed 8-bit seams in a
   gamescope port (first pass P4).
6. **The near-black additivity test** from the first pass, which is still,
   but is the one that F3 says matters most.

### F6. OLED wear under brighter pulses

- https://forums.blurbusters.com/viewtopic.php?t=7162, Chief Blur Buster,
  2020-06-30 [authors]: BFI "does greatly reduce OLED wear and tear.
  Scientists tested pulsed LED and OLED operation and found that it does
  prolong average life, though not nearly as much as average lower
  brightness. Burn in definitely will be greatly reduced in BFI mode, as long
  as the pulses aren't brighter to compensate for dimness."
- https://forums.blurbusters.com/viewtopic.php?t=15447, 2026-04-21
  [authors]: burn-in "no longer a worry" for recent 240 Hz-and-up panels with
  3-year warranties, "especially 165Hz QD-OLED that burnt in faster" as the
  exception.

Has beamplay it? Not discussed in its documents. Its pulses are brighter on
purpose: a ~220-nit average from slots near the 380-nit ceiling.

Inference: OLED ageing grows faster than linearly with drive level (a
general finding of OLED lifetime studies; an exponent of about 1.5 to 2 is
typical; my knowledge, not from these sources). With an exponent of 1.7, a
pixel at 2.5× brightness for 40 % of the time ages about 1.9× as fast as the
same average shown steadily. This is a rough upper picture, not a
measurement. It argues for not raising `white_nits` without a reason, and for
letting the panel run its own compensation cycles; nothing more.

### F7. How Vint paces film: VRR and whole multiples, through mpv

- https://forums.blurbusters.com/viewtopic.php?t=14856, William Sokol
  Erhard, 2025-07-26 [dev]: "Vint outputs a variable refresh rate signal so
  your 240Hz monitor will automatically switch to 100Hz for a 1:1 BFI 50FPS
  input video as well as 120Hz for a 60Hz video seamlessly."
- His article https://blurbusters.com/flicker-vs-framegen/ (2025-05) [dev]:
  "a 50FPS video can be played back perfectly on a 240Hz gsync display at 4x
  (200Hz output)"; Vint "offers multi-projection options to replicate the
  film projector shutter strobing."
- https://www.willse.me/p/vint-docs.html [dev]: realtime playback runs in
  mpv. Forum thread t=14435, 2025-12-22: "configurable CRT Scanout
  multiplier rates but other configuration options require modifying the CRT
  Scanout shader directly"; the beam pass is cheap, the cost is copying frames
  between CPU and GPU. 2025-03-19: software CRT emulation "necessarily has a
  minimum persistence value equal to the minimum persistence of the display."
  His own viewing: "24/25/30 -> 120" interpolated (2026-03-18). Linux is
  "next on the roadmap" (2026-03-18).
- A user on Wayland (t=14435, 2025-12-24) [user]: "24hz playback in wayland is
  broken (random stuttering)"; no details.

Has beamplay it? It chose the opposite: fixed 240 Hz, exact rationals, no
VRR (a non-goal). That avoids the panel's VRR gamma and flicker behaviour.

Inference: nothing here beats beamplay's approach for one fixed panel. The
only idea worth a note is a fixed lower mode (for example a 200 Hz mode for
25p at fph 2), but fph 2 is the ratio that showed the seam, so no.

### F8. Colour surge: the author's explanation and promised fix

- https://forums.blurbusters.com/viewtopic.php?t=15075, 2025-12-18
  [authors]: the shader will "surge out the photons as fast as possible in
  the earliest subframes… if you're doing an orange shade, you'll have a very
  bright yellow surge (clamped out at max monitor brightness) followed by a
  dim red to output the remainder of photons… it does have some chroma
  effects that will require some chroma rebalancing in some future
  algorithms (adjustable)." 2025-12-19: "several variants very soon, one that
  keeps it color-equalized (but less blur busting)." He also wants "to add
  some color-correction adjustments to the phosphor fade effect."

Has beamplay it? Same per-channel budget as upstream (first pass A2); not
fixed upstream yet. This adds the author's description of what to look for
(orange edges leading yellow, trailing red on motion) and that the planned
fix trades blur reduction for colour. For 24p at four flashes, blur reduction
is not the goal (TIMING.md), so the trade looks cheap for film (inference).

### F9. Brighter beam softens stutter; less blur shows more judder

- GitHub #16, 2025-09-05 [authors]: "Brighter will be motion-blurrier but
  also somewhat soften the stutters. Brighter simulates longer persistence
  phosphor with longer fade."
- https://forums.blurbusters.com/viewtopic.php?t=10502, 2023-02-10
  [authors]: "Motion blur hides stutter. So lower persistence = stutter more
  visible. Pick your poison."
- https://forums.blurbusters.com/viewtopic.php?t=11883, 2023-04-27
  [authors]: "Scanout velocity has no effect on stutter… It only affects
  motion geometry (e.g. scanskew effect, www.testufo.com/scanskew)."

Has beamplay it? Yes: gain 1 and decay 0.25 are the defaults. These support
both for film, and say the beam's simulated scan speed is not a judder lever.

### F10. Anime sources: check for cadence baked into the file

- https://forums.blurbusters.com/viewtopic.php?t=5377, 2019-12-28
  [authors]: "sometimes anime is recorded so badly that the file will
  naturally stutter… One can tell by single-frame-stepping through the video,
  that some frames are shown once (1), and some frames are repeated (2
  duplicate frames)… in an erratic cadence such as 1:2:1:2 or 1:2:3:2:1:2:3."
- t=10577, 2022-10-19 [authors]: he wrote the first open-source 3:2
  pulldown deinterlacer (dScaler, 2000) and paced the recovered 24p "every
  1/24sec".

Has beamplay it? Not documented (first pass A1, A7). This adds the check to
do first: step through a few seconds of a pan in a problem file and count
repeats. Regular 1:1 means clean; 2:3 means telecine (A1); erratic means a
bad conversion (A7). No display needed.

### F11. Smaller items

- **Multi-monitor at different rates** is the first thing the author's
  proposed setup wizard checks ("different-Hz multimonitor", t=14435,
  2025-11-28 [authors]; also 2019 in t=5377, on Windows). beamplay's focus
  review already looked at the 59.95 Hz HDMI screen and found it is not the
  common cause (`reviews/2026-11-09-focus-misses.md`). Nothing new to do.
- **DSC.** The author knows of no tool to tell whether DSC is active on AMD
  (t=14108, 2024-12-17). Inference: on Linux, amdgpu's debugfs has per-
  connector DSC entries; worth one look if a fine-grille or dither artefact
  is ever suspected, not otherwise.
- **Dim-frame instead of a dropped frame.** The author's LCD-saver
  alternative: repeat a frame but "proportionally dim both frames to
  preserve Talbot Plateau" (t=15068, 2025-11-01). Not needed on OLED; noted
  only as a way to skip a refresh without a flash.
- **The authors' own "minimums".** 2023-12-11 (t=12229) [authors]: software
  CRT beam is "240Hz 'barely usable' minimum, 360Hz 'it begins to actually
  look good'". At 96 Hz on 240 Hz beamplay runs fph 2.5, below the 4:1 the
  TestUFO page recommends.

## Corrections to the first pass

1. **"Dead ends: OLED burn-in or wear" is wrong.** The author addressed it
   (F6): BFI reduces wear only if pulses are not brightened, and beamplay's
   are.
2. **A4 (48 Hz double strobe) left out the author's conditions:** dark room,
   cinema brightness, 50 % duty (F1). He also suggested 72 Hz triple strobe
   at a wide pulse as the projector look on an LCD.
3. **C1 ("FRAMES_PER_HZ is a float… works too") overstates the endorsement.**
   His example was 72 Hz on 240 Hz (fph 3.33). He later advises integer
   divisors for smoothness and says fractions are fine "at large
   native:simulated Hz ratios, like 4.5 or 7.5" (F2). beamplay's 5/2 is
   supported by recorded viewing results, not by the authors.
4. **P4's RTINGS reference (refresh-dependent near-black gamma) is a WOLED
   effect.** TFTCentral (2026-02) found QD-OLED gamma the same at every
   refresh rate (F3). It is also moot at a fixed 240 Hz.
5. **E, "Vint internals… No HDR handling or pacing method documented":**
   pacing is documented. Vint sends a VRR signal and runs the panel at a
   whole multiple of the video rate (50 fps → 200 Hz); playback is mpv; HDR
   content passes through, and the author says CRT emulation "does
   necessarily impact brightness and HDR reproduction" (F7).
6. **A6 (global refresh as a diagnostic):** users report posterization and
   "fading noise" in global mode on LCDs, which the author attributes to the
   LCD-saver roll (GitHub #10, 2025-12-30). On an OLED with the slew off it
   should still serve as a diagnostic, but expect it to look different for
   reasons unrelated to the seam.
7. **Coverage.** The first pass reported ~1,800 titles in six sections. The
   forum has 18 topic sections and 10,352 topics (section 1, 6 and 11 are
   categories with no topics of their own).

## Reading list

Ordered by use to this player.

1. Blur Busters Law and the journey to 1000 Hz (the "stutter is blur at low
   frequency" idea, the formulas):
   https://blurbusters.com/blur-busters-law-amazing-journey-to-future-1000hz-displays-with-blurfree-sample-and-hold/
2. William Sokol Erhard, "Flicker vs Framegen" (2025): film projection, CRT
   scan-out and BFI in one place, from a video player's point of view:
   https://blurbusters.com/flicker-vs-framegen/
3. TFTCentral, OLED shadow detail (2026-02): measured near-black behaviour on
   QD-OLED and WOLED, refresh-rate dependence, per-refresh dips:
   https://tftcentral.co.uk/articles/does-oled-have-a-black-crush-problem-understanding-and-testing-oled-shadow-detail
4. The pursuit camera paper (how motion photos are made to match the eye):
   https://blurbusters.com/motion-tests/pursuit-camera-paper/
5. GtG versus MPRT (why fast pixels still blur, and why slow ones hide
   judder): https://blurbusters.com/gtg-versus-mprt-frequently-asked-questions-about-display-pixel-response/
6. The stroboscopic effect of finite frame rates (phantom arrays, relevant
   to multi-flash film): https://blurbusters.com/the-stroboscopic-effect-of-finite-framerate-displays/
7. TestUFO pages to look at on the panel: https://testufo.com/crt (split
   screen, slow motion, solid fields); https://testufo.com/blackframes#multistrobe=2
   and `#multistrobe=3` (double and triple image); https://testufo.com/scanskew;
   https://testufo.com/eyetracking. TestUFO 3.0 notes:
   https://blurbusters.com/announcing-testufo-version-3-upgraded-display-testing-suite/
8. RTINGS on "response time stutter" (why low frame rates look choppier on
   fast panels): https://www.rtings.com/tv/learn/motion-plan
9. The authors' list of papers citing them: https://blurbusters.com/category/area51-display-research/
10. Code to read if it ever matters: CRT-Dusha (explicit multi-stage decay,
    integer only) https://github.com/Riskdiver/CRT-Dusha ; the native Linux
    motion test suite https://github.com/Slamy/motionTestSuite

## Coverage

**Crawled.** Topic lists of all 18 forum sections with topics
(`viewforum.php?f=N&start=K`, 25 per page, about 420 pages, one request a
second, no failures): 10,352 unique topics. Per section: General (f=2) 4,386;
Input lag (10) 1,776; Motion blur / BFI (4) 986; G-SYNC (5) 946; BenQ Zowie
(13) 730; Display overclocking (8) 298; Area 51 (7) 240; OLED (25) 170;
FreeSync (17) 167; News (16) 129; Offtopic (15) 107; TestUFO (19) 106;
Display comfort (27) 97; Forum system (3) 67; Consoles (21) 62; Developers
(22) 37; HFR video (20) 34; Pursuit camera (23) 14. Titles were filtered by
keyword, then picked by hand.

**Read.** 96 threads fetched in full through print view
(`viewtopic.php?t=N&view=print`, every page). In each I read every post by
the authors and by the Vint and CRT-Dusha developers.
Thread numbers (all at `https://forums.blurbusters.com/viewtopic.php?t=N`):
3842, 4207, 4514, 4782, 4818, 4938, 5377, 5483, 5693, 6071, 6458, 6823, 7162,
7626, 7919, 8674, 9050, 9200, 9266, 9313, 9486, 9488, 9567, 9705, 9755, 9980,
10123, 10149, 10240, 10369, 10460, 10502, 10577, 10995, 11682, 11883, 11912,
12024, 12229, 12549, 12717, 12718, 12808, 12812, 13083, 13177, 13305, 13590,
13792, 13809, 13847, 13894, 13954, 14044, 14074, 14096, 14108, 14185, 14196,
14240, 14362, 14405, 14435, 14514, 14577, 14579, 14647, 14792, 14832, 14854,
14856, 14887, 14889, 14924, 14958, 14994, 15005, 15029, 15045, 15068, 15074,
15075, 15118, 15139, 15154, 15169, 15172, 15226, 15404, 15447, 15487, 15544,
15581, 15692, 15796, 15829. In the long ones (14435, 3842, 9567, 15447,
12229, 7919) I read the author posts and searched the rest by keyword; in
15074, 15796, 14792, 14832 and 14887 there were no author posts and I only
skimmed. Several (for example 10240, 14196, 12717) turned out to be about
gaming hardware and gave nothing for this player. One 14-page LCD TV thread
(14156) was fetched and discarded unread.

**Other sources read.** GitHub API for blurbusters/crt-beam-simulator: all 17
issues listed, issues 10, 15 and 16 read with comments, and the commit log
(latest 2025-12-30). testufo.com/crt page text. willse.me: home, Vint
announcement, Vint docs, RetroRGB interview post. blurbusters.com articles:
flicker-vs-framegen, open-source-display. TFTCentral OLED shadow detail
article. About a dozen search-engine queries with `site:forums.blurbusters.com`.

**Not reached, and how I tried.**
- The forum's own search and "search user posts" pages: HTTP 403
  (Cloudflare). Used a search engine with `site:` filters and the topic-list
  crawl instead. So posts by the authors in threads whose titles do not
  mention film, HDR, OLED or the beam are under-sampled; the author has
  thousands of posts.
- The RetroRGB interview with the Vint author (2026-01): the page returned no
  article text, only scripts; the content is a video. Not transcribed.
- Shadertoy (Lottes' pre-bright fade): not retried; the first pass got 403.
- No forum or blog post by Timothy Lottes himself was found. His views here
  come only through Rejhon.
- No measurement of any beam simulator's light output (photodiode or
  oscilloscope) was found, as in the first pass.

Nothing in this file was checked on the display. Statements marked
[authors], [dev] and [measured] are quoted from the cited pages as fetched on
2026-11-12; inferences are mine and untested.
