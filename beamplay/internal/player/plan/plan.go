// Package plan computes cadence and picture settings from plain metadata and
// config. It has no decoder, GPU, presenter or thread ownership. The player
// adapts upright decoder metadata at the boundary and allocates the results.
package plan

import (
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/look"
	"beamplay/internal/signal"
	"fmt"
	"math"
)

// Rate preserves the metadata numerator and denominator, including its spelling
// in diagnostics. Cadence calculations reduce a copy through clock.New.
type Rate struct{ Num, Den int64 }

func (r Rate) Float64() float64 {
	if r.Den == 0 {
		return 0
	}
	return float64(r.Num) / float64(r.Den)
}
func (r Rate) String() string { return fmt.Sprintf("%d/%d", r.Num, r.Den) }

// Metadata contains only the facts planning reads. Width, Height and SAR are
// already upright (media.Metadata.DisplayGeometry at the player boundary).
type Metadata struct {
	Width, Height  int
	FrameRate, SAR Rate
	RateSet        []Rate
	Color          Color
	Cadence        string
	DecodePath     string
}

// Color carries the source primaries used to choose the tube signal matrix.
type Color struct{ Primaries string }

// Variable is the decoder's timestamp-driven cadence classification.
const Variable = "vfr-pts-driven"

// MaxBlurSigma is the horizontal pre-pass's supported limit, in native texels.
// The player boundary checks it against gpu.MaxBlurSigma.
const MaxBlurSigma = 16

// Glass describes field diffusion and halation, without GPU resources.
type Glass struct {
	Diffusion, DiffusionSigma                                 float64
	Halation                                                  bool
	HalationSigma                                             float64
	HalationRing, HalationDisc, HalationStrobe, HalationSpill bool
	ScanTransmission                                          float64
	HalationGlass                                             *look.GlassHaloKernel
}

// SVM describes the horizontal scan velocity modulation pre-pass.
type SVM struct {
	Strength float32
	Width    int
}

// Deband describes libplacebo's deband in its native parameter units.
type Deband struct {
	Iterations               int
	Threshold, Radius, Grain float32
}

func (b Deband) On() bool { return b.Iterations > 0 }

// Variant is everything per refresh that depends on a variant's preset.
type Variant struct {
	Plan             clock.PlanResult
	FPH              clock.Rational
	Setup            PictureSetup
	ScanTransmission float64
	Message          string
	Info             PlaybackInfo
	// Mask type, geometry and mean white transmission for the light budget.
	// White is the tube white's luminance.
	MaskType                int
	MaskStripe, MaskCell    float32
	MaskTransmission, White float64
	// DamperRows are the damper wires' centre rows on the panel (look.DamperRows).
	DamperRows [2]float32
}

// BuildVariant derives one preset's cadence and picture geometry for the
// opened file. It is pure: the refresh loop calls it once per variant when
// metadata arrives and switches between the results at seek generations.
func BuildVariant(c config.Config, meta Metadata, w, h int) (Variant, error) {
	return BuildVariantWithDecay(c, meta, w, h, false)
}

