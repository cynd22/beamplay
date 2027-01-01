# Settings reference

Generated from `beamplay/internal/config/keys.go`; edit that table, then run
`cd beamplay && go generate ./internal/config`. A test checks that this file is current.

Defaults are the built-in values before config files and shaders are applied.
The default shader can choose different values. Numbers must be finite.
Bounds and additional rules must all hold; sentinel values are extra accepted
numbers outside the interval. Enum strings are case-sensitive.

Classes overlap: source keys also belong to look and live. Live means a
setting can change during playback. Legacy keys have no class or stored default:

- `first_launch_complete`: bool; True or false (also 1 or 0 on read). Removed bring-up gate; the boolean is checked then discarded.
- `safe`: bool; True or false (also 1 or 0 on read). Removed bring-up gate; the boolean is checked then discarded.

## User

Settings from your config.toml, never from a shader.

| Key | Type | Default | Range and rules | Description |
|---|---|---|---|---|
| `pacing` | enum | `"off"` | One of `off`, `compositor`. | Experimental compositor-aware GPU scheduling; restart required. Off preserves ordinary scheduling. |
| `gpu_priority` | enum | `"default"` | One of `default`, `high`, `realtime`. | Experimental GPU queue priority; high/realtime need CAP_SYS_NICE and driver support, otherwise playback falls back to default. Applies at the next player start. |
| `output` | string | `""` | The name must contain no NUL. | Exact output name; beamplay probe --no-gpu lists the names. |
| `audio_offset_seconds` | float | `0` | At least -10 and at most 10. | Acoustic latency offset in seconds. |
| `audio_device_offset.*` | device-offset | No per-device override | At least -10 and at most 10. Device names must be nonempty and contain no NUL. | Per-device acoustic latency offset in seconds; device names are quoted. |
| `audio_lang` | string | `"jpn,ja"` | At most 64 bytes; no NUL, newline or double quote. | Preferred audio languages in order, separated by commas; fall back to the default track. |
| `audio_drift_correction` | bool | `true` | True or false (also 1 or 0 on read). | Slowly correct audio device versus panel clock drift during free-run playback. |
| `subtitle_style` | enum | `"file"` | One of `file`, `fansub90s`. | Use file styling or pale yellow 1990s fansub dialogue; applies at the next player start. |
| `subtitle_font` | string | `"Cantarell,DejaVu Sans,sans-serif"` | At most 256 bytes; no NUL, carriage return or newline; the list must contain a character other than space, comma or tab. | Ordered system font families for fansub90s, with a generic sans fallback; applies at the next player start. |
| `volume` | float | `1` | At least 0 and at most 1. Values above 1 clamp to 1 on read; Validate accepts only the interval. | Audio gain; 1 is unity and the maximum, and larger values are clamped to 1 when read. |
| `width` | int | `3840` | At least 1 and at most 16384. | Window width in logical pixels; ignored in fullscreen. |
| `height` | int | `2160` | At least 1 and at most 16384. | Window height in logical pixels; ignored in fullscreen. |
| `fullscreen` | bool | `false` | True or false (also 1 or 0 on read). | Use borderless fullscreen on the output, ignoring width and height. |
| `reference_nits` | float | `0` | At least 0. | Override the SDR reference reported by the live probe; 0 uses the probe. |
| `peak_nits` | float | `0` | At least 0. | Override the peak nits reported by the live probe; 0 uses the probe. |
| `nominal_hz` | float | `0` | At least 0. | Override the refresh rate reported by the live probe; 0 uses the probe. |
| `present_queue` | int | `3` | At least 1 and at most 6. | Maximum frames waiting to be shown. Try 1 or 2 for lower latency in direct mode. The default is 3 in both modes. |

## Look

Picture settings that a shader can supply, including source fixes.

