package gpu

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"beamplay/internal/crt"
	"beamplay/internal/look"
	"beamplay/shaders"
	"errors"
	"math"
	"unsafe"
)

// The look passes' shader and bodies live for the process (never freed).
var (
	lookHeader  = C.CString(shaders.LookHeaderWithoutSkirt())
	skirtHeader = C.CString(shaders.LookHeader())
	bodyYIQ     = C.CString("color=look_yiq(ivec2(gl_FragCoord.xy));")
	bodySignal  = C.CString("color=look_signal(ivec2(gl_FragCoord.xy));")
	bodyDown    = C.CString("color=look_down(ivec2(gl_FragCoord.xy));")
	bodyBlur    = C.CString("color=look_blur(ivec2(gl_FragCoord.xy));")
	bodyCompose = C.CString("color=look_compose(ivec2(gl_FragCoord.xy));")
	bodyMix     = C.CString("color=look_mix(ivec2(gl_FragCoord.xy));")
	bodySpill   = C.CString("color=look_spill(ivec2(gl_FragCoord.xy));")
	bodyScale   = C.CString("color=look_scale(ivec2(gl_FragCoord.xy));")
	bodyMean    = C.CString("color=look_mean(ivec2(gl_FragCoord.xy));")
	bodyGain    = C.CString("color=look_gain(ivec2(gl_FragCoord.xy));")
	bodySkirt   = C.CString("color=look_spot_skirt(ivec2(gl_FragCoord.xy));")
)

const (
	lookNearest    = 0
	lookLinear0    = 1
	lookLinearBoth = 3
)

func (d *Device) lookPass(target *Texture, x0, y0, x1, y1 int, s0, s1 *Texture, linear int, q [32]float32, header, body *C.char) error {
	if d.sourceGate != nil && body != bodyScale {
		if err := d.sourceGate(800_000); err != nil {
			return err
		}
	}
	if target == nil || s0 == nil || target == s0 || target == s1 {
		return errors.New("look pass: invalid textures")
	}
	var params C.bp_params
	for i, v := range q {
		if !finite(v) {
			return errors.New("look pass: non-finite uniform")
		}
		params.v[i] = C.float(v)
	}
	var h1 *C.bp_texture
	if s1 != nil {
		h1 = s1.handle
	}
	r := C.bp_look_pass(d.handle, target.handle, C.int(x0), C.int(y0), C.int(x1), C.int(y1), s0.handle, h1, C.int(linear), params, header, body)
	if r == -2 {
		return ErrDeviceLost
	}
	if r == 0 {
		return errors.New("look pass dispatch failed")
	}
	return nil
}

// ScaleEncoded area-resamples src (PQ-encoded output: the beam-off refresh
// at the fullscreen size) into all of target (a window of another size),
// averaging in linear light so the mean brightness is kept. Not a per-refresh
// pass of fullscreen playback: the renderer uses it only while windowed.
func (d *Device) ScaleEncoded(target, src *Texture) error {
	if target == nil || src == nil || target == src || target.Width <= 0 || target.Height <= 0 {
		return errors.New("scale: invalid textures")
	}
	var q [32]float32
	q[crt.ScaleSize], q[crt.ScaleSize+1] = float32(target.Width), float32(target.Height)
	return d.lookPass(target, 0, 0, target.Width, target.Height, src, nil, lookNearest, q, lookHeader, bodyScale)
}

