package config

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

//go:generate go run ../../tools/settings -output ../../../docs/settings.md

// Key describes a config spelling. Default is the resolved Go value (strings
// are unquoted); nil means there is no stored value. Range describes numeric
// bounds or string restrictions. Min/Max describe the numeric interval; nil
// means unbounded. Sentinels are additional accepted numbers outside that
// interval. Allowed lists enum choices. Note holds additional constraints,
// including cross-key rules; all constraints must hold. Numeric bounds
// exclude NaN and infinities. The text Range remains for existing readers.
// Source keys are also look and live keys. Legacy keys are read and validated
// but discarded; they cannot be set or saved. The offset family uses a quoted
// device name in place of *, with no per-device override by default.
//
// Validate deliberately keeps its ordered, sometimes multi-key checks: their
// exact messages and first-error order are a compatibility contract. The
// master fixtures and TestKeyRangesAgreeWithValidator check this table against it.
type Key struct {
	Name         string    `json:"name"`
	Kind         string    `json:"kind"`
	Range        string    `json:"range,omitempty"`
	Allowed      []string  `json:"allowed,omitempty"`
	Min          *float64  `json:"min,omitempty"`
	Max          *float64  `json:"max,omitempty"`
	MinInclusive bool      `json:"min_inclusive"`
	MaxInclusive bool      `json:"max_inclusive"`
	Sentinels    []float64 `json:"sentinels,omitempty"`
	Note         string    `json:"note,omitempty"`
	Default      any       `json:"default"`
	User         bool      `json:"user"`
	Look         bool      `json:"look"`
	Source       bool      `json:"source"`
	Live         bool      `json:"live"`
	Legacy       bool      `json:"legacy,omitempty"`
	Description  string    `json:"description"`
}

type keyEntry struct {
	Key
	get                       func(Config) any
	namedValues               func(Config, map[string]any)
	readFamily                func(*Config, string, string) (bool, error)
	set                       func(*Config, string) error
	defaults                  func(*Config)
	sourceOrder, ignoredOrder int
}

// Classes carry the two independent historical list orders explicitly.
type keyClass struct {
	user, live, clampAtDefault bool
	sourceOrder, ignoredOrder  int
}

var (
	look = keyClass{}
	live = keyClass{live: true}
	user = keyClass{user: true}
)

func (c keyClass) source(n int) keyClass  { c.sourceOrder = n; return c }
func (c keyClass) ignored(n int) keyClass { c.ignoredOrder = n; return c }
func (c keyClass) clamped() keyClass      { c.clampAtDefault = true; return c }

// key ties the field, default and parser together without reflection. All
// conversions use the original strconv calls, including their error text.
func key[T bool | int | float64 | string](name string, field func(*Config) *T, def T, class keyClass, limits, allowed, description string) keyEntry {
	e := keyEntry{Key: Key{Name: name, Default: def, Range: limits, User: class.user,
		Look: !class.user, Live: class.live, Description: description},
		sourceOrder: class.sourceOrder, ignoredOrder: class.ignoredOrder}
	e.Source = e.sourceOrder != 0
	switch any(def).(type) {
	case bool:
		e.Kind = "bool"
	case int:
		e.Kind = "int"
	case float64:
		e.Kind = "float"
	case string:
		e.Kind = "string"
	}
	if allowed != "" {
		e.Kind = "enum"
		e.Allowed = strings.Split(allowed, "|")
	}
	e.get = func(c Config) any { return *field(&c) }
	e.defaults = func(c *Config) { *field(c) = def }
	e.set = func(c *Config, text string) (err error) {
		// Assign even on conversion failure: Read returns this partial Config.
		switch p := any(field(c)).(type) {
		case *bool:
			*p, err = strconv.ParseBool(text)
		case *int:
			*p, err = strconv.Atoi(text)
		case *float64:
			*p, err = strconv.ParseFloat(text, 64)
			if class.clampAtDefault && err == nil && *p > any(def).(float64) {
				*p = any(def).(float64)
			}
		case *string:
			*p, err = strconv.Unquote(text)
		}
		return err
	}
	return e
}

