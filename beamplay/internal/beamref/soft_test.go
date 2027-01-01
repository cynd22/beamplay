package beamref

import (
	"beamplay/internal/clock"
	"math"
	"testing"
)

// At gain .7 these flashes end within history, so softened windows keep the
// photon budget. TestSoftHistoryLoss covers long flashes at gain 1.
// w=0 must equal the hard-edged path.
func TestSoftWindowsConserveEnergy(t *testing.T) {
	for _, r := range []clock.Rational{clock.New(2, 1), clock.New(2001, 1000), clock.New(5, 2), clock.New(10, 3), clock.New(4, 1)} {
		for _, w := range []float64{0, .05, .2, .5, 1} {
			for _, b := range []float64{.02, .21, .5, 1} {
				h := History{{b, b, b}, {b, b, b}, {b, b, b}}
				for y := 0.0005; y < 1; y += 0.0371 {
					sum := 0.0
					for m := uint64(0); m < r.Num; m++ {
						e := EmitSoft(h, clock.Phase(m, r), y, r.Float64(), .7, w)[0]
						if e < -1e-12 || e > 1+1e-9 {
							t.Fatalf("fph %s w %v b %v y %.3f: emission %g outside one slot", r, w, b, y, e)
						}
						if w == 0 && e != Emit(h, clock.Phase(m, r), y, r.Float64(), .7)[0] {
							t.Fatal("w=0 differs from hard path")
						}
						sum += e
					}
					want := PhotonBudget(b, r.Float64(), .7) * float64(r.Den)
					if math.Abs(sum-want) > 1e-9 {
						t.Fatalf("fph %s w %v b %v y %.3f: cycle light %g want %g", r, w, b, y, sum, want)
					}
				}
			}
		}
	}
}

// At fph 2 the hard window switches a dark row's light from refresh 0 to
// refresh 1 between adjacent rows at the centre; softened, the share in
// refresh 0 must change gradually across the seam.
func TestSoftWindowSpreadsCentreSeam(t *testing.T) {
	const H = 1958
	var h History
	share := func(y int, w float64) float64 {
		tube := (float64(y) + .5) / H
		r0 := EmitSoft(h, 0, tube, 2, 1, w)[0]
		r1 := EmitSoft(h, .5, tube, 2, 1, w)[0]
		return r0 / (r0 + r1)
	}
	maxJump := func(w float64) float64 {
		m := 0.0
		for y := H/2 - 150; y < H/2+150; y++ {
			m = math.Max(m, math.Abs(share(y+1, w)-share(y, w)))
		}
		return m
	}
	for _, c := range []struct{ b, w, factor float64 }{{.002, .1, 5}, {.05, .5, 3}} {
		h = History{{c.b, c.b, c.b}, {c.b, c.b, c.b}, {c.b, c.b, c.b}}
		hard, soft := maxJump(0), maxJump(c.w)
		t.Logf("b %.3f: row-to-row share jump hard %.4f soft(w=%.2f) %.4f", c.b, hard, c.w, soft)
		if soft > hard/c.factor {
			t.Fatalf("b %v w %v: soft %.4f not %vx gentler than hard %.4f", c.b, c.w, soft, c.factor, hard)
		}
	}
}

// the first refresh after a field leaves history reaches back by w/2,
// but can no longer fetch that field. Pin measured totals for an isolated
// field and a steady picture, including the comfort presets' w=.5/min=1.5.
func TestSoftHistoryLoss(t *testing.T) {
	rows := []float64{.5, .9, .97, .999}
	for _, tc := range []struct {
		b, w, minimum float64
		want          [4]float64
	}{
		{.8, .4, 0, [4]float64{1.6, 1.6, 1.6, 1.6}},
		{.95, .4, 0, [4]float64{1.9, 1.9, 1.898, 1.887995}},
		{1, .4, 0, [4]float64{2, 2, 1.9755, 1.950995}},
		{.8, .5, 1.5, [4]float64{1.6, 1.6, 1.6, 1.6}},
		{.95, .5, 1.5, [4]float64{1.9, 1.9, 1.8919, 1.878096}},
		{1, .5, 1.5, [4]float64{2, 1.9975, 1.9639, 1.938496}},
	} {
		for i, row := range rows {
			var isolated, steady float64
			for refresh := 0; refresh < 10; refresh++ {
				cycle := refresh / 2
				var h History
				if cycle < 3 {
					h[cycle] = RGB{tc.b, tc.b, tc.b}
				}
				phase := float64(refresh%2) / 2
				isolated += EmitShaped(h, phase, row, 2, 1, tc.w, tc.minimum)[0]
				if cycle == 2 {
					f := RGB{tc.b, tc.b, tc.b}
					steady += EmitShaped(History{f, f, f}, phase, row, 2, 1, tc.w, tc.minimum)[0]
				}
			}
			if math.Abs(isolated-tc.want[i]) > 1e-12 || math.Abs(steady-tc.want[i]) > 1e-12 {
				t.Fatalf("b %g soften %g min %g row %g: isolated %.12g steady %.12g want %.12g", tc.b, tc.w, tc.minimum, row, isolated, steady, tc.want[i])
			}
			t.Logf("b %.2f soften %.1f min %.1f row %.3f: light %.9f / %.3f (loss %.6f%%)", tc.b, tc.w, tc.minimum, row, isolated, 2*tc.b, 100*(1-isolated/(2*tc.b)))
		}
	}
	// Check every physical row at both 120 Hz (fph 2) and the usual
	// 96 Hz (fph 2.5). Over a rational cadence only the refresh at phase
	// zero can lose this slice: the other cycle starts half a refresh later.
	for _, ratio := range []clock.Rational{clock.New(2, 1), clock.New(5, 2)} {
		fph := ratio.Float64()
		for _, w := range []float64{.4, .5} {
			for _, b := range []float64{.8, .95, 1} {
				for y := range 2160 {
					row := (float64(y) + .5) / 2160
					f := RGB{b, b, b}
					got := 0.0
					for m := uint64(0); m < ratio.Num; m++ {
						got += EmitShaped(History{f, f, f}, clock.Phase(m, ratio), row, fph, 1, w, 1.5)[0]
					}
					// Last retained flash ends at fph*row-fph+fph*b;
					// the next refresh's rising ramp begins at fph-w/2.
					d := math.Max(0, fph*row+fph*b-2*fph+w/2)
					want := fph*b*float64(ratio.Den) - d*d/(2*w)
					if math.Abs(got-want) > 1e-12 {
						t.Fatalf("fph %s soften %g b %g row %d: light %.12g want %.12g", ratio, w, b, y, got, want)
					}
				}
			}
		}
	}
}
