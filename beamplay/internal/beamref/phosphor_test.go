package beamref

import (
	"beamplay/internal/clock"
	"math"
	"testing"
)

func TestPhosphorDecayEnergyPeakAndLimit(t *testing.T) {
	for _, r := range []clock.Rational{clock.New(5, 2), clock.New(2, 1), clock.New(10, 3), clock.New(4, 1)} {
		fph := r.Float64()
		for _, tau := range []float64{.05, .15, .3, .5} {
			for _, b := range []float64{.002, .05, .21, .5, .8, 1} {
				h := History{{b, b, b}, {b, b, b}, {b, b, b}}
				e := PhotonBudget(b, fph, 1)
				for y := 0.0005; y < 1; y += 0.0371 {
					sum := 0.0
					for m := uint64(0); m < r.Num; m++ {
						v := EmitPhosphor(h, clock.Phase(m, r), y, fph, 1, tau)[0]
						if v < -1e-12 || v > 1+1e-12 {
							t.Fatalf("fph %s tau %v b %v: refresh light %g outside one slot", r, tau, b, v)
						}
						sum += v
					}
					want := e * float64(r.Den)
					// Dim pixels conserve energy within 1% when the next flash
					// is at least four time constants away. Tails are truncated
					// by history and may overlap; bright-pixel loss is pinned below.
					if e <= fph-4*tau && math.Abs(sum-want) > 0.01*want+1e-9 {
						t.Fatalf("fph %s tau %v b %v y %.3f: cycle light %g want %g", r, tau, b, y, sum, want)
					}
					if sum > want+1e-9 {
						t.Fatalf("decay created light: %g > %g", sum, want)
					}
				}
			}
		}
	}
}

// Pin the approved bright-pixel loss, rather than "fixing" it unnoticed.
// These are decay/plain light ratios for a flat field at gain 1, tau .25,
// over all 2160 pixel-centre rows and a complete cadence (review §2b).
func TestPhosphorBrightPixelLoss(t *testing.T) {
	for _, tc := range []struct {
		r                 clock.Rational
		b, mean, worstRow float64
	}{
		{clock.New(2, 1), .8, .997325013, .988416225},
		{clock.New(2, 1), .9, .994037784, .977084297},
		{clock.New(2, 1), 1, .985027987, .954100148},
		{clock.New(5, 2), .8, .998470516, .996475355},
		{clock.New(5, 2), .9, .996048305, .991483574},
		{clock.New(5, 2), 1, .987923893, .979164960},
	} {
		h := History{{tc.b, tc.b, tc.b}, {tc.b, tc.b, tc.b}, {tc.b, tc.b, tc.b}}
		mean, worstRow := 0.0, 1.0
		for row := 0; row < 2160; row++ {
			y := (float64(row) + .5) / 2160
			decay, plain := 0.0, 0.0
			for m := uint64(0); m < tc.r.Num; m++ {
				phase := clock.Phase(m, tc.r)
				decay += EmitPhosphor(h, phase, y, tc.r.Float64(), 1, .25)[0]
				plain += Emit(h, phase, y, tc.r.Float64(), 1)[0]
			}
			ratio := decay / plain
			mean += ratio / 2160
			worstRow = math.Min(worstRow, ratio)
		}
		if math.Abs(mean-tc.mean) > 1e-8 || math.Abs(worstRow-tc.worstRow) > 1e-8 {
			t.Fatalf("fph %s b %g: mean %.9f worst row %.9f; want %.9f %.9f", tc.r, tc.b, mean, worstRow, tc.mean, tc.worstRow)
		}
	}
}

func TestPhosphorZeroTauIsUpstreamPulse(t *testing.T) {
	h := History{{.9, .03, .3}, {.2, .95, .004}, {.004, .5, 1}}
	for _, r := range []clock.Rational{clock.New(2, 1), clock.New(5, 2)} {
		for m := uint64(0); m < r.Num; m++ {
			for _, y := range []float64{.0005, .37, .9995} {
				phase := clock.Phase(m, r)
				got := EmitPhosphor(h, phase, y, r.Float64(), .85, 0)
				want := Emit(h, phase, y, r.Float64(), .85)
				if got != want {
					t.Fatalf("fph %s MSC %d y %g: %v want %v", r, m, y, got, want)
				}
			}
		}
	}
}

func TestPhosphorTinyTauIsUpstreamPulse(t *testing.T) {
	h := History{{.3, .6, .9}, {.3, .6, .9}, {.3, .6, .9}}
	for m := uint64(0); m < 5; m++ {
		got := EmitPhosphor(h, clock.Phase(m, clock.New(5, 2)), .37, 2.5, 1, 1e-4)
		want := Emit(h, clock.Phase(m, clock.New(5, 2)), .37, 2.5, 1)
		for c := range got {
			if math.Abs(got[c]-want[c]) > 2e-4 {
				t.Fatalf("MSC %d ch %d: %g vs %g", m, c, got[c], want[c])
			}
		}
	}
}
