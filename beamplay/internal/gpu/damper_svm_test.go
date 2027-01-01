package gpu

import (
	"beamplay/internal/budget"
	"beamplay/internal/look"
	"beamplay/internal/signal"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

// Damper wires in the refresh pass: on a white field each row keeps
// look.DamperFactor of its light (both beam on and off), on black nothing
// changes, they never brighten a pixel (so the 0.95 x peak budget is
// untouched), they need the mask, and with output encoding a wire over a
// bar outside the picture frame leaves the bar at PQ code 0.
func TestOffscreenDamperWires(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 24, 300
	rows := [2]float32{100.3, 200.5}
	white, black := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	white.Clear(1, 1, 1, 1)
	black.Clear(0, 0, 0, 1)
	plain, wired := texture(t, d, w, h, 32), texture(t, d, w, h, 32)
	for _, beam := range []bool{false, true} {
		for _, typ := range []int{look.MaskMG, look.MaskRGB} {
			p := RefreshParameters{FPH: 2.5, Phase: .4, Gain: 1, Beam: beam, Mask: true, MaskSize: 3, MaskStrength: .5, MaskCut: .5, MaskType: typ, MaskStripe: 2, MaskCell: 4}
			if err := d.Refresh(plain, white, white, white, p); err != nil {
				t.Fatal(err)
			}
			p.DamperRows, p.DamperStrength = rows, look.DamperStrength
			if err := d.Refresh(wired, white, white, white, p); err != nil {
				t.Fatal(err)
			}
			a, _ := plain.Readback()
			b, _ := wired.Readback()
			seen := 0.0
			for y := range h {
				want := look.DamperFactor(y, [2]float64{float64(rows[0]), float64(rows[1])}, look.DamperStrength)
				for x := range w {
					for c := range 3 {
						i := (y*w+x)*4 + c
						if b[i] > a[i]+1e-7 {
							t.Fatalf("beam %t type %d (%d,%d): wire brightened %g -> %g", beam, typ, x, y, a[i], b[i])
						}
						if a[i] > 0 {
							if r := float64(b[i] / a[i]); math.Abs(r-want) > 2e-4 {
								t.Fatalf("beam %t type %d row %d: kept %g, want %g", beam, typ, y, r, want)
							}
						}
					}
				}
				seen = math.Max(seen, 1-want)
			}
			if seen < .2 {
				t.Fatalf("no visible wire on white (deepest row lost %g)", seen)
			}
			// Black: identical (zero) with and without the wires.
			if err := d.Refresh(wired, black, black, black, p); err != nil {
				t.Fatal(err)
			}
			b, _ = wired.Readback()
			for i, v := range b {
				if i%4 != 3 && v != 0 {
					t.Fatalf("black field lit at %d: %g", i, v)
				}
			}
			// Mask off: no wires.
			p.Mask = false
			if err := d.Refresh(wired, white, white, white, p); err != nil {
				t.Fatal(err)
			}
			b, _ = wired.Readback()
			p.DamperStrength = 0
			if err := d.Refresh(plain, white, white, white, p); err != nil {
				t.Fatal(err)
			}
			a, _ = plain.Readback()
			for i := range a {
				if a[i] != b[i] {
					t.Fatalf("mask off: wires drawn at %d (%g vs %g)", i, b[i], a[i])
				}
			}
		}
	}
	// Encoded output: a white field, picture frame rows 150..300 (a wire at
	// row 100 lies in the "bar" above it). Bars stay PQ code 0; the wire at
	// 200 still shows, and no pixel exceeds the ceiling code.
	const peak = 400
	b, err := budget.Compute(budget.Request{WhiteNits: 230, PeakNits: peak, Gain: 1, MaskTransmission: .75, ScanlineTransmission: 1})
	if err != nil {
		t.Fatal(err)
	}
	p := RefreshParameters{FPH: 2.5, Phase: .4, Gain: 1, Beam: true, Mask: true, MaskSize: 3, MaskStrength: .5, MaskCut: .5, SlotNits: float32(b.SlotNits), PeakNits: peak, ReferenceNits: 270, AbsolutePQ: true, Encode: true,
		BlackLift: .2, Picture: [4]float32{0, 150, w, h}, DamperRows: rows, DamperStrength: 1}
	out := texture(t, d, w, h, 32)
	if err := d.Refresh(out, white, white, white, p); err != nil {
		t.Fatal(err)
	}
	px, _ := out.Readback()
	ceiling := float32(math.Floor(budget.PQEncode(budget.Headroom*peak)*1023-1e-4) / 1023)
	for y := range h {
		for x := range w {
			for c := range 3 {
				v := px[(y*w+x)*4+c]
				if y < 150 && v != 0 {
					t.Fatalf("bar pixel (%d,%d) = %g, want PQ 0", x, y, v)
				}
				if v > ceiling+1e-6 {
					t.Fatalf("(%d,%d) code %g above the ceiling %g", x, y, v, ceiling)
				}
			}
		}
	}
	if px[(200*w+1)*4+1] >= px[(250*w+1)*4+1] {
		t.Fatalf("wire at row 200 not darker in the picture: %g vs %g", px[(200*w+1)*4+1], px[(250*w+1)*4+1])
	}
}

// Scan velocity modulation in the horizontal beam pre-pass matches its CPU
// reference (signal.SVMRow, then the spot) with the brightness spot and the
// fixed one; strength 0 is the old pass exactly.
func TestOffscreenSVMMatchesCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 32, 2
	vals := []float32{0, 0, .02, .1, 1, 1, .05, .5, .5, .9, 0, 0, .3, 1, 1, 1, .01, .7, 0, .2, .6, .6, .6, .02, 0, 1, .4, .1, .1, .1, .8, .8}
	pix := make([]float32, w*h*4)
	for y := range h {
		for x := range w {
			v := vals[(x+7*y)%w]
			pix[(y*w+x)*4+0], pix[(y*w+x)*4+1], pix[(y*w+x)*4+2], pix[(y*w+x)*4+3] = v, v*v, 1-v, 1
		}
	}
	src := texture(t, d, w, h, 32)
	if err := src.UploadRGBA(pix); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		width     int
		sigma     float32
		sw, sd    float32
		svm       float32
		svmTexels int
		label     string
	}{
		{2 * w, 1.89, .42, .30, .3, 2, "spot 2x"},
		{4 * w, .4725, .42, .30, 1, 1, "spot 4x strong"},
		{4 * w, .5, .32, .32, .3, 3, "fixed 4x"},
	} {
		out := texture(t, d, tc.width, h, 32)
		if err := d.BlurHorizontalSVM(out, src, tc.sigma, tc.sw, tc.sd, SVM{Strength: tc.svm, Width: tc.svmTexels}); err != nil {
			t.Fatal(err)
		}
		got, _ := out.Readback()
		for y := range h {
			row := make([][3]float64, w)
			for x := range row {
				for c := range 3 {
					row[x][c] = float64(pix[(y*w+x)*4+c])
				}
			}
			mod := signal.SVMRow(row, float64(tc.svm), tc.svmTexels)
			changed := false
			for x := range row {
				changed = changed || mod[x] != row[x]
			}
			if !changed {
				t.Fatalf("%s: SVM changed nothing (test row too flat)", tc.label)
			}
			for c := range 3 {
				ch := make([]float64, w)
				for x := range ch {
					ch[x] = mod[x][c]
				}
				want := signal.HSpotRow(ch, tc.width, float64(tc.sigma), float64(tc.sw), float64(tc.sd))
				for x := range want {
					if g := float64(got[(y*tc.width+x)*4+c]); math.Abs(g-want[x]) > 5e-5 {
						t.Fatalf("%s row %d ch %d x %d: got %g want %g", tc.label, y, c, x, g, want[x])
					}
				}
			}
		}
		off, base := texture(t, d, tc.width, h, 32), texture(t, d, tc.width, h, 32)
		if err := d.BlurHorizontalSVM(off, src, tc.sigma, tc.sw, tc.sd, SVM{}); err != nil {
			t.Fatal(err)
		}
		if err := d.BlurHorizontalSpot(base, src, tc.sigma, tc.sw, tc.sd); err != nil {
			t.Fatal(err)
		}
		a, _ := off.Readback()
		b, _ := base.Readback()
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("%s: svm 0 differs from the old pass at %d", tc.label, i)
			}
		}
	}
	if err := d.BlurHorizontalSVM(texture(t, d, w, h, 32), src, 1, .32, .32, SVM{Strength: .3}); err == nil {
		t.Fatal("svm without a width accepted")
	}
}