// Bounds annotate the schema only; the ordered validators stay independent.
func (e keyEntry) minimum(value float64, inclusive bool) keyEntry {
	e.Min, e.MinInclusive = &value, inclusive
	return e
}

func (e keyEntry) maximum(value float64, inclusive bool) keyEntry {
	e.Max, e.MaxInclusive = &value, inclusive
	return e
}

func (e keyEntry) sentinels(values ...float64) keyEntry {
	e.Sentinels = values
	return e
}

func (e keyEntry) note(text string) keyEntry {
	e.Note = text
	return e
}

func legacyBool(name string) keyEntry {
	return keyEntry{Key: Key{Name: name, Kind: "bool", Legacy: true,
		Description: "Removed bring-up gate; the boolean is checked then discarded."},
		set: func(_ *Config, text string) error { _, err := strconv.ParseBool(text); return err }}
}

// deviceOffsetKey describes the dotted family, including its different map
// access and quoted-name parser. Invalid numbers still assign their partial
// value before returning an error, just as the original Read did.
func deviceOffsetKey() keyEntry {
	const prefix = "audio_device_offset."
	return keyEntry{
		Key: Key{Name: prefix + "*", Kind: "device-offset", Range: "[-10,10]; nonempty device name without NUL", User: true,
			Description: "Per-device acoustic latency offset in seconds; device names are quoted."},
		namedValues: func(c Config, values map[string]any) {
			for device, value := range c.AudioDeviceOffsets {
				values[prefix+strconv.Quote(device)] = value
			}
		},
		readFamily: func(c *Config, name, text string) (bool, error) {
			suffix, ok := strings.CutPrefix(name, prefix)
			if !ok {
				return false, nil
			}
			device, err := strconv.Unquote(suffix)
			if err != nil {
				return true, err
			}
			value, err := strconv.ParseFloat(text, 64)
			if c.AudioDeviceOffsets == nil {
				c.AudioDeviceOffsets = make(map[string]float64)
			}
			c.AudioDeviceOffsets[device] = value
			return true, err
		},
	}.minimum(-10, true).maximum(10, true).note("Device names must be nonempty and contain no NUL.")
}

