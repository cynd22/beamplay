"""Library presentation policy, separate from the player's config schema.

Labels/help and the Settings page order are library wording and layout. The
shader editor's groups and their order are not here: they come from the
player's feature files (`config keys --json` "feature"); FIELDS only says how
a known key is shown. Widget kinds
are explicit: mask_size uses whole-number editing even though the player accepts
fractions; damper_wires uses a choice widget for the player's integer range.
Step sizes here are editing/key increments, not player validation limits.
Read-only cadence/tube rows protect the chosen workflow; source rows belong to
the Source page and appear in the editor only when a file already sets them.
No permission follows merely from a key being live. Numeric field limits show
the interval plus its sentinel values (for example auto = -1). The player's
validator still checks gaps between sentinels and the interval, and cross-key
rules; read-only rows omit numeric limits, just as they did before.
"""

# UI minima for open player bounds: convenient first editable positive values.
EDITOR_MINIMUMS = {
    "white_nits": 1,   # The player accepts any positive white; the UI started at 1 nit.
    "gain": 0.01,      # Keep the UI's positive gain floor, rather than zero.
    "beam_sigma": 0.01,  # Keep the UI's positive beam-width floor.
}
# Custom means enabled: zero belongs to the separate Off choice.
SOURCE_MINIMUMS = {"deflicker": 0.05}
# Preserve the familiar order while taking membership from metadata.
CHOICE_ORDER = {"pq_mapping": ("absolute", "relative")}
# Beam-on is never saved or copied, independently of its look class.
NEVER_COPIED = frozenset({"beam"})

SECTIONS = [
    ("playback", "Playback", [
        ("present_queue", "Present queue", "int", {"unit": "frames",
                                                   "help": "Lower values shorten picture delay. Try 1 or 2 in direct mode. The desktop usually needs 3"}),
    ]),
    ("picture", "Picture", [
        # The shader's: read-only here (SettingsView shows the active one).
    ]),
    ("audio", "Audio", [
        ("audio_lang", "Audio language", "text", {"help": "Comma-separated ISO 639 preference, e.g. jpn,ja; else the file's default track"}),
        ("audio_offset_seconds", "Default audio offset", "float", {"step": 0.01, "unit": "s",
                                                                   "help": "Signed latency for every device without its own offset below"}),
        ("volume", "Volume", "float", {"step": 0.05, "help": "1.0 = unity, the most"}),
        ("audio_drift_correction", "Correct slow A/V drift", "bool",
         {"help": "Speeds the sound up or down by at most 0.02 %, slowly, so lip sync stays put over a long film. Takes effect at the next start."}),
    ]),
    ("subtitles", "Subtitles", [
        ("subtitle_style", "Subtitle style", "enum", {"help": "File styling, or pale yellow 1990s fansub dialogue. Takes effect at the next player start."}),
        ("subtitle_font", "Fansub font families", "text", {
            "help": "Comma-separated system families in preference order; generic sans is the fallback. Takes effect at the next player start."}),
    ]),
    ("display", "Display", [
        # `output` has its own picker (OutputPage.qml, playback_settings.py).
        ("reference_nits", "SDR reference", "float", {"unit": "nits", "help": "0 = from the live probe"}),
        ("peak_nits", "Peak", "float", {"unit": "nits", "help": "0 = from the live probe"}),
        ("nominal_hz", "Nominal refresh", "float", {"unit": "Hz", "help": "0 = from the live probe"}),
    ]),
    # Only `beamplay play` run by hand reads these: the library always passes
    # --fullscreen (session.py), and never sends the socket's `fullscreen off`.
    ("window", "Window (plain beamplay play only)", [
        ("fullscreen", "Fullscreen", "bool", {"help": "Whether `beamplay play` opens fullscreen. The library always starts the player fullscreen, whatever this says."}),
        ("width", "Window width", "int", {"unit": "px",
                                          "help": "`beamplay play` without fullscreen (and its windowed `fullscreen off`). Unused by the library."}),
        ("height", "Window height", "int", {"unit": "px",
                                            "help": "Same. Without a config.toml, `beamplay play` opens 1280×720."}),
    ]),
]

