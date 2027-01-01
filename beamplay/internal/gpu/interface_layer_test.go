package gpu

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"slices"
	"testing"

	"beamplay/internal/budget"
	"beamplay/internal/panel"
)

// The normal refresh entry point draws through both display backends. Compare
// exact readbacks at the same phase and dither seed after showing and hiding.
func TestInterfaceLayerOnRefresh(t *testing.T) {
	d := device(t)
	const w, h = 16, 8
	in, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	in.Clear(.45, .3, .7, 1)
	p := RefreshParameters{FPH: 2.5, Gain: 1, Beam: true, Encode: true, Dither: true, AbsolutePQ: true, ReferenceNits: 270, PeakNits: 50, SlotNits: 45}
	render := func() []float32 {
		t.Helper()
		if err := d.Refresh(out, in, in, in, p); err != nil {
			t.Fatal(err)
		}
		pixels, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		return pixels
	}
	img := image.NewRGBA(image.Rect(0, 0, 3, 3))
	img.SetRGBA(0, 0, color.RGBA{255, 255, 255, 255})
	img.SetRGBA(1, 0, color.RGBA{64, 64, 64, 128})
	for _, absolute := range []bool{false, true} {
		p.AbsolutePQ = absolute
		for seed := 0; seed < 4; seed++ {
			p.PeakNits = 50
			if seed >= 2 {
				p.PeakNits = 400
			}
			p.Beam = seed%2 == 0
			p.Phase = float32(seed) * .25
			p.TemporalSeed = uint32(seed)
			before := render()
			// Resize a visible texture, then replace its contents in place.
			for _, size := range []int{1, 3} {
				blank := image.NewRGBA(image.Rect(0, 0, size, size))
				if err := d.SetInterface(blank); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(render(), before) {
					t.Fatal("transparent replacement changed picture")
				}
			}
			if err := d.SetInterface(img); err != nil {
				t.Fatal(err)
			}
			got := render()
			mapping := budget.PQRelative
			if absolute {
				mapping = budget.PQAbsolute
			}
			ceiling, _ := budget.Encode(.95*float64(p.PeakNits), float64(p.ReferenceNits), mapping)
			uiCode, _ := budget.Encode(min(80, .95*float64(p.PeakNits)), float64(p.ReferenceNits), mapping)
			white := math.Floor(uiCode*1023-.0001) / 1023
			for i, v := range got {
				want := float64(before[i])
				if i%4 != 3 {
					switch i / 4 {
					case (h-3)*w + w - 3:
						want = white
					case (h-3)*w + w - 2:
						want = want*(1-128./255) + white*64/255
					default:
						if v != before[i] {
							t.Fatalf("outside ink changed at %d", i)
						}
					}
					if math.Round(float64(v)*1023)/1023 > ceiling {
						t.Fatalf("ceiling exceeded at %d", i)
					}
				}
				if math.Abs(float64(v)-want) > 2e-5 {
					t.Fatalf("seed %d absolute %v component %d got %g want %g", seed, absolute, i, v, want)
				}
			}
			if err := d.SetInterface(nil); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(render(), before) {
				t.Fatal("hidden image differs from baseline")
			}
		}
	}
}

// Alternate visibility on the same 4K picture, outside the timed blocks.
// Timings cover CPU submission and drained GPU work for the refresh only.
func TestInterfaceLayerCost4K(t *testing.T) {
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("set BEAMPLAY_COST_TESTS=1 to measure GPU cost")
	}
	d := device(t)
	const w, h = 3840, 2160
	in, out := texture(t, d, w, h, 16), texture(t, d, w, h, 16)
	in.Clear(.25, .3, .2, 1)
	img := image.NewRGBA(image.Rect(0, 0, 1240, 1960))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{180, 190, 185, 255}), image.Point{}, draw.Src)
	p := RefreshParameters{FPH: 2.5, Gain: 1, Beam: true, Mask: true, MaskSize: 2, MaskStrength: .7, MaskCut: .7, PhosphorDecay: .25, Encode: true, AbsolutePQ: true, Dither: true, ReferenceNits: 270, PeakNits: 400, SlotNits: 120}
	refresh := func() error { return d.Refresh(out, in, in, in, p) }
	const rounds = 4
	var hidden, visible float64
	for i := range 2 * rounds {
		shown := i%4 == 1 || i%4 == 2
		var frame *image.RGBA
		if shown {
			frame = img
		}
		if err := d.SetInterface(frame); err != nil {
			t.Fatal(err)
		}
		cost := gpuCost(t, d, refresh)
		if shown {
			visible += cost / rounds
		} else {
			hidden += cost / rounds
		}
	}
	t.Logf("4K per refresh: hidden %.3f ms, visible %.3f ms, difference %+.3f ms", hidden, visible, visible-hidden)
}

// Compare the shader arrow to the same arrow painted into a reference bitmap.
// The production image is a single pixel even when the pointer is far away.
func TestInterfaceCursorAcrossPicture(t *testing.T) {
	d := device(t)
	const w, h = 80, 64
	in, out := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	in.Clear(.15, .22, .07, 1)
	p := RefreshParameters{FPH: 2.5, Gain: 1, Beam: true, Encode: true, AbsolutePQ: true, PeakNits: 400, ReferenceNits: 270, SlotNits: 100}
	render := func() []float32 {
		t.Helper()
		if err := d.Refresh(out, in, in, in, p); err != nil {
			t.Fatal(err)
		}
		px, err := out.Readback()
		if err != nil {
			t.Fatal(err)
		}
		return px
	}
	set := func(img *image.RGBA) {
		t.Helper()
		if err := d.SetInterface(img); err != nil {
			t.Fatal(err)
		}
	}
	baseline := render()
	marker := image.NewRGBA(image.Rect(0, 0, 1, 1))
	marker.SetRGBA(0, 0, color.RGBA{90, 60, 30, 255})
	for _, at := range []image.Point{{0, 0}, {25, 12}, {w - 1, h - 1}} {
		set(marker)
		d.SetInterfaceCursor(at, 2)
		got := render()
		d.SetInterfaceCursor(image.Point{}, 0)
		reference := image.NewRGBA(image.Rect(0, 0, w, h))
		reference.SetRGBA(w-1, h-1, marker.RGBAAt(0, 0))
		panel.DrawCursor(reference, at, 2)
		set(reference)
		want := render()
		for i, v := range got {
			if math.Abs(float64(v-want[i])) > 2e-6 {
				t.Fatalf("pointer %v pixel %d component %d: %g want %g", at, i/4, i%4, v, want[i])
			}
		}
	}
	set(nil)
	if !slices.Equal(baseline, render()) {
		t.Fatal("cursor left pixels after hide")
	}
}