// LookSignal runs the S-video/tube-colour signal pass on the picture source
// (linear BT.2020, spanning sourceWidth bandwidth-reference samples:
// look.LineSamples across the tube), writing it into target
// at (left, top) with the source's size. S-video needs yiq, a scratch
// texture of the source's size.
func (d *Device) LookSignal(target, source, yiq *Texture, left, top int, s look.Signal, sourceWidth int) error {
	if source == nil || target == nil || sourceWidth <= 0 || left < 0 || top < 0 || left+source.Width > target.Width || top+source.Height > target.Height {
		return errors.New("look signal: invalid geometry")
	}
	if !(s.EncodeGamma > 0) || !(s.TubeGamma > 0) {
		return errors.New("look signal: invalid gamma")
	}
	if s.SVideo && (yiq == nil || yiq.Width != source.Width || yiq.Height != source.Height || yiq == source || yiq == target) {
		return errors.New("look signal: S-video needs a source-sized YIQ scratch")
	}
	var q [32]float32
	for i := range 3 {
		for j := range 3 {
			q[[3]int{crt.SignalEncode0, crt.SignalEncode1, crt.SignalEncode2}[i]+j] = float32(s.Encode[i][j])
			q[[3]int{crt.SignalDecode0, crt.SignalDecode1, crt.SignalDecode2}[i]+j] = float32(s.Decode[i][j])
		}
	}
	scale := float64(source.Width) / float64(sourceWidth)
	q[crt.SignalEncodeGamma], q[crt.SignalSigmaI], q[crt.SignalSigmaQ] = float32(s.EncodeGamma), float32(s.SigmaI*scale), float32(s.SigmaQ*scale)
	q[crt.SignalTubeGamma], q[crt.SignalSigmaY] = float32(s.TubeGamma), float32(s.SigmaY*scale)
	if !s.SVideo {
		q[crt.SignalOffset], q[crt.SignalOffset+1] = float32(left), float32(top)
		return d.lookPass(target, left, top, left+source.Width, top+source.Height, source, nil, lookNearest, q, lookHeader, bodySignal)
	}
	if err := d.lookPass(yiq, 0, 0, yiq.Width, yiq.Height, source, nil, lookNearest, q, lookHeader, bodyYIQ); err != nil {
		return err
	}
	q[crt.SignalSVideo], q[crt.SignalOffset], q[crt.SignalOffset+1] = 1, float32(left), float32(top)
	return d.lookPass(target, left, top, left+source.Width, top+source.Height, yiq, nil, lookNearest, q, lookHeader, bodySignal)
}

// LookDown box-averages field into low (look.Downsample per side). With
// level, alpha gets the mean of max(rgb)^2 over 2x2 means (strobed
// halation's source level).
func (d *Device) LookDown(low, field *Texture, level ...bool) error {
	return d.lookDown(low, field, look.Downsample, len(level) > 0 && level[0])
}

func (d *Device) lookDown(low, field *Texture, factor int, level bool) error {
	if low == nil || field == nil || low.Width != (field.Width+factor-1)/factor || low.Height != (field.Height+factor-1)/factor {
		return errors.New("look down: low-res size must be the field size divided by the factor, rounded up")
	}
	var q [32]float32
	q[crt.DownFactor] = float32(factor)
	if level {
		q[crt.DownLevel] = 1
	}
	return d.lookPass(low, 0, 0, low.Width, low.Height, field, nil, lookLinear0, q, lookHeader, bodyDown)
}

// LookMix writes a x s0 + b x s1 (same sizes, all four channels) into
// target, clamped at 0 when clamp is set.
func (d *Device) LookMix(target, s0, s1 *Texture, a, b float64, clamp bool) error {
	if target == nil || s0 == nil || s1 == nil || s0 == s1 || target == s1 || target.Width != s0.Width || target.Height != s0.Height || s1.Width != s0.Width || s1.Height != s0.Height || math.IsNaN(a) || math.IsInf(a, 0) || math.IsNaN(b) || math.IsInf(b, 0) {
		return errors.New("look mix: invalid textures or weights")
	}
	var q [32]float32
	q[crt.MixA], q[crt.MixB] = float32(a), float32(b)
	if clamp {
		q[crt.MixClamp] = 1
	}
	return d.lookPass(target, 0, 0, target.Width, target.Height, s0, s1, lookNearest, q, lookHeader, bodyMix)
}

// LookSpill writes the spill of halo past the field's own level into
// target: rgb = max(halo - scale x own, 0) (own = low, the downsampled
// field, clamped at 0), alpha = halo's alpha x max(spill)/max(halo), which
// keeps the strobe's flash length (alpha / max rgb) and its Cauchy-Schwarz
// bound (halo.glsl).
func (d *Device) LookSpill(target, halo, low *Texture, scale float64) error {
	if target == nil || halo == nil || low == nil || halo == low || target.Width != halo.Width || target.Height != halo.Height || low.Width != halo.Width || low.Height != halo.Height || !(scale > 0) || math.IsInf(scale, 0) {
		return errors.New("look spill: invalid textures or scale")
	}
	var q [32]float32
	q[crt.SpillScale] = float32(scale)
	return d.lookPass(target, 0, 0, target.Width, target.Height, halo, low, lookNearest, q, lookHeader, bodySpill)
}

