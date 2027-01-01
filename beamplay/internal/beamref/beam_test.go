package beamref

import (
	"beamplay/internal/clock"
	"beamplay/internal/testenv"
	"math"
	"math/rand"
	"testing"
)

func TestPhotonConservationExactRationalCycles(t *testing.T) {
	rng := rand.New(rand.NewSource(73))
	for _, ratio := range []clock.Rational{clock.New(2, 1), clock.New(4, 1), clock.New(10, 3), clock.New(24, 5), clock.New(55, 24), clock.New(72, 25)} {
		fph := ratio.Float64()
		for i := 0; i < 100; i++ {
			b := RGB{rng.Float64() * 2, rng.Float64(), rng.Float64() * .05}
			gain := rng.Float64()
			tube := rng.Float64()
			history := History{b, b, b}
			var energy RGB
			for msc := uint64(0); msc < ratio.Num; msc++ {
				e := Emit(history, clock.Phase(msc, ratio), tube, fph, gain)
				for ch := range energy {
					energy[ch] += e[ch]
				}
			}
			for ch := range energy {
				want := math.Min(b[ch]*fph*gain, fph) * float64(ratio.Den)
				if math.Abs(energy[ch]-want) > 1e-10 {
					t.Fatalf("fph %s channel%d energy%g want%g", ratio, ch, energy[ch], want)
				}
			}
		}
	}
}

func TestSingleFieldPhotonConservationAndHistorySeams(t *testing.T) {
	// An isolated cycle exercises ring rotation and trailing tails instead of
	// hiding history mistakes behind a constant image.
	for _, ratio := range []clock.Rational{clock.New(4, 1), clock.New(10, 3), clock.New(24, 5)} {
		for _, tube := range []float64{0, .00001, .5, .99999, 1} {
			brightness := RGB{.02, .6, 2}
			var sum RGB
			for msc := uint64(0); msc < ratio.Num*4; msc++ {
				cycle, _ := clock.Cycle(msc, ratio)
				var h History
				for age := uint64(0); age < 3; age++ {
					if cycle >= age && cycle-age == 1 {
						h[age] = brightness
					}
				}
				e := Emit(h, clock.Phase(msc, ratio), tube, ratio.Float64(), .7)
				for ch := range sum {
					sum[ch] += e[ch]
				}
			}
			for ch := range sum {
				want := PhotonBudget(brightness[ch], ratio.Float64(), .7)
				if math.Abs(sum[ch]-want) > 1e-10 {
					t.Fatalf("fph %s tube %g ch%d got%g want%g", ratio, tube, ch, sum[ch], want)
				}
			}
		}
	}
}

func TestEmissionWindowsTileWithoutGapOrDoubleEmission(t *testing.T) {
	rng := rand.New(rand.NewSource(71))
	for i := 0; i < 10000; i++ {
		start := rng.Float64()*40 - 20
		length := rng.Float64() * 10
		sum := 0.0
		for refresh := -21; refresh <= 31; refresh++ {
			sum += Overlap(start, start+length, float64(refresh), float64(refresh)+1)
		}
		if math.Abs(sum-length) > 1e-12 {
			t.Fatal("windows lost or duplicated energy", sum, length)
		}
	}
	if Overlap(0, 1, 1, 2) != 0 {
		t.Fatal("hard edge double emitted")
	}
}

func TestPerChannelAndLinearInput(t *testing.T) {
	h := History{{.25, .5, 1}, {.25, .5, 1}, {.25, .5, 1}}
	got := Emit(h, 0, 0, 4, .5)
	want := RGB{.5, 1, 1}
	if got != want {
		t.Fatal(got, want)
	}
	if PhotonBudget(-.1, 4, .7) != 0 || PhotonBudget(3, 4, .7) != 4 {
		t.Fatal("invalid photon length")
	}
	if Emit(History{{1, 1, 1}}, math.NaN(), 0, 4, .7) != (RGB{}) {
		t.Fatal("NaN was emitted")
	}
}

func TestEmitNoAllocations(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	h := History{{1, .5, .2}, {.5, .2, .1}, {.2, .1, 0}}
	if n := testing.AllocsPerRun(1000, func() { _ = Emit(h, .5, .7, 10.0/3, .7) }); n != 0 {
		t.Fatal("reference refresh allocates", n)
	}
}
