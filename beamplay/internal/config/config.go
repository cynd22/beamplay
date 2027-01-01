// Package config reads the deliberately small v1 TOML subset without a module dependency.
package config

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"
)

type Config struct {
	// GPUPriority changes Vulkan queue priority at startup; default preserves
	// normal device creation. High/realtime are experiments, with fallback.
	GPUPriority        string
	Output             string
	Pacing             string
	AudioOffsetSeconds float64
	AudioDeviceOffsets map[string]float64
	TubeLines          int
	// TubeSamples is the samples per tube line of the scanline picture (the
	// SD master's horizontal sample count): TubeSamplesAuto (default) = 720
	// (Rec. 601) whenever scanlines are drawn, 0 = the panel's pixels across
	// the picture (full source detail), else that many (16-16384).
	TubeSamples  int
	ColorProfile string
	// AudioDriftCorrection (audio_drift_correction, default on) lets
	// free-run audio bend its rate by at most ±200 ppm, slowly, to cancel
	// the drift between the sound device's clock and the panel's (see
	// internal/audio/drift.go). Off plays at the bare planned speed.
	AudioDriftCorrection bool
	// AudioLang is a comma-separated audio language preference (ISO 639),
	// e.g. \"jpn,ja\"; the file's default track when nothing matches.
	AudioLang string
	// SubtitleStyle and SubtitleFont are user preferences, kept across looks.
	SubtitleStyle, SubtitleFont string
	// ScanlineFit is integer (whole rows per line, may border), fill
	// (fractional rows, fills the screen) or overscan (whole rows, edges cropped).
	ScanlineFit     string
	WhiteNits, Gain float64
	// CRTHz is the planner's target CRT rate; 0 keeps the per-rate default
	// (96 for film). The planner snaps to the nearest exact cadence.
	CRTHz float64
	// FPHSlew nudges whole-number fph (2 -> 2.001) so the band seam rolls
	// instead of sitting on fixed rows. Upstream uses it for LCD inversion.
	// 0 disables.
	FPHSlew float64
	// SeamSoften ramps refresh-window edges over this many refreshes (0 =
	// upstream's hard edge) to widen the band where rows hand off.
	SeamSoften float64
	// MinFlash is the shortest beam flash in refreshes (0 = upstream pulse);
	// dim pixels glow longer and fainter, widening their seam hand-off.
	MinFlash float64
	// PhosphorDecay (refreshes, 0-0.5) fades each flash out exponentially;
	// BlackLift (nits, 0-5) adds steady light like CRT glass. 0 = off.
	PhosphorDecay, BlackLift float64
	// FlashBalance (0-1) moves each colour channel's flash toward the timing
	// of the pixel's brightest channel: 0 = upstream's per-channel flash
	// lengths, 1 = the three channels flash together (no colour fringe on
	// moving saturated colours).
	FlashBalance                       float64
	ReferenceNits, PeakNits, NominalHz float64
	Width, Height                      int
	Beam, Scanlines, Mask              bool
	// MaskSize is the aperture-grille stripe width in panel pixels (the
	// magenta/green pair repeats every 2 x MaskSize); MaskStrength 0-1 is
	// how dark the stripes go (0.7 default; white transmits 1 - strength/2).
	MaskSize, MaskStrength float64
	// BeamSigma is the scanline beam width for white, in lines (0.32 default,
	// up to 0.5). BeamBloom > 0 narrows dark lines to BeamSigma - BeamBloom,
	// so bright lines swell and dark ones show gaps: brightness-dependent
	// scanline bloom.
	// BeamHSigma controls horizontal video softness in source pixels
	// (0 = sharp; ~0.4 NTSC DVD, ~0.6 a cheaper TV), or
	// BeamHSigmaAuto (the default): a round spot, as wide horizontally on
	// screen as the beam is tall at every brightness (beam_sigma x the line
	// pitch for white, narrowing with beam_bloom like the vertical spot).
	BeamSigma, BeamBloom, BeamHSigma float64
	// Pulldown runs the CRT at exactly CRTHz with real-time playback and
	// frames changing between beam passes by timestamp (uneven passes per
	// frame, like NTSC 3:2 pulldown) instead of a whole-passes cadence.
	Pulldown bool
	// CRT look (reviews/crt-shader-design-2026-11.md items 3-6). Every key
	// is optional; the defaults are the look before these existed.
	//
	// MaskType is mg (magenta/green, default), rgb (true RGB aperture
	// grille), slot or dot. MaskStripe is the RGB family's stripe width in
	// pixels (0 = auto: triad = 2 x mask_size, min 2 px); MaskCell the slot
	// or dot cell height (0 = auto). MaskCut is the mask strength in the
	// darks (-1 = same as mask_strength; the budget uses mask_strength).
	MaskType             string
	MaskStripe, MaskCell int
	MaskCut              float64
	// Diffusion (0-0.5) mixes the field with its own small blur (glass
	// refraction; energy-preserving). Halation (0-0.3) adds a wide steady
	// glow of up to Halation x white nits, reserved under the ceiling;
	// HalationRadius is its size as a fraction of picture height (the
	// Gaussian's sigma, the ring's radius, the disc's edge) and
	// HalationShape 0-1 how much mid-tones glow (0 = highlights only).
	Diffusion, Halation, HalationRadius, HalationShape float64
	// DiffusionRadius is the blur width as a share of tube height. Zero
	// keeps the original blur. SpotSkirt is the share of spot light spread
	// across a few panel pixels.
	DiffusionRadius, SpotSkirt float64
	// HalationSpill (default on) keeps only the light that spills outside
	// bright areas, max(halo - own level, 0) per channel: a flat bright area
	// gets no veil over itself, only its surroundings glow. HalationMask 0-1
	// is how much of the grille the halo carries (0 unmasked, 1 masked like
	// the picture; energy-preserving, so its peak is reserved).
	HalationSpill bool
	HalationMask  float64
	// HalationStrobe (default on for smoother pans) emits the
	// halo with the beam (it flashes and decays like the light it scatters)
	// instead of steady; the budget reserves its peak.
	// HalationKernel is gauss (a blob), ring (the faceplate's internal-
	// reflection annulus at halation_radius plus a little near haze), disc
	// (plain glass: a near-uniform disc of radius halation_radius), or glass
	// (a first-reflection ring scaled from the thickness and screen width).
	HalationStrobe bool
	HalationKernel string
	// Physical dimensions used by the glass kernel. Screen width excludes the bezel.
	GlassThicknessMM, GlassPanelWidthMM float64
	// TubePrimaries off (default), source, rec709, smpte-c, ebu, p22 or
	// trinitron: the signal drives these phosphors, with white TubeWhiteK
	// (kelvin; 6500 = D65) and decode gamma TubeGamma.
	TubePrimaries         string
	TubeWhiteK, TubeGamma float64
	// VideoLink rgb (default), svideo (band-limited chroma) or composite
	// (also softer luma and wider chroma bleed; no dot crawl).
	VideoLink string
	// DamperWires (0, 1 or 2) draws the aperture grille's horizontal damper
	// wires as thin dark lines across the tube: two at 1/3 and 2/3 of its
	// height (tubes of ~25" and up), one in the middle (smaller tubes).
	// They are part of the mask (mask on only), so they block a share of
	// the emitted light, DamperStrength (0-1) at the wire's centre, and are
	// invisible on black. look.DamperSigma is their width.
	DamperWires    int
	DamperStrength float64
	// SVM (scan velocity modulation, 0-1, 0 = off) redistributes each
	// line's light toward the bright side of luminance edges (punchier
	// edges, a thin dark undershoot and bright overshoot) without adding
	// any; SVMWidth is the edge detector's reach in tube samples (1-4).
	// It runs in the horizontal beam pre-pass, so it needs scanlines and a
	// horizontal spot (beam_h_sigma auto or > 0).
	SVM      float64
	SVMWidth int
	// Deflicker (0-1, 0 = off) evens out film-scan exposure flicker: fast
	// whole-frame brightness swings of a few percent from the scan, not the
	// scene (look.Deflicker). 1 cancels them fully; cuts and fades pass.
	// DeflickerWindow (0.1-2 s) is the smoothing time for slower swings
	// (faster ones are evened out, slower followed); frame-to-frame flicker
	// always goes and changes above ~4 % always pass.
	Deflicker, DeflickerWindow float64
	// Deband (off by default and in every preset) smooths banding and
	// compression blocking in flat areas (dark skies) with libplacebo's
	// deband, mpv's algorithm, per source frame in the file's own encoding,
	// before every look pass; subtitles are drawn after it. The other keys
	// are on mpv's scales (deband-iterations/-threshold/-range/-grain):
	// DebandIterations 1-4, DebandThreshold 0-256 (mpv default 48),
	// DebandRadius 1-64 (16), DebandGrain 0-128 (mpv default 32 = libplacebo 4).
	Deband                                     bool
	DebandIterations                           int
	DebandThreshold, DebandRadius, DebandGrain float64
	// Fullscreen opens borderless fullscreen on the output at native pixels;
	// width/height are then ignored.
	Fullscreen bool
	// PresentQueue is frames in flight (1-6): more = more slack against
	// compositor jitter, +1 refresh latency each.
	PresentQueue     int
	PQMapping, Gamut string
	// Volume is the audio gain, 0-1 (1 = unity, the SDL default, and the cap).
	Volume float64
	// Diag holds per-run test switches (flags only; never loaded or saved).
	Diag Diag
	// EmitterLayout enables the per-colour sample positions in EmitterX and
	// EmitterY, in panel pixels from the pixel centre, in red/green/blue order.
	EmitterLayout      bool
	EmitterX, EmitterY [3]float64
}

