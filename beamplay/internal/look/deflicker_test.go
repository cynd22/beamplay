package look

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

const frame24 = time.Second * 1001 / 24000

// scene is a picture's cell means (a random layout, mean ~0.3).
func scene(seed int64) []float32 {
	r := rand.New(rand.NewSource(seed))
	c := make([]float32, DeflickerCells)
	for i := range c {
		c[i] = .05 + .5*r.Float32()
	}
	return c
}

func exposed(base []float32, e float64) []float32 {
	c := make([]float32, len(base))
	for i, v := range base {
		c[i] = float32(float64(v) * e)
	}
	return c
}

// run feeds exposures e(n) of base (switching to cut's layout from frame
// cutAt, if any) and returns the output exposure log(e x gain) per frame.
func run(t *testing.T, frames int, e func(n int) float64, strength float64, cutAt int) (out []float64, steps []DeflickerStep) {
	t.Helper()
	var f Deflicker
	a, b := scene(1), scene(2)
	for n := range frames {
		base := a
		if cutAt > 0 && n >= cutAt {
			base = b
		}
		s := f.Update(exposed(base, e(n)), time.Duration(n)*frame24, strength, .5)
		if s.Gain < 1/DeflickerMaxGain-1e-12 || s.Gain > DeflickerMaxGain+1e-12 {
			t.Fatalf("frame %d gain %g outside the clamp", n, s.Gain)
		}
		out = append(out, math.Log(e(n)*s.Gain))
		steps = append(steps, s)
	}
	return out, steps
}

func alternate(a float64) func(int) float64 {
	return func(n int) float64 { return 1 + a*float64(1-2*(n%2)) }
}

// Frame-to-frame alternation (a common pattern in flickering Blu-ray animation) goes
// completely, from a few frames in (a fresh filter has seen no flicker yet:
// the first steps pass as they are); strength scales the correction; 0 is
// off.
func TestDeflickerCancelsAlternation(t *testing.T) {
	out, _ := run(t, 120, alternate(.03), 1, 0)
	for n := 8; n < len(out); n++ {
		if d := math.Abs(out[n] - out[n-1]); d > .003 {
			t.Fatalf("frame %d: output step %.4f", n, d)
		}
	}
	if d := math.Abs(out[119] - out[118]); d > 3e-4 { // the log floor biases dark cells a little
		t.Fatalf("settled output still steps %.5f", d)
	}
	half, _ := run(t, 120, alternate(.03), .5, 0)
	for n := 60; n < 120; n++ {
		raw := math.Log(alternate(.03)(n))
		if math.Abs((half[n]-raw)-(out[n]-raw)/2) > 1e-9 {
			t.Fatalf("strength 0.5 frame %d: correction %g, full %g", n, half[n]-raw, out[n]-raw)
		}
	}
	_, steps := run(t, 60, alternate(.03), 0, 0)
	for n, s := range steps {
		if s.Gain != 1 {
			t.Fatalf("strength 0 frame %d gain %g", n, s.Gain)
		}
	}
}

// Slower flicker (a 4 Hz sine, +/-3 %) is cut to a few tenths of a percent.
func TestDeflickerSlowFlicker(t *testing.T) {
	sine := func(n int) float64 { return 1 + .03*math.Sin(2*math.Pi*4*float64(n)*frame24.Seconds()) }
	out, _ := run(t, 240, sine, 1, 0)
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, v := range out[72:] {
		lo, hi = min(lo, v), max(hi, v)
	}
	t.Logf("4 Hz +/-3 %%: output swing +/-%.2f %%", 100*(hi-lo)/2)
	if (hi-lo)/2 > .006 {
		t.Fatalf("output swing +/-%.4f", (hi-lo)/2)
	}
}

// A cut (another layout) or a jump past deflickerJump resets: gain 1 on
// that frame, and nothing is carried over.
func TestDeflickerCutAndJumpReset(t *testing.T) {
	_, steps := run(t, 60, alternate(.03), 1, 30)
	if !steps[30].Reset || steps[30].Gain != 1 || steps[30].Spread < deflickerSpread {
		t.Fatalf("cut frame: %+v", steps[30])
	}
	for n, s := range steps {
		if s.Reset != (n == 0 || n == 30) {
			t.Fatalf("frame %d reset %t (%+v)", n, s.Reset, s)
		}
	}
	jump := func(n int) float64 {
		if n >= 30 {
			return 1.25 * alternate(.03)(n)
		}
		return alternate(.03)(n)
	}
	_, steps = run(t, 40, jump, 1, 0)
	if !steps[30].Reset || steps[30].Gain != 1 || steps[30].Spread > .01 {
		t.Fatalf("jump frame: %+v", steps[30])
	}
}

