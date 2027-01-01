package budget

import (
	"beamplay/internal/testenv"
	"math"
	"testing"
)

func physicalPQ(code, reference float64, mapping Mapping) float64 {
	n := PQDecode(code)
	if mapping == PQRelative {
		n *= reference / 203
	}
	return n
}

func TestDitherPQHeadroomSurvivesPNGAndSwapchainQuantization(t *testing.T) {
	for _, mapping := range []Mapping{PQRelative, PQAbsolute} {
		for _, calibration := range [][2]float64{{400, 270}, {80, 203}, {1000, 100}, {10000, 1000}} {
			peak, reference := calibration[0], calibration[1]
			ceiling := Headroom * peak
			encoded, _ := Encode(ceiling, reference, mapping)
			for seed := uint32(0); seed < 2048; seed++ {
				got, err := DitherPQ(encoded, seed%3840, seed*17%2160, seed, peak, reference, mapping)
				if err != nil {
					t.Fatal(err)
				}
				png := math.Round(got*65535) / 65535
				for _, output := range []float64{got, png, math.Round(got*1023) / 1023, math.Round(png*1023) / 1023} {
					if n := physicalPQ(output, reference, mapping); n > ceiling {
						t.Fatalf("mapping=%s peak=%g reference=%g seed=%d code=%g physical=%g ceiling=%g", mapping, peak, reference, seed, output, n, ceiling)
					}
				}
			}
		}
	}
}

func TestDitherPQExactGridCeilings(t *testing.T) {
	for _, mapping := range []Mapping{PQRelative, PQAbsolute} {
		for _, level := range []float64{1, 17, 511, 700, 1000} {
			const reference = 270
			ceiling := physicalPQ(level/1023, reference, mapping)
			got, err := DitherPQ(level/1023, 0, 0, 7, ceiling/Headroom, reference, mapping)
			if err != nil {
				t.Fatal(err)
			}
			if physicalPQ(math.Round(got*1023)/1023, reference, mapping) > ceiling {
				t.Fatal("exact grid ceiling became brighter", mapping, level, got)
			}
		}
	}
}

func TestDitherPQPreservesHashAndNoiseBelowCeiling(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	for _, c := range []struct {
		x, y, seed uint32
	}{{0, 0, 0}, {1, 2, 3}, {3839, 2159, 4294967295}} {
		// Independent uint64 modular arithmetic checks GPU's uint32 wraparound.
		h := (uint64(c.x)*1664525 + uint64(c.y)*1013904223 + uint64(c.seed)*747796405) & 0xffffffff
		h ^= h >> 16
		h = h * 2246822519 & 0xffffffff
		h ^= h >> 13
		want := .5 + (float64(h&65535)/65535-.5)/1023
		got, err := DitherPQ(.5, c.x, c.y, c.seed, 400, 270, PQAbsolute)
		if err != nil || got != want {
			t.Fatal(c, got, want, err)
		}
	}
	zero, err := DitherPQ(0, 0, 0, 0, 400, 270, PQAbsolute)
	if err != nil || zero != 0 {
		t.Fatal("negative dither did not clamp black", zero, err)
	}
	if allocations := testing.AllocsPerRun(1000, func() { DitherPQ(.5, 1, 2, 3, 400, 270, PQAbsolute) }); allocations != 0 {
		t.Fatal("dither allocated", allocations)
	}
}

func TestDitherPQRejectsInvalidCalibration(t *testing.T) {
	for _, c := range []struct {
		code, peak, reference float64
		mapping               Mapping
	}{{math.NaN(), 400, 270, PQRelative}, {.5, 0, 270, PQAbsolute}, {.5, 400, math.Inf(1), PQRelative}, {.5, 400, 270, SCRGBRelative}, {1.1, 400, 270, PQAbsolute}} {
		if _, err := DitherPQ(c.code, 0, 0, 0, c.peak, c.reference, c.mapping); err == nil {
			t.Fatal("invalid dither input accepted", c)
		}
	}
}
