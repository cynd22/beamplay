package present

import (
	"beamplay/internal/testenv"
	"math"
	"testing"
)

// Independent two-pass centering checks both sliding-window ring order and
// changing measured rates without relying on the cached implementation.
func independentRefresh(samples []Feedback) (float64, bool) {
	if len(samples) < 32 {
		return 0, false
	}
	origin := samples[0]
	var meanX, meanY float64
	for _, f := range samples {
		meanX += float64(f.MSC - origin.MSC)
		meanY += float64(f.TimestampNS - origin.TimestampNS)
	}
	meanX /= float64(len(samples))
	meanY /= float64(len(samples))
	var xx, xy float64
	for _, f := range samples {
		x := float64(f.MSC-origin.MSC) - meanX
		y := float64(f.TimestampNS-origin.TimestampNS) - meanY
		xx += x * x
		xy += x * y
	}
	return 1e9 / (xy / xx), true
}
func TestClockCacheRingWrapAndDrift(t *testing.T) {
	c := &Clock{}
	history := make([]Feedback, 0, len(c.samples))
	timestamp := int64(900000000000000)
	for i := uint64(1); i <= 9000; i++ {
		timestamp += int64(math.Round(1e9 / (239.98 + float64(i)*0.000001)))
		f := Feedback{MSC: i, TimestampNS: timestamp, HardwareClock: true}
		if err := c.Observe(f); err != nil {
			t.Fatal(err)
		}
		if len(history) == cap(history) {
			copy(history, history[1:])
			history = history[:len(history)-1]
		}
		history = append(history, f)
		if i%17 != 0 && i != 31 && i != 32 {
			continue
		}
		got, ok := c.RefreshHz()
		want, wok := independentRefresh(history)
		if ok != wok || ok && math.Abs(got-want) > 1e-8 {
			t.Fatalf("sample %d: got %.12f,%v want %.12f,%v", i, got, ok, want, wok)
		}
		if !c.cacheValid {
			t.Fatal("regression was not cached")
		}
		for poll := 0; poll < 10; poll++ {
			again, aok := c.RefreshHz()
			if again != got || aok != ok {
				t.Fatal("unchanged poll changed timing")
			}
		}
	}
}
func TestClockCacheInvalidSamplesPreserveTiming(t *testing.T) {
	c := &Clock{}
	for i := uint64(1); i <= 40; i++ {
		if err := c.Observe(Feedback{MSC: i, TimestampNS: int64(i) * 4000000, HardwareClock: true}); err != nil {
			t.Fatal(err)
		}
	}
	hz, ok := c.RefreshHz()
	for _, f := range []Feedback{{MSC: 41, TimestampNS: 164000000, Discarded: true}, {MSC: 41, TimestampNS: 164000000}, {MSC: 40, TimestampNS: 164000000, HardwareClock: true}, {MSC: 41, TimestampNS: 160000000, HardwareClock: true}} {
		_ = c.Observe(f)
		if !c.cacheValid {
			t.Fatal("nonmutating sample invalidated cache")
		}
		again, aok := c.RefreshHz()
		if again != hz || aok != ok {
			t.Fatal("invalid sample changed cached timing")
		}
	}
}
func TestWaylandZeroMSCInvalidatesCachedEligibility(t *testing.T) {
	c, _ := NewWaylandClock(1)
	for i := uint64(1); i <= 40; i++ {
		_ = c.Observe(Feedback{MSC: i, TimestampNS: int64(i) * 4000000, HardwareClock: true})
	}
	if _, ok := c.RefreshHz(); !ok {
		t.Fatal("not qualified")
	}
	if err := c.Observe(Feedback{TimestampNS: 164000000, HardwareClock: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.RefreshHz(); ok {
		t.Fatal("zero MSC retained cached eligibility")
	}
	for i := uint64(1); i <= 31; i++ {
		_ = c.Observe(Feedback{MSC: i, TimestampNS: int64(i) * 5000000, HardwareClock: true})
	}
	if _, ok := c.RefreshHz(); ok {
		t.Fatal("requalified before warmup")
	}
	_ = c.Observe(Feedback{MSC: 32, TimestampNS: 160000000, HardwareClock: true})
	if hz, ok := c.RefreshHz(); !ok || hz != 200 {
		t.Fatal("stale cache after reset", hz, ok)
	}
}
func TestClockCachedPollNoAlloc(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	c := &Clock{}
	for i := uint64(1); i <= 4096; i++ {
		_ = c.Observe(Feedback{MSC: i, TimestampNS: int64(i) * 4000000, HardwareClock: true})
	}
	_, _ = c.RefreshHz()
	if n := testing.AllocsPerRun(1000, func() { _, _ = c.RefreshHz() }); n != 0 {
		t.Fatal(n)
	}
}