// LookBlur is one normalised Gaussian direction (sigma in texels) of src
// into target (same size), scaled by scale.
func (d *Device) LookBlur(target, src *Texture, horizontal bool, sigma, scale float64) error {
	if target == nil || src == nil || target.Width != src.Width || target.Height != src.Height || !(sigma > 0) || math.IsInf(sigma, 0) || !(scale > 0) {
		return errors.New("look blur: invalid size/sigma/scale")
	}
	var q [32]float32
	if horizontal {
		q[crt.BlurDirection] = 1
	} else {
		q[crt.BlurDirection+1] = 1
	}
	q[crt.BlurSigma], q[crt.BlurScale] = float32(sigma), float32(scale)
	return d.lookPass(target, 0, 0, target.Width, target.Height, src, nil, lookNearest, q, lookHeader, bodyBlur)
}

// LookCompose writes (1-weight) x field + weight x upsampled blur into target.
func (d *Device) LookCompose(target, field, blur *Texture, weight float64) error {
	return d.lookCompose(target, field, blur, weight, look.Downsample)
}

func (d *Device) lookCompose(target, field, blur *Texture, weight float64, factor int) error {
	if target == nil || field == nil || blur == nil || field == blur || target.Width != field.Width || target.Height != field.Height || !(weight >= 0 && weight <= 1) {
		return errors.New("look compose: invalid textures or weight")
	}
	var q [32]float32
	q[crt.ComposeWeight], q[crt.ComposeDownsample] = float32(weight), float32(factor)
	return d.lookPass(target, 0, 0, target.Width, target.Height, field, blur, lookNearest, q, lookHeader, bodyCompose)
}

// ApplyFineDiffusion uses the same light mix as the original diffusion on
// a finer grid, with sigma in half-resolution texels.
func (d *Device) ApplyFineDiffusion(target, field, low, work *Texture, weight, sigma float64) error {
	if err := d.lookDown(low, field, look.FineDownsample, false); err != nil {
		return err
	}
	if err := d.blur2D(low, work, low, sigma, 1); err != nil {
		return err
	}
	return d.lookCompose(target, field, low, weight, look.FineDownsample)
}

// ApplySpotSkirt spreads a little light inside the visible picture, using a
// horizontal intermediate and then mixing the vertical blur with the field.
// The frame uses the same pixel centres as the final output's black bars.
func (d *Device) ApplySpotSkirt(target, field, work *Texture, frame [4]float32, weight float64) error {
	if target == nil || field == nil || work == nil || target == field || target == work || field == work ||
		target.Width != field.Width || target.Height != field.Height || work.Width != field.Width || work.Height != field.Height ||
		!(weight >= 0 && weight <= .1) {
		return errors.New("spot skirt: invalid textures or weight")
	}
	var q [32]float32
	copy(q[crt.SpotSkirtFrame:], frame[:])
	q[crt.SpotSkirtAxis], q[crt.SpotSkirtWeight] = 1, 1
	if err := d.lookPass(work, 0, 0, work.Width, work.Height, field, nil, lookNearest, q, skirtHeader, bodySkirt); err != nil {
		return err
	}
	q[crt.SpotSkirtAxis], q[crt.SpotSkirtAxis+1], q[crt.SpotSkirtWeight] = 0, 1, float32(weight)
	return d.lookPass(target, 0, 0, target.Width, target.Height, work, field, lookNearest, q, skirtHeader, bodySkirt)
}

// Glass is one field's glass work: diffusion mixes the field with its own
// blur (energy-preserving); halation writes the wide blur into halo,
// normalised by scanTransmission so flat white is 1. scratch holds the
// undiffused field when Diffusion > 0. low0..2 are low-res temporaries.
// HalationGlass supplies a planned faceplate profile. Otherwise HalationRing
// selects the ring kernel, HalationDisc the disc, or neither for the Gaussian.
// HalationStrobe also writes the source level to the halo's alpha.
// HalationSpill keeps only the halo
// past each texel's own level (LookSpill): zero on flat fields.
type Glass struct {
	Diffusion, DiffusionSigma float64
	Halation                  bool
	HalationSigma             float64
	HalationRing              bool
	HalationDisc              bool
	HalationStrobe            bool
	HalationSpill             bool
	ScanTransmission          float64
	HalationGlass             *look.GlassHaloKernel
}