| Key | Type | Default | Range and rules | Description |
|---|---|---|---|---|
| `white_nits` | float | `120` | Greater than 0. | Average picture white in nits; the brightness budget lowers it to fit the panel. |
| `gain` | float | `1` | Greater than 0 and at most 1. | Beam brightness versus motion blur (Blur Busters GAIN_VS_BLUR). |
| `phosphor_decay` | float | `0` | At least 0 and at most 0.5. | Phosphor-like fade after each flash, measured in refreshes; default SD/WEGA shaders use 0.25; other presets differ. |
| `flash_balance` | float | `0` | At least 0 and at most 1. | Experimental flash timing shared by a pixel's three colour channels to reduce per-channel timing differences on moving saturated colours; its display effect remains unjudged; 0 keeps upstream timing, and no preset enables it. |
| `black_lift` | float | `0` | At least 0 and at most 5. | Steady light added inside the picture in nits, like CRT glass; the default shaders use 0.2. |
| `min_flash` | float | `0` | At least 0 and at most 8. | Experimental minimum beam flash length in refreshes. |
| `seam_soften` | float | `0` | At least 0 and at most 1. | Experimental ramp at the hand-off between refreshes. |
| `fph_slew` | float | `0.001` | At least 0 and at most 0.1. | Seam movement at whole-number refresh ratios, such as a 120 Hz tube on a 240 Hz panel. |
| `crt_hz` | float | `0` | At least 0 and at most 1000. | Tube rate in Hz; 0 selects 96 for film, 100 for 25p, 120 for 30p, the source rate above 30 fps, or 60 for true variable frame rate. |
| `pulldown` | bool | `false` | True or false (also 1 or 0 on read). | Run the tube at exactly crt_hz when it is positive, giving source frames uneven passes like NTSC 3:2. |
| `mask` | bool | `true` | True or false (also 1 or 0 on read). | Enable the aperture-grille mask. |
| `mask_size` | float | `2` | At least 1 and at most 8. | Grille stripe width in panel pixels; a pair spans twice this width. |
| `mask_strength` | float | `0.7` | At least 0 and at most 1. | Stripe darkness; white transmits 1 - mask_strength/2 of its light. |
| `beam_sigma` | float | `0.32` | Greater than 0 and at most 0.5. beam_bloom < beam_sigma - 0.05. | Scanline beam width for white, measured in tube lines. |
| `beam_bloom` | float | `0` | At least 0. beam_bloom < beam_sigma - 0.05. | Narrow dark lines to beam_sigma - beam_bloom so bright lines appear wider. |
| `beam_h_sigma` | float | `-1` | At least 0 and at most 2; or -1. | Horizontal beam width in source pixels; -1 selects a round spot that follows beam_bloom, 0 is sharp, about 0.4 resembles an NTSC DVD, and about 0.6 a cheaper TV. |
| `scanlines` | bool | `true` | True or false (also 1 or 0 on read). | Draw scanlines when the tube has at most 576 lines. |
| `tube_lines` | int | `0` | At least 0 and at most 16384. | Tube line count; 0 uses the file height, while 480 suits DVD upscales. |
| `tube_samples` | int | `-1` | At least 16 and at most 16384; or -1 or 0. | Samples per tube line with scanlines; -1 selects 720 (Rec. 601's SD master), and 0 uses the panel width for full source detail. |
| `scanline_fit` | enum | `"integer"` | One of `integer`, `fill`, `overscan`. | Fit tube lines evenly with possible borders (integer), fill with fractional lines (fill), or crop the edges (overscan). |
| `mask_type` | enum | `"mg"` | One of `mg`, `rgb`, `slot`, `dot`. | Select magenta/green stripes (mg), a true RGB grille (rgb), slots (slot), or dots (dot). |
| `mask_stripe` | int | `0` | At least 0 and at most 8. | RGB, slot or dot stripe width in panel pixels; 0 selects a triad of twice mask_size, at least 2 pixels. |
| `mask_cell` | int | `0` | At least 2 and at most 32; or 0. | Slot or dot cell height in rows; 0 selects it automatically. |
| `mask_cut` | float | `-1` | At least 0 and at most 2; or -1. | Mask strength in dark areas; -1 uses mask_strength. |
| `diffusion` | float | `0` | At least 0 and at most 0.5. | Share of light spread into the near glow. Zero turns diffusion off. |
| `halation` | float | `0` | At least 0 and at most 0.3. | Glow as a fraction of picture white, reserved within the brightness ceiling. |
| `halation_radius` | float | `0.05` | At least 0.005 and at most 0.25. | The Gaussian sigma, ring radius or disc edge as a fraction of picture height. The glass kernel uses glass_thickness_mm instead. |
| `halation_shape` | float | `0.5` | At least 0 and at most 1. | Glow coverage from highlights only (0) to mid-tones too (1). |
| `halation_strobe` | bool | `true` | True or false (also 1 or 0 on read). | Flash and decay the glow with the beam; false gives steady glow with the same average, and the higher flash peak is reserved within the ceiling. |
| `halation_kernel` | enum | `"gauss"` | One of `gauss`, `ring`, `disc`, `glass`. | Select a Gaussian blob (gauss), a ring with near haze (ring), a soft-edged uniform disc (disc), or a ring shaped by faceplate thickness (glass). |
| `halation_spill` | bool | `true` | True or false (also 1 or 0 on read). | Keep only light spilling outside bright areas, max(halo - own level, 0), to avoid a veil over large bright areas. |
| `halation_mask` | float | `0.4` | At least 0 and at most 1. | Grille carried by the halo, from unmasked (0) to masked like the picture (1); this energy-preserving mix matches guest's hmask1. |
| `tube_primaries` | enum | `"off"` | One of `off`, `source`, `rec709`, `smpte-c`, `ebu`, `p22`, `trinitron`. | Select the tube phosphor colours, follow the source, or disable the conversion with off. |
| `tube_white_k` | float | `6500` | At least 5000 and at most 12000. | Tube white temperature in kelvin; 6500 is D65, while 9300 is bluish and lowers white. |
| `tube_gamma` | float | `2.4` | At least 1.8 and at most 3. | Tube decode gamma when tube_primaries is enabled. |
| `video_link` | enum | `"rgb"` | One of `rgb`, `svideo`, `composite`. | Select RGB, S-video with softer chroma and clean luma, or composite with softer luma and wider chroma bleed; composite adds no dot crawl. |
| `damper_wires` | int | `0` | At least 0 and at most 2. | Draw no damper wire (0), one in the middle for tubes under about 25 inches (1), or two at one-third and two-thirds of tube height (2). |
| `damper_strength` | float | `0.3` | At least 0 and at most 1. | Light blocked at the centre of each damper wire, which is about 1.2 panel pixels wide at 4K. |
| `svm` | float | `0` | At least 0 and at most 1. | Scan velocity modulation strength; 0 disables it, and the WEGA shaders use 0.3. |
| `svm_width` | int | `2` | At least 1 and at most 4. | Edge detector reach in tube samples. |
| `deflicker` | float | `0` | At least 0 and at most 1. | Film-scan flicker cancellation strength, from disabled (0) to full cancellation (1). |
| `deflicker_window` | float | `0.5` | At least 0.1 and at most 2. | Flicker smoothing time in seconds. |
| `deband` | bool | `false` | True or false (also 1 or 0 on read). | Enable debanding to smooth banding and blocking in the source. |
| `deband_iterations` | int | `2` | At least 1 and at most 4. | Debanding passes (mpv deband-iterations); mpv defaults to 1, and each pass costs more than the last. |
| `deband_threshold` | float | `48` | At least 0 and at most 256. | Debanding threshold (mpv deband-threshold); higher values smooth more and can remove faint detail. |
| `deband_radius` | float | `16` | At least 1 and at most 64. | Debanding reach in source pixels (mpv deband-range); wider reaches cost more. |
| `deband_grain` | float | `32` | At least 0 and at most 128. | Debanding grain added afresh each source frame (mpv deband-grain); 32 is libplacebo's mild 3.9. |
| `color_profile` | enum | `"auto"` | One of `auto`, `ntsc`, `pal`, `bt709`. | Source colour profile; changing it needs a restart. |
| `beam` | bool | `false` | True or false (also 1 or 0 on read). | Enable the beam in the file; launch always forces it off, and it cannot be set or saved on. |
| `pq_mapping` | enum | `"absolute"` | One of `relative`, `absolute`. | Select absolute or relative PQ mapping; absolute PQ at 270 nits matched desktop white on the test machine. |
| `gamut` | enum | `"accurate"` | One of `accurate`. | Use the accurate gamut mapping, the only implemented choice. |
| `diffusion_radius` | float | `0` | At least 0.001 and at most 0.008; or 0. | Near glow blur width as a fraction of tube picture height. Zero keeps the original 0.8 percent blur. |
| `spot_skirt` | float | `0` | At least 0 and at most 0.1. | Share of spot light spread within a few panel pixels. Zero turns the skirt off. |
| `glass_thickness_mm` | float | `13` | At least 1 and at most 40. | Simulated faceplate thickness in millimetres when halation_kernel is glass. |
| `glass_panel_width_mm` | float | `597` | At least 200 and at most 3000. | Active screen width in millimetres for the glass halo's physical scale. |
| `emitter_layout` | bool | `false` | True or false (also 1 or 0 on read). Uses the six emitter offset settings. Calibrate them for your display. | Experimental QD-OLED emitter offsets, applied when the look draws scanlines. |
| `emitter_r_x` | float | `0` | At least -0.5 and at most 0.5. | Red horizontal emitter position from the pixel centre, in panel pixels. |
| `emitter_g_x` | float | `0` | At least -0.5 and at most 0.5. | Green horizontal emitter position from the pixel centre, in panel pixels. |
| `emitter_b_x` | float | `0` | At least -0.5 and at most 0.5. | Blue horizontal emitter position from the pixel centre, in panel pixels. |
| `emitter_r_y` | float | `0` | At least -0.5 and at most 0.5. | Red vertical emitter position from the pixel centre, in panel pixels. |
| `emitter_g_y` | float | `0` | At least -0.5 and at most 0.5. | Green vertical emitter position from the pixel centre, in panel pixels. |
| `emitter_b_y` | float | `0` | At least -0.5 and at most 0.5. | Blue vertical emitter position from the pixel centre, in panel pixels. |

## Source

Deband and deflicker settings layered over the shader for the source file.

| Key | Type | Default | Range and rules | Description |
|---|---|---|---|---|
| `deflicker` | float | `0` | At least 0 and at most 1. | Film-scan flicker cancellation strength, from disabled (0) to full cancellation (1). |
| `deflicker_window` | float | `0.5` | At least 0.1 and at most 2. | Flicker smoothing time in seconds. |
| `deband` | bool | `false` | True or false (also 1 or 0 on read). | Enable debanding to smooth banding and blocking in the source. |
| `deband_iterations` | int | `2` | At least 1 and at most 4. | Debanding passes (mpv deband-iterations); mpv defaults to 1, and each pass costs more than the last. |
| `deband_threshold` | float | `48` | At least 0 and at most 256. | Debanding threshold (mpv deband-threshold); higher values smooth more and can remove faint detail. |
| `deband_radius` | float | `16` | At least 1 and at most 64. | Debanding reach in source pixels (mpv deband-range); wider reaches cost more. |
| `deband_grain` | float | `32` | At least 0 and at most 128. | Debanding grain added afresh each source frame (mpv deband-grain); 32 is libplacebo's mild 3.9. |

## Live

Settings that can be changed during playback without restarting.

| Key | Type | Default | Range and rules | Description |
|---|---|---|---|---|
| `white_nits` | float | `120` | Greater than 0. | Average picture white in nits; the brightness budget lowers it to fit the panel. |
| `gain` | float | `1` | Greater than 0 and at most 1. | Beam brightness versus motion blur (Blur Busters GAIN_VS_BLUR). |
| `phosphor_decay` | float | `0` | At least 0 and at most 0.5. | Phosphor-like fade after each flash, measured in refreshes; default SD/WEGA shaders use 0.25; other presets differ. |
| `flash_balance` | float | `0` | At least 0 and at most 1. | Experimental flash timing shared by a pixel's three colour channels to reduce per-channel timing differences on moving saturated colours; its display effect remains unjudged; 0 keeps upstream timing, and no preset enables it. |
| `black_lift` | float | `0` | At least 0 and at most 5. | Steady light added inside the picture in nits, like CRT glass; the default shaders use 0.2. |
| `min_flash` | float | `0` | At least 0 and at most 8. | Experimental minimum beam flash length in refreshes. |
| `seam_soften` | float | `0` | At least 0 and at most 1. | Experimental ramp at the hand-off between refreshes. |
| `fph_slew` | float | `0.001` | At least 0 and at most 0.1. | Seam movement at whole-number refresh ratios, such as a 120 Hz tube on a 240 Hz panel. |
| `crt_hz` | float | `0` | At least 0 and at most 1000. | Tube rate in Hz; 0 selects 96 for film, 100 for 25p, 120 for 30p, the source rate above 30 fps, or 60 for true variable frame rate. |
| `pulldown` | bool | `false` | True or false (also 1 or 0 on read). | Run the tube at exactly crt_hz when it is positive, giving source frames uneven passes like NTSC 3:2. |
| `mask` | bool | `true` | True or false (also 1 or 0 on read). | Enable the aperture-grille mask. |
| `mask_size` | float | `2` | At least 1 and at most 8. | Grille stripe width in panel pixels; a pair spans twice this width. |
| `mask_strength` | float | `0.7` | At least 0 and at most 1. | Stripe darkness; white transmits 1 - mask_strength/2 of its light. |
| `beam_sigma` | float | `0.32` | Greater than 0 and at most 0.5. beam_bloom < beam_sigma - 0.05. | Scanline beam width for white, measured in tube lines. |
| `beam_bloom` | float | `0` | At least 0. beam_bloom < beam_sigma - 0.05. | Narrow dark lines to beam_sigma - beam_bloom so bright lines appear wider. |
| `beam_h_sigma` | float | `-1` | At least 0 and at most 2; or -1. | Horizontal beam width in source pixels; -1 selects a round spot that follows beam_bloom, 0 is sharp, about 0.4 resembles an NTSC DVD, and about 0.6 a cheaper TV. |
| `scanlines` | bool | `true` | True or false (also 1 or 0 on read). | Draw scanlines when the tube has at most 576 lines. |
| `tube_lines` | int | `0` | At least 0 and at most 16384. | Tube line count; 0 uses the file height, while 480 suits DVD upscales. |
| `tube_samples` | int | `-1` | At least 16 and at most 16384; or -1 or 0. | Samples per tube line with scanlines; -1 selects 720 (Rec. 601's SD master), and 0 uses the panel width for full source detail. |
| `scanline_fit` | enum | `"integer"` | One of `integer`, `fill`, `overscan`. | Fit tube lines evenly with possible borders (integer), fill with fractional lines (fill), or crop the edges (overscan). |
| `mask_type` | enum | `"mg"` | One of `mg`, `rgb`, `slot`, `dot`. | Select magenta/green stripes (mg), a true RGB grille (rgb), slots (slot), or dots (dot). |
| `mask_stripe` | int | `0` | At least 0 and at most 8. | RGB, slot or dot stripe width in panel pixels; 0 selects a triad of twice mask_size, at least 2 pixels. |
| `mask_cell` | int | `0` | At least 2 and at most 32; or 0. | Slot or dot cell height in rows; 0 selects it automatically. |
| `mask_cut` | float | `-1` | At least 0 and at most 2; or -1. | Mask strength in dark areas; -1 uses mask_strength. |
| `diffusion` | float | `0` | At least 0 and at most 0.5. | Share of light spread into the near glow. Zero turns diffusion off. |
| `halation` | float | `0` | At least 0 and at most 0.3. | Glow as a fraction of picture white, reserved within the brightness ceiling. |
| `halation_radius` | float | `0.05` | At least 0.005 and at most 0.25. | The Gaussian sigma, ring radius or disc edge as a fraction of picture height. The glass kernel uses glass_thickness_mm instead. |
| `halation_shape` | float | `0.5` | At least 0 and at most 1. | Glow coverage from highlights only (0) to mid-tones too (1). |
| `halation_strobe` | bool | `true` | True or false (also 1 or 0 on read). | Flash and decay the glow with the beam; false gives steady glow with the same average, and the higher flash peak is reserved within the ceiling. |
| `halation_kernel` | enum | `"gauss"` | One of `gauss`, `ring`, `disc`, `glass`. | Select a Gaussian blob (gauss), a ring with near haze (ring), a soft-edged uniform disc (disc), or a ring shaped by faceplate thickness (glass). |
| `halation_spill` | bool | `true` | True or false (also 1 or 0 on read). | Keep only light spilling outside bright areas, max(halo - own level, 0), to avoid a veil over large bright areas. |
| `halation_mask` | float | `0.4` | At least 0 and at most 1. | Grille carried by the halo, from unmasked (0) to masked like the picture (1); this energy-preserving mix matches guest's hmask1. |
| `tube_primaries` | enum | `"off"` | One of `off`, `source`, `rec709`, `smpte-c`, `ebu`, `p22`, `trinitron`. | Select the tube phosphor colours, follow the source, or disable the conversion with off. |
| `tube_white_k` | float | `6500` | At least 5000 and at most 12000. | Tube white temperature in kelvin; 6500 is D65, while 9300 is bluish and lowers white. |
| `tube_gamma` | float | `2.4` | At least 1.8 and at most 3. | Tube decode gamma when tube_primaries is enabled. |
| `video_link` | enum | `"rgb"` | One of `rgb`, `svideo`, `composite`. | Select RGB, S-video with softer chroma and clean luma, or composite with softer luma and wider chroma bleed; composite adds no dot crawl. |
| `damper_wires` | int | `0` | At least 0 and at most 2. | Draw no damper wire (0), one in the middle for tubes under about 25 inches (1), or two at one-third and two-thirds of tube height (2). |
| `damper_strength` | float | `0.3` | At least 0 and at most 1. | Light blocked at the centre of each damper wire, which is about 1.2 panel pixels wide at 4K. |
| `svm` | float | `0` | At least 0 and at most 1. | Scan velocity modulation strength; 0 disables it, and the WEGA shaders use 0.3. |
| `svm_width` | int | `2` | At least 1 and at most 4. | Edge detector reach in tube samples. |
| `deflicker` | float | `0` | At least 0 and at most 1. | Film-scan flicker cancellation strength, from disabled (0) to full cancellation (1). |
| `deflicker_window` | float | `0.5` | At least 0.1 and at most 2. | Flicker smoothing time in seconds. |
| `deband` | bool | `false` | True or false (also 1 or 0 on read). | Enable debanding to smooth banding and blocking in the source. |
| `deband_iterations` | int | `2` | At least 1 and at most 4. | Debanding passes (mpv deband-iterations); mpv defaults to 1, and each pass costs more than the last. |
| `deband_threshold` | float | `48` | At least 0 and at most 256. | Debanding threshold (mpv deband-threshold); higher values smooth more and can remove faint detail. |
| `deband_radius` | float | `16` | At least 1 and at most 64. | Debanding reach in source pixels (mpv deband-range); wider reaches cost more. |
| `deband_grain` | float | `32` | At least 0 and at most 128. | Debanding grain added afresh each source frame (mpv deband-grain); 32 is libplacebo's mild 3.9. |
| `diffusion_radius` | float | `0` | At least 0.001 and at most 0.008; or 0. | Near glow blur width as a fraction of tube picture height. Zero keeps the original 0.8 percent blur. |
| `spot_skirt` | float | `0` | At least 0 and at most 0.1. | Share of spot light spread within a few panel pixels. Zero turns the skirt off. |
| `glass_thickness_mm` | float | `13` | At least 1 and at most 40. | Simulated faceplate thickness in millimetres when halation_kernel is glass. |
| `glass_panel_width_mm` | float | `597` | At least 200 and at most 3000. | Active screen width in millimetres for the glass halo's physical scale. |
| `emitter_layout` | bool | `false` | True or false (also 1 or 0 on read). Uses the six emitter offset settings. Calibrate them for your display. | Experimental QD-OLED emitter offsets, applied when the look draws scanlines. |
| `emitter_r_x` | float | `0` | At least -0.5 and at most 0.5. | Red horizontal emitter position from the pixel centre, in panel pixels. |
| `emitter_g_x` | float | `0` | At least -0.5 and at most 0.5. | Green horizontal emitter position from the pixel centre, in panel pixels. |
| `emitter_b_x` | float | `0` | At least -0.5 and at most 0.5. | Blue horizontal emitter position from the pixel centre, in panel pixels. |
| `emitter_r_y` | float | `0` | At least -0.5 and at most 0.5. | Red vertical emitter position from the pixel centre, in panel pixels. |
| `emitter_g_y` | float | `0` | At least -0.5 and at most 0.5. | Green vertical emitter position from the pixel centre, in panel pixels. |
| `emitter_b_y` | float | `0` | At least -0.5 and at most 0.5. | Blue vertical emitter position from the pixel centre, in panel pixels. |

