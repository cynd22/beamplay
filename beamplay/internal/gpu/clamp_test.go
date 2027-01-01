package gpu

import (
	"beamplay/internal/beamref"
	"beamplay/internal/budget"
	"beamplay/internal/testenv"
	"math"
	"testing"
)

func TestClampCounterAndEncodedCeiling(t *testing.T) {
	d := device(t)
	current := texture(t, d, 64, 1, 32)
	out := texture(t, d, 64, 1, 32)
	pixels := make([]float32, 64*4)
	for i := 0; i < 64; i++ {
		copy(pixels[4*i:], []float32{.4, .3, .2, 1})
	}
	// Multiple offending channels still count as one clamped pixel.
	pixels[0], pixels[1], pixels[2] = 4, 5, 6
	pixels[4], pixels[5] = -.1, -2
	pixels[8] = float32(math.NaN())
	pixels[12] = float32(math.Inf(1))
	pixels[16] = float32(math.Inf(-1))
	expected := uint64(0)
	for i := 0; i < 64; i++ {
		bad := false
		for ch := 0; ch < 3; ch++ {
			_, clamped := budget.Clamp(float64(pixels[4*i+ch])*100, 400)
			bad = bad || clamped
		}
		if bad {
			expected++
		}
	}
	if err := current.UploadRGBA(pixels); err != nil {
		t.Fatal(err)
	}
	params := RefreshParameters{Gain: 1, SlotNits: 100, PeakNits: 400, ReferenceNits: 270, CountClamps: true}
	for _, encode := range []bool{false, true} {
		params.Encode = encode
		if err := d.Refresh(out, current, current, current, params); err != nil {
			t.Fatal(err)
		}
		// Completion waits belong only to this offline test. The safety API polls.
		d.Finish()
		feedback := d.PollClamps()
		if !feedback.Valid || feedback.Pending != 0 || feedback.Submitted != 1 || feedback.Completed != 1 || feedback.ClampedPixels != expected {
			t.Fatalf("encode=%t feedback=%+v expected_clamped_pixels=%d", encode, feedback, expected)
		}
		t.Logf("encode=%t feedback=%+v", encode, feedback)
		if encode {
			data, err := out.Readback()
			if err != nil {
				t.Fatal(err)
			}
			ceiling := budget.PQEncode(.95 * 400 * 203 / 270)
			for i := 0; i < 64; i++ {
				for ch := 0; ch < 3; ch++ {
					code := float64(data[4*i+ch])
					if math.IsNaN(code) || math.IsInf(code, 0) || code < 0 || code > ceiling+2e-6 {
						t.Fatalf("encoded unsafe output pixel=%d ch=%d code=%g ceiling=%g", i, ch, code, ceiling)
					}
				}
			}
		}
		if !d.ResetClamps() || d.PollClamps().Valid {
			t.Fatal("idle reset did not clear feedback validity")
		}
	}
	current.Clear(.4, .3, .2, 1)
	if err := d.Refresh(out, current, current, current, params); err != nil {
		t.Fatal(err)
	}
	d.Finish()
	if f := d.PollClamps(); !f.Valid || f.ClampedPixels != 0 {
		t.Fatalf("under-budget refresh counted a clamp: %+v", f)
	}
}

func TestClampCounterCumulativeAndNoGoAllocations(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	d := device(t)
	current := texture(t, d, 8, 8, 32)
	out := texture(t, d, 8, 8, 32)
	current.Clear(4, 5, 6, 1)
	params := RefreshParameters{Gain: 1, SlotNits: 100, PeakNits: 400, ReferenceNits: 270, CountClamps: true, Encode: true}
	if err := d.Refresh(out, current, current, current, params); err != nil {
		t.Fatal(err)
	}
	d.Finish()
	d.PollClamps()
	if !d.ResetClamps() {
		t.Fatal("idle reset refused")
	}
	var refreshErr error
	allocs := testing.AllocsPerRun(100, func() {
		refreshErr = d.Refresh(out, current, current, current, params)
		d.Finish()
		d.PollClamps()
	})
	if refreshErr != nil || allocs != 0 {
		t.Fatalf("counted refresh allocated %g Go objects: %v", allocs, refreshErr)
	}
	feedback := d.PollClamps()
	if !feedback.Valid || feedback.Submitted != 101 || feedback.Completed != 101 || feedback.ClampedPixels != 101*64 {
		t.Fatalf("cumulative feedback mismatch: %+v", feedback)
	}
	if allocs := testing.AllocsPerRun(100, func() { d.PollClamps() }); allocs != 0 {
		t.Fatalf("nonblocking poll allocated %g Go objects", allocs)
	}
	t.Logf("counted_refresh_go_allocs=%g feedback=%+v", allocs, feedback)
}

