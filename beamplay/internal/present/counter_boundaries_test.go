package present

import (
	"math"
	"testing"
)

// Hardware clocks must keep refresh rate, next target and miss counts correct
// at large timestamp and refresh origins.
func TestPresentationRegressionLargeOrigins(t *testing.T) {
	for _, origin := range []uint64{1<<31 - 64, 1<<32 - 64, 1<<53 - 64} {
		var c Clock
		for i := uint64(0); i < 5000; i++ {
			// A huge absolute uptime with a small, exact hardware interval.
			f := Feedback{MSC: origin + i, TimestampNS: 8_000_000_000_000_000_000 + int64(i)*4_000_000, HardwareClock: true}
			if err := c.Observe(f); err != nil {
				t.Fatal(err)
			}
		}
		hz, ok := c.RefreshHz()
		if !ok || math.Abs(hz-250) > 1e-9 || c.Missed() != 0 || c.TargetMSC() != origin+5000 {
			t.Fatalf("origin %d: Hz=%g qualified=%t misses=%d target=%d", origin, hz, ok, c.Missed(), c.TargetMSC())
		}
	}
}

// Recovered vblank indices cross signed/unsigned 32-bit boundaries without
// misses or discontinuities.
func TestVblankIndexCrosses32Bits(t *testing.T) {
	for _, start := range []uint64{1<<31 - 32, 1<<32 - 32} {
		c, err := NewVblankClock(4_000_000)
		if err != nil {
			t.Fatal(err)
		}
		for i := uint64(0); i < 100; i++ {
			f := Feedback{RecoveredMSC: start + i, TimestampNS: 86400e9 + int64(i)*4_000_000,
				RefreshNS: 4_000_000, HardwareClock: true, VSync: true}
			if err := c.Observe(f); err != nil {
				t.Fatal(err)
			}
		}
		if c.LastIndex() != start+99 || c.TargetMSC() != start+100 || c.Missed() != 0 || c.Discontinuities() != 0 {
			t.Fatalf("start %d: index=%d target=%d missed=%d resets=%d", start, c.LastIndex(), c.TargetMSC(), c.Missed(), c.Discontinuities())
		}
	}
}