// Diag is the frame-drop test suite's switches. Defaults are normal playback.
type Diag struct {
	AutoBeam       bool          // turn the beam on as soon as timing allows
	AutoBeamOnce   bool          // with AutoBeam: only the first time; after the beam goes off by itself, B is the viewer's (ab, compare)
	QuitAfter      time.Duration // quit this long after playback starts; 0 = never
	OutputWatch    time.Duration // kscreen-doctor output check interval; 0 = off
	DRMProbe       bool          // DRM vblank sequence probe + connector audit
	CountClamps    bool          // per-pixel clamp counter in the beam shader
	RenderPriority int           // render thread: 0 normal, 1 high (nice), 2 realtime
	GPUTime        bool          // read the beam pass GPU timer each refresh
	OSDWithClient  bool          // keep the player's OSD while a control client is connected (play --kms: the shell's overlay cannot be seen)
}

// Defaults follow the 2026-11-06 suites: the DRM probe, clamp counter and a
// 1 s kscreen-doctor poll together roughly doubled missed-vblank episodes
// (pooled ~2.5/min vs ~1.1/min), and none of them is needed for playback
// (timestamp phase matched the DRM index on every one of 21,505 presents).
func DefaultDiag() Diag {
	return Diag{OutputWatch: 30 * time.Second, RenderPriority: 2}
}

