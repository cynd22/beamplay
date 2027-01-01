package picture

import (
	"beamplay/internal/budget"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/signal"
	"beamplay/internal/testenv"
	"context"
	"math"
	"runtime"
	"testing"
)

// The letterbox lines of a scope source carry black signal, so the beam
// draws nothing there: the tube image is exactly 0 outside the picture
// window and the field is dark on those lines (the beam's spill only
// reaches the first one), with and without the signal pass.
func TestDVDTubeLetterboxIsBlack(t *testing.T) {
	testenv.RequireGPU(t)
	path := phase0Clip(t, "grey_flat_160.mkv")
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	dec, err := media.Open(path)
	if err != nil {
		t.Fatalf("headless fixture: %v", err)
	}
	defer dec.Close()
	frame, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer frame.Close()
	// Plan it as a cropped 1920x800 scope file (the frame is scaled into
	// the window whatever its own size).
	meta := media.Metadata{Width: 1920, Height: 800, FrameRate: media.Rate{Num: 24, Den: 1}, SAR: media.Rate{Num: 1, Den: 1}, Color: media.Color{Primaries: "bt709"}}
	const w, h = 1920, 1080
	for _, link := range []string{"rgb", "svideo"} {
		t.Run(link, func(t *testing.T) {
			c := config.Default()
			c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines, c.VideoLink, c.TubePrimaries = 240, 400, 270, 480, link, "trinitron"
			v, err := planVariant(c, meta, w, h)
			if err != nil {
				t.Fatal(err)
			}
			sp := v.Setup
			var all []*gpu.Texture
			alloc := func(tw, th int) *gpu.Texture {
				x, err := d.NewTexture(tw, th, 16)
				if err != nil {
					t.Fatal(err)
				}
				all = append(all, x)
				return x
			}
			defer func() {
				d.Finish()
				for _, x := range all {
					x.Close()
				}
			}()
			native := alloc(sp.NativeWidth(), sp.Lines)
			blur := alloc(BlurWidth(sp, native.Width), native.Height)
			lk, err := NewLookTextures(d, []pictureSetup{sp}, []*gpu.Texture{native}, w, h)
			defer lk.Close()
			if err != nil {
				t.Fatal(err)
			}
			slot := &pictureSlot{texture: alloc(w, h)}
			for _, x := range append([]*gpu.Texture{native, blur, slot.texture}, lk.all...) {
				x.Clear(5, 5, 5, 1) // garbage: every bar texel must be rewritten black
			}
			if err := drawPicture(context.Background(), d, slot, lk, sp, 0, native, blur, frame.AVFrame(), nil, nil); err != nil {
				t.Fatal(err)
			}
			d.Finish()
			img, err := native.Readback()
			if err != nil {
				t.Fatal(err)
			}
			wn := sp.Window
			for y := range native.Height {
				in := y >= wn.Top && y < wn.Top+wn.Height
				for x := range native.Width {
					px := img[(y*native.Width+x)*4:][:3]
					if in && !(px[0] > 0) {
						t.Fatalf("picture texel (%d,%d) = %v", x, y, px)
					}
					if !in && (px[0] != 0 || px[1] != 0 || px[2] != 0) {
						t.Fatalf("letterbox texel (%d,%d) = %v (window %+v)", x, y, px, wn)
					}
				}
			}
			field, err := slot.texture.Readback()
			if err != nil {
				t.Fatal(err)
			}
			rc := sp.Rect
			pitch := int(rc.Pitch)
			row := func(y int) (m float32) {
				for x := rc.Left; x < rc.Left+rc.Width; x++ {
					m = max(m, field[(y*w+x)*4], field[(y*w+x)*4+1], field[(y*w+x)*4+2])
				}
				return m
			}
			// Second tube line above the picture onward: no light at all.
			for line := 0; line < wn.Top-1; line++ {
				for y := rc.Top + line*pitch; y < rc.Top+(line+1)*pitch; y++ {
					if m := row(y); m != 0 {
						t.Fatalf("letterbox line %d (row %d) lit: %g", line, y, m)
					}
				}
			}
			for line := wn.Top + wn.Height + 1; line < sp.Lines; line++ {
				for y := rc.Top + line*pitch; y < rc.Top+(line+1)*pitch; y++ {
					if m := row(y); m != 0 {
						t.Fatalf("letterbox line %d (row %d) lit: %g", line, y, m)
					}
				}
			}
			mid := rc.Top + (wn.Top+wn.Height/2)*pitch + pitch/2
			if row(mid) <= 0 {
				t.Fatal("no picture drawn")
			}
		})
	}
}

