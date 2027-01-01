package budget

import (
	"math"
	"testing"
)

// A strobed halo has the steady halo's average (ReserveNits = fraction x
// white) but peaks at StrobeFactor x that, and the peak is what stacks on a
// full slot: slot + lift + HaloPeakNits <= ceiling.
func TestBudgetStrobedHalo(t *testing.T) {
	for _, gain := range []float64{1, .7} {
		for _, white := range []float64{150, 194, 1000} {
			r := Request{WhiteNits: white, PeakNits: 400, Gain: gain, MaskTransmission: .65, ScanlineTransmission: .72, SteadyNits: .5, SteadyFraction: .12}
			steady, err := Compute(r)
			if err != nil {
				t.Fatal(err)
			}
			r.HaloStrobe = true
			got, err := Compute(r)
			if err != nil {
				t.Fatal(err)
			}
			f := StrobeFactor(.72, gain)
			if math.Abs(f-1/(.72*gain)) > 1e-12 || math.Abs(got.HaloPeakNits-f*got.ReserveNits) > 1e-9 || math.Abs(got.ReserveNits-.12*got.WhiteNits) > 1e-9 {
				t.Fatalf("gain %g white %g: %+v", gain, white, got)
			}
			if total := got.SlotNits + r.SteadyNits + got.HaloPeakNits; total > got.CeilingNits+1e-9 {
				t.Fatalf("slot %g + lift + peak %g = %g > ceiling %g", got.SlotNits, got.HaloPeakNits, total, got.CeilingNits)
			}
			if steady.HaloPeakNits != steady.ReserveNits {
				t.Fatalf("steady peak %g != reserve %g", steady.HaloPeakNits, steady.ReserveNits)
			}
			// Where the ceiling allows, the same white and the same average halo.
			if !got.Lowered && (got.WhiteNits != steady.WhiteNits || got.ReserveNits != steady.ReserveNits) {
				t.Fatalf("unlowered strobe changed white: %+v vs %+v", got, steady)
			}
			if got.Lowered && got.WhiteNits > steady.WhiteNits {
				t.Fatalf("strobe raised white: %+v vs %+v", got, steady)
			}
			t.Logf("gain %.1f white %4.0f: steady white %.1f reserve %.1f | strobed white %.1f avg %.1f peak %.1f lowered=%t", gain, white, steady.WhiteNits, steady.ReserveNits, got.WhiteNits, got.ReserveNits, got.HaloPeakNits, got.Lowered)
		}
	}
}
