# Colour-balanced flash (`flash_balance`) — 2026-11-12

Nothing here was run on the display.

## Summary

- **It exists as a look key, `flash_balance`, off by default and in no
  preset.** 0 is today's beam, bit for bit. 1 makes the three colour
  channels of every pixel flash together. Values in between go part of the
  way.
- **The original proposal holds up, with one change of wording.** The shared
  timing has to come from the brightest channel, not from luma: only then
  does every channel stay at or under one slot without clipping.
- **In the maths the fringe goes to zero.** For an orange (0.8, 0.4, 0.1) at
  96 Hz with decay 0.25, red today ends 1.18 refreshes (4.9 ms) after blue.
  With the key at 1 they end in the same refresh.
- **What it costs in the picture:** the dimmer channels of a saturated
  colour now stay lit as long as the brightest one, at a lower level. The
  fringe is traded for a little more motion blur on saturated colours. Grey,
  white and black are untouched.
- **What it costs the GPU:** no extra texture reads. Fully on, the beam pass
  does less arithmetic than today. Measured numbers are in "Cost".
- **To try it:** tune mode (T), then **X** (up) and **Z** (down) step it
  0 → 0.5 → 1. Or `--flash-balance 1`, or `flash_balance = 1` in a shader.
- **What to look at:** one slow pan over something saturated that includes both an orange or red object and a mid-blue one (sky or blue UI), key 0 then key 1 (skip 0.5). Watch the trailing edge's colour on the orange and the edge softness on the blue. Nothing in it flickers.

The first X press lands on 0.5, the most expensive setting (the independent
checker measured +0.12 ms against the shader without the key). For the
comparison use 0 and 1. On the direct display, Ctrl+Z in tune mode also
lowers flash balance: signal keys are off in raw mode.

Grey's strobing is unchanged. Saturated colours' dimmer channels have lower,
longer pulses and strobe less; flicker can only go down.

## Terms

- **fph**: panel refreshes per simulated CRT cycle (2.5 at 96 Hz, 2 at 120 Hz).
- **slot**: the light of one panel refresh at full strength.
- **field**: one picture handed to the beam; the shader keeps the last three.
- **e**: a channel's flash energy in slot-refreshes,
  `e = clamp(b × fph × gain, 0, fph)`, where b is the channel's linear value.
- **e_max**: the largest of a pixel's three e values in one field.
- **profile**: how a flash's light is spread over time (hold, then decay tail
  if `phosphor_decay` is on).

## What it does

Today each channel gets its own flash: full strength for a time equal to its
e. Brightness is flash length. A bright orange therefore has a long red
flash and a shorter green one, both starting together. When the eye follows
the object, light that arrives later lands further back on the retina, so
the red trails (`beamplay/shaders/beam.glsl`, the per-channel loop in
`beam_emission`).

With the key on, the shader works out the profile once per pixel per field,
for a flash of energy e_max, and gives channel c that profile multiplied by
`e_c / e_max`. All three channels start, hold and fade at the same moments.
The dimmer channels are lower instead of shorter.

For values between 0 and 1 (k), channel c uses the profile of a flash of
energy `e' = e_c + k × (e_max − e_c)`, multiplied by `e_c / e'`. So k moves
each channel's flash length part of the way to the brightest channel's.

Code: `balanced_flash` in `beamplay/shaders/beam.glsl`; the CPU mirror is
`EmitBalanced` in `beamplay/internal/beamref/beam.go`.

It is the same kind of change as phosphor decay: both only alter how one
flash's light is divided among consecutive refreshes. It works together with
decay, `min_flash` and `seam_soften`, because it reuses whichever profile is
active. The strobed halo already takes one flash length from the brightest
channel (`beamplay/shaders/halo.glsl:31-38`), so with the key on the picture
and its halo are timed alike.

## What it does to each property

Verified by the tests named; "inferred" where not.

| property | result | evidence |
|---|---|---|
| Key at 0 | Bit-identical to today. The old per-channel loop is untouched and runs when the key is 0. | GPU: `TestOffscreenFlashBalanceOffEqualsShaderWithoutKey` compares against a build of the shader with the new code compiled out, 210 refreshes. `TestOffscreenFlashBalanceOffProductionBuilds` adds 840 comparisons across all five history headers, halos and clamp counting on/off, float16/float32 output, damper wires and black lift. CPU: `TestBalanceOffIsBitIdentical`. |
| Grey pixels | Bit-identical at any setting (e_c = e_max, so the multiplier is skipped). | `TestBalanceLeavesGreyBitIdentical`, `TestOffscreenFlashBalanceLeavesGreyBitIdentical` |
| Energy per channel | Unchanged without decay or soften (exact to 1e-9), over a run of six different fields including saturated colours. With decay or soften it is held to the same rule as today's path; see "Light lost" below. | `TestBalanceConservesEnergyAcrossDistinctFields` |
| One-slot limit over the three fields | Kept. Without decay the three fields' profiles cannot overlap (each is at most fph long and they start fph apart), so the sum is at most one slot. With decay the existing cap `min(…, 1)` stays, per channel. | same test (peak ≤ 1) |
| Peak per refresh, per channel | One field gives channel c at most `e_c / e_max` of a slot. Orange (0.8, 0.4, 0.1) at 96 Hz: today's peaks are 1.00 / 1.00 / 0.25 slot, balanced 1.00 / 0.50 / 0.125. | `TestBalancePeakIsTheChannelsShare`; numbers from a probe |
| Hand-off between refreshes | Every channel now hands off on the rows where the brightest channel does. The dimmer channels' hand-off gets wider (its height is proportional to flash length), never narrower. | inferred from the profile being shared; not tested separately |
| GPU against CPU | Worst difference 5.4e-7 slot, with three different fields, gain 0.85, saturated colours, every flash shape, key at 0.5 and 1, at fph 2, 2.001, 2.5, 2.4 and 4. | `TestOffscreenFlashBalanceMatchesCPU` |

