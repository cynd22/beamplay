package gpu

import (
	"beamplay/internal/media"
	"beamplay/internal/signal"
	"beamplay/internal/testenv"
	"math"
	"runtime"
	"testing"
)

func TestT6ScanlineAreaIntegrationUniformity4K(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	decoder, e := media.Open("../../../phase0/clips/t6_scanlines_480p.mkv")
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestDecoder(d, decoder)
	frame, e := decoder.Next()
	if e != nil {
		t.Fatal(e)
	}
	defer closeTestFrame(d, frame)
	source := texture(t, d, 720, 480, 16)
	out := texture(t, d, 3840, 2160, 32)
	if e = d.RenderAVFrame(source, frame.AVFrame(), 0, 0, 720, 480); e != nil {
		t.Fatal(e)
	}
	runtime.KeepAlive(frame)
	rect, e := signal.Fit(720, 480, 8.0/9, 3840, 2160, true)
	if e != nil {
		t.Fatal(e)
	}
	if e = d.ScanlineRect(out, source, float32(rect.Left), float32(rect.Top), float32(rect.Width), float32(rect.Pitch), signal.DefaultSigma); e != nil {
		t.Fatal(e)
	}
	fields, e := source.Readback()
	if e != nil {
		t.Fatal(e)
	}
	pixels, e := out.Readback()
	if e != nil {
		t.Fatal(e)
	}
	maxDifference := 0.0
	for y := 0; y < 2160; y++ {
		x := rect.Left + 128
		lo := float64(y-rect.Top) / float64(rect.Pitch)
		hi := lo + 1/float64(rect.Pitch)
		var want [3]float64
		if lo >= 0 && lo < 480 {
			line := int(math.Floor((lo + hi) / 2))
			other := line + 1
			if (lo+hi)/2 < float64(line)+.5 {
				other = line - 1
			}
			for _, l := range []int{line, other} {
				if l < 0 || l >= 480 {
					continue
				}
				weight := signal.Weight(lo, hi, float64(l)+.5, float64(rect.Pitch), signal.DefaultSigma)
				sx := int(float64(x-rect.Left) * 720 / float64(rect.Width))
				for ch := 0; ch < 3; ch++ {
					want[ch] += float64(fields[(l*720+sx)*4+ch]) * weight
				}
			}
		}
		for ch := 0; ch < 3; ch++ {
			diff := math.Abs(float64(pixels[(y*3840+x)*4+ch]) - want[ch])
			if diff > maxDifference {
				maxDifference = diff
			}
			if diff > 4e-6 {
				t.Fatalf("scanline CPU/GPU row%d ch%d got%g want%g", y, ch, pixels[(y*3840+x)*4+ch], want[ch])
			}
		}
	}
	// T6's alternating one-line stripes repeat every two lines. Comparing the
	// integrated energy of these pairs detects beats without looking at output.
	energies := make([]float64, 0, 236)
	for line := 4; line < 476; line += 2 {
		sum := 0.0
		for row := 0; row < 8; row++ {
			sum += float64(pixels[((rect.Top+line*4+row)*3840+rect.Left+128)*4])
		}
		energies = append(energies, sum)
	}
	mean := 0.0
	for _, v := range energies {
		mean += v
	}
	mean /= float64(len(energies))
	variance := 0.0
	for _, v := range energies {
		variance += (v - mean) * (v - mean)
	}
	variance /= float64(len(energies))
	maxBeat := 0.0
	for harmonic := 1; harmonic <= 20; harmonic++ {
		re, im := 0.0, 0.0
		for i, v := range energies {
			phase := 2 * math.Pi * float64(harmonic*i) / float64(len(energies))
			re += (v - mean) * math.Cos(phase)
			im += (v - mean) * math.Sin(phase)
		}
		amplitude := math.Hypot(re, im) / float64(len(energies))
		if amplitude > maxBeat {
			maxBeat = amplitude
		}
	}
	t.Logf("T6 pitch=%g CPU/GPU max_difference=%g line_pair_energy_variance=%g low_frequency_DFT_max=%g transmission=%g", rect.Pitch, maxDifference, variance, maxBeat, signal.Transmission(rect.Pitch, signal.DefaultSigma))
	if variance > 1e-10 || maxBeat > 1e-6 {
		t.Fatal("scanline beat/uniformity failure")
	}
	for _, x := range []int{0, rect.Left - 1, rect.Left + rect.Width, 3839} {
		for _, y := range []int{0, rect.Top, 1080, 2159} {
			if pixels[(y*3840+x)*4] != 0 {
				t.Fatal("picture bars emitted scanline light")
			}
		}
	}
}