func TestDitherAtPhysicalCeiling(t *testing.T) {
	d := device(t)
	current := texture(t, d, 8, 8, 32)
	out := texture(t, d, 8, 8, 32)
	current.Clear(1, 1, 1, 1)
	params := RefreshParameters{Gain: 1, SlotNits: 380, PeakNits: 400, ReferenceNits: 270, Encode: true, Dither: true, CountClamps: true}
	for _, mode := range []struct{ absolute, dither bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		absolute := mode.absolute
		params.Dither = mode.dither
		params.AbsolutePQ = absolute
		scale := 203.0 / 270.0
		if absolute {
			scale = 1
		}
		ceiling := budget.PQEncode(380 * scale)
		for seed := uint32(0); seed < 8; seed++ {
			params.TemporalSeed = seed
			if err := d.Refresh(out, current, current, current, params); err != nil {
				t.Fatal(err)
			}
			data, err := out.Readback()
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 64; i++ {
				code := float64(data[i*4])
				quantized := math.Round(code*1023) / 1023
				if code > ceiling || quantized > ceiling {
					t.Fatalf("dither exceeded ceiling absolute=%t seed=%d code=%g quantized=%g ceiling=%g", absolute, seed, code, quantized, ceiling)
				}
			}
			d.Finish()
		}
	}
	if f := d.PollClamps(); !f.Valid || f.ClampedPixels != 0 {
		t.Fatalf("ceiling equality counted a physical violation: %+v", f)
	}
}

// Run this tiny test under headless synchronization validation. Counting
// changes feedback only: both shader variants must preserve the same ceiling.
func TestCountedAndUncountedEncodedCeilingParity(t *testing.T) {
	d := device(t)
	current := texture(t, d, 8, 8, 32)
	counted := texture(t, d, 8, 8, 32)
	uncounted := texture(t, d, 8, 8, 32)
	data := make([]float32, 64*4)
	for i := 0; i < 64; i++ {
		copy(data[i*4:], []float32{4, -1, .3, 1})
	}
	data[0] = float32(math.NaN())
	data[4] = float32(math.Inf(1))
	if err := current.UploadRGBA(data); err != nil {
		t.Fatal(err)
	}
	p := RefreshParameters{FPH: 4, Phase: .25, Beam: false, Gain: 1, SlotNits: 100, PeakNits: 400, ReferenceNits: 270, Encode: true, Dither: true}
	for _, absolute := range []bool{false, true} {
		p.AbsolutePQ = absolute
		p.CountClamps = true
		if err := d.Refresh(counted, current, current, current, p); err != nil {
			t.Fatal(err)
		}
		p.CountClamps = false
		if err := d.Refresh(uncounted, current, current, current, p); err != nil {
			t.Fatalf("uncounted dispatch refused: %v", err)
		}
		want, err := counted.Readback()
		if err != nil {
			t.Fatal(err)
		}
		got, err := uncounted.Readback()
		if err != nil {
			t.Fatal(err)
		}
		scale := 203.0 / 270.0
		if absolute {
			scale = 1
		}
		ceiling := budget.PQEncode(.95 * 400 * scale)
		for i := range got {
			if math.Abs(float64(got[i]-want[i])) > 1e-6 {
				t.Fatalf("counting changed output absolute=%t component=%d counted=%g uncounted=%g", absolute, i, want[i], got[i])
			}
			if i%4 != 3 && (math.IsNaN(float64(got[i])) || math.IsInf(float64(got[i]), 0) || float64(got[i]) < 0 || float64(got[i]) > ceiling) {
				t.Fatalf("uncounted ceiling violated absolute=%t component=%d code=%g ceiling=%g", absolute, i, got[i], ceiling)
			}
		}
		d.Finish()
		if f := d.PollClamps(); !f.Valid || f.ClampedPixels != 64 || f.Submitted != 1 || f.Completed != 1 || f.ClampsSkipped != 0 {
			t.Fatalf("counted feedback: %+v", f)
		}
		if !d.ResetClamps() {
			t.Fatal("idle reset refused")
		}
	}
}

// Positive clamp feedback is diagnostic only: an older offending job's
// latched count must not change the next refresh's beam output.
func TestClampFeedbackNeverChangesBeam(t *testing.T) {
	d := device(t)
	current := texture(t, d, 8, 8, 32)
	actual := texture(t, d, 8, 8, 32)
	current.Clear(4, 5, 6, 1)
	p := RefreshParameters{FPH: 4, Phase: .25, Gain: 1, SlotNits: 100, PeakNits: 400, ReferenceNits: 270, CountClamps: true}
	if err := d.Refresh(actual, current, current, current, p); err != nil {
		t.Fatal(err)
	}
	d.Finish()
	if f := d.PollClamps(); f.ClampedPixels != 64 {
		t.Fatalf("offending job not counted: %+v", f)
	}
	current.Clear(.2, .3, .4, 1)
	p.Beam, p.Gain = true, .7
	if err := d.Refresh(actual, current, current, current, p); err != nil {
		t.Fatal(err)
	}
	got, err := actual.Readback()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(got); i += 4 {
		y := (i / 4) / current.Width
		picture := beamref.RGB{.2, .3, .4}
		want := beamref.Emit(beamref.History{picture, picture, picture}, float64(p.Phase), (float64(y)+.5)/float64(current.Height), float64(p.FPH), float64(p.Gain))
		for ch := range want {
			if math.Abs(float64(got[i+ch])-want[ch]) > 1e-6 {
				t.Fatalf("beam output pixel=%d channel=%d got=%g want=%g", i/4, ch, got[i+ch], want[ch])
			}
		}
	}
	d.Finish()
	d.PollClamps()
	if !d.ResetClamps() {
		t.Fatal("idle reset refused")
	}
}