_F = dict
# How each look key the editor knows is shown: label, widget kind, unit, step and
# help. Which group a key sits in, the group's title and order come from the
# player (`config keys --json` "feature", read from the feature files under
# beamplay/shaders), not from here. A look key missing from this list still gets
# an editable field, labelled from its name, with the player's description as help.
FIELDS = [
    ("white_nits", "White", "float", _F(unit="nits", help="Average picture white; the budget lowers it to fit the panel. Above 0")),
    ("gain", "Gain", "float", _F(step=0.05, help="Beam brightness vs blur (Blur Busters GAIN_VS_BLUR), above 0 and up to 1")),
    ("phosphor_decay", "Phosphor decay", "float", _F(step=0.05, unit="refreshes", help="Phosphor-like fade after each flash, 0-0.5 (presets use 0.25)")),
    ("flash_balance", "Flash balance", "float", _F(step=0.5, help="Experimental: gives a pixel's three colour channels the same flash timing, so moving saturated colours do not fringe. 0 = off, 1 = fully balanced")),
    ("black_lift", "Black lift", "float", _F(step=0.1, unit="nits", help="Steady light added inside the picture, like CRT glass, 0-5 (the default shaders use 0.2). Letterbox bars stay black")),
    ("beam_sigma", "Beam width", "float", _F(step=0.01, unit="lines", help="Scanline beam width for white, up to 0.5 lines")),
    ("beam_bloom", "Beam bloom", "float", _F(step=0.01, unit="lines", help="Above 0 narrows dark lines to beam width minus bloom (bright lines swell); 0 to beam width − 0.05")),
    ("beam_h_sigma", "Horizontal softness", "float", _F(step=0.05, unit="source px", help="−1 = auto, a round spot; else 0-2 (0 sharp, ~0.4 an NTSC DVD, ~0.6 a cheaper TV)")),
    ("scanlines", "Scanlines", "bool", _F(help="Only drawn for up to 576 tube lines")),
    ("mask", "Grille", "bool", _F(help="The aperture-grille mask")),
    ("mask_type", "Grille type", "enum", _F(help="mg = magenta/green, rgb = a true grille, slot or dot mask")),
    ("mask_size", "Stripe width", "int", _F(unit="panel px", help="1-8; the pair repeats every 2 × width")),
    ("mask_strength", "Strength", "float", _F(step=0.05, help="How dark the stripes go, 0-1 (white transmits 1 − strength/2)")),
    ("mask_stripe", "RGB stripe", "int", _F(unit="px", help="rgb/slot/dot stripe, 0 = auto (triad = 2 × stripe width) or 1-8")),
    ("mask_cell", "Cell rows", "int", _F(help="slot/dot cell rows, 0 = auto or 2-32")),
    ("mask_cut", "Strength in the darks", "float", _F(step=0.05, help="−1 = the same as Strength, else 0-2")),
    ("diffusion", "Diffusion", "float", _F(step=0.01, help="Glass diffusion mix 0-0.5: the tight near glow")),
    ("halation", "Halation", "float", _F(step=0.005, help="The faceplate's wide halo, 0-0.3. Sensible amounts are 0.02-0.03; treat 0.04 as the ceiling. 0 = off")),
    ("halation_radius", "Halation radius", "float", _F(step=0.005, unit="× height", help="Sigma, ring radius or disc edge as a fraction of picture height, 0.005-0.25 (0.05 is the physical estimate)")),
    ("halation_shape", "Halation shape", "float", _F(step=0.05, help="0 = highlights only … 1 = mid-tones glow too")),
    ("halation_kernel", "Halation kernel", "enum", _F(help="gauss = a blob, ring = coated glass (annulus + near haze), disc = plain glass, glass = a ring sized from the glass thickness below")),
    ("glass_thickness_mm", "Glass thickness", "float", _F(step=0.5, unit="mm", help="With the glass kernel, thicker simulated faceplate glass puts the halo ring further out (1–40 mm)")),
    ("glass_panel_width_mm", "Panel width", "float", _F(step=1, unit="mm", help="With the glass kernel, your display's active width excluding the bezel sets the halo's scale (200–3000 mm)")),
    ("halation_spill", "Spill only", "bool", _F(help="Only the light that spills outside bright areas: no veil over a large bright area")),
    ("halation_mask", "Halation masked", "float", _F(step=0.05, help="How much of the grille the halo carries, 0 unmasked … 1 masked like the picture")),
    ("halation_strobe", "Halation strobes", "bool", _F(help="The glow flashes and decays with the beam (same average); off = steady")),
    ("diffusion_radius", "Diffusion radius", "float", _F(step=0.0001, unit="× height", help="Width of the near glow. 0 keeps the original blur. Choose 0.001–0.008 of the visible tube height")),
    ("spot_skirt", "Spot skirt", "float", _F(step=0.01, help="Share of spot light spread over a few panel pixels, 0–0.1")),
    ("tube_primaries", "Tube primaries", "enum", _F(help="The phosphors' colours; off = none")),
    ("tube_white_k", "Tube white", "float", _F(step=100, unit="K", help="5000-12000 (6500 = D65; 9300 = bluish, lowers white)")),
    ("tube_gamma", "Tube gamma", "float", _F(step=0.05, help="Tube decode gamma 1.8-3 (with tube primaries)")),
    ("svm", "Scan velocity modulation", "float", _F(step=0.05, help="Late-90s edge punch by moving light along the line, 0 off … 1 (the WEGA shaders use 0.3)")),
    ("svm_width", "SVM reach", "int", _F(unit="samples", help="Edge detector reach in tube samples, 1-4")),
    ("emitter_layout", "Emitter offsets", "bool", _F(help="Experimental: place each colour within a panel pixel using the offsets below when scanlines are drawn; off keeps the ordinary picture")),
    ("emitter_r_x", "Red emitter X", "float", _F(step=0.01, unit="panel px", help="Red emitter offset from the pixel centre, −0.5 to 0.5; right is positive")),
    ("emitter_g_x", "Green emitter X", "float", _F(step=0.01, unit="panel px", help="Green emitter offset from the pixel centre, −0.5 to 0.5; right is positive")),
    ("emitter_b_x", "Blue emitter X", "float", _F(step=0.01, unit="panel px", help="Blue emitter offset from the pixel centre, −0.5 to 0.5; right is positive")),
    ("emitter_r_y", "Red emitter Y", "float", _F(step=0.01, unit="panel px", help="Red emitter offset from the pixel centre, −0.5 to 0.5; down is positive")),
    ("emitter_g_y", "Green emitter Y", "float", _F(step=0.01, unit="panel px", help="Green emitter offset from the pixel centre, −0.5 to 0.5; down is positive")),
    ("emitter_b_y", "Blue emitter Y", "float", _F(step=0.01, unit="panel px", help="Blue emitter offset from the pixel centre, −0.5 to 0.5; down is positive")),
    ("deflicker", "Deflicker", "float", _F(readonly=True, source=True, help="0 off … 1 full")),
    ("deflicker_window", "Deflicker window", "float", _F(readonly=True, source=True, unit="s")),
    ("deband", "Deband", "bool", _F(readonly=True, source=True)),
    ("deband_iterations", "Deband passes", "int", _F(readonly=True, source=True)),
    ("deband_threshold", "Deband threshold", "float", _F(readonly=True, source=True)),
    ("deband_radius", "Deband radius", "float", _F(readonly=True, source=True, unit="source px")),
    ("deband_grain", "Deband grain", "float", _F(readonly=True, source=True)),
    ("color_profile", "Colour profile", "enum", _F(help="Primaries for untagged sources: auto, ntsc, pal or bt709")),
    ("pq_mapping", "PQ mapping", "enum", _F(help="absolute (raw PQ 270 matches desktop white here) or relative")),
    ("gamut", "Gamut", "enum", _F(readonly=True, help="Only \"accurate\" is implemented")),
    ("crt_hz", "CRT rate", "float", _F(readonly=True, unit="Hz", help="0 = 96 for film, 100 for 25p, 120 for 30p, the source rate above 30 fps; 60 for true VFR")),
    ("pulldown", "Pulldown", "bool", _F(readonly=True, help="With a fixed CRT rate: frames get uneven passes (like NTSC 3:2)")),
    ("fph_slew", "Seam roll", "float", _F(readonly=True, help="Rolls the seam on whole-number ratios, 0-0.1")),
    ("min_flash", "Shortest flash", "float", _F(readonly=True, unit="refreshes", help="Experimental, 0-8")),
    ("seam_soften", "Seam soften", "float", _F(readonly=True, help="Experimental: ramps the refresh hand-off, 0-1")),
    ("tube_lines", "Tube lines", "int", _F(readonly=True, help="0 = the file's height; 480 or 576 for a DVD")),
    ("tube_samples", "Tube samples", "int", _F(readonly=True, help="−1 = auto (720 per line), 0 = panel width, or 16-16384")),
    ("scanline_fit", "Scanline fit", "enum", _F(readonly=True, help="integer (even lines, may border), fill or overscan (crops edges)")),
    ("damper_wires", "Damper wires", "enum", _F(help="0 = none, 1 = one wire in the middle, 2 = at 1/3 and 2/3 of the height")),
    ("damper_strength", "Damper strength", "float", _F(step=0.05, help="Light blocked at the wire's centre, 0-1")),
    ("video_link", "Video link", "enum", _F(help="rgb (the best DVD output), svideo (soft chroma) or composite (softer luma, wider chroma bleed)")),
]