// Fill (4.5 rows per line, fills 2160) and overscan (5 rows, picture larger
// than the surface, edges cropped) must match the CPU area integration too.
func TestScanlineFillAndOverscanMatchCPU(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const sw, lines = 64, 480
	source := texture(t, d, sw, lines, 32)
	src := make([]float32, sw*lines*4)
	for l := 0; l < lines; l++ {
		for x := 0; x < sw; x++ {
			v := float32(l%7)/7*.8 + .1
			i := (l*sw + x) * 4
			src[i], src[i+1], src[i+2], src[i+3] = v, v*.5, float32(x)/sw, 1
		}
	}
	if e := source.UploadRGBA(src); e != nil {
		t.Fatal(e)
	}
	fields, e := source.Readback()
	if e != nil {
		t.Fatal(e)
	}
	out := texture(t, d, 3840, 2160, 32)
	for _, mode := range []signal.FitMode{signal.FitFill, signal.FitOverscan} {
		rect, e := signal.FitWith(1024, lines, 480.0/576, 3840, 2160, true, mode)
		if e != nil {
			t.Fatal(e)
		}
		if e = d.ScanlineRect(out, source, float32(rect.Left), float32(rect.Top), float32(rect.Width), float32(rect.Pitch), signal.DefaultSigma); e != nil {
			t.Fatal(e)
		}
		pixels, e := out.Readback()
		if e != nil {
			t.Fatal(e)
		}
		// Avoid exact source-column boundaries, where float rounding may pick
		// either neighbour (harmless in pictures, ambiguous in a test).
		for _, x := range []int{7, 1925, 3833} {
			for y := 0; y < 2160; y++ {
				lo := float64(y-rect.Top) / rect.Pitch
				hi := lo + 1/rect.Pitch
				var want [3]float64
				if lo >= 0 && lo < lines && x >= rect.Left && x < rect.Left+rect.Width {
					line := int(math.Floor((lo + hi) / 2))
					other := line + 1
					if (lo+hi)/2 < float64(line)+.5 {
						other = line - 1
					}
					sx := min(max(int(float64(x-rect.Left)*sw/float64(rect.Width)), 0), sw-1)
					for _, l := range []int{line, other} {
						if l < 0 || l >= lines {
							continue
						}
						weight := signal.Weight(lo, hi, float64(l)+.5, rect.Pitch, signal.DefaultSigma)
						for ch := 0; ch < 3; ch++ {
							want[ch] += float64(fields[(l*sw+sx)*4+ch]) * weight
						}
					}
				}
				for ch := 0; ch < 3; ch++ {
					// The shader's erf is the A&S 7.1.26 approximation (abs error
					// ~1.5e-7) and, at non-dyadic pitches (4.5, 5), float32 line positions
					// near line 256 (ulp ~3e-5): <0.015% relative, invisible.
					if diff := math.Abs(float64(pixels[(y*3840+x)*4+ch]) - want[ch]); diff > 1e-5+1.5e-4*want[ch] {
						t.Fatalf("%s row %d x %d ch %d GPU %g CPU %g", mode, y, x, ch, pixels[(y*3840+x)*4+ch], want[ch])
					}
				}
			}
		}
	}
}