// TubeSamplesAuto is tube_samples' "auto" (720 per line), its default.
const TubeSamplesAuto = -1

// BeamHSigmaAuto is beam_h_sigma's "auto" (round spot), its default.
const BeamHSigmaAuto = -1

// MaxVolume is the largest audio gain: unity (no boost
// past 100 %). Higher values from a config file, --volume or the control
// socket are clamped to it, never refused.
const MaxVolume = 1.0

// ClampVolume limits a requested gain to 0-MaxVolume; NaN is unity.
func ClampVolume(v float64) float64 {
	if math.IsNaN(v) {
		return 1
	}
	return math.Max(0, math.Min(MaxVolume, v))
}

func Default() Config {
	c := Config{Diag: DefaultDiag()}
	for _, e := range keyTable {
		if e.defaults != nil {
			e.defaults(&c)
		}
	}
	return c
}

// Hardware values have no default: the offline harness requires explicit inputs.
func (c Config) Validate() error {
	if c.Pacing != "off" && c.Pacing != "compositor" {
		return fmt.Errorf("pacing must be off or compositor")
	}
	for name, value := range c.AudioDeviceOffsets {
		if name == "" || strings.ContainsRune(name, 0) || math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 10 {
			return fmt.Errorf("invalid audio device offset")
		}
	}
	if math.IsNaN(c.AudioOffsetSeconds) || math.IsInf(c.AudioOffsetSeconds, 0) || math.Abs(c.AudioOffsetSeconds) > 10 {
		return fmt.Errorf("invalid audio_offset_seconds")
	}
	if strings.ContainsRune(c.Output, 0) {
		return fmt.Errorf("invalid output name")
	}
	if !(c.Volume >= 0 && c.Volume <= MaxVolume) {
		return fmt.Errorf("volume must be between 0 and 1")
	}
	if c.TubeLines < 0 || c.TubeLines > 16384 {
		return fmt.Errorf("invalid tube_lines")
	}
	if c.TubeSamples != TubeSamplesAuto && c.TubeSamples != 0 && (c.TubeSamples < 16 || c.TubeSamples > 16384) {
		return fmt.Errorf("tube_samples must be -1 (auto: 720), 0 (panel width) or 16-16384")
	}
	if len(c.AudioLang) > 64 || strings.ContainsAny(c.AudioLang, "\x00\n\"") {
		return fmt.Errorf("invalid audio_lang")
	}
	if c.GPUPriority != "default" && c.GPUPriority != "high" && c.GPUPriority != "realtime" {
		return fmt.Errorf("gpu_priority must be default, high or realtime")
	}
	if c.SubtitleStyle != "file" && c.SubtitleStyle != "fansub90s" {
		return fmt.Errorf("subtitle_style must be file or fansub90s")
	}
	if len(c.SubtitleFont) > 256 || strings.ContainsAny(c.SubtitleFont, "\x00\r\n") || strings.Trim(c.SubtitleFont, " ,\t") == "" {
		return fmt.Errorf("subtitle_font must be a nonempty family list of at most 256 bytes without NUL or newlines")
	}
	if !(c.MaskSize >= 1 && c.MaskSize <= 8) || !(c.MaskStrength >= 0 && c.MaskStrength <= 1) {
		return fmt.Errorf("mask_size must be 1-8 and mask_strength 0-1")
	}
	if !(c.BeamSigma > 0 && c.BeamSigma <= .5) || !(c.BeamBloom >= 0 && c.BeamBloom < c.BeamSigma-.05) || !(c.BeamHSigma == BeamHSigmaAuto || (c.BeamHSigma >= 0 && c.BeamHSigma <= 2)) {
		return fmt.Errorf("beam_sigma must be 0-0.5, beam_bloom 0 to beam_sigma-0.05, beam_h_sigma -1 (auto) or 0-2")
	}
	if err := c.validateLook(); err != nil {
		return err
	}
	if c.PresentQueue < 1 || c.PresentQueue > 6 {
		return fmt.Errorf("present_queue must be 1-6")
	}
	if c.ScanlineFit != "integer" && c.ScanlineFit != "fill" && c.ScanlineFit != "overscan" {
		return fmt.Errorf("scanline_fit must be integer, fill or overscan")
	}
	if c.ColorProfile != "auto" && c.ColorProfile != "ntsc" && c.ColorProfile != "pal" && c.ColorProfile != "bt709" {
		return fmt.Errorf("invalid color_profile")
	}
	for _, v := range []float64{c.WhiteNits, c.Gain} {
		if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("invalid brightness parameter")
		}
	}
	if c.CRTHz < 0 || math.IsNaN(c.CRTHz) || math.IsInf(c.CRTHz, 0) || c.CRTHz > 1000 {
		return fmt.Errorf("crt_hz must be 0 (auto) or a positive rate up to 1000 Hz")
	}
	if c.PhosphorDecay < 0 || math.IsNaN(c.PhosphorDecay) || c.PhosphorDecay > 0.5 {
		return fmt.Errorf("phosphor_decay must be between 0 and 0.5 refresh")
	}
	if c.FlashBalance < 0 || math.IsNaN(c.FlashBalance) || c.FlashBalance > 1 {
		return fmt.Errorf("flash_balance must be between 0 and 1")
	}
	for _, offsets := range [2][3]float64{c.EmitterX, c.EmitterY} {
		for _, offset := range offsets {
			if !(offset >= -0.5 && offset <= 0.5) {
				return fmt.Errorf("emitter offsets must be between -0.5 and 0.5 panel pixels")
			}
		}
	}
	if c.BlackLift < 0 || math.IsNaN(c.BlackLift) || c.BlackLift > 5 {
		return fmt.Errorf("black_lift must be between 0 and 5 nits")
	}
	if c.MinFlash < 0 || math.IsNaN(c.MinFlash) || c.MinFlash > 8 {
		return fmt.Errorf("min_flash must be between 0 and 8 refreshes")
	}
	if c.SeamSoften < 0 || math.IsNaN(c.SeamSoften) || c.SeamSoften > 1 {
		return fmt.Errorf("seam_soften must be between 0 and 1")
	}
	if c.FPHSlew < 0 || math.IsNaN(c.FPHSlew) || c.FPHSlew > 0.1 {
		return fmt.Errorf("fph_slew must be between 0 and 0.1")
	}
	if c.Gain > 1 {
		return fmt.Errorf("gain must be <=1")
	}
	for _, v := range []float64{c.ReferenceNits, c.PeakNits, c.NominalHz} {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("invalid display override")
		}
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width > 16384 || c.Height > 16384 {
		return fmt.Errorf("invalid output size")
	}
	if c.PQMapping != "relative" && c.PQMapping != "absolute" {
		return fmt.Errorf("pq_mapping must be relative or absolute")
	}
	if c.Gamut != "accurate" {
		return fmt.Errorf("vivid gamut mapping is not implemented")
	}
	return nil
}
func Read(r io.Reader) (Config, error) {
	return read(r, os.Stderr)
}

