package gpu

import (
	"beamplay/internal/budget"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

func TestBorrowedGPUAndTextureLifetimeHeadlessly(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	owner := device(t)
	source := texture(t, owner, 16, 8, 32)
	source.Clear(.25, .5, 1, 1)
	ownedTarget := texture(t, owner, 16, 8, 32)
	borrowed, e := NewBorrowed(owner.NativeHandle())
	if e != nil {
		t.Fatal(e)
	}
	target, e := borrowed.WrapTexture(ownedTarget.NativeHandle())
	if e != nil {
		t.Fatal(e)
	}
	if n := testing.AllocsPerRun(100, func() {
		if e := target.Rebind(ownedTarget.NativeHandle()); e != nil {
			panic(e)
		}
	}); n != 0 {
		t.Fatal("target rebind allocates", n)
	}
	if e = borrowed.Refresh(target, source, source, source, RefreshParameters{FPH: 4, Gain: .7}); e != nil {
		t.Fatal(e)
	}
	borrowed.Finish()
	target.Close()
	borrowed.Close()
	// Both borrowed destructors leave the original GPU and texture usable.
	p, e := ownedTarget.Readback()
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < len(p); i += 4 {
		if math.Abs(float64(p[i])-.175) > 1e-6 || math.Abs(float64(p[i+1])-.35) > 1e-6 || math.Abs(float64(p[i+2])-.7) > 1e-6 {
			t.Fatal("borrowed ownership damaged original texture")
		}
	}
}

func TestBorrowedTextureRebindUpdatesShape(t *testing.T) {
	d := device(t)
	first := texture(t, d, 16, 8, 16)
	second := texture(t, d, 32, 24, 32)
	target, err := d.WrapTexture(first.NativeHandle())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeTestTexture(d, target) })
	for _, source := range []*Texture{second, first} {
		handle := source.NativeHandle()
		before := d.Diagnostics().ObjectCalls
		if err := target.Rebind(handle); err != nil {
			t.Fatal(err)
		}
		after := d.Diagnostics().ObjectCalls
		// The second Diagnostics snapshot also takes one guard.
		if after-before != 2 {
			t.Fatalf("rebind took %d object guards, want one", after-before-1)
		}
		if target.Width != source.Width || target.Height != source.Height || target.Bits != source.Bits || target.NativeHandle() != handle {
			t.Fatalf("rebind metadata/handle does not match %dx%d/%d", source.Width, source.Height, source.Bits)
		}
	}
}

func TestGPUOutputPQBothHypothesesAndHeadroom(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	source := texture(t, d, 16, 8, 32)
	out := texture(t, d, 16, 8, 32)
	for _, absolute := range []bool{false, true} {
		for _, brightness := range []float32{0, .0001, .01, .25, 1, 2} {
			source.Clear(brightness, brightness, brightness, 1)
			p := RefreshParameters{FPH: 4, Gain: 1, SlotNits: 380, PeakNits: 400, ReferenceNits: 270, Encode: true, AbsolutePQ: absolute}
			if e := d.Refresh(out, source, source, source, p); e != nil {
				t.Fatal(e)
			}
			got, e := out.Readback()
			if e != nil {
				t.Fatal(e)
			}
			physical := math.Min(float64(brightness)*380, 380)
			mapping := budget.PQRelative
			if absolute {
				mapping = budget.PQAbsolute
			}
			want, e := budget.Encode(physical, 270, mapping)
			if e != nil {
				t.Fatal(e)
			}
			cap, _ := budget.Encode(380, 270, mapping)
			want = math.Min(want, math.Floor(cap*1023-.0001)/1023)
			if math.Abs(float64(got[0])-want) > 3e-5 {
				t.Fatalf("PQ hypothesis_absolute=%v brightness%g GPU%g CPU%g", absolute, brightness, got[0], want)
			}
		}
	}
	source.Clear(.5, .5, .5, 1)
	p := RefreshParameters{FPH: 4, Gain: 1, SlotNits: 380, PeakNits: 400, ReferenceNits: 270, Encode: true, Dither: true}
	if e := d.Refresh(out, source, source, source, p); e != nil {
		t.Fatal(e)
	}
	a, e := out.Readback()
	if e != nil {
		t.Fatal(e)
	}
	p.TemporalSeed = 1
	if e = d.Refresh(out, source, source, source, p); e != nil {
		t.Fatal(e)
	}
	b, e := out.Readback()
	if e != nil {
		t.Fatal(e)
	}
	changed := false
	want, _ := budget.Encode(190, 270, budget.PQRelative)
	for i := 0; i < len(a); i += 4 {
		if a[i] != b[i] {
			changed = true
		}
		if math.Abs(float64(a[i])-want) > .5001/1023+3e-5 {
			t.Fatal("dither escaped half-code-value bound")
		}
	}
	if !changed {
		t.Fatal("dither did not change with MSC seed")
	}
}

func TestSurfaceMaskRemainsFixedWhenPictureFitChanges(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 64, 32
	field := texture(t, d, w, h, 32)
	out := texture(t, d, w, h, 32)
	p := RefreshParameters{FPH: 4, Gain: 1, Mask: true, MaskSize: 2, MaskStrength: .7, MaskCut: .7}
	var masks [2][]float32
	for fit, left := range []int{4, 13} {
		pixels := make([]float32, w*h*4)
		for y := 2; y < h-2; y++ {
			for x := left; x < w-left; x++ {
				i := (y*w + x) * 4
				pixels[i] = .5
				pixels[i+1] = .5
				pixels[i+2] = .5
				pixels[i+3] = 1
			}
		}
		if e := field.UploadRGBA(pixels); e != nil {
			t.Fatal(e)
		}
		if e := d.Refresh(out, field, field, field, p); e != nil {
			t.Fatal(e)
		}
		got, e := out.Readback()
		if e != nil {
			t.Fatal(e)
		}
		masks[fit] = got
	}
	for y := 2; y < h-2; y++ {
		for x := 13; x < w-13; x++ {
			i := (y*w + x) * 4
			for ch := 0; ch < 3; ch++ {
				if masks[0][i+ch] != masks[1][i+ch] {
					t.Fatalf("surface mask moved atpixel x%d y%d", x, y)
				}
			}
		}
	}
}
