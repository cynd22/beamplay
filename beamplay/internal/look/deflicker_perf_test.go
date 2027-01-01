package look

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"os"
	"testing"
	"time"
)

func deflickerPerformanceCells(moving bool) [120][DeflickerCells]float32 {
	var out [120][DeflickerCells]float32
	r := rand.New(rand.NewSource(213))
	for n := range out {
		for i := range out[n] {
			v := .1 + float64(i%DeflickerGrid)*.015
			if moving {
				v += .03*r.Float64() + .02*math.Sin(float64(n+i)/13)
			}
			out[n][i] = float32(v * (1 + .03*math.Cos(float64(n)*math.Pi)))
		}
	}
	return out
}

func BenchmarkDeflickerUpdate(b *testing.B) {
	for _, moving := range []bool{false, true} {
		b.Run(fmt.Sprintf("motion=%t", moving), func(b *testing.B) {
			cells := deflickerPerformanceCells(moving)
			var f Deflicker
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f.Update(cells[i%len(cells)][:], time.Duration(i)*41708333, 1, .3)
			}
		})
	}
}

// Baseline/candidate fingerprint: every output bit across motion,
// flicker, cuts, bad cells, short inputs, reset, file changes and time gaps.
// Set BEAMPLAY_DEFLICKER_HASH to the baseline digest for an exact comparison.
func TestDeflickerUpdateFingerprint(t *testing.T) {
	cells := deflickerPerformanceCells(true)
	var f Deflicker
	var at time.Duration
	hash := sha256.New()
	for i := 0; i < 10000; i++ {
		row := cells[i%len(cells)]
		if i%53 == 0 {
			row[3] = float32(math.NaN())
			row[4] = float32(math.Inf(1))
			row[5] = -1
		}
		if i%173 == 0 {
			f.Reset()
		}
		if i%419 == 0 {
			f.Forget()
		}
		at += 41708333
		if i%211 == 0 {
			at += time.Second
		}
		input := row[:]
		if i%71 == 0 {
			input = input[:100]
		}
		step := f.Update(input, at, []float64{0, .5, 1}[i%3], []float64{.1, .3, 2}[i%3])
		for _, v := range []float64{step.Gain, step.Step, step.Spread, step.Mean, f.r, f.r1, f.r2, f.s, f.amp, f.wander, f.drift} {
			if err := binary.Write(hash, binary.LittleEndian, math.Float64bits(v)); err != nil {
				t.Fatal(err)
			}
		}
		if step.Reset {
			hash.Write([]byte{1})
		} else {
			hash.Write([]byte{0})
		}
	}
	got := fmt.Sprintf("%x", hash.Sum(nil))
	if want := os.Getenv("BEAMPLAY_DEFLICKER_HASH"); want != "" && got != want {
		t.Fatalf("filter changed: %s", got)
	}
	t.Logf("deflicker_fingerprint=%s", got)
}
