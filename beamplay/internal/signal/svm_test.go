package signal

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
)

func svmGrey(v ...float64) [][3]float64 {
	out := make([][3]float64, len(v))
	for i, x := range v {
		out[i] = [3]float64{x, x, x}
	}
	return out
}

func svmSums(row [][3]float64) (s [3]float64) {
	for _, c := range row {
		for ch := range 3 {
			s[ch] += c[ch]
		}
	}
	return s
}

// An edge: the dark side dips below its level, the bright side rises above
// its level, and the line's light is unchanged.
func TestSVMEdgeOvershootUndershoot(t *testing.T) {
	for _, width := range []int{1, 2, 3} {
		for _, lv := range [][2]float64{{.2, .6}, {.05, .5}, {0, .6}, {.3, .9}} {
			row := make([]float64, 40)
			for i := range row {
				row[i] = lv[0]
				if i >= 20 {
					row[i] = lv[1]
				}
			}
			in := svmGrey(row...)
			out := SVMRow(in, .35, width)
			minDark, maxBright := 1.0, 0.0
			for i, c := range out {
				if i < 20 {
					minDark = math.Min(minDark, c[1])
				} else {
					maxBright = math.Max(maxBright, c[1])
				}
			}
			if lv[0] > 0 && !(minDark < lv[0]-1e-3) {
				t.Errorf("w=%d %v: no dark undershoot (min %g)", width, lv, minDark)
			}
			if !(maxBright > lv[1]+1e-3) && (width > 1 || lv[0] > 0) {
				t.Errorf("w=%d %v: no bright overshoot (max %g)", width, lv, maxBright)
			}
			// Mirrored edge: the same, mirrored.
			rev := make([][3]float64, len(in))
			for i := range in {
				rev[i] = in[len(in)-1-i]
			}
			back := SVMRow(rev, .35, width)
			for i := range back {
				if math.Abs(back[i][1]-out[len(out)-1-i][1]) > 1e-12 {
					t.Fatalf("w=%d %v: not mirror-symmetric at %d", width, lv, i)
				}
			}
			a, b := svmSums(in), svmSums(out)
			if math.Abs(a[1]-b[1]) > 1e-12 {
				t.Fatalf("w=%d %v: light %g -> %g", width, lv, a[1], b[1])
			}
			// Away from the edge nothing changes.
			if out[2] != in[2] || out[37] != in[37] {
				t.Fatalf("w=%d %v: far samples changed %v %v", width, lv, out[2], out[37])
			}
		}
	}
}

// A flat line (any level, any colour) is unchanged; strength 0 is a copy.
func TestSVMFlatAndOff(t *testing.T) {
	for _, c := range [][3]float64{{0, 0, 0}, {.5, .5, .5}, {1, 1, 1}, {.9, .1, .3}} {
		row := make([][3]float64, 30)
		for i := range row {
			row[i] = c
		}
		for i, got := range SVMRow(row, 1, 4) {
			if got != c {
				t.Fatalf("flat %v changed at %d: %v", c, i, got)
			}
		}
	}
	row := svmGrey(0, 1, 0, .5, .5, 1)
	for i, got := range SVMRow(row, 0, 2) {
		if got != row[i] {
			t.Fatal("svm 0 changed the line")
		}
	}
}

// Random lines, strongest setting: every channel stays in [0, 1] and keeps
// its line sum (energy conserved per channel).
func TestSVMRangeAndEnergy(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for trial := range 400 {
		n := 2 + rng.Intn(80)
		row := make([][3]float64, n)
		for i := range row {
			for ch := range 3 {
				switch rng.Intn(4) {
				case 0:
					row[i][ch] = 0
				case 1:
					row[i][ch] = 1
				default:
					row[i][ch] = rng.Float64()
				}
			}
			if i > 0 && rng.Intn(3) == 0 {
				row[i] = row[i-1]
			}
		}
		for _, w := range []int{1, 2, 4} {
			out := SVMRow(row, 1, w)
			a, b := svmSums(row), svmSums(out)
			for ch := range 3 {
				if math.Abs(a[ch]-b[ch]) > 1e-9 {
					t.Fatalf("trial %d w=%d ch %d: light %g -> %g", trial, w, ch, a[ch], b[ch])
				}
				for i, c := range out {
					if c[ch] < 0 || c[ch] > 1 || math.IsNaN(c[ch]) {
						t.Fatalf("trial %d w=%d: sample %d ch %d = %g", trial, w, i, ch, c[ch])
					}
				}
			}
		}
	}
}

func TestSVMWidthTexels(t *testing.T) {
	if SVMWidthTexels(2, 720) != 2 || SVMWidthTexels(2, 2880) != 8 || SVMWidthTexels(1, 360) != 1 {
		t.Fatal(SVMWidthTexels(2, 720), SVMWidthTexels(2, 2880), SVMWidthTexels(1, 360))
	}
}

// The WEGA value on typical edges (logged for the preset's comment).
func TestSVMWegaMagnitude(t *testing.T) {
	for _, lv := range [][2]float64{{.2, .6}, {0, .6}, {.05, 1}, {.1, .3}} {
		row := make([]float64, 20)
		for i := range row {
			row[i] = lv[0]
			if i >= 10 {
				row[i] = lv[1]
			}
		}
		out := SVMRow(svmGrey(row...), .35, 2)
		var s string
		for i := 6; i < 15; i++ {
			s += fmt.Sprintf(" %.3f", out[i][1])
		}
		t.Logf("%v ->%s", lv, s)
	}
}