// BuildVariantWithDecay uses the calibration cadence when decay is true.
func BuildVariantWithDecay(c config.Config, meta Metadata, w, h int, decay bool) (Variant, error) {
	var v Variant
	var plan clock.PlanResult
	var e error
	if decay {
		plan, e = CalibrationCadence(c.NominalHz, c.CRTHz)
	} else {
		plan, e = clock.Plan(clock.New(uint64(meta.FrameRate.Num), uint64(meta.FrameRate.Den)), c.NominalHz, c.NominalHz, c.CRTHz)
		if c.Pulldown && c.CRTHz > 0 && !TrueVFR(meta) {
			plan, e = clock.PlanPulldown(c.CRTHz, c.NominalHz, c.NominalHz)
		} else if TrueVFR(meta) {
			rates := make([]clock.Rational, 0, len(meta.RateSet))
			for _, rate := range meta.RateSet {
				rates = append(rates, clock.New(uint64(rate.Num), uint64(rate.Den)))
			}
			plan, e = clock.PlanVFR(rates, c.NominalHz, c.NominalHz, c.CRTHz)
		}
	}
	if e != nil {
		return v, e
	}
	fph := clock.New(2, 1)
	if plan.Beam {
		if !decay {
			fph = clock.Slew(plan.FPH, c.FPHSlew)
		} else {
			fph = plan.FPH
		}
		if fph != plan.FPH && plan.Flashes > 0 {
			speed := (c.NominalHz / fph.Float64()) / (meta.FrameRate.Float64() * float64(plan.Flashes))
			// Seam movement is optional; keep the qualified cadence when
			// the nudge would push playback outside its speed budget.
			if math.Abs(speed-1) > clock.SpeedTolerance {
				fph = plan.FPH
			}
		}
		if fph != plan.FPH {
			plan.CRTHz = c.NominalHz / fph.Float64()
			if plan.Flashes > 0 { // pulldown/VFR play in real time (speed 1)
				plan.Speed = plan.CRTHz / (meta.FrameRate.Float64() * float64(plan.Flashes))
			}
		}
	}
	width, height, sar := meta.Width, meta.Height, meta.SAR
	lines := height
	if c.TubeLines > 0 {
		lines = c.TubeLines
	}
	if width <= 0 || height <= 0 {
		return v, fmt.Errorf("invalid picture geometry")
	}
	// The tube: an HD look (tube_lines 0) is the source's own shape; an SD
	// look is a DVD tube (4:3 or 16:9, signal.TubeAspect) with the picture
	// letterboxed or pillarboxed inside it (signal.TubeWindow).
	dar := float64(width) * sar.Float64() / float64(height)
	tube := dar
	if c.TubeLines > 0 && dar > 0 && !math.IsInf(dar, 0) {
		tube = signal.TubeAspect(dar)
	}
	scan := c.Scanlines && lines <= 576
	rect, e := signal.FitWith(width, lines, tube*float64(lines)/float64(width), w, h, scan, signal.FitMode(c.ScanlineFit))
	if e != nil {
		return v, e
	}
	samples := TubeSamples(c.TubeSamples, scan, rect.Width)
	// The picture's window in the image libplacebo renders into: the
	// samples x lines tube image with scanlines, else the tube rectangle.
	// libplacebo resamples the file's lines to the window's, once per source
	// frame, in either direction: a 480-line file on a 576-line tube is
	// scaled up to 576 lines like a DVD player set to PAL output, a 1080-line one down.
	window := signal.TubeWindow(dar, tube, samples, lines)
	if !scan {
		window = signal.TubeWindow(dar, tube, rect.Width, rect.Height)
	}
	v.Plan, v.FPH, v.Setup = plan, fph, PictureSetup{Rect: rect, Lines: lines, Scanlines: scan, Plan: plan, Samples: samples, Window: window,
		SigmaWhite: c.BeamSigma, SigmaDark: c.BeamSigma - c.BeamBloom,
		HScale: float64(window.Width) / float64(width)}
	if scan && c.EmitterLayout {
		for ch := range c.EmitterX {
			v.Setup.Emitters.X[ch] = float32(c.EmitterX[ch])
			v.Setup.Emitters.Y[ch] = float32(c.EmitterY[ch])
		}
	}
	v.Setup.HSigma = v.Setup.NativeHSigma(c.BeamHSigma, c.BeamSigma)
	v.Setup.HSpot = c.BeamHSigma < 0
	if e = planLook(&v, c, meta); e != nil {
		return v, e
	}
	if v.Setup.Glass.Halation && c.HalationKernel == "glass" {
		kernel := look.NewGlassHaloKernel(c.GlassThicknessMM, c.GlassPanelWidthMM, w)
		v.Setup.Glass.HalationGlass = &kernel
	}
	v.Message = fmt.Sprintf("%s %s FPH %s CRT %.0F", meta.DecodePath, meta.FrameRate.String(), fph.String(), plan.CRTHz)
	v.Info = PlaybackInfo{Source: meta.FrameRate.String(), Decode: meta.DecodePath, TargetCRTHz: c.CRTHz, CRTHz: plan.CRTHz, FPH: fph.String(), Flashes: plan.Flashes, Speed: plan.Speed, Beam: plan.Beam, Reason: plan.Reason}
	return v, nil
}

