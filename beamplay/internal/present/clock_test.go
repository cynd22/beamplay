package present

import (
	"beamplay/internal/testenv"
	"math"
	"testing"
)

func TestHardwareRegression(t *testing.T) {
	c := &Clock{}
	for i := uint64(1); i <= 12000; i++ {
		m := i
		if i > 6000 {
			m += 9
		}
		f := Feedback{MSC: (1 << 53) + m, TimestampNS: 8e15 + int64(math.Round(float64(m)*1e9/239.98)) + int64(i%7)*100, HardwareClock: true}
		if e := c.Observe(f); e != nil {
			t.Fatal(e)
		}
	}
	hz, ok := c.RefreshHz()
	if !ok || math.Abs(hz-239.98) > 0.00001 {
		t.Fatalf("%v %.9f", ok, hz)
	}
	if c.Missed() != 9 {
		t.Fatal(c.Missed())
	}
	if c.TargetMSC() != (1<<53)+12010 {
		t.Fatal(c.TargetMSC())
	}
}
func TestRejectUnsafeFeedback(t *testing.T) {
	c := &Clock{}
	if c.Observe(Feedback{MSC: 1, TimestampNS: 1}) == nil {
		t.Fatal("software clock accepted")
	}
	if e := c.Observe(Feedback{MSC: 1, TimestampNS: 1, HardwareClock: true}); e != nil {
		t.Fatal(e)
	}
	if c.Observe(Feedback{MSC: 1, TimestampNS: 2, HardwareClock: true}) == nil {
		t.Fatal("duplicate MSC accepted")
	}
	if e := c.Observe(Feedback{Discarded: true}); e != nil {
		t.Fatal(e)
	}
}
func TestWaylandWords(t *testing.T) {
	if WaylandSequence(1, 2) != 4294967298 {
		t.Fatal("MSC words")
	}
	if n, e := WaylandTimestamp(0, 5, 123); e != nil || n != 5000000123 {
		t.Fatal(n, e)
	}
	if _, e := WaylandTimestamp(^uint32(0), 0, 0); e == nil {
		t.Fatal("overflow")
	}
	if _, e := WaylandTimestamp(0, 0, 1000000000); e == nil {
		t.Fatal("nsec")
	}
}
func TestObserveNoAlloc(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	c := &Clock{}
	var m uint64
	if n := testing.AllocsPerRun(1000, func() { m++; _ = c.Observe(Feedback{MSC: m, TimestampNS: int64(m), HardwareClock: true}) }); n != 0 {
		t.Fatal(n)
	}
}
