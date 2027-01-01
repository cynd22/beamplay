# What the Blur Busters side has that beamplay does not — 2026-11-12

Research based on beamplay's documents (not
its code), then the Blur Busters forums, the shader's GitHub issues and
ports, Blur Busters articles and the TestUFO shader. All outside requests
used generic terms; nothing was logged in to or posted.

Source labels: **[authors]** Mark Rejhon ("Chief Blur Buster") or Timothy
Lottes, or the shader's own code and comments. **[measured]** a test someone
reported doing. **[dev]** another implementer (ShaderBeam, Vint, wmpl,
RetroArch maintainers). **[user]** one forum or GitHub user's impression.
**Inference** is the researcher's own reasoning. Author explanations and
measurements carry the most weight; forum opinion matters where it points
at something testable.

Coverage: topic titles of six forum sections (about 1,800 topics) crawled,
about 30 threads read in full. Not reached: the forum's own search and
shadertoy pages (Cloudflare 403), the RetroRGB interview with the Vint
author (audio only).

## Summary

1. **A near-black linearity test on the panel** (P4, A3). Cheap, uses the
   existing pattern tool, and would say whether the panel really adds light
   up correctly near black. See also the phosphor decay review, which now
   ranks an eye-movement cause above this one.
2. **Check whether the 480i/29.97 anime sources are telecined film, and if so
   add inverse telecine** (A1). If they are, those files are playing with 3:2
   judder instead of clean 24p on the 96 Hz tube. Checkable from the files,
   no screen needed.
3. **Colour-balanced spread** (A2). A known artifact of the exact algorithm
   beamplay ported: red fringing on moving saturated colours. The authors'
   own fix has not shipped. A small change to try as an optional setting.
4. **Treat the top-of-range compression as a calibration table, not a
   constant** (B3). The authors say HDR panels tone-map unpredictably; this
   frames the open DESIGN.md question.
5. **A 48 Hz double-strobe 24p preset** (A4) would mimic cinema projection.
   It is ruled out for comfort: screen tests use rates of at least 96 Hz.
   Longer decay remains a separate way to widen the flash.

## Phosphor decay

### P1. The authors model fade only through the energy budget, and say so

The live TestUFO shader carries a comment block that is not in the GitHub
file ([authors], code embedded in https://testufo.com/ufos/__crt.js, version
202609271641, fetched 2026-11-12). Its "SYNTHETIC PHOSPHOR CURVE SHAPE
COMPROMISE" section says:

> "phosphor on real tubes can *mostly* fade within a millisecond. But
> simulating to 120Hz … or 240Hz … requires some clever compromises. When a
> subframe gets 'overexposed', any remaining light … is carried over to the
> next refresh cycle."

> "we are not fully accurately simulating phosphor decay curves due to
> limited native refresh rate & limited dynamic range (often 400nit)"

> "the 'slowness' of our synthetic phosphor decay in our algorithm is
> 'conveniently' a result of the energy redistribution algorithm.
> Eventually, with 1000 Hz OLEDs, a future version of CRT simulator (v3)
> will provide an option of a more accurate phosphor curve."

The GitHub GLSL says the same in shorter form: "This also concurrently
produces a phosphor-fade style behavior" ([authors],
https://github.com/blurbusters/crt-beam-simulator/blob/main/crt-simulator.glsl).

So an explicit decay curve was **deferred, not rejected**. The stated reason
is native refresh granularity and dynamic range. It is planned for "v3".

### P2. Before the shader existed, Rejhon described decay as compatible

All [authors]:

- **2020-02-09.** Proposed "4-segment BFI for 60fps at 240Hz with
  gamma-corrected alpha-blended zones between segments, an equivalent of
  phosphor decay emulation" (https://forums.blurbusters.com/viewtopic.php?t=6306).
