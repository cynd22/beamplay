package budget

import (
	"math"
	"math/rand"
	"testing"
)

// Exact budget boundaries must preserve requested light without exceeding
// headroom; black, halo reserves and PQ quantization have distinct endpoints.
func TestBudgetExactCeilingIsNotLowered(t *testing.T) {
	// All terms here are exact binary fractions: equality must not be
	// mistaken for a lowered request in the plain or reserved budget.
	for _, r := range []Request{
		{WhiteNits: 76, PeakNits: 80, Gain: 1, MaskTransmission: 1, ScanlineTransmission: 1},
		{WhiteNits: 48, PeakNits: 80, Gain: 1, MaskTransmission: 1, ScanlineTransmission: 1, SteadyNits: 4, SteadyFraction: .5},
	} {
		got, err := Compute(r)
		if err != nil || got.Lowered || got.WhiteNits != r.WhiteNits || got.SlotNits != r.WhiteNits {
			t.Fatalf("exactly fits: request=%+v result=%+v err=%v", r, got, err)
		}
	}
}

func TestDimAndBlackRequestsDoNotAcquireExtraLight(t *testing.T) {
	for _, white := range []float64{0, .25} {
		for _, halo := range []float64{0, .1} {
			r := Request{WhiteNits: white, PeakNits: 400, Gain: .5, MaskTransmission: .5, ScanlineTransmission: 1,
				SteadyFraction: halo, SteadyNits: .2}
			got, err := Compute(r)
			// The beam slot is four times white because gain and grille each
			// pass half the light. Black lift has its own separate reserve.
			if err != nil || got.Lowered || got.WhiteNits != white || got.SlotNits != 4*white {
				t.Errorf("dim request %+v: %+v, %v", r, got, err)
			}
		}
	}
}

func TestHaloReserveDoesNotRequireBlackLift(t *testing.T) {
	got, err := Compute(Request{WhiteNits: 1000, PeakNits: 400, Gain: 1, MaskTransmission: 1, ScanlineTransmission: 1, SteadyFraction: .25})
	// 304-nit slot + a halo one quarter as bright (76 nits) fills 380.
	if err != nil || !got.Lowered || got.WhiteNits != 304 || got.SlotNits != 304 || got.ReserveNits != 76 || got.HaloPeakNits != 76 {
		t.Fatalf("halo reserve with zero black lift: %+v, %v", got, err)
	}
}

// All mappings preserve zero.
func TestOutputMappingsAcceptExactBlack(t *testing.T) {
	for _, mapping := range []Mapping{PQRelative, PQAbsolute, SCRGBRelative} {
		if got, err := Encode(0, 270, mapping); err != nil || got != 0 {
			t.Errorf("black mapping %s: %g, %v", mapping, got, err)
		}
	}
}

func TestDitherKeepsAnExactlySafeGridLevel(t *testing.T) {
	const reference = 270.0
	checked := 0
	for level := 1; level < 1023; level++ {
		ceiling := physicalPQ(float64(level)/1023, reference, PQRelative)
		peak := ceiling / Headroom
		ceiling = Headroom * peak
		encoded, _ := Encode(ceiling, reference, PQRelative)
		initial := math.Floor(encoded * 1023)
		if initial <= 0 || physicalPQ(initial/1023, reference, PQRelative) != ceiling {
			continue
		}
		// This initial 10-bit level is already safe. The closest 16-bit
		// PNG grid point at or below it must not lose another level.
		want := math.Floor(initial/1023*65535) / 65535
		got, err := DitherPQ(1, 1, 2, 3, peak, reference, PQRelative)
		if err != nil || got != want {
			t.Fatalf("safe exact-grid level %g at peak %g: got %g want %g, err=%v", initial, peak, got, want, err)
		}
		checked++
	}
	if checked == 0 {
		t.Skip("this platform had no exactly equal physical/grid round trips")
	}
	t.Logf("checked %d exactly safe grid levels", checked)
}

func TestDitherKeepsExactlySafeMaximumPQCode(t *testing.T) {
	// At 10000 physical nits, PQ code 1 is both the 10-bit and 16-bit
	// endpoint. A peak of 10000/0.95 puts it exactly at the headroom
	// ceiling. Seed 4's positive noise reaches the cap without dimming it.
	got, err := DitherPQ(1, 0, 0, 4, 10000/Headroom, 270, PQAbsolute)
	if err != nil || got != 1 {
		t.Fatalf("exactly safe maximum PQ code: %g, %v; want 1", got, err)
	}
}

func TestMaskedHaloIncludesFloatAllowance(t *testing.T) {
	// Open stripes are divided by their mean transmission. The additional
	// relative 1e-6 is the documented shader-roundoff reserve, not spare
	// brightness that can be removed from the budget.
	got := MaskFactor(.5, .5)
	want := 1.000001 / .75
	if !(math.Abs(got-want) <= 1e-14) {
		t.Fatalf("masked halo peak factor %g, want %g", got, want)
	}
}