// On a QD-OLED, letterboxing must be pure black. The bars
// inside the tube (letterbox lines of a cropped scope source, pillarbox
// samples of a 1.66 one) are PQ code 0 at the output: no black lift, no
// halation spill or mask, no diffusion, no beam spread or decay tail and
// no dither, over several refreshes of a rolling beam; the picture's own
// blacks (SMPTE bars) still get the lift.
func TestDVDTubeBarsArePQZero(t *testing.T) {
	testenv.RequireGPU(t)
	path := phase0Clip(t, "a3_smpte_bars.mkv")
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	dec, err := media.Open(path)
	if err != nil {
		t.Fatalf("headless fixture: %v", err)
	}
	defer dec.Close()
	frame, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer frame.Close()
	const w, h, lift = 1920, 1080, .2
	one := media.Rate{Num: 1, Den: 1}
	for _, s := range []struct {
		name           string
		width, height  int
		sar            media.Rate
		lines          int
		letter, pillar bool
	}{
		{"scope 1920x800", 1920, 800, one, 480, true, false},
		{"1.66 1660x1000", 1660, 1000, one, 480, false, true},
		// a cropped NTSC scope file resampled up to PAL's 576 lines.
		{"NTSC scope 720x356 on 576", 720, 356, media.Rate{Num: 32, Den: 27}, 576, true, false},
		{"NTSC DAR 1 720x480 on 576", 720, 480, media.Rate{Num: 2, Den: 3}, 576, false, true},
	} {
		t.Run(s.name, func(t *testing.T) {
			c := config.Default()
			c.NominalHz, c.PeakNits, c.ReferenceNits, c.TubeLines, c.TubePrimaries = 240, 400, 270, s.lines, "trinitron"
			c.BlackLift, c.Diffusion, c.Halation, c.PhosphorDecay = lift, .07, .1, .25
			c.DamperWires, c.SVM = 2, .3 // the wires cross the pillarbox bars; svm moves light only within lines
			meta := media.Metadata{Width: s.width, Height: s.height, FrameRate: media.Rate{Num: 24, Den: 1}, SAR: s.sar, Color: media.Color{Primaries: "bt709"}}
			v, err := planVariant(c, meta, w, h)
			if err != nil {
				t.Fatal(err)
			}
			sp := v.Setup
			wn := sp.Window
			if sp.Lines != s.lines {
				t.Fatalf("%d tube lines, want %d", sp.Lines, s.lines)
			}
			if got := wn.Height < sp.Lines; got != s.letter {
				t.Fatalf("letterbox %v, window %+v", got, wn)
			}
			if got := wn.Width < sp.Samples; got != s.pillar {
				t.Fatalf("pillarbox %v, window %+v (samples %d)", got, wn, sp.Samples)
			}
			var all []*gpu.Texture
			alloc := func(tw, th int) *gpu.Texture {
				x, err := d.NewTexture(tw, th, 16)
				if err != nil {
					t.Fatal(err)
				}
				all = append(all, x)
				return x
			}
			defer func() {
				d.Finish()
				for _, x := range all {
					x.Close()
				}
			}()
			native := alloc(sp.NativeWidth(), sp.Lines)
			blur := alloc(BlurWidth(sp, native.Width), native.Height)
			lk, err := NewLookTextures(d, []pictureSetup{sp}, []*gpu.Texture{native}, w, h)
			defer lk.Close()
			if err != nil {
				t.Fatal(err)
			}
			if lk.low[0] == nil {
				t.Fatal("glass passes off")
			}
			hw, hh := (w+look.Downsample-1)/look.Downsample, (h+look.Downsample-1)/look.Downsample
			var slots [3]*pictureSlot
			for i := range slots {
				slots[i] = &pictureSlot{texture: alloc(w, h), halo: alloc(hw, hh)}
				if err := drawPicture(context.Background(), d, slots[i], lk, sp, 0, native, blur, frame.AVFrame(), nil, nil); err != nil {
					t.Fatal(err)
				}
			}
			// The refresh uniforms as the player builds them (native_run.go, renderLoop.beam).
			request := budget.Request{WhiteNits: c.WhiteNits, PeakNits: c.PeakNits, Gain: c.Gain, MaskTransmission: v.MaskTransmission, ScanlineTransmission: v.ScanTransmission, WhiteLuminance: v.White,
				SteadyNits: c.BlackLift, SteadyFraction: c.Halation, HaloStrobe: c.HalationStrobe, HaloMask: c.HalationMask}
			b, err := budget.Compute(request)
			if err != nil {
				t.Fatal(err)
			}
			frameRect := sp.PictureFrame()
			p := gpu.RefreshParameters{Gain: float32(c.Gain), Beam: true, FPH: 4, Mask: true, MaskSize: float32(c.MaskSize), MaskStrength: float32(c.MaskStrength), MaskCut: float32(c.EffectiveMaskCut()),
				MaskType: v.MaskType, MaskStripe: v.MaskStripe, MaskCell: v.MaskCell, SlotNits: float32(b.SlotNits), PeakNits: float32(c.PeakNits), ReferenceNits: float32(c.ReferenceNits), AbsolutePQ: true,
				Encode: true, Dither: true, PhosphorDecay: float32(c.PhosphorDecay), BlackLift: lift, Picture: frameRect,
				HaloNits: float32(b.ReserveNits), HaloShape: float32(c.HalationShape), HaloPeakNits: float32(b.HaloPeakNits), HaloMask: float32(c.HalationMask),
				Halos: [3]*gpu.Texture{slots[0].halo, slots[1].halo, slots[2].halo}, DamperRows: v.DamperRows, DamperStrength: float32(c.DamperStrength)}
			out := alloc(w, h)
			inFrame := func(x, y int) bool {
				qx, qy := float32(x)+.5, float32(y)+.5
				return qx >= frameRect[0] && qx < frameRect[2] && qy >= frameRect[1] && qy < frameRect[3]
			}
			// Some field light (beam spread, diffusion) must reach the bars
			// inside the tube, or the clamp is untested.
			field, err := slots[0].texture.Readback()
			if err != nil {
				t.Fatal(err)
			}
			rc := sp.Rect
			leak := float32(0)
			bars := 0
			for y := rc.ClipTop; y < rc.ClipTop+rc.ClipHeight; y++ {
				for x := rc.ClipLeft; x < rc.ClipLeft+rc.ClipWidth; x++ {
					if !inFrame(x, y) {
						bars++
						leak = max(leak, field[(y*w+x)*4], field[(y*w+x)*4+1], field[(y*w+x)*4+2])
					}
				}
			}
			if bars == 0 || leak <= 0 {
				t.Fatalf("no bars inside the tube (%d px) or no field light in them (%g): frame %v rect %+v", bars, leak, frameRect, rc)
			}
			minLift := math.Inf(1)
			for i, phase := range []float32{0, .2, .45, .7, .95} {
				p.Phase, p.TemporalSeed = phase, uint32(100+i)
				if err := d.Refresh(out, slots[i%3].texture, slots[(i+2)%3].texture, slots[(i+1)%3].texture, p); err != nil {
					t.Fatal(err)
				}
				d.Finish()
				px, err := out.Readback()
				if err != nil {
					t.Fatal(err)
				}
				for y := range h {
					for x := range w {
						o := px[(y*w+x)*4:][:3]
						if !inFrame(x, y) {
							if o[0] != 0 || o[1] != 0 || o[2] != 0 {
								t.Fatalf("refresh %d: bar pixel (%d,%d) = %v, want PQ code 0 (frame %v)", i, x, y, o, frameRect)
							}
							continue
						}
						for ch := range 3 {
							minLift = math.Min(minLift, budget.PQDecode(float64(o[ch])))
						}
					}
				}
			}
			// Picture blacks keep the lift (10-bit PQ quantisation and dither).
			if minLift < .8*lift {
				t.Fatalf("darkest picture pixel %g nits, want the %g nit lift", minLift, lift)
			}
			t.Logf("frame %v in tube %+v: %d bar px (field light up to %g) at PQ 0; picture min %.3f nits", frameRect, rc, bars, leak, minLift)
		})
	}
}

func win(left, top, width, height int) signal.Window {
	return signal.Window{Left: left, Top: top, Width: width, Height: height}
}
