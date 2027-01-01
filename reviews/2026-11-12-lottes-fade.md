# Lottes "pre-bright" / leading-edge fade: research — 2026-11-12

Research only. No code changed, nothing run on the display. Evidence and
the worked-example script are in
[2026-11-12-lottes-fade/](2026-11-12-lottes-fade/).

## Summary

- **The Lottes code was not found.** His MIT-licensed rolling-BFI shader
  is Shadertoy `MXdyzS`. He links it himself, and ShaderBeam issue #5 links
  it too. Shadertoy refuses this machine (HTTP 403), and no copy of its code
  exists in any archive, fork, gist or issue that I could reach. There is
  **no published evidence that `MXdyzS` contains a leading-edge fade at
  all.** Lottes's own posts from that week describe a different
  addition, a "temporal sharpener".
- **It has not shipped anywhere I can check.** None of these has a
  fade-in ahead of the beam: the upstream GitHub shader (last change
  2025-12-30), the shader TestUFO serves today, ShaderBeam, or RetroArch.
  The user who asked for it wrote on 2025-12-30 that they would "wait for
  pre-bright fade option". Upstream's answer to banding that month was
  "Scan Direction 0", a global refresh with no rolling scan.
- **What it is for (the authors' words):** a "band aid for inferior panels"
  (Rejhon). It hides the line where one refresh hands a row to the next, on
  panels that don't add light up exactly. It is not for realism. The person
  asking said "this will make it less like CRT".
- **Relation to this player's phosphor decay (reconstruction, not Lottes's
  code):** a fade-in before the beam is the time-mirror of the decay tail.
  For dark pixels it widens the hand-off by exactly the same amount, with
  the same steepest step (0.37% of the light per row at 120 Hz, 0.46% at
  96 Hz, against 2.31% upstream). The difference is where the hand-off sits
  and which way the faint copy goes. Decay puts the hand-off above the line
  and the faint copy one refresh *late*, which reads as a trail behind
  moving things, like real phosphor. A fade-in puts the hand-off below the
  line and the copy one refresh *early*, which reads as a faint pre-echo
  ahead of moving things. No CRT does that.
- **Recommendation:** nothing to add. Decay already does the job a
  leading-edge fade would do, in the more natural direction. A symmetric
  version (half before, half after) is already roughly what `seam_soften`
  does. If the trailing copy is ever objectionable, combining the two
  halves the strength of each copy without improving the seam further.

## Terms

- **fph**: panel refreshes per simulated tube cycle. 240 Hz panel: 2 at a
  120 Hz tube, 2.5 at a 96 Hz tube.
- **tube time t**: when the simulated beam reaches a row, in refreshes from
  the start of the cycle: `t = row fraction × fph`.
- **b, e**: the pixel's linear value (0 to 1), and its light in
  "slot-refreshes" (one refresh at full strength), `e = b × fph × gain`,
  capped at fph.
- **slot**: one refresh at full strength.
- **hand-off**: rows whose light is split between two consecutive refreshes.
- **leading edge**: the bottom edge of the lit band, where the beam is now.
  **Trailing edge**: the top edge, rows the beam passed earlier.

## 1. What I found, and what I could not reach

### Verified (read directly, with dates)

1. **The request.** crt-beam-simulator issue #10, 2025-01-06, user Jobima1st:
   "maybe it's better to add option to add pre-bright fade in this area …
   it should be same as dark fade in upper part … I know this will make it
   less like CRT". The attached image is one shader subframe. The picture
   fades out gradually towards the top, where only bright parts are still
   lit. The bottom (beam) edge is a hard cut, and the user drew a red line
   under it.
   https://github.com/blurbusters/crt-beam-simulator/issues/10
2. **Rejhon's reply**, same day: "Yes, some panels like TN (6 bit color) is
   having difficulty in that region. This is a band aid for inferior panels
   but a good hack … Timothy Lottes has an algorithm that does this and I
   will figure out how to do this, in one of the upcoming revisions of our
   CRT simulator."
   https://github.com/blurbusters/crt-beam-simulator/issues/10#issuecomment-2573907748
3. **Status a year later.** 2025-12-30, Rejhon: "Try the 'Scan Direction 0'
   to eliminate banding in ShaderBeam! … There will be MORE ways to reduce
   banding" (issuecomment-3698251963). Jobima1st the same day: "maybe my
   screen dont like 'global refresh' so I think I will wait for pre-bright
   fade option" (issuecomment-3699451272). The issue is still open, and
   nothing has been posted on it since.
