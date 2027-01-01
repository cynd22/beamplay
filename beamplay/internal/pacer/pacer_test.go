package pacer

import "testing"

func TestPrediction(t *testing.T) {
	const flip = 100_000_000
	for _, tc := range []struct {
		name        string
		history     bool
		now, period int64
		valid       bool
		wantFlip    int64
	}{
		{"startup", false, flip, 4_000_000, false, 0},
		{"steady", true, flip, 4_000_000, true, 108_000_000},
		{"feedback gap", true, flip + 40_000_000, 4_000_000, false, 0},
		{"new rate", true, flip, 8_000_000, true, 108_000_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := New(Defaults())
			if tc.history {
				e.Feedback(flip, tc.period)
			}
			w := e.Next(tc.now)
			if w.Valid != tc.valid || w.FlipNS != tc.wantFlip {
				t.Fatalf("window %+v", w)
			}
			if w.Valid && (w.StartNS != w.FlipNS-4_450_000 || w.EndNS-w.StartNS != 1_330_000 || w.SubmitByNS != w.StartNS-800_000) {
				t.Fatal(w)
			}
		})
	}
}
func TestSlowFrameAndDecay(t *testing.T) {
	e := New(Defaults())
	e.Feedback(100_000_000, 4_166_667)
	e.Complete(1, 2_000_001)
	if e.client != 2_000_000 {
		t.Fatal(e.client)
	}
	if got := e.ForFlip(110_000_000).SubmitByNS; got != 103_350_000 {
		t.Fatal(got)
	}
	e.Complete(1, 100_001)
	if e.client != 1_960_000 {
		t.Fatal(e.client)
	}
	for range 200 {
		e.Complete(1, 100_001)
	}
	if e.client != 600_000 {
		t.Fatal(e.client)
	}
}
func TestFeedbackMissRateAndOrdering(t *testing.T) {
	e := New(Defaults())
	e.Feedback(100_000_000, 4_000_000)
	e.Feedback(108_000_000, 4_000_000) // one skipped refresh
	if w := e.Next(108_000_000); w.FlipNS != 116_000_000 {
		t.Fatal(w)
	}
	e.Feedback(104_000_000, 8_000_000)
	if e.Period() != 4_000_000 {
		t.Fatal("old feedback changed grid")
	}
	e.Feedback(116_000_000, 8_000_000)
	if w := e.Next(116_000_000); w.FlipNS != 124_000_000 {
		t.Fatal(w)
	}
	e.Feedback(120_000_000, 0)
	if e.Period() != 8_000_000 {
		t.Fatal("invalid period accepted")
	}
}
func TestFreeWindows(t *testing.T) {
	e := New(Defaults())
	e.Feedback(100_000_000, 4_166_667)
	for _, tc := range []struct {
		name      string
		now, cost int64
		wait, ok  bool
	}{
		{"free", 101_250_000, 300_000, false, true},
		{"compositor busy", 100_000_000, 300_000, true, true},
		{"client reserved", 102_900_000, 300_000, true, true},
		{"job too long", 101_250_000, 4_000_000, false, false},
		{"stale", 200_000_000, 300_000, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, _, ok := e.Job(tc.now, tc.cost)
			if ok != tc.ok || (start > tc.now) != tc.wait {
				t.Fatalf("start=%d ok=%v", start, ok)
			}
			if ok { // Independently check all neighbouring protected intervals.
				for n := int64(-2); n < 8; n++ {
					w := e.ForFlip(100_000_000 + n*e.Period())
					if start < w.EndNS+e.P.MarginNS && start+tc.cost > w.SubmitByNS-e.P.MarginNS {
						t.Fatalf("job overlaps %+v", w)
					}
				}
			}
		})
	}
}