// PictureSetup describes picture geometry and pass settings without resources.
type PictureSetup struct {
	Rect      signal.Rect
	Lines     int
	Scanlines bool
	Plan      clock.PlanResult
	// Samples is the native (tube-line) picture's width in texels: the
	// tube_samples per line, or Rect.Width (one texel per panel pixel).
	Samples int
	// Window is the picture inside the tube: in the samples x lines
	// tube image with scanlines, else relative to Rect. It is the whole
	// image for HD looks and pictures of the tube's own shape; the rest is
	// black signal (letterbox lines, pillarbox samples).
	Window signal.Window
	// Beam spot: white/dark vertical sigma (lines), horizontal sigma in
	// native-texture texels (white's, when HSpot). HSpot (beam_h_sigma
	// auto): the horizontal spot follows the vertical one's brightness-
	// dependent width, so it stays round with beam_bloom.
	SigmaWhite, SigmaDark, HSigma float64
	HSpot                         bool
	HScale                        float64 // native texels per source pixel
	Emitters                      signal.EmitterOffsets
	// The signal pass (tube colour, S-video) on the
	// picture and the glass passes on the field. SourceWidth is the
	// signal-pass bandwidth reference: Rec. 601's 720 samples across the
	// tube, whatever the source's coded width.
	Signal      look.Signal
	Glass       Glass
	SourceWidth int
	// FineDiffusionSigma is in half-resolution texels. Zero uses the
	// original glass graph. SpotSkirt is a fraction of the spot's light.
	FineDiffusionSigma, SpotSkirt float64
	// SVM is scan velocity modulation in the horizontal beam pre-pass
	// (width in native texels); it needs that pass (Scanlines, HSigma > 0).
	SVM SVM
	// Deflicker (0-1, 0 = off) and its window (s): look.Deflicker, run on
	// the rendered picture before every other pass (picture/deflicker.go).
	Deflicker, DeflickerWindow float64
	// Deband (zero: off) runs inside the picture render (renderAV), on the
	// source planes before scaling, so before the deflicker measures and
	// every look pass; subtitles are drawn after it.
	Deband Deband
}

// PictureFrame is the picture's frame in panel pixels (left, top, right,
// bottom) for the refresh pass: the tube rectangle's overscan clip narrowed
// to the picture window. Black lift and halation light only inside
// it; letterbox and pillarbox bars and the panel around the tube are PQ
// code 0 (output.glsl).
func (s PictureSetup) PictureFrame() [4]float32 {
	rc, wn := s.Rect, s.Window
	l, t := float64(rc.Left), float64(rc.Top)
	r, b := l+float64(rc.Width), t+float64(rc.Height)
	if wn.Width > 0 && wn.Height > 0 {
		if s.Scanlines && s.Samples > 0 && s.Lines > 0 {
			// Native texels span rect.Width/samples pixels; lines rect.Pitch rows.
			sx := float64(rc.Width) / float64(s.Samples)
			r, l = l+float64(wn.Left+wn.Width)*sx, l+float64(wn.Left)*sx
			b, t = t+float64(wn.Top+wn.Height)*rc.Pitch, t+float64(wn.Top)*rc.Pitch
		} else {
			r, b = l+float64(wn.Left+wn.Width), t+float64(wn.Top+wn.Height)
			l, t = l+float64(wn.Left), t+float64(wn.Top)
		}
	}
	l, t = max(l, float64(rc.ClipLeft)), max(t, float64(rc.ClipTop))
	r, b = min(r, float64(rc.ClipLeft+rc.ClipWidth)), min(b, float64(rc.ClipTop+rc.ClipHeight))
	return [4]float32{float32(l), float32(t), float32(r), float32(b)}
}

