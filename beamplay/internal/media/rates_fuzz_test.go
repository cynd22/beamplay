package media

import (
	"math"
	"testing"
)

// Uniform increasing timestamps in a positive time base must identify a
// positive frame rate.
func FuzzUniformTimestampRates(f *testing.F) {
	f.Add(int64(0), int64(1), int64(1), int64(1000))
	f.Add(int64(0), int64(42), int64(1), int64(1000))
	f.Fuzz(func(t *testing.T, start, step, num, den int64) {
		if step <= 0 || num <= 0 || den <= 0 || step > math.MaxInt64/10 || start > math.MaxInt64-4*step {
			return
		}
		pts := []int64{start, start + step, start + 2*step, start + 3*step, start + 4*step}
		r, _, _ := IdentifyRates(pts, Rate{num, den}, Rate{})
		if r.Num <= 0 || r.Den <= 0 {
			t.Fatalf("positive uniform timestamps produced invalid rate %+v (start=%d step=%d tb=%d/%d)", r, start, step, num, den)
		}
	})
}
