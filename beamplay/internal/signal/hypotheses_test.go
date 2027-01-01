package signal

import (
	"beamplay/internal/beamref"
	"math"
	"testing"
)

// H3: applying a brightness-dependent scanline profile before versus after
// beam emission changes the picture.
// This ports only the brightness-dependent sw0 profile of the earlier
// player's scanline shader (not part of this tree), isolating H3 from
// halation and masks.
func oldProfile(value, fraction float64) float64 {
	c := math.Pow(math.Max(value, 0), 1/2.4)
	width := 1.3 + (1-1.3)*c
	offset := fraction - .5
	shape := 6 + (8-6)*fraction
	weight := math.Exp2(-shape * offset * offset * width * width)
	return math.Pow(c*weight*1.3, 2.4)
}

func TestH3OldBrightnessProfileAppliedToEmissionChangesShape(t *testing.T) {
	const brightness = .4
	maxDifference, rms, count := 0.0, 0.0, 0
	for y := 0; y < 2160; y++ {
		fraction := math.Mod((float64(y)+.5)/4-.5+1000, 1)
		picture := oldProfile(brightness, fraction)
		for refresh := 0; refresh < 4; refresh++ {
			phase := float64(refresh) / 4
			tube := (float64(y) + .5) / 2160
			unprocessed := beamref.Emit(beamref.History{{brightness, brightness, brightness}, {brightness, brightness, brightness}, {brightness, brightness, brightness}}, phase, tube, 4, .7)[0]
			post := oldProfile(unprocessed, fraction)
			pre := beamref.Emit(beamref.History{{picture, picture, picture}, {picture, picture, picture}, {picture, picture, picture}}, phase, tube, 4, .7)[0]
			difference := math.Abs(post - pre)
			if difference > maxDifference {
				maxDifference = difference
			}
			rms += difference * difference
			count++
		}
	}
	rms = math.Sqrt(rms / float64(count))
	t.Logf("H3 reproduced old sw0 pre-vs-post strobe max_linear_difference=%g RMS=%g", maxDifference, rms)
	if maxDifference < .01 || rms < .005 {
		t.Fatal("H3 nonlinear stage placement mechanism did not reproduce")
	}
}

// H4: a wrong line count and point sampling create beats and phase-dependent energy.
func TestH4WrongLineCountAndPointSamplingProduceBeat(t *testing.T) {
	// Each 9-row block is exactly two source lines at 4.5 px pitch. Counting
	// 468 lines instead of T6's 480 makes the profile walk across the content.
	profile := func(position float64) float64 {
		offset := position - math.Floor(position) - .5
		return math.Exp(-.5 * (offset / .20) * (offset / .20))
	}
	energies := func(count int) []float64 {
		out := make([]float64, 240)
		for pair := 0; pair < 240; pair++ {
			for row := 0; row < 9; row++ {
				y := pair*9 + row
				line := int((float64(y) + .5) / 4.5)
				if line%2 == 1 {
					out[pair] += profile((float64(y) + .5) * float64(count) / 2160)
				}
			}
		}
		return out
	}
	variance := func(v []float64) float64 {
		mean := 0.0
		for _, x := range v {
			mean += x
		}
		mean /= float64(len(v))
		sum := 0.0
		for _, x := range v {
			sum += (x - mean) * (x - mean)
		}
		return sum / float64(len(v))
	}
	good, wrong := energies(480), energies(468)
	goodVar, wrongVar := variance(good), variance(wrong)
	beat := 0.0
	for k := 1; k <= 20; k++ {
		re, im := 0.0, 0.0
		for i, v := range wrong {
			angle := 2 * math.Pi * float64(k*i) / 240
			re += v * math.Cos(angle)
			im += v * math.Sin(angle)
		}
		amplitude := math.Hypot(re, im) / 240
		if amplitude > beat {
			beat = amplitude
		}
	}
	// Pixel footprints integrate the source-line area exactly at arbitrary
	// pitch, unlike the point-sampled profile whose phase modulates energy.
	pointMin, pointMax := math.Inf(1), 0.0
	areaMin, areaMax := math.Inf(1), 0.0
	for phase := 0; phase < 100; phase++ {
		center := 10 + .01*float64(phase)
		point, area := 0.0, 0.0
		for row := 0; row < 100; row++ {
			lo := float64(row) / 4.5
			hi := float64(row+1) / 4.5
			point += math.Exp(-.5 * math.Pow(((lo+hi)/2-center)/.08, 2))
			area += Weight(lo, hi, center, 4.5, .08)
		}
		pointMin = math.Min(pointMin, point)
		pointMax = math.Max(pointMax, point)
		areaMin = math.Min(areaMin, area)
		areaMax = math.Max(areaMax, area)
	}
	t.Logf("H4 reproduced pitch4.5 count480_variance=%g count468_variance=%g lowfreq_DFT=%g point_phase_energy_range=%g integrated_phase_energy_range=%g", goodVar, wrongVar, beat, pointMax-pointMin, areaMax-areaMin)
	if goodVar > 1e-20 || wrongVar < .01 || beat < .05 || pointMax-pointMin < .05 || areaMax-areaMin > 1e-12 {
		t.Fatal("H4 mismatch or point-sampling mechanism did not reproduce")
	}
}