// planLook fills the look parts of a variant's plan (pure, like BuildVariant).
func planLook(v *Variant, c config.Config, meta Metadata) error {
	typ, err := look.MaskTypeIndex(c.MaskType)
	if err != nil {
		return err
	}
	sig, err := look.NewSignalLink(c.TubePrimaries, c.TubeWhiteK, c.TubeGamma, c.VideoLink, look.SourcePrimaries(meta.Color.Primaries))
	if err != nil {
		return err
	}
	v.MaskType, v.White, v.Setup.Signal = typ, sig.WhiteY, sig
	v.ScanTransmission = 1
	if v.Setup.Scanlines {
		v.ScanTransmission = v.Setup.ScanlineTransmission(c.BeamSigma) // at white: widest spot
	}
	m := PlanMask(v, c)
	v.MaskTransmission, v.MaskStripe, v.MaskCell = m.Transmission, m.Stripe, m.Cell
	height := v.Setup.Rect.Height
	if v.Setup.Rect.ClipHeight > 0 {
		height = v.Setup.Rect.ClipHeight
	}
	v.Setup.SourceWidth = look.LineSamples
	// Damper wires sit on the tube's visible face (the clip: the overscan
	// frame, else the tube rectangle), not the panel or the picture inside.
	rc := v.Setup.Rect
	top, faceHeight := float64(rc.Top), float64(rc.Height)
	if rc.ClipHeight > 0 {
		top, faceHeight = float64(rc.ClipTop), float64(rc.ClipHeight)
	}
	rows := look.DamperRows(c.DamperWires, top, faceHeight)
	v.DamperRows = [2]float32{float32(rows[0]), float32(rows[1])}
	v.Setup.Deflicker, v.Setup.DeflickerWindow = c.Deflicker, c.DeflickerWindow
	v.Setup.Deband = DebandParams(c)
	if c.SVM > 0 && v.Setup.Scanlines {
		v.Setup.SVM = SVM{Strength: float32(c.SVM), Width: signal.SVMWidthTexels(c.SVMWidth, v.Setup.Samples)}
	}
	v.Setup.Glass = Glass{Diffusion: c.Diffusion, DiffusionSigma: look.BlurSigma(look.DiffusionRadius, height), Halation: c.Halation > 0, HalationSigma: look.BlurSigma(c.HalationRadius, height),
		HalationRing: c.HalationKernel == "ring", HalationDisc: c.HalationKernel == "disc", HalationStrobe: c.HalationStrobe, HalationSpill: c.HalationSpill, ScanTransmission: v.ScanTransmission}
	if c.Diffusion > 0 {
		v.Setup.FineDiffusionSigma = c.DiffusionRadius * float64(height) / look.FineDownsample
	}
	v.Setup.SpotSkirt = c.SpotSkirt
	return nil
}

// MaskPlan is the mask's mean white transmission (for the budget) and its
// RGB-family stripe/cell geometry (panel px), from the mask knobs of c.
type MaskPlan struct {
	Transmission float64
	Stripe, Cell float32
}

// PlanMask needs v.MaskType and v.Setup.Signal (the tube white) set.
func PlanMask(v *Variant, c config.Config) MaskPlan {
	stripe, cell := look.MaskGeometry(v.MaskType, c.MaskSize, c.MaskStripe, c.MaskCell)
	m := MaskPlan{Transmission: 1, Stripe: float32(stripe), Cell: float32(cell)}
	if c.Mask {
		m.Transmission = look.MaskTransmission(v.MaskType, c.MaskSize, c.MaskStrength, stripe, cell, &v.Setup.Signal.White)
	}
	return m
}

// PlaybackInfo describes the cadence for diagnostics; it has no protocol role.
type PlaybackInfo struct {
	Source             string
	Decode             string
	TargetCRTHz, CRTHz float64
	FPH                string
	Flashes            int
	Speed              float64
	Beam               bool
	Reason             string
}

// TrueVFR: a "variable" file with one detected rate (e.g. a telecine-removed
// DVD in MKV with 1 ms timestamps) is constant-rate film and is planned as
// such (96 Hz); true VFR uses a timestamp plan (60 Hz unless overridden).
func TrueVFR(meta Metadata) bool {
	var detected Rate
	if len(meta.RateSet) == 1 {
		detected = meta.RateSet[0]
	}
	return HasVariableRate(meta.Cadence == Variable, meta.FrameRate, detected, len(meta.RateSet))
}

// HasVariableRate classifies cadence without copying a decoder's rate slice on
// each refresh. detected is read only when exactly one rate was measured.
func HasVariableRate(variable bool, frameRate, detected Rate, rateCount int) bool {
	singleRate := rateCount == 1 && detected == frameRate
	return (variable && !singleRate) || rateCount > 1
}

// TubeSamples is the native picture's width for tube_samples: auto is
// Rec. 601's 720 per line wherever scanlines are drawn, 0 (or no scanlines:
// the picture then goes straight to the field) the panel width; never wider
// than the panel width, which already resolves every panel pixel.
func TubeSamples(n int, scanlines bool, panel int) int {
	if !scanlines || n == 0 {
		return panel
	}
	if n < 0 {
		n = 720
	}
	return max(1, min(n, panel))
}

// NativeWidth is the tube-line picture's width (the native texture).
func (sp PictureSetup) NativeWidth() int {
	if sp.Samples > 0 {
		return sp.Samples
	}
	return sp.Rect.Width
}