// Order preserves LiveKeys and UserKeys as reported by config get. Source
// and ignored ranks preserve those lists' independent historical order.
var keyTable = []keyEntry{
	key("pacing", func(c *Config) *string { return &c.Pacing }, "off", user, "off|compositor", "off|compositor", "Experimental compositor-aware GPU scheduling; restart required. Off preserves ordinary scheduling."),
	key("white_nits", func(c *Config) *float64 { return &c.WhiteNits }, float64(120), live,
		"(0,+inf); finite", "", "Average picture white in nits; the brightness budget lowers it to fit the panel.").minimum(0, false),
	key("gain", func(c *Config) *float64 { return &c.Gain }, float64(1), live,
		"(0,1]", "", "Beam brightness versus motion blur (Blur Busters GAIN_VS_BLUR).").minimum(0, false).maximum(1, true),
	key("phosphor_decay", func(c *Config) *float64 { return &c.PhosphorDecay }, float64(0), live,
		"[0,0.5]", "", "Phosphor-like fade after each flash, measured in refreshes; default SD/WEGA shaders use 0.25; other presets differ.").minimum(0, true).maximum(0.5, true),
	key("flash_balance", func(c *Config) *float64 { return &c.FlashBalance }, float64(0), live,
		"[0,1]", "", "Experimental flash timing shared by a pixel's three colour channels to reduce per-channel timing differences on moving saturated colours; its display effect remains unjudged; 0 keeps upstream timing, and no preset enables it.").minimum(0, true).maximum(1, true),
	key("black_lift", func(c *Config) *float64 { return &c.BlackLift }, float64(0), live,
		"[0,5]", "", "Steady light added inside the picture in nits, like CRT glass; the default shaders use 0.2.").minimum(0, true).maximum(5, true),
	key("min_flash", func(c *Config) *float64 { return &c.MinFlash }, float64(0), live,
		"[0,8]", "", "Experimental minimum beam flash length in refreshes.").minimum(0, true).maximum(8, true),
	key("seam_soften", func(c *Config) *float64 { return &c.SeamSoften }, float64(0), live,
		"[0,1]", "", "Experimental ramp at the hand-off between refreshes.").minimum(0, true).maximum(1, true),
	key("fph_slew", func(c *Config) *float64 { return &c.FPHSlew }, float64(0.001), live,
		"[0,0.1]", "", "Seam movement at whole-number refresh ratios, such as a 120 Hz tube on a 240 Hz panel.").minimum(0, true).maximum(0.1, true),
	key("crt_hz", func(c *Config) *float64 { return &c.CRTHz }, float64(0), live,
		"[0,1000]", "", "Tube rate in Hz; 0 selects 96 for film, 100 for 25p, 120 for 30p, the source rate above 30 fps, or 60 for true variable frame rate.").minimum(0, true).maximum(1000, true),
	key("pulldown", func(c *Config) *bool { return &c.Pulldown }, false, live,
		"", "", "Run the tube at exactly crt_hz when it is positive, giving source frames uneven passes like NTSC 3:2."),
	key("mask", func(c *Config) *bool { return &c.Mask }, true, live,
		"", "", "Enable the aperture-grille mask."),
	key("mask_size", func(c *Config) *float64 { return &c.MaskSize }, float64(2), live,
		"[1,8]", "", "Grille stripe width in panel pixels; a pair spans twice this width.").minimum(1, true).maximum(8, true),
	key("mask_strength", func(c *Config) *float64 { return &c.MaskStrength }, float64(.7), live,
		"[0,1]", "", "Stripe darkness; white transmits 1 - mask_strength/2 of its light.").minimum(0, true).maximum(1, true),
	key("beam_sigma", func(c *Config) *float64 { return &c.BeamSigma }, float64(.32), live,
		"(0,0.5]; beam_bloom < beam_sigma - 0.05", "", "Scanline beam width for white, measured in tube lines.").minimum(0, false).maximum(0.5, true).note("beam_bloom < beam_sigma - 0.05."),
	key("beam_bloom", func(c *Config) *float64 { return &c.BeamBloom }, float64(0), live,
		"[0,beam_sigma - 0.05)", "", "Narrow dark lines to beam_sigma - beam_bloom so bright lines appear wider.").minimum(0, true).note("beam_bloom < beam_sigma - 0.05."),
	key("beam_h_sigma", func(c *Config) *float64 { return &c.BeamHSigma }, float64(BeamHSigmaAuto), live,
		"-1 or [0,2]", "", "Horizontal beam width in source pixels; -1 selects a round spot that follows beam_bloom, 0 is sharp, about 0.4 resembles an NTSC DVD, and about 0.6 a cheaper TV.").minimum(0, true).maximum(2, true).sentinels(-1),
	key("scanlines", func(c *Config) *bool { return &c.Scanlines }, true, live,
		"", "", "Draw scanlines when the tube has at most 576 lines."),
	key("tube_lines", func(c *Config) *int { return &c.TubeLines }, 0, live,
		"[0,16384]", "", "Tube line count; 0 uses the file height, while 480 suits DVD upscales.").minimum(0, true).maximum(16384, true),
	key("tube_samples", func(c *Config) *int { return &c.TubeSamples }, TubeSamplesAuto, live,
		"-1 or 0 or [16,16384]", "", "Samples per tube line with scanlines; -1 selects 720 (Rec. 601's SD master), and 0 uses the panel width for full source detail.").minimum(16, true).maximum(16384, true).sentinels(-1, 0),
	key("scanline_fit", func(c *Config) *string { return &c.ScanlineFit }, "integer", live,
		"", "integer|fill|overscan", "Fit tube lines evenly with possible borders (integer), fill with fractional lines (fill), or crop the edges (overscan)."),
	key("mask_type", func(c *Config) *string { return &c.MaskType }, "mg", live,
		"", "mg|rgb|slot|dot", "Select magenta/green stripes (mg), a true RGB grille (rgb), slots (slot), or dots (dot)."),
	key("mask_stripe", func(c *Config) *int { return &c.MaskStripe }, 0, live,
		"[0,8]", "", "RGB, slot or dot stripe width in panel pixels; 0 selects a triad of twice mask_size, at least 2 pixels.").minimum(0, true).maximum(8, true),
	key("mask_cell", func(c *Config) *int { return &c.MaskCell }, 0, live,
		"0 or [2,32]", "", "Slot or dot cell height in rows; 0 selects it automatically.").minimum(2, true).maximum(32, true).sentinels(0),
	key("mask_cut", func(c *Config) *float64 { return &c.MaskCut }, float64(-1), live,
		"-1 or [0,2]", "", "Mask strength in dark areas; -1 uses mask_strength.").minimum(0, true).maximum(2, true).sentinels(-1),
	key("diffusion", func(c *Config) *float64 { return &c.Diffusion }, float64(0), live,
		"[0,0.5]", "", "Share of light spread into the near glow. Zero turns diffusion off.").minimum(0, true).maximum(0.5, true),
	key("halation", func(c *Config) *float64 { return &c.Halation }, float64(0), live,
		"[0,0.3]", "", "Glow as a fraction of picture white, reserved within the brightness ceiling.").minimum(0, true).maximum(0.3, true),
	key("halation_radius", func(c *Config) *float64 { return &c.HalationRadius }, float64(.05), live,
		"[0.005,0.25]", "", "The Gaussian sigma, ring radius or disc edge as a fraction of picture height. The glass kernel uses glass_thickness_mm instead.").minimum(0.005, true).maximum(0.25, true),
	key("halation_shape", func(c *Config) *float64 { return &c.HalationShape }, float64(.5), live,
		"[0,1]", "", "Glow coverage from highlights only (0) to mid-tones too (1).").minimum(0, true).maximum(1, true),
	key("halation_strobe", func(c *Config) *bool { return &c.HalationStrobe }, true, live,
		"", "", "Flash and decay the glow with the beam; false gives steady glow with the same average, and the higher flash peak is reserved within the ceiling."),
	key("halation_kernel", func(c *Config) *string { return &c.HalationKernel }, "gauss", live,
		"", "gauss|ring|disc|glass", "Select a Gaussian blob (gauss), a ring with near haze (ring), a soft-edged uniform disc (disc), or a ring shaped by faceplate thickness (glass)."),
	key("halation_spill", func(c *Config) *bool { return &c.HalationSpill }, true, live,
		"", "", "Keep only light spilling outside bright areas, max(halo - own level, 0), to avoid a veil over large bright areas."),
	key("halation_mask", func(c *Config) *float64 { return &c.HalationMask }, float64(.4), live,
		"[0,1]", "", "Grille carried by the halo, from unmasked (0) to masked like the picture (1); this energy-preserving mix matches guest's hmask1.").minimum(0, true).maximum(1, true),
	key("tube_primaries", func(c *Config) *string { return &c.TubePrimaries }, "off", live,
		"", "off|source|rec709|smpte-c|ebu|p22|trinitron", "Select the tube phosphor colours, follow the source, or disable the conversion with off."),
	key("tube_white_k", func(c *Config) *float64 { return &c.TubeWhiteK }, float64(6500), live,
		"[5000,12000]", "", "Tube white temperature in kelvin; 6500 is D65, while 9300 is bluish and lowers white.").minimum(5000, true).maximum(12000, true),
	key("tube_gamma", func(c *Config) *float64 { return &c.TubeGamma }, float64(2.4), live,
		"[1.8,3]", "", "Tube decode gamma when tube_primaries is enabled.").minimum(1.8, true).maximum(3, true),
	key("video_link", func(c *Config) *string { return &c.VideoLink }, "rgb", live,
		"", "rgb|svideo|composite", "Select RGB, S-video with softer chroma and clean luma, or composite with softer luma and wider chroma bleed; composite adds no dot crawl."),
	key("damper_wires", func(c *Config) *int { return &c.DamperWires }, 0, live,
		"[0,2]", "", "Draw no damper wire (0), one in the middle for tubes under about 25 inches (1), or two at one-third and two-thirds of tube height (2).").minimum(0, true).maximum(2, true),
	key("damper_strength", func(c *Config) *float64 { return &c.DamperStrength }, float64(.3), live,
		"[0,1]", "", "Light blocked at the centre of each damper wire, which is about 1.2 panel pixels wide at 4K.").minimum(0, true).maximum(1, true),
	key("svm", func(c *Config) *float64 { return &c.SVM }, float64(0), live,
		"[0,1]", "", "Scan velocity modulation strength; 0 disables it, and the WEGA shaders use 0.3.").minimum(0, true).maximum(1, true),
	key("svm_width", func(c *Config) *int { return &c.SVMWidth }, 2, live,
		"[1,4]", "", "Edge detector reach in tube samples.").minimum(1, true).maximum(4, true),
	key("deflicker", func(c *Config) *float64 { return &c.Deflicker }, float64(0), live.source(6),
		"[0,1]", "", "Film-scan flicker cancellation strength, from disabled (0) to full cancellation (1).").minimum(0, true).maximum(1, true),
	key("deflicker_window", func(c *Config) *float64 { return &c.DeflickerWindow }, float64(.5), live.source(7),
		"[0.1,2]", "", "Flicker smoothing time in seconds.").minimum(0.1, true).maximum(2, true),
	key("deband", func(c *Config) *bool { return &c.Deband }, false, live.source(1),
		"", "", "Enable debanding to smooth banding and blocking in the source."),
	key("deband_iterations", func(c *Config) *int { return &c.DebandIterations }, 2, live.source(2),
		"[1,4]", "", "Debanding passes (mpv deband-iterations); mpv defaults to 1, and each pass costs more than the last.").minimum(1, true).maximum(4, true),
	key("deband_threshold", func(c *Config) *float64 { return &c.DebandThreshold }, float64(48), live.source(3),
		"[0,256]", "", "Debanding threshold (mpv deband-threshold); higher values smooth more and can remove faint detail.").minimum(0, true).maximum(256, true),
	key("deband_radius", func(c *Config) *float64 { return &c.DebandRadius }, float64(16), live.source(4),
		"[1,64]", "", "Debanding reach in source pixels (mpv deband-range); wider reaches cost more.").minimum(1, true).maximum(64, true),
	key("deband_grain", func(c *Config) *float64 { return &c.DebandGrain }, float64(32), live.source(5),
		"[0,128]", "", "Debanding grain added afresh each source frame (mpv deband-grain); 32 is libplacebo's mild 3.9.").minimum(0, true).maximum(128, true),
	key("gpu_priority", func(c *Config) *string { return &c.GPUPriority }, "default", user,
		"", "default|high|realtime", "Experimental GPU queue priority; high/realtime need CAP_SYS_NICE and driver support, otherwise playback falls back to default. Applies at the next player start."),
	key("output", func(c *Config) *string { return &c.Output }, "", user,
		"no NUL", "", "Exact output name; beamplay probe --no-gpu lists the names.").note("The name must contain no NUL."),
	key("audio_offset_seconds", func(c *Config) *float64 { return &c.AudioOffsetSeconds }, float64(0), user.ignored(2),
		"[-10,10]", "", "Acoustic latency offset in seconds.").minimum(-10, true).maximum(10, true),
	deviceOffsetKey(),
	key("audio_lang", func(c *Config) *string { return &c.AudioLang }, "jpn,ja", user,
		"at most 64 bytes; no NUL, newline or double quote", "", "Preferred audio languages in order, separated by commas; fall back to the default track.").note("At most 64 bytes; no NUL, newline or double quote."),
	key("audio_drift_correction", func(c *Config) *bool { return &c.AudioDriftCorrection }, true, user.ignored(4),
		"", "", "Slowly correct audio device versus panel clock drift during free-run playback."),
	key("subtitle_style", func(c *Config) *string { return &c.SubtitleStyle }, "file", user,
		"", "file|fansub90s", "Use file styling or pale yellow 1990s fansub dialogue; applies at the next player start."),
	key("subtitle_font", func(c *Config) *string { return &c.SubtitleFont }, "Cantarell,DejaVu Sans,sans-serif", user,
		"nonempty family list; at most 256 bytes; no NUL or newlines", "", "Ordered system font families for fansub90s, with a generic sans fallback; applies at the next player start.").note("At most 256 bytes; no NUL, carriage return or newline; the list must contain a character other than space, comma or tab."),
	key("volume", func(c *Config) *float64 { return &c.Volume }, float64(MaxVolume), user.clamped().ignored(3),
		"[0,1]; larger values clamp on read", "", "Audio gain; 1 is unity and the maximum, and larger values are clamped to 1 when read.").minimum(0, true).maximum(1, true).note("Values above 1 clamp to 1 on read; Validate accepts only the interval."),
	key("width", func(c *Config) *int { return &c.Width }, 3840, user,
		"[1,16384]", "", "Window width in logical pixels; ignored in fullscreen.").minimum(1, true).maximum(16384, true),
	key("height", func(c *Config) *int { return &c.Height }, 2160, user,
		"[1,16384]", "", "Window height in logical pixels; ignored in fullscreen.").minimum(1, true).maximum(16384, true),
	key("fullscreen", func(c *Config) *bool { return &c.Fullscreen }, false, user,
		"", "", "Use borderless fullscreen on the output, ignoring width and height."),
	key("reference_nits", func(c *Config) *float64 { return &c.ReferenceNits }, float64(0), user,
		"[0,+inf); finite", "", "Override the SDR reference reported by the live probe; 0 uses the probe.").minimum(0, true),
	key("peak_nits", func(c *Config) *float64 { return &c.PeakNits }, float64(0), user,
		"[0,+inf); finite", "", "Override the peak nits reported by the live probe; 0 uses the probe.").minimum(0, true),
	key("nominal_hz", func(c *Config) *float64 { return &c.NominalHz }, float64(0), user,
		"[0,+inf); finite", "", "Override the refresh rate reported by the live probe; 0 uses the probe.").minimum(0, true),
	key("present_queue", func(c *Config) *int { return &c.PresentQueue }, 3, user,
		"[1,6]", "", "Maximum frames waiting to be shown. Try 1 or 2 for lower latency in direct mode. The default is 3 in both modes.").minimum(1, true).maximum(6, true),
	key("color_profile", func(c *Config) *string { return &c.ColorProfile }, "auto", look,
		"", "auto|ntsc|pal|bt709", "Source colour profile; changing it needs a restart."),
	key("beam", func(c *Config) *bool { return &c.Beam }, false, look.ignored(1),
		"", "", "Enable the beam in the file; launch always forces it off, and it cannot be set or saved on."),
	// Calibration test T1 (a grid of raw PQ luminance steps): raw PQ270
	// matches desktop white on the native HDR10 path; relative encoding
	// remains an explicit alternative.
	key("pq_mapping", func(c *Config) *string { return &c.PQMapping }, "absolute", look,
		"", "relative|absolute", "Select absolute or relative PQ mapping; absolute PQ at 270 nits matched desktop white on the test machine."),
	key("gamut", func(c *Config) *string { return &c.Gamut }, "accurate", look,
		"", "accurate", "Use the accurate gamut mapping, the only implemented choice."),
	legacyBool("first_launch_complete"),
	legacyBool("safe"),
	key("diffusion_radius", func(c *Config) *float64 { return &c.DiffusionRadius }, float64(0), live,
		"0 or [0.001,0.008]", "", "Near glow blur width as a fraction of tube picture height. Zero keeps the original 0.8 percent blur.").minimum(.001, true).maximum(.008, true).sentinels(0),
	key("spot_skirt", func(c *Config) *float64 { return &c.SpotSkirt }, float64(0), live,
		"[0,0.1]", "", "Share of spot light spread within a few panel pixels. Zero turns the skirt off.").minimum(0, true).maximum(.1, true),
	key("glass_thickness_mm", func(c *Config) *float64 { return &c.GlassThicknessMM }, float64(13), live,
		"[1,40]", "", "Simulated faceplate thickness in millimetres when halation_kernel is glass.").minimum(1, true).maximum(40, true),
	key("glass_panel_width_mm", func(c *Config) *float64 { return &c.GlassPanelWidthMM }, float64(597), live,
		"[200,3000]", "", "Active screen width in millimetres for the glass halo's physical scale.").minimum(200, true).maximum(3000, true),
	key("emitter_layout", func(c *Config) *bool { return &c.EmitterLayout }, false, live,
		"", "", "Experimental QD-OLED emitter offsets, applied when the look draws scanlines.").
		note("Uses the six emitter offset settings. Calibrate them for your display."),
	emitterOffsetKey("emitter_r_x", "Red horizontal", func(c *Config) *float64 { return &c.EmitterX[0] }),
	emitterOffsetKey("emitter_g_x", "Green horizontal", func(c *Config) *float64 { return &c.EmitterX[1] }),
	emitterOffsetKey("emitter_b_x", "Blue horizontal", func(c *Config) *float64 { return &c.EmitterX[2] }),
	emitterOffsetKey("emitter_r_y", "Red vertical", func(c *Config) *float64 { return &c.EmitterY[0] }),
	emitterOffsetKey("emitter_g_y", "Green vertical", func(c *Config) *float64 { return &c.EmitterY[1] }),
	emitterOffsetKey("emitter_b_y", "Blue vertical", func(c *Config) *float64 { return &c.EmitterY[2] }),
}

