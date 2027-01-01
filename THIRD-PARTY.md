# Third-party material in beamplay

beamplay as a whole is licensed under the GNU General Public License,
version 3 or (at your option) any later version; see `LICENSE`. This file
lists the parts that came from other projects, what was taken, and the
terms they carry. Their notices must stay with any copy.

## Code that is part of the program

### Blur Busters CRT Beam Simulator (MIT)

- Upstream: <https://github.com/blurbusters/crt-beam-simulator>
- Copyright 2024 Mark Rejhon (@BlurBusters) & Timothy Lottes (@NOTimothyLottes)
- Licence text: `LICENSES/MIT-BlurBusters.txt` (also kept beside the code as
  `beamplay/shaders/BLUR_BUSTERS_LICENSE.txt` and
  `beamplay/internal/beamref/LICENSE`)
- What was taken: the beam algorithm and its structure, ported from
  `crt-simulator.glsl` and then extended (decay, softening, colour balance).
- Where: `beamplay/shaders/pulse_overlap.glsl`, `beamplay/shaders/beam.glsl`
  and the flash, decay and output shaders built on them;
  `beamplay/internal/beamref/beam.go` (CPU reference port);
  `beamplay/internal/clock/slew.go` (one constant);
  `contrib/nvidia-2070-super/shaders/` (a WGSL port).

The upstream authors ask to be credited where the algorithm is used. The
README does so. beamplay is not affiliated with or endorsed by Blur Busters.

### CRT Guest Advanced, via mpv-retro-shaders (GPL-2.0-or-later)

- Upstream: crt-guest-advanced-ntsc in libretro slang-shaders, as ported by
  <https://github.com/hhirtz/mpv-retro-shaders>
- Copyright (c) 2023 The mpv-retro-shaders Contributors;
  (c) 2019-2022 guest(r) and Dr. Venom; (c) 2018-2023 guest(r)
- Licence text: `LICENSES/GPL-2.0-or-later.txt`
- What was taken: the magenta/green grille pattern and its strength formula
  ("mask 5"), a few lines, adapted.
- Where: `beamplay/shaders/mask.glsl` (mask type 0) and its CPU mirror
  `MaskPattern` in `beamplay/internal/look/look.go`.

This is the part that makes the whole program GPL. "Or later" lets it be
combined under version 3.

## Files kept for tests only (not compiled into the program)

| File | From | Licence |
|---|---|---|
| `beamplay/testdata/upstream/crt-simulator.reference.glsl` | Blur Busters CRT Beam Simulator, unmodified | MIT, notice in the file |
| `beamplay/testdata/upstream/crt-guest-advanced-ntsc-anime.glsl` | CRT Guest Advanced (NTSC) via mpv-retro-shaders, modified as its header says | GPL-2.0-or-later, notice in the file |
| `beamplay/shaders/reference/crt-guest-advanced-ntsc-textures.glsl` | mpv-retro-shaders, unmodified | GPL-2.0-or-later, notice in the file |

## Ideas and values, no code

Named here as credit; nothing was copied from these. The near-glow width,
spot skirt, glass-thickness halo and QD-OLED emitter offsets follow ideas in
[Phosphor](https://github.com/edenfps/Phosphor); the code is our own. The horizontal spot
size and its growth with brightness follow crt-royale's description. The
halo-through-mask mix follows an idea in CRT Guest Advanced. Tube primaries,
YIQ matrices and the error-function approximation are published figures.

## Libraries beamplay links to or imports

None of these is included in this repository. You build against the copies
on your own system. The list is here for anyone who wants to pass on a
built copy, because a built copy carries these terms too.

| Library | Licence |
|---|---|
| FFmpeg (libavformat, libavcodec, libavutil, libavfilter, libswresample) | LGPL-2.1-or-later, or GPL when built with GPL parts (many distributions, including Arch, ship a GPL-3.0 build) |
| libplacebo | LGPL-2.1-or-later |
| SDL3 | Zlib |
| libass | ISC |
| golang.org/x/image (includes the Go Regular font), golang.org/x/text | BSD-3-Clause |
| libsystemd, libudev | LGPL-2.1-or-later |
| libinput, libseat | MIT |
| fontconfig | HPND and Unicode-DFS-2016 |
| libdrm, wayland-client | MIT |
| Vulkan loader and headers | Apache-2.0 (headers: Apache-2.0 or MIT) |
| Go runtime and standard library (compiled into the binary) | BSD-3-Clause |
| PySide6 / Qt 6 | LGPL-3.0 |
| KDE Kirigami, layer-shell-qt | LGPL (see each project) |
| jeepney | MIT |

A binary built against a GPL-3.0 FFmpeg may only be passed on under
GPL-3.0 terms, which this project's licence already satisfies.

## Names

Sony, Trinitron, WEGA and PVM are trademarks of Sony. Preset names that use
them describe the hardware a look imitates; beamplay is not affiliated with
Sony. Product names of monitors, graphics cards and desktops appear only
to say what the program was tested on.