- **2022-06-14.** "Even adding simulated phosphor decay would only affect
  that slightly, since it's a logarithmic fade. The next refresh cycle could
  be as 75% fade, and the one after, a ~95% fade … the fade curve can be
  custom tuned as a compromise between motion clarity and CRT simulation."
  Same post: early prototypes showed "seams still are visible — like a
  super-blurry tearing" on fast pans
  (https://forums.blurbusters.com/viewtopic.php?t=10123).
- **2022-05-27.** "You can soften the leading and trailing edges and have a
  fade-strobe or a fade-scan (like CRT phosphor) … there can be only one
  risetime and only one falltime per unique frame, to get
  motion-artifactless BFI" (https://forums.blurbusters.com/viewtopic.php?t=10050).

beamplay's decay (one rise, one exponential fall, energy kept) fits that rule.

### P3. The only port with an explicit decay term: CRT-Dusha

A ReShade shader Rejhon has promoted for TestUFO and Vint: "Multi-stage
Fibonacci-weighted exponential decay model simulating per-channel phosphor
persistence (red, green, blue decay at different rates, matching P22 or
custom…)" ([dev], https://github.com/Riskdiver/CRT-Dusha). It works per frame
over N "frames per effect", with no rolling scan. Rejhon suggested Vint add
it ([authors], 2025-11-28, https://forums.blurbusters.com/viewtopic.php?t=14435).

No explicit decay term in: the RetroArch slang port
(https://github.com/libretro/slang-shaders/blob/master/subframe-bfi/shaders/crt-beam-simulator.slang),
ShaderBeam, or wmpl, a Linux compositor port
(https://github.com/caedenhq/wmpl).

### P4. Seams and bands at integer ratios: what others say causes them

- **Gamma or transfer mismatch** is the authors' standing explanation
  ("GAMMA … Necessary to prevent horizontal-bands artifacts"). Their fixes
  ([authors], https://github.com/blurbusters/crt-beam-simulator/issues/4):
  calibrate on solid 25/50/75/100 IRE fields, avoid black and white
  clipping, SDR rather than HDR, ABL/APL off, lower GAIN_VS_BLUR.
- **8-bit quantization.** The developer of a gamescope port saw "seams
  between the fake beams faintly visible" and "nailed it down to 8-bit
  quantization as the culprit for the seams with a slow motion gradient
  test" ([dev], 2026-06-11/12, https://github.com/mausimus/ShaderBeam/issues/25).
- **Global refresh (scan direction 0)** is the authors' cure for banding,
  "best at FRAMES_PER_HZ >= 3" ([authors], GitHub commit 2025-12-30). The
  ShaderBeam developer says it "will degrade visual quality slightly
  (especially on OLEDs)" ([dev]).
- **Slow rolling bands** are attributed to the LCD-saver slew; the authors
  say it is "Not needed for OLEDs" ([authors]).
- **Nothing found** that reports a fixed mid-height seam at 2:1 on OLED in
  dark content, or that names a cause for it.

Inference (a hypothesis): the same "narrow hand-off in dark content plus a
panel that is not time-linear near black" account the other reviews reached.
Test: compare a steady near-black patch with the same mean shown as an
alternating 2×level / 0 pattern at 240 Hz, at several levels; this would
extend `pattern t4m` to the dark end. Loosely relevant: RTINGS documents
refresh-dependent near-black gamma shift on OLEDs
(https://www.rtings.com/monitor/learn/gamma-shift-investigation).

### P5. Measurements

- **Nothing found:** no photodiode or oscilloscope capture of the
  simulator's light output, and no measurement of OLED near-black response
  under rolling scan or BFI.
- **Closest:** 240 fps camera videos of RetroArch subframe pacing on
  Linux/Wayland/Vulkan ([measured],
  https://github.com/libretro/RetroArch/issues/19658, 2026-10-01); pursuit
  photos of ShaderGlass beam-sim on a 180 Hz LCD ([user],
  https://forums.blurbusters.com/viewtopic.php?t=14889); a 2014 thread
  collecting phosphor decay formulas, exponential for fast phosphors and
  inverse power law for medium ones, with per-channel P22 models ([user]
  with [authors] replies, https://forums.blurbusters.com/viewtopic.php?t=418).

## A. Things beamplay appears to be missing that look worth trying

**A1. Inverse telecine (3:2 field matching) for NTSC DVD anime.**
Rejhon wrote an early 3:2 pulldown deinterlacer (dScaler, 2000) and added
"3:2 reverse telecine" plus 24p "dejudder" to the RetroTINK 4K ([authors],
2024-07-17, https://forums.blurbusters.com/viewtopic.php?t=13590).
beamplay's documents say interlaced sources are "deinterlaced to field
rate"; they do not mention field matching. Inference: for telecined film
this could be the largest picture improvement for the DVD-anime use, but
only if the sources are actually telecined. Probe with `inspect` and look at
field patterns.

**A2. Colour ghosting from per-channel budgets.**
The authors acknowledge red ghosting on bright oranges: "it takes fewer
refresh cycles to finish emitting the green component" ([authors],
https://github.com/blurbusters/crt-beam-simulator/issues/17, 2025-12-30).
Their mitigations are a lower GAIN_VS_BLUR and softer pixels; a planned
"Color balanced variable MPRT setting (toggle)" (issue #4, 2024-12-27) has
not shipped. beamplay uses the same per-channel `min(b·fph·gain, fph)` at
gain 1, so it should show this. Inference: derive the temporal spread from
the max channel (or luma) and apply the same profile to all three channels;
try it as a look key.

**A3. A near-black temporal-linearity test and correction.** See P4.
beamplay has a top-end linearity match (`t4m`) but no dark-end equivalent.

**A4. 24p as a 48 Hz double strobe (35 mm projector).**
Rejhon recommends "48Hz double-strobe (accomplishable via 96Hz)" for 24 fps
and rejects 24 Hz single strobe for comfort ([authors],
https://forums.blurbusters.com/viewtopic.php?t=13590). Vint offers "multiple
strobing to simulate 35mm film projection formats" ([dev],
https://willse.itch.io/vint). (Screen tests here use at least 96 Hz for comfort.)

**A5. An "LCD GtG simulator" (slow crossfade) for low frame rates on OLED.**
Rejhon proposes alpha-blended crossfade refresh cycles "to 'slow down' OLEDs
for low frame rate material" and "soften OLED stutter & make movies more
watchable on OLED" ([authors],
https://forums.blurbusters.com/viewtopic.php?t=13590;
https://github.com/blurbusters/crt-beam-simulator/issues/11). Inference:
worth an experimental look for HD/film sources; for the CRT look the
existing decay does a similar job.

**A6. A "global refresh" (scan direction 0) mode as a diagnostic.**
A 5-line change in the authors' shader (commit 2025-12-30). Not as a look,
but as a test switch it separates rolling-geometry seams from
panel-linearity seams in one run.

**A7. Duplicate-frame cleanup.** Vint 1.4.0 added a hotkey for FFmpeg
`mpdecimate`, with the warning that it "can and will desync audio" ([dev],
2026-09-05). Only for badly converted encodes. Low priority.

## B. Pitfalls others hit that beamplay's documents do not mention

**B1. Frame drops must hit the content, never the beam.** "Framedrops in CRT
simulator = malfunctioning CRT tube … run your shader processing in a
separate thread at a HIGHER priority than the content" ([authors], TestUFO
shader comment). Rejhon's single-GPU advice also includes avoiding GPU
power-state drops ([authors],
https://github.com/mausimus/ShaderBeam/issues/18, 2026-01-25). Inference:
the AMD/Linux equivalent (GPU power-profile pinning) is worth one check, but
measure first; changes here have raised misses before (DESIGN.md).

**B2. Linux compositor experience from other ports.** gamescope can run
beam-sim every vblank but "only works very well at all in DRM and kinda just
limps along in nested mode" ([dev], ShaderBeam #25). RetroArch's subframe
pacing on Wayland/Vulkan is "incorrect", with camera evidence; the
maintainer plans to "reimplement this feature entirely" ([measured]/[dev],
RetroArch #19658). All of this supports the direct display path.
None of it gives a KWin fix.

**B3. HDR display nonlinearity is a black box.** "the monitor clamps a
requested nits (e.g. 3000 nits) to a specific actual nits (e.g. 773 nits)
in odd black-box tonemapping … a bit of calibration (like the solid fields
…) will be necessary to calibrate the banding out" ([authors], ShaderBeam
#14, 2026-01-24). beamplay's measured ~10% compression above ~280-nit pulses
is this effect. Expect it to need a per-panel table.

**B4. The GitHub shader as written produces wrong output in HDR** ([user],
ShaderBeam #14). beamplay avoids this by beaming in linear light and
encoding PQ itself. A warning against swapping in upstream code verbatim.

**B5. The upstream "gamma" code is admittedly imperfect.** Rejhon calls the
file his "Hello World shader" with "known math deviations"; Lottes has
better formulas not yet merged ([authors]/[user], issue #17, 2025-12).
Matters only if upstream transfer code survives in the port; the documents
suggest it does not.

- **ShaderBeam pacing, from its source** (added 2026-11-25; read at
  mausimus/ShaderBeam `5f9eef6`, nothing built or run). Pacing is
  `Present1(1)` on a flip-model swap chain from one TIME_CRITICAL thread
  (Renderer.cpp:93, :223; RenderThread.cpp:35). Beam phase is a count of
  Render calls; no present timestamps are read, so a missed refresh is not
  detected (Renderer.cpp:76-81; CRTBeamSimulatorShader.h:145-167). `Skip`
  realigns the cycle to capture lag, not to drops (Renderer.cpp:143-147).
  New content is taken only at a cycle start, so it never changes mid-cycle
  (RenderThread.cpp:84-86). No handling for rates that do not divide the
  display (README tells users to cap games with RTSS), no audio; HDR is
  scRGB with the sRGB-gamma beam, which the author calls unfinished (#14).
  Inference: 24 fps at the default 60 Hz tube shows frames for 2 or 3
  cycles, i.e. 3:2 cadence. Unknown: whether `Present1(1)` blocks once per
  refresh on every driver.

## C. Things beamplay does that the community confirms or disputes

- **C1. Rational fph and per-file CRT rates: confirmed.** "FRAMES_PER_HZ is a
  float, just need at least 2:1 … 24fps movies via 72Hz simulated CRT on a
  240Hz display (works too)" ([authors], issue #4).
- **C2. Linear-light beam plus own PQ encode: confirmed.** "pq2linear() /
  linear2pq() … Otherwise you get rather severe banding" ([authors],
  ShaderBeam #14). This is what the planned CRTv2 adds; beamplay already
  works this way.
- **C3. 10-bit output plus temporal dither: confirmed** by the 8-bit seam
  finding (ShaderBeam #25).
- **C4. `fph_slew` on whole-number ratios: nuanced.** Upstream's slew exists
  for LCD inversion and is "Not needed for OLEDs". ShaderBeam warns that on
  OLED it "causes occasional stutters and adds input lag". beamplay uses it
  for a different reason and only on whole ratios.
- **C5. Gain 1 default: disputed, reasonably.** The authors recommend ~0.7
  at 240 Hz and note 1.0 gives "no blur reduction for brightest pixels". For
  24p at 4 flashes motion clarity is not the goal, so brightness wins; 60p
  sources are where 0.7 should matter.
- **C6. Picture adjustments before the beam, mask after: confirmed**
  ([authors], https://blurbusters.com/crt-simulation-in-a-gpu-shader-looks-better-than-bfi/).
  One dispute: the authors recommend running the beam "at the original
  resolution before scaling"; beamplay runs it at panel resolution after
  scanlines.
- **C7. OLED as the right panel: confirmed** ([authors], README, issue #8).
- **C8. Flicker in peripheral vision and brightness: confirmed.** The authors recommend a higher simulated tube rate for comfort ([authors], issue
  #15).
- **C9. History depth.** The live TestUFO rewrite keeps only the previous and
  current CRT frames and adds a half-subframe raster offset. beamplay ports
  the older three-cycle version. Inference: equivalent when glow ≤ fph.

## D. Roadmap and unreleased ideas from the authors

- **D1. "CRTv2".** Promised since January 2025, not found released as of
  2026-11-12: selectable transfer curves including PQ, HDR banding
  calibration, "Color balanced variable MPRT", a black-level lifter
  ([authors], issue #4; ShaderBeam #14 and #25).
- **D2. "v3".** "a more accurate phosphor curve" once 1000 Hz OLEDs exist.
- **D3. Pre-bright fade.** A Lottes algorithm to fade in the band's leading
  edge ([authors], issue #10, 2025-01-06). The linked shadertoy was not
  reachable.
- **D4. Other temporal shaders:** an LCD simulator for OLEDs, plasma, a
  "35mm projector simulator", "VRR-CRT" ([authors], issue #6, 2024-12-28).
- **D5. Beam racing alignment** in v2: latency only, irrelevant for film.

## E. Dead ends: looked for, found nothing

- Interlace simulation on top of the beam.
- OLED burn-in or wear from beam-sim's higher instantaneous drive.
- Subpixel layout (QD-OLED triangular RGB) interacting with the grille or
  beam.
- 480 Hz specifics beyond the ratio arithmetic.
- Photodiode measurements of any beam-sim implementation.
- A fixed mid-height seam at exactly 2:1 on OLED.
- **Vint internals.** Identified with confidence as *Vint: Realtime Video
  Interpolation and CRT Emulation* by William Sokol Erhard (Steam app
  3448910): Windows-only, mpv-based, $20. CRT emulation "set to the
  recommended 4x multiplier", user-configurable integer multiples since
  1.1.0, "other configuration options require modifying the CRT Scanout
  shader directly". No HDR handling or pacing method documented
  (https://willse.itch.io/vint, https://www.willse.me/p/vint-docs.html).
- **Other comparable video players.** Only an unofficial mpv port needing
  `--video-sync=display-resample --vo=gpu-next`
  (https://github.com/gavtroy/crt-beam-simulator/tree/mpv), per mpv vsync
  with no hardware vblank phase; and BFI-only threads for MPC-HC and
  VLC/RetroArch.