// Warn about decay once after a successful read, rather than on Validate.
// The optional path names file-backed reads for retired-key warnings;
// text-only parsing omits it so retired keys stay quiet during edits.
func read(r io.Reader, warnings io.Writer, paths ...string) (Config, error) {
	c := Default()
	ignored := map[string]bool{}
	if len(paths) > 0 {
		defer warnRetired(paths[0], ignored)
	}
	s := bufio.NewScanner(r)
	line := 0
	for s.Scan() {
		line++
		text := strings.TrimSpace(withoutComment(s.Text()))
		if text == "" {
			continue
		}
		var parts []string
		if i := unquotedIndex(text, '='); i >= 0 {
			parts = []string{text[:i], text[i+1:]}
		} else {
			if strings.Contains(text, "=") {
				return c, fmt.Errorf("config line %d: invalid syntax", line)
			}
			parts = nil
		}
		if len(parts) != 2 {
			return c, fmt.Errorf("config line %d: expected key = value", line)
		}
		k, v := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		known, e := readKey(&c, k, v)
		if !known {
			if retiredKeys[k] {
				ignored[k] = true
			} else {
				return c, fmt.Errorf("config line %d: unknown key %q", line, k)
			}
		}
		if e != nil {
			return c, fmt.Errorf("config line %d: %w", line, e)
		}
	}
	if e := s.Err(); e != nil {
		return c, e
	}
	if err := c.Validate(); err != nil {
		return c, err
	}
	if c.PhosphorDecay > 0 && (c.MinFlash > 0 || c.SeamSoften > 0) {
		fmt.Fprintln(warnings, "config warning: phosphor_decay overrides min_flash and seam_soften; those settings are ignored while decay is enabled")
	}
	return c, nil
}

