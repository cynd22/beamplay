package picture

import (
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/player/plan"
)

// Textures are the picture owner's media-sized textures: one
// tube-line image per distinct size of the scanline setups (A/B and compare
// variants may differ in tube_lines or fit; nil for a setup without
// scanlines, which libplacebo renders straight into the field), a
// horizontal beam pre-pass target per scanline image, and the look passes'
// scratch.
type Textures struct {
	Natives []*gpu.Texture
	blurs   map[blurKey]*gpu.Texture
	Looks   *LookTextures
}

// blurKey: one horizontal-beam target per tube-line image and target width.
type blurKey struct {
	native *gpu.Texture
	width  int
}

// BlurWidth is the horizontal beam pass's target width for a tube-line
// image nativeWidth wide: the same, or the panel width when tube_samples
// made it narrower (the pass then resamples it up).
func BlurWidth(sp plan.PictureSetup, nativeWidth int) int {
	return max(nativeWidth, sp.Rect.Width)
}

// BlurFor is setup sp's horizontal beam target for native (nil: none).
func (t *Textures) BlurFor(sp plan.PictureSetup, native *gpu.Texture) *gpu.Texture {
	if native == nil {
		return nil
	}
	return t.blurs[blurKey{native, BlurWidth(sp, native.Width)}]
}

// NewTextures allocates them for setups; on an error the partial set
// is returned for close.
func NewTextures(d *gpu.Device, setups []plan.PictureSetup, w, h int) (*Textures, error) {
	t := &Textures{Natives: make([]*gpu.Texture, len(setups)), blurs: map[blurKey]*gpu.Texture{}}
	var err error
	for i, sp := range setups {
		// Draw uses the tube-line image only with scanlines. Without
		// them (an HD look, or tube_lines above 576, which plans on
		// any file) it would be nativeWidth x tube_lines of unused RGBA16F,
		// up to 2880x16384 (377 MB) per variant.
		if !sp.Scanlines {
			continue
		}
		for j := range i {
			if setups[j].Scanlines && setups[j].NativeWidth() == sp.NativeWidth() && setups[j].Lines == sp.Lines {
				t.Natives[i] = t.Natives[j]
				break
			}
		}
		if t.Natives[i] == nil {
			if t.Natives[i], err = d.NewTexture(sp.NativeWidth(), sp.Lines, 16); err != nil {
				return t, err
			}
		}
	}
	for i, sp := range setups {
		if !sp.Scanlines {
			continue
		}
		// Every scanline picture gets one, so live tuning can turn it on.
		k := blurKey{t.Natives[i], BlurWidth(sp, t.Natives[i].Width)}
		if t.blurs[k] == nil {
			b, e := d.NewTexture(k.width, t.Natives[i].Height, 16)
			if e != nil {
				return t, e
			}
			t.blurs[k] = b
		}
	}
	t.Looks, err = NewLookTextures(d, setups, t.Natives, w, h)
	return t, err
}

func (t *Textures) Close() {
	if t == nil {
		return
	}
	closed := map[*gpu.Texture]bool{} // Natives are shared between setups
	for _, n := range t.Natives {
		if n != nil && !closed[n] {
			closed[n] = true
			n.Close()
		}
	}
	for _, b := range t.blurs {
		b.Close()
	}
	if t.Looks != nil {
		t.Looks.Close()
	}
}

// LookTextures are the picture worker's scratch textures for the look
// passes, allocated only when some variant uses them.
type LookTextures struct {
	// Per variant (shared between variants of equal size): the signal pass
	// output (tube-line picture, or the picture rect without scanlines) and
	// its S-video YIQ scratch.
	signal, yiq []*gpu.Texture
	// The sharp field and optional diffusion, halation and skirt buffers.
	scratch *gpu.Texture
	low     [3]*gpu.Texture
	fine    [2]*gpu.Texture
	skirt   *gpu.Texture
	all     []*gpu.Texture
	// Deflicker (variants with deflicker > 0): the gained picture per
	// variant (the tube-line image's size, else the picture rect's; on the
	// plain path it is the render target and the field takes the gain), and
	// the measurement, shared.
	gained []*gpu.Texture
	dfl    *deflicker
}

func NewLookTextures(d *gpu.Device, setups []plan.PictureSetup, natives []*gpu.Texture, w, h int) (*LookTextures, error) {
	lk := &LookTextures{signal: make([]*gpu.Texture, len(setups)), yiq: make([]*gpu.Texture, len(setups)), gained: make([]*gpu.Texture, len(setups))}
	alloc := func(tw, th int) (*gpu.Texture, error) {
		t, err := d.NewTexture(tw, th, 16)
		if err == nil {
			lk.all = append(lk.all, t)
		}
		return t, err
	}
	var glass, fineDiffusion, skirt bool
	for i, sp := range setups {
		glass = glass || sp.UsesGlassTextures()
		fineDiffusion = fineDiffusion || sp.FineDiffusionSigma > 0
		skirt = skirt || sp.SpotSkirt > 0
		if !sp.Signal.On {
			continue
		}
		tw, th := sp.Rect.Width, sp.Rect.Height
		if sp.Scanlines {
			tw, th = natives[i].Width, natives[i].Height
		}
		for j := range i {
			if lk.signal[j] != nil && lk.signal[j].Width == tw && lk.signal[j].Height == th {
				lk.signal[i], lk.yiq[i] = lk.signal[j], lk.yiq[j]
				break
			}
		}
		if lk.signal[i] != nil {
			continue
		}
		var err error
		if lk.signal[i], err = alloc(tw, th); err != nil {
			return lk, err
		}
		if lk.yiq[i], err = alloc(tw, th); err != nil {
			return lk, err
		}
	}
	for i, sp := range setups {
		if !(sp.Deflicker > 0) {
			continue
		}
		tw, th := sp.Rect.Width, sp.Rect.Height
		if sp.Scanlines {
			tw, th = natives[i].Width, natives[i].Height
		}
		for j := range i {
			if lk.gained[j] != nil && lk.gained[j].Width == tw && lk.gained[j].Height == th {
				lk.gained[i] = lk.gained[j]
				break
			}
		}
		var err error
		if lk.gained[i] == nil {
			if lk.gained[i], err = alloc(tw, th); err != nil {
				return lk, err
			}
		}
		if lk.dfl == nil {
			if lk.dfl, err = newDeflicker(d); err != nil {
				return lk, err
			}
		}
	}
	var err error
	if glass || fineDiffusion || skirt {
		if lk.scratch, err = alloc(w, h); err != nil {
			return lk, err
		}
	}
	if glass {
		for i := range lk.low {
			if lk.low[i], err = alloc((w+look.Downsample-1)/look.Downsample, (h+look.Downsample-1)/look.Downsample); err != nil {
				return lk, err
			}
		}
	}
	if fineDiffusion {
		for i := range lk.fine {
			if lk.fine[i], err = alloc((w+look.FineDownsample-1)/look.FineDownsample, (h+look.FineDownsample-1)/look.FineDownsample); err != nil {
				return lk, err
			}
		}
	}
	if skirt {
		if lk.skirt, err = alloc(w, h); err != nil {
			return lk, err
		}
	}
	return lk, nil
}

func (lk *LookTextures) Close() {
	for _, t := range lk.all {
		t.Close()
	}
	lk.dfl.close()
}
