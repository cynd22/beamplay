# Sources (upstream candidates and references)

This is a bibliography, including historical candidates, not a list of
features implemented here. Upstream pages were not rechecked in the offline
2026-11-13 docs sweep; version and status claims below are dated notes.

## The beam algorithm (temporal)

- **Blur Busters CRT Beam Simulator** (Mark Rejhon, Timothy Lottes), MIT:
  https://github.com/blurbusters/crt-beam-simulator
  - The pinned [comparison shader](beamplay/testdata/upstream/crt-simulator.reference.glsl)
    is the reference for three-sweep history and brightness-dependent pulse overlap.
    Beamplay handles video cadence, timing feedback and HDR budgeting.
  - [Upstream tuning guide](https://github.com/blurbusters/crt-beam-simulator/issues/4).
    Key rules used in this spec: "Do picture adjustment processing before the
    CRT beam simulator shader", "Do CRT phosphor mask filters last", "Disable
    VRR", "FRAMES_PER_HZ is a float, just need at least 2:1", gamma-preserving
    filters, "Try both SDR and HDR".
  - An earlier upstream README mentioned a Version 2 for banding/colour
    ghosting. Current upstream status is unverified; it is not an implemented
    beamplay feature claim.
  - Live demo for calibration: https://testufo.com/crt
- **ShaderBeam** (mausimus), a Windows desktop overlay running the BB shader
  with subframes: https://github.com/mausimus/ShaderBeam (v0.2.1, Jan 2026).
  Reference for frame-counter phase, `Renderer::Skip` on drops, and the
  anti-retention subtleties.
- **RetroArch** subframe shaders (`subframe-bfi/crt-beam-simulator.slangp`),
  Vulkan only. Reference for `FrameCount * TotalSubFrames + CurrentSubFrame`.
- **Vint Video Player** (Steam): an existing video player with CRT, BFI, and
  RIFE modes. Worth looking at for UX ideas and as a comparison.

## The spatial look

- **CRT Guest Advanced (NTSC)** by guest(r) and Dr. Venom, via
  mpv-retro-shaders (GPL-2.0-or-later). The default grille adapts this shader.
  See the [pinned shader](beamplay/testdata/upstream/crt-guest-advanced-ntsc-anime.glsl)
  and [lookup table provenance](beamplay/shaders/reference/README.md).
- **Sony Megatron** (MajorPainTheCactus), an HDR-aware mask approach that uses
  HDR headroom to offset mask light loss. Reference for the mask-plus-HDR
  budget, not a port target for v1 (it assumes subpixel layouts; this panel is
  triangular RGB).
- Beamplay is GPL-3.0-or-later. See [third-party notices](THIRD-PARTY.md)
  for the original shader licences and credits.

## Colour, HDR, and KWin

- Wayland colour-management protocol: https://wayland.app/protocols/color-management-v1
  (scRGB reference white unspecified, suggests 203; sRGB default reference 80).
- KWin HDR blog series, Xaver Hugl (zamundaaa): https://zamundaaa.github.io/
  - "On brightness, and calibrating your displays" (2025-03-31): KWin maps
    `output = input × output_reference / input_reference`; the brightness
    slider sets the reference.
  - Parts 1–5 on HDR and colour management in KWin.
- KDE bug 504349 (scRGB at 80 nits instead of 203), closed as not-a-bug:
  https://bugs.kde.org/show_bug.cgi?id=504349
- SDL issue 16460 (Wayland SDR white vs headroom): https://github.com/libsdl-org/SDL/issues/16460
- libplacebo (Niklas Haas): https://code.videolan.org/videolan/libplacebo.
  `pl_map_avframe`, `pl_render_image`, `pl_mpv_user_shader_parse`,
  `pl_swapchain_colorspace_hint`, `pl_vulkan_import`/`pl_vulkan_wrap`.

## FFmpeg 9

- FFmpeg 9.0 "Lei" release coverage:
  [Phoronix](https://www.phoronix.com/news/FFmpeg-9.0-Released) ·
  [9to5Linux](https://9to5linux.com/ffmpeg-9-0-lei-open-source-multimedia-framework-officially-released) ·
  [J-B Kempf](https://jbkempf.com/blog/2026/ffmpeg-9.0/) (ABI break, new
  swscale with Vulkan SPIR-V backend). Recorded local build: n9.0.2 with
  `--enable-vulkan --enable-libplacebo --enable-libass --enable-libdav1d`.

## Display

- Gigabyte MO27U2: 26.5" 4K 240 Hz QD-OLED, 166 PPI, **triangular RGB
  subpixels** (DisplaySpecifications / reviews). Sources disagree on whether
  it's a 3rd- or 4th-gen panel.
  https://www.displayspecifications.com/en/model/10dd4077

The direct-mode run measured 239.998 Hz at 3840 × 2160; 240 Hz elsewhere
is nominal. [Direct-mode results](docs/kms.md#first-results-2026-11-12)
record that local measurement, not a claim about every MO27U2.