// Comments outside quoted strings must not truncate an output name or path.
func withoutComment(s string) string {
	if i := unquotedIndex(s, '#'); i >= 0 {
		return s[:i]
	}
	return s
}

// unquotedIndex finds syntax outside quoted strings, respecting escapes.
func unquotedIndex(s string, target rune) int {
	quoted, escaped := false, false
	for i, ch := range s {
		if escaped {
			escaped = false
			continue
		}
		if quoted && ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			quoted = !quoted
		}
		if ch == target && !quoted {
			return i
		}
	}
	return -1
}

func inRange(v, lo, hi float64) bool { return v >= lo && v <= hi }

// validateLook checks the CRT look keys.
func (c Config) validateLook() error {
	switch c.MaskType {
	case "mg", "rgb", "slot", "dot":
	default:
		return fmt.Errorf("mask_type must be mg, rgb, slot or dot")
	}
	if c.MaskStripe < 0 || c.MaskStripe > 8 || c.MaskCell < 0 || c.MaskCell == 1 || c.MaskCell > 32 {
		return fmt.Errorf("mask_stripe must be 0 (auto) or 1-8 and mask_cell 0 (auto) or 2-32")
	}
	if c.MaskCut != -1 && !inRange(c.MaskCut, 0, 2) {
		return fmt.Errorf("mask_cut must be -1 (= mask_strength) or 0-2")
	}
	if !inRange(c.Diffusion, 0, .5) || !inRange(c.Halation, 0, .3) || !inRange(c.HalationRadius, .005, .25) || !inRange(c.HalationShape, 0, 1) || !inRange(c.HalationMask, 0, 1) {
		return fmt.Errorf("diffusion must be 0-0.5, halation 0-0.3, halation_radius 0.005-0.25, halation_shape 0-1 and halation_mask 0-1")
	}
	if c.DiffusionRadius != 0 && !inRange(c.DiffusionRadius, .001, .008) {
		return fmt.Errorf("diffusion_radius must be 0 (original) or 0.001-0.008")
	}
	if !inRange(c.SpotSkirt, 0, .1) {
		return fmt.Errorf("spot_skirt must be 0-0.1")
	}
	switch c.TubePrimaries {
	case "off", "source", "rec709", "smpte-c", "ebu", "p22", "trinitron":
	default:
		return fmt.Errorf("tube_primaries must be off, source, rec709, smpte-c, ebu, p22 or trinitron")
	}
	if !inRange(c.TubeWhiteK, 5000, 12000) || !inRange(c.TubeGamma, 1.8, 3) {
		return fmt.Errorf("tube_white_k must be 5000-12000 and tube_gamma 1.8-3")
	}
	switch c.HalationKernel {
	case "gauss", "ring", "disc", "glass":
	default:
		return fmt.Errorf("halation_kernel must be gauss, ring, disc or glass")
	}
	if c.VideoLink != "rgb" && c.VideoLink != "svideo" && c.VideoLink != "composite" {
		return fmt.Errorf("video_link must be rgb, svideo or composite")
	}
	if c.DamperWires < 0 || c.DamperWires > 2 || !inRange(c.DamperStrength, 0, 1) {
		return fmt.Errorf("damper_wires must be 0, 1 or 2 and damper_strength 0-1")
	}
	if !inRange(c.SVM, 0, 1) || c.SVMWidth < 1 || c.SVMWidth > 4 {
		return fmt.Errorf("svm must be 0-1 and svm_width 1-4")
	}
	if !inRange(c.Deflicker, 0, 1) || !inRange(c.DeflickerWindow, .1, 2) {
		return fmt.Errorf("deflicker must be 0-1 and deflicker_window 0.1-2")
	}
	if c.DebandIterations < 1 || c.DebandIterations > 4 || !inRange(c.DebandThreshold, 0, 256) || !inRange(c.DebandRadius, 1, 64) || !inRange(c.DebandGrain, 0, 128) {
		return fmt.Errorf("deband_iterations must be 1-4, deband_threshold 0-256, deband_radius 1-64 and deband_grain 0-128")
	}
	if !inRange(c.GlassThicknessMM, 1, 40) || !inRange(c.GlassPanelWidthMM, 200, 3000) {
		return fmt.Errorf("glass_thickness_mm must be 1-40 and glass_panel_width_mm 200-3000")
	}
	return nil
}

// EffectiveMaskCut is the mask strength in the darks: mask_cut, or
// mask_strength when unset (-1).
func (c Config) EffectiveMaskCut() float64 {
	if c.MaskCut < 0 {
		return c.MaskStrength
	}
	return c.MaskCut
}
