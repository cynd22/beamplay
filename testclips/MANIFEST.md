# Optional real-source test clips

Put stream-copy excerpts with the names below and a `.mkv` extension in
`testclips/real/` (ignored by Git). Supply your own suitable sources; no media
is distributed here. Tests skip these optional clips when they are absent.
Generated patterns in `phase0/clips/` remain mandatory ground truth. If a
real clip looks wrong while the patterns pass, inspect the source first.

`beamplay/scripts/check.sh` generates the mandatory synthetic patterns in
`phase0/clips/` using `tools/phase0/make_patterns.sh`. Before running a single
GPU test directly, generate them from `beamplay/` with
`sh ../tools/phase0/make_patterns.sh ../phase0/clips`.

Optional real clips in `testclips/real/` are used by media tests
`TestRealSourceClipsTagsRateSetsAndDecode` and `TestUntaggedSDSeriesOverride`,
and GPU tests `TestRealSkinDarkAndGradientColorAgainstFFmpeg` and
`TestRealHEVCAndH264SharedHardwareColor`. These tests skip missing real clips;
synthetic coverage still runs.

## Required source properties

All three groups use progressive frames. Preserve source timestamps, colour
tags and bit depth when cutting excerpts; do not rescale or re-encode them.

| Filename prefix | Geometry and codec | Rate | Colour and purpose |
|---|---|---|---|
| `film-hd-` | 1920×1040 HEVC, 10-bit, true HD detail | 24000/1001 fps | Untagged; tests expect the BT.709 HD fallback. Heavy grain, dark gradients and bright edges exercise the picture pipeline. Normal decode must be clean even if keyframe-only decode warns about duplicate picture order counts. |
| `dvd-upscale-` | 1024×576 H.264, 8-bit, about 480 lines of actual DVD detail | 24000/1001 fps | Untagged NTSC DVD upscale; tests expect SMPTE 170M despite the 576-line container. Exercises SD colour fallback and banding. |
| `animation-hd-` | 1440×1080 HEVC, 10-bit, 4:3, true HD detail | Variable 24000/1001 ↔ 30000/1001 fps; header 30000/1001 | Tagged BT.709. The opening excerpt needs both rates (reference: 42 switches in two minutes; full source: 358 switches). Exercises timestamp-driven mixed-rate planning; the current automatic tube policy selects 60 Hz. |

## Clip content

| clip | tests |
|---|---|
| `film-hd-credits-gradients` (270 s) | white credits on black, coloured text, smooth gradients, skin, a silhouette. Whole-picture look test |
| `film-hd-text-on-black` | white and coloured text on black: near-black, high-contrast edges |
| `film-hd-underwater-dark` | deep blue near-black: near-black test pattern comparison, headroom at the bottom end |
| `film-hd-night-neon` | night city, bright points on dark: highlight budget |
| `film-hd-warm-interior` | warm lit interior with a saturated green light: colour on untagged source |
| `film-hd-city-pans` (200 s) | slow pans, rain, water: 72 Hz cadence, judder, scanline beat on fine lines |
| `film-hd-fast-action` | fast motion, flashes, debris |
| `dvd-upscale-nearblack-sea` | fade from black to dark sea, then a saturated scene: 8-bit near-black |
| `dvd-upscale-trees-sky` | high-contrast silhouettes, cluttered room |
| `dvd-upscale-interior-faces` | faces, purple light: SD colour guess |
| `dvd-upscale-backlit-window` | warm gradients on an 8-bit source: banding |
| `animation-hd-vfr-opening` | 42 rate switches in 2 min: the VFR planner |
| `animation-hd-flat-gradient` | near-flat cyan sky/water: banding, dither, mask and scanline uniformity |
| `animation-hd-architecture-wide` | fine architecture, water: detail, mask moiré; also the "calm HD that looks SD" detector trap |
| `animation-hd-bridge-detail` | fine detail, 4:3 pillarbox |

## Inspection tools

- `sh tools/characterise.sh FILE`: geometry, tags, interlace and telecine evidence.
- From `beamplay/`, `./beamplay tube FILE`: sample vertical detail without a
  display (see BUILD_SPEC §4.2). Without a calibrated threshold it reports
  the file height; it never chooses the playback shader.