// ScanlineTransmission is the mean fraction of white light passed by the scanlines.
func (sp PictureSetup) ScanlineTransmission(sigma float64) float64 {
	white := sp.Signal.White
	for c := range white {
		white[c] *= look.Luma2020[c]
	}
	return signal.EmitterTransmission(sp.Rect.Pitch, sigma, sp.Emitters.Y, white)
}

// NativeHSigma converts the horizontal beam sigma from source pixels to
// native-texture texels, capped at the blur's limit: a low-resolution source
// on a large output gets the widest blur the GPU pass can draw, not an error.
// Auto (config.BeamHSigmaAuto, negative) is a round spot: the white beam's
// vertical sigma (beamSigma lines x pitch panel rows per line), converted
// from panel pixels to native texels; with beam_bloom the pre-pass narrows
// it for darker texels like the vertical spot (BlurHorizontalSpot).
func (sp PictureSetup) NativeHSigma(sourceSigma, beamSigma float64) float64 {
	if sourceSigma < 0 {
		if sp.Rect.Width <= 0 {
			return 0
		}
		return min(max(beamSigma*sp.Rect.Pitch*float64(sp.NativeWidth())/float64(sp.Rect.Width), 0), MaxBlurSigma)
	}
	return min(sourceSigma*sp.HScale, MaxBlurSigma)
}

// BuildVariants is the render thread's metadata step (BuildVariant per
// preset) for a loaded file; pure.
func BuildVariants(cfgs []config.Config, meta Metadata, w, h int) ([]Variant, error) {
	return BuildVariantsWithDecay(cfgs, meta, w, h, false)
}

// BuildVariantsWithDecay plans every preset with the same calibration policy.
func BuildVariantsWithDecay(cfgs []config.Config, meta Metadata, w, h int, decay bool) ([]Variant, error) {
	vs := make([]Variant, len(cfgs))
	for i, c := range cfgs {
		v, err := BuildVariantWithDecay(c, meta, w, h, decay)
		if err != nil {
			return nil, err
		}
		vs[i] = v
	}
	return vs, nil
}

// LogLine preserves the startup/load plan diagnostics. Loads format it
// on the picture worker; the render thread only queues it without blocking.
func LogLine(i, count int, c config.Config, meta Metadata, v Variant) string {
	tag := ""
	if count > 1 {
		tag = fmt.Sprintf(" variant=%d", i)
	}
	return fmt.Sprintf("event=plan%s source=%s target_crt_hz=%g crt_hz=%.6f fph=%s flashes=%d speed=%.6f beam=%t reason=%q\n", tag, meta.FrameRate.String(), c.CRTHz, v.Plan.CRTHz, v.FPH.String(), v.Plan.Flashes, v.Plan.Speed, v.Plan.Beam, v.Plan.Reason)
}

// SubtitleSize is the frame subtitles are drawn into for a setup: the
// picture's window in the tube, so they belong to the picture and
// sit where the source places them (renderAV crops to the window and draws
// overlays relative to it); without a window, the whole image.
func SubtitleSize(sp PictureSetup) (int, int) {
	if sp.Window.Width > 0 && sp.Window.Height > 0 {
		return sp.Window.Width, sp.Window.Height
	}
	if sp.Scanlines {
		return sp.NativeWidth(), sp.Lines
	}
	return sp.Rect.Width, sp.Rect.Height
}

// DebandParams is the look's deband in libplacebo's units (zero: off).
// The config keys are on mpv's scales, converted as mpv's vo_gpu_next
// does: libplacebo gets deband-threshold / 16.384 and deband-grain / 8.192
// (mpv's defaults 48 and 32 are libplacebo's 2.93 and 3.91); deband-range
// is libplacebo's radius as it is.
//
// Order: the deband runs inside the picture render (libplacebo debands
// each source plane as it reads it, in the file's own encoding, before
// scaling and colour conversion), so it comes before the deflicker's
// measurement and gain and before every look, scanline and beam pass.
// The deflicker then measures the picture as it will be shown, and the
// deband sees the file's own code values, where banding and blocking are
// steps of one or a few codes (in linear light after the black lift they
// are not). Subtitles are drawn after the deband, never debanded.
func DebandParams(c config.Config) Deband {
	if !c.Deband {
		return Deband{}
	}
	return Deband{Iterations: c.DebandIterations, Threshold: float32(c.DebandThreshold / 16.384), Radius: float32(c.DebandRadius), Grain: float32(c.DebandGrain / 8.192)}
}