func emitterOffsetKey(name, label string, field func(*Config) *float64) keyEntry {
	return key(name, field, 0, live, "[-0.5,0.5]", "", label+" emitter position from the pixel centre, in panel pixels.").
		minimum(-0.5, true).maximum(0.5, true)
}

var keysByName = func() map[string]*keyEntry {
	out := make(map[string]*keyEntry, len(keyTable))
	for i := range keyTable {
		out[keyTable[i].Name] = &keyTable[i]
	}
	return out
}()

// Keys returns an independent copy of the public table, in stable order.
// It reads no config file and needs no display or device probing.
func Keys() []Key {
	out := make([]Key, 0, len(keyTable))
	for _, e := range keyTable {
		k := e.Key
		k.Allowed = append([]string(nil), k.Allowed...)
		k.Sentinels = append([]float64(nil), k.Sentinels...)
		if k.Min != nil {
			value := *k.Min
			k.Min = &value
		}
		if k.Max != nil {
			value := *k.Max
			k.Max = &value
		}
		out = append(out, k)
	}
	return out
}

func keyList(class string) []string {
	var entries []keyEntry
	for _, e := range keyTable {
		if class == "live" && e.Live || class == "user" && e.User ||
			class == "source" && e.Source || class == "ignored" && e.ignoredOrder != 0 {
			entries = append(entries, e)
		}
	}
	if class == "source" {
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].sourceOrder < entries[j].sourceOrder })
	}
	if class == "ignored" {
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].ignoredOrder < entries[j].ignoredOrder })
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}

// readKey returns false only for unknown or retired keys. Family parsing
// preserves the old partial-map assignment on an invalid numeric value.
func readKey(c *Config, name, text string) (bool, error) {
	if e, ok := keysByName[name]; ok && e.set != nil {
		return true, e.set(c, text)
	}
	for _, e := range keyTable {
		if e.readFamily != nil {
			if known, err := e.readFamily(c, name, text); known {
				return true, err
			}
		}
	}
	// These measured signal-stage values have never been settings.
	if name == "mask_transmission" || name == "scanline_transmission" {
		return true, fmt.Errorf("%s is measured from the signal stage, not configurable", name)
	}
	return false, nil
}

// WithLiveValue validates one typed edit against the complete current look.
// It preserves run-only fields and never writes a preset or config file.
func (c Config) WithLiveValue(name string, value any) (Config, error) {
	e := keysByName[name]
	if e == nil || !e.Live {
		return c, fmt.Errorf("%s cannot change during playback", name)
	}
	text, err := FormatValue(name, value)
	if err != nil {
		return c, err
	}
	next := c
	if err = e.set(&next, text); err != nil {
		return c, err
	}
	if err = next.Validate(); err != nil {
		return c, err
	}
	return next, nil
}