4. **The Lottes shader.** Lottes on X, 2025-01-22: "Hell they could put
   rolling frame BFI in the driver in one month … (shader is free as in MIT:
   https://www.shadertoy.com/view/MXdyzS). Way better than fake-frames on
   OLEDs!" (status 1882128574142206169). So `MXdyzS` is his own variant, and
   he states its licence as MIT.
5. **ShaderBeam issue #5**, 2025-12-29, by the ShaderBeam author: title "Add
   Lottes modded version of Beam Simulator". The body is just the same link.
   It is open and has no comments. ShaderBeam's shader folder has only
   `CRTBeamSimulator.hlsl` (the upstream interval code, `:274-281`) and a
   simple BFI shader. Neither has a fade-in.
   https://github.com/mausimus/ShaderBeam/issues/5
6. **What Lottes said he was adding that week**, all on X:
   - 2024-12-24 (1871374118538608941): "Shader merging of BlurBusters
     rolling BFI with my variable-pixel BFI." That is the brightness-dependent
     flash length now in upstream.
   - 2024-12-29 (1873465501445431710): "Rolling BFI … manages fractional
     frame rates … There is a tear line, but it gets hidden where the frame
     goes dark in the rolling BFI region".
   - 2024-12-31 (1873967216422682635 and replies): "can one amplify motion
     clarity by sharpening the temporal difference in rolling BFI. And it
     seems the answer is yes. RED = energy conserving (and invisible in
     realtime) temporal ringing, increases motion clarity". Then "48 Hz
     rolling BFI with the temporal sharpener" (1873973160678481994).

   None of these mentions a fade-in ahead of the beam. A temporal
   sharpener works the opposite way to a fade: it exaggerates the change
   between refreshes instead of smoothing it.
7. **Issue #11 (Open Source Display Initiative)**: I read the body and all
   four comments. They are about display-industry APIs and an LCD
   pixel-transition simulator, with nothing on a Lottes fade.
8. **Upstream's own plans**, Rejhon, 2024-12-28, RetroArch issue #16373
   (issuecomment-2564244470). The listed upcoming features are a chroma-ghost
   fix, a global "phosphor BFI" mode and a black-level lifter. No fade-in is
   listed. The upstream README still says "Version 2 of this algorithm will
   come in early 2025 that will reduce artifacts (banding, color ghosting)".
9. **Shipped shaders, checked 2026-11-12.** All of these compute plain
   interval overlaps, with no fade-in:
   - upstream `crt-simulator.glsl` at commit `734786a6` (2025-12-30), which is
     identical to `beamplay/testdata/upstream/crt-simulator.reference.glsl`;
   - RetroArch `crt-beam-simulator.slang` (last change 2025-04-14, `:390-397`);
   - ShaderBeam `CRTBeamSimulator.hlsl` (`:274-281`);
   - the TestUFO shader
     ([TestUFO shader source](https://testufo.com/ufos/__crt.js),
     observed 2026-11-12).

   The TestUFO variable called `leadingEdge` (`:395`) is just the overlap of
   the current cycle's flash with the refresh. Its comment says "Both leading
   and trailing edge smear equally" (`:335`).

### What I could not reach, and how I tried

- `shadertoy.com/view/MXdyzS` returns HTTP 403 to curl and to the fetch tool.
  The API needs a key, which I don't have and didn't request.
- **Wayback Machine:** it has the view page (2025-09-08) and the embed page.
  Shadertoy loads the code in a separate POST to `/shadertoy`, so the code is
  not in either page. Wayback files all such POSTs under one address. The
  capture nearest the view page (2025-09-09) is a different shader (iq's
  `4sXXRN`), and there is none on 2025-09-08.
- **archive.ph:** curl timed out and the fetch tool refused it.
- **Searches** (web; GitHub issue search; Lottes's GitHub user, which
  returned 404, so there are no gists under that name): no page quotes
  `MXdyzS` or its code.
- **X posts** were read through the read-only `api.fxtwitter.com` mirror.
- **blurbusters.com** returns 403. I read its article through the Wayback
  copy of 2026-10-18. The article credits Lottes only for the per-pixel
  variable-MPRT ("brightness redistribution").

## 2. What the upstream shader computes, and what a fade-in would change

### Upstream (verified, `crt-simulator.reference.glsl:319-345`)

For each pixel and each panel refresh:

1. Take the pixel's linear value b and turn it into light
   `e = b × fph × gain` (the pixel's photon budget).
2. Picture that light as one full-strength flash that starts when the beam
   reaches the row (tube time t) and lasts e refreshes: the interval
   `[t, t+e]`.
3. This refresh covers the time `[s, s+1]`. Output the part of the flash
   that falls inside it, the overlap, and the same for the previous and
   next cycle's frames.

So each refresh shows a lit band with these edges:

- **Bottom edge:** the beam's position at the end of the refresh, a hard
  cut for every pixel. That is the edge in the user's image.
- **Top edge:** depends on brightness. A dark pixel is lit only for a
  sliver just above the beam, while a bright pixel stays lit up to fph
  refreshes higher. That brightness-dependent top edge is the "dark fade in
  upper part" in the issue.

On a flat field both edges of the hand-off are equally sharp, which is the
TestUFO comment's point. For a dark pixel the whole hand-off is only e
refreshes wide, which is b × gain of the screen height at any fph: at b = 0.02
that is 2% of the height (about 43 rows of 2160). The share of the pixel's
light in a refresh then jumps by 2.31% per row. That narrow zone is where a
panel that doesn't add light up exactly (6-bit TN, VA, near-black gamma
errors) shows a line.

### Reconstruction A: a fixed fade-in ahead of the beam (most likely meaning)

**Labelled reconstruction.** This is what a fade-in "same as the dark fade
in upper part" must do to reduce banding:

- start emitting before the beam arrives, rising over a fixed time;
- reach full strength at the beam;
- keep the same total energy.

The worked example uses the exact mirror of this player's decay. The pixel
rises exponentially with time constant tau = 0.25 refresh up to the beam
time, then holds; a dark pixel with e < tau is just a fainter rise.

Dark pixel, b = 0.02. Each cell shows the % of the pixel's light in
**previous | this | next** refresh, for refresh `[0, 1]`. The hand-off
boundary is at t = 1. Cells don't always add up to 100 because a little
light can land two refreshes away.

**fph 2 (120 Hz tube).** The line is at 50% of the height.

| t | row | upstream | decay (trail) | lead (reconstruction) | lead + decay, tau/2 each |
|---|---|---|---|---|---|
| 0.75 | 37.5% | 0 \| 100 \| 0 | 0 \| 63 \| 36 | 5 \| 95 \| 0 | 0 \| 93 \| 7 |
| 0.95 | 47.5% | 0 \| 100 \| 0 | 0 \| 18 \| 80 | 2 \| 98 \| 0 | 0 \| 66 \| 34 |
| 0.98 | 49.0% | 0 \| 50 \| 50 | 0 \| 8 \| 91 | 2 \| 98 \| 0 | 0 \| 57 \| 43 |
| 1.00 | 50.0% | 0 \| 0 \| 100 | 0 \| 0 \| 98 | 2 \| 98 \| 0 | 0 \| 50 \| 50 |
| 1.05 | 52.5% | 0 \| 0 \| 100 | 0 \| 0 \| 98 | 1 \| 80 \| 18 | 0 \| 34 \| 66 |
| 1.25 | 62.5% | 0 \| 0 \| 100 | 0 \| 0 \| 95 | 1 \| 36 \| 63 | 0 \| 7 \| 93 |
| steepest step per row | | 2.31% | 0.37% | 0.37% | 0.37% |

**fph 2.5 (96 Hz tube).** Every number above is the same. Only the rows
move: the boundary at t = 1 is at 40% of the height. The next cycle
starts half a refresh later, so its boundaries fall at t = 1.5 (60%) and
t = 0.5 (20%). The table is identical shifted by 0.5 (see
[worked-example.out.txt](2026-11-12-lottes-fade/worked-example.out.txt)).
That gives the four line positions (20, 40, 60, 80%), each used every other
cycle, as the decay review found. The steepest step is 0.46% per row,
because one row is a larger slice of time at fph 2.5.

What the table shows:

- **Upstream:** the whole switch happens in 2% of the height (43 rows), so
  the hand-off is close to a line.
- **Decay:** spreads the switch over the rows *above* the line, and the
  late copy goes into the *next* refresh.
- **Lead:** the exact mirror. It spreads the switch over the rows *below*
  the line, and the early copy goes into the *previous* refresh. The
  numbers are the decay column reflected about t = 1.
- **Both, half each:** centres the hand-off on the line, with each copy
  half as strong. The steepest step is unchanged, because an exponential is
  steepest at its start (slope 1/tau) whichever side it is on. To flatten
  the steepest point further, a fade with a straight or S-shaped ramp would
  do better than an exponential. That is inferred, not measured on screen.

For a bright pixel (e ≥ 1) upstream already hands off over a whole refresh,
and none of these shapes changes much.

### Reconstruction B: a centred flash (literal reading, does not help banding)

Read literally, "same as the dark fade in upper part" could mean centring
each pixel's brightness-dependent flash on the beam (`[t - e/2, t + e/2]`)
instead of starting it there. On a flat field that moves the hand-off but
does not widen it, because the width is still e. It would make the bottom
edge of a mixed picture look like the top, but it would not hide a seam.
Rejhon tied the idea to banding, so A is the more likely meaning.

### What is not known

Lottes's actual shape (exponential, straight, S-shaped), its length, and
whether it depends on brightness are all unknown. So is whether `MXdyzS`
contains it, or contains only the temporal sharpener. One person with a
browser that Shadertoy accepts could settle this in a minute by opening the
page and saving the "Image" tab.

## 3. Relation to this player's trailing phosphor decay

What the player's decay does (`beamplay/shaders/beam.glsl:38-48`,
`tail_light` at `:32-37`): it holds full strength for e − tau, then fades
exponentially with energy tau. A dark pixel is only a fainter fade. The
decay review found that it works because it gives every dark pixel the same
wide hand-off. It costs a faint late copy (about a quarter of a dark
pixel's light on about a third of rows).

- **Is a leading-edge fade a mirror of it?** Yes, in time (reconstruction
  A). Same width, same steepest step, same displaced energy, on the other
  side of the line (table above).
- **Same purpose?** Yes. Both widen the hand-off so a panel's
  non-additivity, or the one-refresh timing jump, is spread over hundreds
  of rows instead of a few. Neither is about softening the strobing:
  neither changes the total light per cycle, and both stretch the dark
  flash by only about tau. Rejhon's framing ("band aid for inferior panels")
  matches decay's role here.
- **Different in three ways:**
  1. **Direction of the faint copy.** For an eye tracking motion, light
     emitted early lands ahead of the object and light emitted late lands
     behind it. Decay gives a trail, like CRT phosphor. A fade-in gives a
     faint pre-echo ahead of motion, which no CRT has. (Inferred from
     geometry, not seen.)
  2. **It needs the frame earlier.** Rows at the top of a cycle would
     pre-glow during the last refresh of the previous cycle. Upstream
     returns black for a frame "not rendered yet"
     (`crt-simulator.reference.glsl:240`), so in a game or emulator a
     fade-in costs either extra latency or a cut-off fade at the top. This
     player already holds the next field (tex0, the field "c" at
     `beam.glsl:79`), and the decoder runs ahead. So a fade-in up to about
     one refresh long would need no extra latency here. That is inferred
     from the code and not tested.
  3. **Where the hand-off sits:** above the line for decay, below it for a
     fade-in. On a flat field the two are equivalent. Which looks better
     around a moving seam (the fph 2.001 slew) is unknown.
- **Could they be combined?** Mathematically yes: rise, then hold, then
  tail, with total energy kept and the peak still at most one slot. The
  existing pieces already cover it. `seam_soften` (`beam.glsl:9-25`)
  smooths both edges of the refresh window with a linear ramp, which moves
  half the softened light earlier and half later; the decay review notes it
  "only moves half of it earlier". A combined decay + fade-in split tau/2 :
  tau/2 halves each copy's strength but does not reduce the steepest step
  (0.37% per row at fph 2 either way). It is only worth trying if the late
  copy itself becomes the complaint. That would change an approved look, so it requires an explicit design decision.

## 4. What the authors say it is for, and whether it shipped

- **Purpose, in their words:** hiding the bands on panels that struggle
  ("some panels like TN (6 bit color) is having difficulty in that region";
  "a band aid for inferior panels but a good hack"). The requester
  acknowledges it makes the picture "less like CRT".
- **Shipped:** no, as far as anything public shows (section 1, item 9).
  Upstream's banding fixes so far are gamma/black-level tuning (issue #4),
  the LCD-saver slew, and the global-refresh "Scan Direction 0" (December
  2025). The fade-in was promised in January 2025 and has not appeared in
  any public shader I could read. Lottes's `MXdyzS` was published by
  2025-01-22, but its contents are unverified, and ShaderBeam has not
  adopted it (issue #5 still open).

## Sources

- https://github.com/blurbusters/crt-beam-simulator/issues/10 (and the comments cited above)
- https://github.com/blurbusters/crt-beam-simulator/issues/11
- https://github.com/blurbusters/crt-beam-simulator/blob/734786a6/crt-simulator.glsl and README.md
- https://github.com/mausimus/ShaderBeam/issues/5, `ShaderBeam/Shaders/CRTBeamSimulator.hlsl`
- https://github.com/libretro/slang-shaders/blob/master/subframe-bfi/shaders/crt-beam-simulator.slang
- https://github.com/libretro/RetroArch/issues/16373#issuecomment-2564244470
- https://testufo.com/ufos/__crt.js (fetched 2026-11-12)
- X, NOTimothyLottes: statuses 1871374118538608941, 1873465501445431710,
  1873967216422682635, 1873968148900438027, 1873973160678481994,
  1882128574142206169 (read via api.fxtwitter.com)
- https://web.archive.org/web/20250908184813/https://www.shadertoy.com/view/MXdyzS (page shell only, no code)
- https://web.archive.org/web/20261018011620/https://blurbusters.com/crt-simulation-in-a-gpu-shader-looks-better-than-bfi/
- `reviews/2026-11-12-phosphor-decay.md`.