// Too dark to measure, a gap in time, or no time passing: reset.
func TestDeflickerResetsOnDarkAndGaps(t *testing.T) {
	var f Deflicker
	a := scene(1)
	at := time.Duration(0)
	next := func(e float64, dt time.Duration) DeflickerStep {
		at += dt
		return f.Update(exposed(a, e), at, 1, .5)
	}
	next(1, 0)
	if s := next(1.03, frame24); s.Reset {
		t.Fatalf("ordinary frame reset: %+v", s)
	}
	if s := next(.003, frame24); !s.Reset { // mean ~0.001
		t.Fatalf("dark frame not reset: %+v", s)
	}
	next(1, frame24)
	if s := next(1.03, 300*time.Millisecond); !s.Reset {
		t.Fatalf("gap not reset: %+v", s)
	}
	if s := next(1, 0); !s.Reset {
		t.Fatalf("same time not reset: %+v", s)
	}
	f.Reset()
	if s := next(1, frame24); !s.Reset || s.Gain != 1 {
		t.Fatalf("after Reset: %+v", s)
	}
	if s := f.Update(make([]float32, 10), at+frame24, 1, .5); !s.Reset {
		t.Fatalf("short measurement: %+v", s)
	}
}

// A subtitle appearing (the bottom row of cells three times brighter) or a
// moving highlight changes only some cells: no reset, and the exposure
// estimate (the light-weighted median) barely moves.
func TestDeflickerIgnoresLocalChanges(t *testing.T) {
	var f Deflicker
	a := scene(1)
	for n := range 60 {
		c := exposed(a, alternate(.03)(n))
		if n >= 30 {
			for i := DeflickerCells - DeflickerGrid; i < DeflickerCells; i++ {
				c[i] *= 3
			}
		}
		if n >= 40 { // a highlight moving across the picture
			c[(n-40)*3+100] = 1
		}
		s := f.Update(c, time.Duration(n)*frame24, 1, .5)
		if n > 0 && s.Reset {
			t.Fatalf("frame %d reset: %+v", n, s)
		}
		if want := math.Log(alternate(.03)(n) / alternate(.03)(n-1)); n > 0 && math.Abs(s.Step-want) > 5e-4 {
			t.Fatalf("frame %d step %.5f, want %.5f", n, s.Step, want)
		}
	}
}

// A fade (linear light 1 -> 0.4 over 2 s, flickering) still fades: the
// output goes down all the way, ends where the source does, and doesn't
// overshoot after it.
func TestDeflickerFadePasses(t *testing.T) {
	fade := func(n int) float64 {
		e := 1.0
		if n >= 96 {
			e = .4
		} else if n >= 48 {
			e = 1 - .6*float64(n-48)/48
		}
		return e * alternate(.03)(n)
	}
	out, steps := run(t, 200, fade, 1, 0)
	for n, s := range steps {
		if n > 0 && s.Reset {
			t.Fatalf("frame %d reset in the fade: %+v", n, s)
		}
	}
	for n := 50; n < 140; n++ {
		if out[n] > out[n-1]+5e-4 {
			t.Fatalf("frame %d goes back up: %.4f after %.4f", n, out[n], out[n-1])
		}
	}
	// Starts and ends on the source's level (the 2-frame mean of its
	// flicker), the band's lag gone a second after the fade.
	mid := func(n int) float64 { return (math.Log(fade(n)) + math.Log(fade(n-1))) / 2 }
	if math.Abs(out[47]-mid(47)) > .002 || math.Abs(out[199]-mid(199)) > .002 {
		t.Fatalf("before %.4f vs %.4f, after %.4f vs %.4f", out[47], mid(47), out[199], mid(199))
	}
	// During the fade the output stays within the band of the source.
	for n := 50; n < 96; n++ {
		if d := out[n] - mid(n); d < -.01 || d > deflickerBand+.02 {
			t.Fatalf("fade frame %d: %.4f off the source", n, d)
		}
	}
}