// blur2D is a separable Gaussian of src into dst through tmp.
func (d *Device) blur2D(dst, tmp, src *Texture, sigma, scale float64) error {
	if err := d.LookBlur(tmp, src, true, sigma, 1); err != nil {
		return err
	}
	return d.LookBlur(dst, tmp, false, sigma, scale)
}

// halation writes the halo of low0 (the downsampled field) into halo, using
// low1 and low2 as scratch and keeping low0. The ring and disc are three
// blurs: halo = (W2 x B2 + (W0 x B0 + W1 x B1)) / scanT, clamped at 0; the
// weights sum to 1 (energy-normalised). With spill the unspilled halo goes
// to a scratch texture first and LookSpill writes halo.
func (d *Device) halation(halo, low0, low1, low2 *Texture, g Glass) error {
	inv := 1 / g.ScanTransmission
	if g.HalationGlass != nil {
		return d.glassHalation(halo, low0, low1, low2, g, inv)
	}
	if !g.HalationRing && !g.HalationDisc {
		if !g.HalationSpill {
			return d.blur2D(halo, low1, low0, g.HalationSigma, inv)
		}
		if err := d.blur2D(low2, low1, low0, g.HalationSigma, inv); err != nil {
			return err
		}
		return d.LookSpill(halo, low2, low0, inv)
	}
	k := look.NewRingKernel(g.HalationSigma).Terms()
	if g.HalationDisc {
		k = look.NewDiscKernel(g.HalationSigma)
	}
	if !g.HalationSpill {
		// The ring's order since it was added (bit-identical).
		if err := d.blur2D(low2, low1, low0, k.Sigma[1], 1); err != nil {
			return err
		}
		if err := d.blur2D(halo, low1, low0, k.Sigma[0], 1); err != nil {
			return err
		}
		if err := d.LookMix(low1, halo, low2, k.Weight[0], k.Weight[1], false); err != nil {
			return err
		}
		if err := d.blur2D(low2, halo, low0, k.Sigma[2], 1); err != nil {
			return err
		}
		return d.LookMix(halo, low2, low1, k.Weight[2]*inv, inv, true)
	}
	// Spill: the same sums, ending in low1 instead of halo.
	if err := d.blur2D(low2, low1, low0, k.Sigma[0], 1); err != nil {
		return err
	}
	if err := d.blur2D(low1, halo, low0, k.Sigma[1], 1); err != nil {
		return err
	}
	if err := d.LookMix(halo, low2, low1, k.Weight[0], k.Weight[1], false); err != nil {
		return err
	}
	if err := d.blur2D(low2, low1, low0, k.Sigma[2], 1); err != nil {
		return err
	}
	if err := d.LookMix(low1, low2, halo, k.Weight[2]*inv, inv, true); err != nil {
		return err
	}
	return d.LookSpill(halo, low1, low0, inv)
}

// ApplyGlass runs the glass passes. With diffusion the undiffused field must
// be in scratch and the result goes to field; otherwise field is read only.
// Halation writes halo, or clears it when off. low0 (the downsampled field)
// is kept for diffusion; low1, low2 and halo are scratch until the end.
func (d *Device) ApplyGlass(field, scratch, halo, low0, low1, low2 *Texture, g Glass) error {
	if !(g.Diffusion > 0) && !g.Halation {
		if halo != nil {
			halo.Clear(0, 0, 0, 1)
		}
		return nil
	}
	src := field
	if g.Diffusion > 0 {
		src = scratch
	}
	if err := d.LookDown(low0, src, g.Halation && g.HalationStrobe); err != nil {
		return err
	}
	if g.Halation {
		if halo == nil || !(g.ScanTransmission > 0) {
			return errors.New("halation needs a halo texture and scanline transmission")
		}
		if err := d.halation(halo, low0, low1, low2, g); err != nil {
			return err
		}
	} else if halo != nil {
		halo.Clear(0, 0, 0, 1)
	}
	if g.Diffusion > 0 {
		if err := d.blur2D(low2, low1, low0, g.DiffusionSigma, 1); err != nil {
			return err
		}
		return d.LookCompose(field, scratch, low2, g.Diffusion)
	}
	return nil
}