### The fringe in numbers

One field of orange (0.8, 0.4, 0.1), averaged over all rows, from the CPU
reference (`TestBalanceRemovesChannelTimingSpread`; one refresh is 4.17 ms):

| | red's light arrives later than blue's by (mean time) | red ends later than blue by |
|---|---|---|
| 96 Hz, decay 0, key 0 | 0.85 refresh (3.5 ms) | 1.77 refreshes (7.4 ms) |
| 96 Hz, decay 0, key 0.5 | 0.43 | 0.88 |
| 96 Hz, decay 0, key 1 | 0 | 0 |
| 96 Hz, decay 0.25, key 0 | 0.75 (3.1 ms) | 1.18 (4.9 ms) |
| 96 Hz, decay 0.25, key 0.5 | 0.42 | 0.73 |
| 96 Hz, decay 0.25, key 1 | 0 | 0 |
| 120 Hz, decay 0.25, key 0 | 0.57 (2.4 ms) | 0.87 (3.6 ms) |
| 120 Hz, decay 0.25, key 1 | 0 | 0 |
| 60 Hz (fph 4), decay 0.25, key 0 | 1.33 (5.6 ms) | 2.28 (9.5 ms) |
| 60 Hz, decay 0.25, key 1 | 0 | 0 |

On the GPU (`TestOffscreenFlashBalanceRemovesChannelSpread`), steady orange
at 96 Hz: the largest difference between red's and green's share of any one
refresh is 0.25 with the key off and 0 with it on (decay 0); 0.18 to 0.20
off and 0.0001 to 0.002 on with decay 0.25. The small remainder with decay
is the one-slot cap trimming red's tail and not green's.

Inferred, not measured: the width of the fringe on screen is the pan speed
times the time difference. At 1000 px per second, 4.9 ms is about 5 px of
red-only trailing edge.

Two things already limit the fringe today, which may be why it is not
obvious (inferred):

- With decay on, any pixel whose brightest channel is below
  `tau / (fph × gain)` (b = 0.1 at 96 Hz with decay 0.25) already has all
  three channels on the same profile. Only brighter colours fringe.
- A channel at b = 1 with gain 1 is lit the whole cycle and does not strobe.

## Costs

### In the picture

- **More blur on saturated colours.** A pixel's light now lasts as long as
  its brightest channel for all three channels. For the orange above at
  96 Hz, the luminance-weighted flash length goes from 1.36 to 2.0 refreshes;
  for a sky blue (0.3, 0.5, 0.9) from 1.32 to 2.25. A blue-dominant
  (0.1, 0.2, 0.9) goes from 0.97 to 2.25 refreshes, about 2.3 times as long
  (arithmetic from the flash lengths with Rec. 709 luma weights, not a test).
  The trade can be larger when the brightest channel carries little of the
  luminance: the blue trail being removed is also the colour detail the eye
  resolves worst, so the blur cost is largest where the gain is smallest.
  The coloured edge goes, and the edge is as soft as the brightest channel's
  already was.
- **Light lost with decay on.** Today, with decay, a bright channel loses a
  little light on the bottom rows: its tail runs past the three fields the
  shader keeps, or into the next flash where the one-slot cap cuts it
  (`reviews/2026-11-12-phosphor-decay.md` section 2b). Balanced, the dimmer channels share the
  brightest channel's long profile, so they inherit that loss. It is never a
  larger fraction than the brightest channel loses today
  (`TestBalanceDecayLossBoundedByBrightestChannel`). The distinct-field
  energy check now includes dimmer sequences so its decay comparison runs
  (189 sequences), using an exponential tail bound instead of a 1% tolerance;
  `TestBalanceSequenceLossBoundedByUnbalancedProfiles` also compares losses
  with today's unbalanced shaped profiles across changing fields, gain
  0.6/0.85/1, balance 0.5/1, decay, soften and minimum flash. Decay 0.25, steady
  colour, percent of the channel's light, mean over rows / worst row:

  | colour | rate | red, key 0 and 1 | green, key 0 | green, key 1 |
  |---|---|---|---|---|
  | (0.8, 0.4, 0.1) | 96 Hz | 0.15 / 0.35 | 0.00 / 0.01 | 0.04 / 0.35 |
  | (1, 0.5, 0) | 96 Hz | 1.21 / 2.08 | 0.00 / 0.03 | 0.21 / 2.05 |
  | (0.8, 0.4, 0.1) | 120 Hz | 0.27 / 1.14 | 0.01 / 0.09 | 0.14 / 1.14 |
  | (1, 0.5, 0) | 120 Hz | 1.50 / 4.58 | 0.02 / 0.17 | 0.57 / 4.53 |

  This gives saturated areas a slight vertical brightness gradient in the
  dimmer channels: up to about 4.5% on the worst row for (1, 0.5, 0) at
  120 Hz. Hue on those rows improves because the channels lose more nearly
  the same fraction than they do today. The decay review's proposed fix
  (shorten the tail for near-saturated flashes) would remove this for both
  settings.