# Notes shown at the top of a group when one of its keys is listed here.
CADENCE_NOTE = ("Read-only here: this sets how the picture flashes (flicker-sensitive). "
                "Pick a shader that sets it, or edit the file by hand.")
TUBE_NOTE = ("Read-only here: the tube lines are chosen by shader on purpose (480 or 576). "
             "Pick a shader that sets them, or edit the file by hand.")
PERIOD_NOTE = ("The base shaders keep the damper wires off and use the RGB link (DESIGN.md: the wires looked "
               "too faithful on the display; RGB is the best output a DVD player had). Your shaders may set them.")
SOURCE_NOTE = ("Deband and deflicker fix the file, not the tube: set them from the Source menu (right-click while "
               "playing) or Settings → Source, remembered per folder. Shaders don't set them; one that still does "
               "keeps working where the Source menu sets nothing (its choice wins). Shown here only when this file "
               "sets them.")
RESTART_NOTE = "Changing a setting marked (restart) restarts the player (the screen blinks once)."
KEY_NOTES = {**{k: CADENCE_NOTE for k in ("crt_hz", "pulldown", "fph_slew", "min_flash", "seam_soften")},
             **{k: TUBE_NOTE for k in ("tube_lines", "tube_samples", "scanline_fit")},
             **{k: PERIOD_NOTE for k in ("damper_wires", "damper_strength", "video_link")}}