// Exact ceiling is unclamped, while negative light becomes black and reports
// clamping.
func TestClampBoundaryAndNegativeLight(t *testing.T) {
	for _, tc := range []struct {
		in, want float64
		clamped  bool
	}{{380, 380, false}, {0, 0, false}, {-.5, 0, true}} {
		got, clamped := Clamp(tc.in, 400)
		if got != tc.want || clamped != tc.clamped {
			t.Errorf("Clamp(%g): %g, %t; want %g, %t", tc.in, got, clamped, tc.want, tc.clamped)
		}
	}
}

func TestPQSaturatesAboveRepresentableRange(t *testing.T) {
	// ST 2084 represents at most 10000 nits; code values at and beyond 1
	// decode to that maximum. It must not extrapolate beyond the range.
	if got := PQEncode(20000); !(math.Abs(got-1) <= 1e-12) {
		t.Fatalf("20000 nits encoded to %g, want saturated code 1", got)
	}
	if got := PQDecode(1.1); !(math.Abs(got-10000) <= 1e-7) {
		t.Fatalf("code 1.1 decoded to %g, want saturated 10000 nits", got)
	}
}

func TestDitherCorrectsUnsafeGridByOneLevel(t *testing.T) {
	// At an exact 10-bit grid boundary, encode/decode roundoff can put the
	// initially floored level just above the physical ceiling. The next
	// level down is safe; going down twice needlessly darkens the picture.
	const reference = 270.0
	checked := 0
	for level := 1; level < 1023; level++ {
		ceiling := PQDecode(float64(level)/1023) * reference / 203
		peak := ceiling / Headroom
		if peak < 250 || peak > 1000 {
			continue
		}
		ceiling = Headroom * peak
		encoded, err := Encode(ceiling, reference, PQRelative)
		if err != nil {
			t.Fatal(err)
		}
		initial := math.Floor(encoded * 1023)
		if physicalPQ(initial/1023, reference, PQRelative) <= ceiling ||
			physicalPQ((initial-1)/1023, reference, PQRelative) > ceiling {
			continue
		}
		got, err := DitherPQ(1, 1, 2, 3, peak, reference, PQRelative)
		if err != nil || math.Round(got*1023) != initial-1 || physicalPQ(got, reference, PQRelative) > ceiling {
			t.Fatalf("level %g at peak %g needs exactly one safety step: code=%g output level=%g err=%v", initial, peak, got, math.Round(got*1023), err)
		}
		checked++
	}
	if checked == 0 {
		t.Skip("this platform's floating-point results did not hit a grid-roundoff correction")
	}
	t.Logf("checked %d exact-grid roundoff corrections", checked)
}

func TestBudgetPreservesEnergyAndUsesAvailableLight(t *testing.T) {
	rng := rand.New(rand.NewSource(20261114))
	for i := 0; i < 5000; i++ {
		unit := func() float64 { return .1 + .9*rng.Float64() }
		r := Request{WhiteNits: []float64{0, .25, 100, 1000}[i%4], PeakNits: 100 + 900*rng.Float64(),
			Gain: unit(), MaskTransmission: unit(), ScanlineTransmission: unit(), WhiteLuminance: unit(),
			SteadyNits: rng.Float64(), SteadyFraction: []float64{0, .1, 1}[i%3], HaloStrobe: i%2 == 0, HaloMask: []float64{0, .5, 1}[i%3]}
		got, err := Compute(r)
		if err != nil {
			t.Fatal(err)
		}
		// First account for energy reaching the viewer through gain,
		// grille, scanlines and the tube white's luminance.
		white := got.SlotNits * r.Gain * r.MaskTransmission * r.ScanlineTransmission * r.WhiteLuminance
		if !(math.Abs(got.WhiteNits-white) <= 1e-9) || got.WhiteNits > r.WhiteNits+1e-9 {
			t.Fatalf("light was created/lost: request=%+v result=%+v physical white=%g", r, got, white)
		}
		// Then stack black lift and the halo's open-stripe peak on the
		// flash. The halo is divided by its mean mask weight to keep its
		// average unchanged; strobed light has a shorter duty cycle.
		halo := r.SteadyFraction * white
		if r.HaloMask > 0 {
			halo *= 1.000001 / ((1 - r.HaloMask) + r.HaloMask*r.MaskTransmission)
		}
		if r.HaloStrobe {
			halo /= r.Gain * r.ScanlineTransmission
		}
		total := got.SlotNits + r.SteadyNits + halo
		if !(math.Abs(got.HaloPeakNits-halo) <= 1e-9) || total > .95*r.PeakNits+1e-9 {
			t.Fatalf("peak reserve does not bound actual light: %+v total=%g halo=%g", got, total, halo)
		}
		// A lowered request must fill the available headroom. Otherwise
		// it must reach the requested white: unnecessary dimming is wrong.
		if got.Lowered {
			if !(math.Abs(total-.95*r.PeakNits) <= 1e-9) {
				t.Fatalf("lowered white leaves unused headroom: %+v total=%g", got, total)
			}
		} else if !(math.Abs(got.WhiteNits-r.WhiteNits) <= 1e-9) {
			t.Fatalf("unlowered white changed: request=%g got=%+v", r.WhiteNits, got)
		}
	}
}