- **Colour of bright saturated areas on the panel (unverified).** The panel
  shows tall pulses about 10% dim (BUILD_SPEC §4.5). With the key on, the
  dimmer channels use lower pulses, so they may be compressed less than the
  brightest one, which would shift a bright saturated colour slightly toward
  its weaker channels. The maths cannot show this; it needs a look.

### On the GPU (per refresh)

- **Texture reads: none added.** The same three field reads, skipped on the
  same rows as today.
- **Arithmetic.** Key at 0: one extra comparison of a uniform per pixel.
  Key at 1: one flash profile per field instead of three (3 calls instead of
  9), plus per field two `max`, one three-way divide, one compare and one
  multiply. Between 0 and 1: the same 9 profile calls as today plus, per
  channel, a subtract, two multiplies, an add and a divide.
- **Uniforms.** The block grew from nine to ten 4-float vectors (all 36
  slots were in use), 16 more bytes per pass.
- **Measured** (`TestFlashBalanceCost4K`, offscreen 4K beam pass, SD 480
  look with decay 0.25, saturated picture, RX 9060 XT, wall time per pass
  with the GPU drained, three runs under concurrent machine load):

  | | ms per refresh (three runs) |
  |---|---|
  | shader built without the key | 0.92, 0.83, 0.91 |
  | key 0 | 0.88, 0.82, 0.95 |
  | key 0.5 | 0.97, 0.92, 0.98 |
  | key 1 | 0.74, 0.70, 0.76 |

  Key 0 is the same as the shader without the key, within the run-to-run
  spread. Key 1 is about 0.13 ms cheaper than today. Key 0.5 is about
  0.07 ms dearer. Offscreen pass cost is not the same thing as misses on
  the display.
- **Still required.** This is on the per-refresh path, so per DESIGN.md
  ("Timing-path changes merge after review…") misses per minute in ordinary playback logs must be compared for a few days before and after the
  merge, and the change reverted if they rise. With the key off the added
  per-refresh work is one comparison, so no dedicated A/B is asked for.

## Where the key is threaded

Same places as `phosphor_decay`: config key and validation
(`internal/config/config.go`, `store.go`), live-switchable
(`internal/config/live.go`), `--flash-balance` (`cmd/beamplay/play.go`),
renderer uniform (`internal/player/native_run.go`, `internal/gpu/gpu.go`),
tune knob FLASH BALANCE (`internal/player/tune.go`, keys X/Z in
`internal/present/native.c`), and in the UI the tune panel, default hotkeys
and shader editor (`ui/beamplay_ui/overlay_tune.py`, `keymap.py`,
`keys.default.toml`, `shader_editor.py`).

One side effect to know about: adding a ninth tune knob moved the control
socket's tune codes for save and reset from 17 and 18 to 19 and 20
(`ui/PROTOCOL.md`). The UI and player are updated together.

## Checks run

- `sh scripts/check.sh --cpu-only`: exit 0 (gofmt, build, vet,
  CPU tests plain and with the race detector). Its first run failed on one
  test expectation of this change (an "invalid tune code" that had become
  valid); fixed, then rerun.
- `go test ./internal/gpu` (offscreen): ok, 37.6 s.
- Checker follow-up (2026-11-13): offscreen GPU bit-identity tests pass,
  210 original + 840 production-build comparisons, all bit-identical.
  CPU balance tests pass with the tighter energy/loss checks.
- UI suite rerun after the UI fixes (2026-11-13, offscreen Qt): 449 tests
  in 198.492 s, OK (5 skipped). A restricted environment blocks private test
  sockets; this successful run used local socket access. `check.sh --full` was not run.
- After merging master (2026-11-13): required Go run passed GPU, beamref
  and CLI; preset snapshot/status sample integration mismatches were corrected
  in tests only, then the affected tests passed (whole config package also
  passed). Full offscreen UI rerun: 460 tests in 202.549 s, OK (5 skipped).

## Not verified

- Anything on the display: whether the fringe is visible today, whether the
  key removes it, and whether the extra blur or any colour shift is
  noticeable.
- The fringe width in pixels on a pan (calculated, not photographed).
- Misses per minute with the key on.
- The hand-off rows with the key on (reasoned from the shared profile).

## Found on the way

`seam_soften` loses up to about 2.5% of a near-saturated channel's light on
the bottom rows, with or without this key (the ramp runs past the three
fields the shader keeps). This is a separate softening-loss finding.