# A group whose every key is here starts collapsed (the period options).
COLLAPSED_KEYS = frozenset({"damper_wires", "damper_strength", "video_link"})
# The source fixes (source_fixes.py): the Source menu's, never written here.
SOURCE_KEYS = frozenset(k for k, _l, _k, x in FIELDS if x.get("source"))
# Read-only in the editor whichever group they land in (DESIGN.md).
# This set is the one place that says so; the player does not know about it.
READONLY = frozenset(k for k, _l, _k, x in FIELDS if x.get("readonly") and not x.get("source"))
SPEC_KEYS = frozenset(k for k, *_ in FIELDS)
NEVER = NEVER_COPIED        # never written by the editor (the beam is never saved on)


STRENGTHS = ("light", "normal", "strong", "custom")
STRENGTH_LABELS = {"light": "Light", "normal": "Normal", "strong": "Strong", "custom": "Custom"}
# mpv's scales (deband-iterations/-threshold/-range/-grain). Normal is the
# player's default (mpv's threshold and grain, 2 passes); Strong is for very
# compressed sources (presets/README: threshold 96 takes x264 CRF 40 bands
# to ~52 %), at ~0.4 ms (1080p) / ~2.5 ms (UHD) of GPU per film frame.
DEBAND_PRESETS = {
    # Fewer passes and gentler smoothing/grain for lightly compressed sources.
    "light": {"deband_iterations": 1, "deband_threshold": 32, "deband_radius": 16, "deband_grain": 16},
    # More passes and wider/stronger smoothing for heavily compressed sources.
    "strong": {"deband_iterations": 3, "deband_threshold": 96, "deband_radius": 24, "deband_grain": 48},
}
DEFLICKER_PRESETS = {
    # Half cancellation; retain the normal half-second smoothing window.
    "light": {"deflicker": 0.5, "deflicker_window": 0.5},
    # Full cancellation over a longer one-second smoothing window.
    "strong": {"deflicker": 1.0, "deflicker_window": 1.0},
}

# Normal deband follows the player's defaults. Normal deflicker deliberately
# enables cancellation (0.8); the player's default is 0 (off). Light/Strong
# are fixed library strength recipes, including their smoothing windows.
NORMAL_DEFLICKER = {"deflicker": 0.8}

# Source page wording/order; the numeric part of each hint comes from metadata.
SOURCE_FIELDS = (
    ("deband_iterations", "Deband passes", ""),
    ("deband_threshold", "Deband threshold", ""),
    ("deband_radius", "Deband radius", "source px"),
    ("deband_grain", "Deband grain", ""),
    ("deflicker", "Deflicker strength", ""),
    ("deflicker_window", "Deflicker window", "s"),
)

# Key-step settings live in library.db; these are increments, not config ranges.
STEP_SPECS = (
    ("seek_small", "Short seek", "s", 1, 10.0, 1, 600, 0, ("seek_back", "seek_forward")),
    ("seek_big", "Long seek", "s", 1, 60.0, 1, 3600, 0, ("seek_back_big", "seek_forward_big")),
    ("volume", "Volume step", "%", 100, 0.05, 1, 25, 0, ("volume_down", "volume_up")),
    ("offset", "Audio offset step", "ms", 1000, 0.010, 1, 500, 0, ("audio_offset_down", "audio_offset_up")),
    ("offset_big", "Big audio offset step", "ms", 1000, 0.100, 1, 2000, 0,
     ("audio_offset_down_big", "audio_offset_up_big")),
)

# The source page describes these fixed recipes in library wording.
SOURCE_STRENGTH_HELP = "Used by the Custom strength, here and in the Source menu. Light, Normal and Strong are fixed: deband 1 pass / threshold 32 / grain 16, 2 / 48 / 32 (mpv's), 3 / 96 / 48 at radius 24; deflicker 0.5, 0.8 and 1 (window 1 s). More passes and a wider radius cost more GPU per film frame (up to several ms on a UHD file), never per refresh."