// LookMean writes the deflicker measurement of src's region (left, top,
// width, height; texels) into grid (look.DeflickerGrid square, RGBA32F):
// each texel's red is the mean linear BT.2020 luma of one cell. About one
// bilinear tap per 2x2 texels, at most 32 x 32 taps per cell.
func (d *Device) LookMean(grid, src *Texture, left, top, width, height int) error {
	const n = look.DeflickerGrid
	if grid == nil || src == nil || grid == src || grid.Width != n || grid.Height != n || grid.Bits != 32 ||
		left < 0 || top < 0 || width < n || height < n || left+width > src.Width || top+height > src.Height {
		return errors.New("look mean: invalid grid or region")
	}
	var q [32]float32
	cw, ch := float64(width)/n, float64(height)/n
	q[crt.MeanOrigin], q[crt.MeanOrigin+1], q[crt.MeanCell], q[crt.MeanCell+1] = float32(left), float32(top), float32(cw), float32(ch)
	q[crt.MeanTaps], q[crt.MeanTaps+1] = float32(min(max(math.Round(cw/2), 1), 32)), float32(min(max(math.Round(ch/2), 1), 32))
	return d.lookPass(grid, 0, 0, n, n, src, nil, lookLinear0, q, lookHeader, bodyMean)
}

// LookGain writes src x gain into target with src's (0,0) at (left, top),
// over src's size; with fill it writes the whole target, black outside
// src (so a target's bars need no clear of their own). A gain below 1 scales
// every pixel; a gain above 1 lifts a pixel at most to max(its own max(rgb),
// 1), keeping its hue: pixels below video white get brighter (by up to the
// gain), but none ends above max(its own value, video white), so the 0.95 x
// peak ceiling and the budget after it see no new highlight.
func (d *Device) LookGain(target, src *Texture, left, top int, gain float64, fill bool) error {
	if target == nil || src == nil || target == src || left < 0 || top < 0 || left+src.Width > target.Width || top+src.Height > target.Height ||
		!(gain > 0) || math.IsInf(gain, 0) {
		return errors.New("look gain: invalid geometry or gain")
	}
	var q [32]float32
	q[crt.SourceGain], q[crt.GainOffset], q[crt.GainOffset+1] = float32(gain), float32(left), float32(top)
	if fill {
		return d.lookPass(target, 0, 0, target.Width, target.Height, src, nil, lookNearest, q, lookHeader, bodyGain)
	}
	return d.lookPass(target, left, top, left+src.Width, top+src.Height, src, nil, lookNearest, q, lookHeader, bodyGain)
}

// Readback is an asynchronous copy of a small texture to the host (the
// deflicker grid): Start never waits, Poll copies the data out once the GPU
// is done. Only the picture worker uses one.
type Readback struct {
	handle *C.bp_readback
	device *Device
	n      int
}

// NewReadback makes a readback for t (RGBA32F).
func (d *Device) NewReadback(t *Texture) (*Readback, error) {
	if t == nil || t.Bits != 32 {
		return nil, errors.New("readback needs an RGBA32F texture")
	}
	h := C.bp_readback_create(d.handle, t.handle)
	if h == nil {
		return nil, errors.New("readback buffer creation failed")
	}
	return &Readback{handle: h, device: d, n: t.Width * t.Height * 4}, nil
}

// Start queues the copy of the texture as it will be after everything
// submitted so far.
func (r *Readback) Start() error {
	switch C.bp_readback_start(r.device.handle, r.handle) {
	case 1:
		return nil
	case -2:
		return ErrDeviceLost
	}
	return errors.New("readback start failed (one already pending?)")
}

// Poll reports whether the copy finished and, if so, writes it to out
// (width x height x 4 floats); it never waits.
func (r *Readback) Poll(out []float32) (bool, error) {
	if len(out) != r.n {
		return false, errors.New("readback: wrong output size")
	}
	switch C.bp_readback_poll(r.device.handle, r.handle, unsafe.Pointer(&out[0])) {
	case 1:
		return true, nil
	case 0:
		return false, nil
	case -2:
		return false, ErrDeviceLost
	}
	return false, errors.New("readback: nothing started")
}

// Close frees the buffer (kept, quarantined, while the GPU still writes it).
func (r *Readback) Close() {
	if r != nil && r.handle != nil {
		C.bp_readback_destroy(r.device.handle, r.handle)
		r.handle = nil
	}
}
