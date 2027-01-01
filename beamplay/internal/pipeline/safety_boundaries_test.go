package pipeline

import (
	"math"
	"math/rand"
	"testing"
)

// Miss thresholds include their stated time endpoints, sum missed refreshes
// without wrapping and forget prior samples when the beam is re-enabled.
func TestEpisodeGapIsInclusive(t *testing.T) {
	s := NewSafety()
	s.Key('B')
	// Misses at most 100 ms apart are one episode, however long it lasts.
	for _, ns := range []int64{1e9, 1100e6, 1200e6, 1300e6} {
		s.Missed(ns, 1)
	}
	if !s.Beam || s.Bursts != 0 {
		t.Fatalf("one episode disabled beam: %+v", s)
	}
}

// 24 misses stay below the limit, and the 25th trips it and increments
// Bursts.
func TestRawMissThresholdAndCount(t *testing.T) {
	s := NewSafety()
	s.Key('B')
	s.Missed(1e9, 24)
	if !s.Beam || s.Bursts != 0 {
		t.Fatal("24 missed refreshes must stay below the raw limit")
	}
	s.Missed(1010e6, 1)
	if s.Beam || s.Bursts != 1 {
		t.Fatalf("25 missed refreshes in one episode must disable beam and count the burst: %+v", s)
	}
}

// One call reporting 25 missed refreshes also trips the limit.
func TestSingleLongStallTripsRawLimit(t *testing.T) {
	s := NewSafety()
	s.Key('B')
	s.Missed(1e9, 25)
	if s.Beam || s.Bursts != 1 {
		t.Fatalf("one stall missing 25 refreshes must trip the raw limit: %+v", s)
	}
}

// A sample exactly one second old counts; one nanosecond older expires, for
// both raw misses and episodes.
func TestMissWindowEndpoints(t *testing.T) {
	t.Run("raw", func(t *testing.T) {
		for _, delta := range []int64{0, 1} {
			s := NewSafety()
			s.Key('B')
			s.Missed(1e9, 24)
			s.Missed(2e9+delta, 1)
			if s.Beam != (delta == 1) {
				t.Fatalf("raw miss exactly one second old counts; one ns older expires: delta=%d beam=%t", delta, s.Beam)
			}
		}
	})
	t.Run("episodes", func(t *testing.T) {
		for _, delta := range []int64{0, 1} {
			s := NewSafety()
			s.Key('B')
			for _, ns := range []int64{1e9, 1300e6, 1600e6, 2e9 + delta} {
				s.Missed(ns, 1)
			}
			if s.Beam != (delta == 1) {
				t.Fatalf("four-episode sliding-window endpoint: delta=%d beam=%t", delta, s.Beam)
			}
		}
	})
}

// An enormous reported count cannot wrap below the threshold.
func TestMissSumCannotWrap(t *testing.T) {
	s := NewSafety()
	s.Key('B')
	s.Missed(1e9, 1)
	s.Missed(1010e6, math.MaxUint64)
	if s.Beam || s.Bursts != 1 {
		t.Fatalf("large reported count wrapped past the burst limit: %+v", s)
	}
}

func TestEnableClearsEveryRawMiss(t *testing.T) {
	s := NewSafety()
	// Seed several ring entries so resetting only the write index leaves
	// old entries behind after the next write.
	s.Missed(1e9, 12)
	s.Missed(1010e6, 12)
	s.Key('B')
	s.Missed(1020e6, 13)
	if !s.Beam || s.Bursts != 0 {
		t.Fatalf("fresh beam session inherited old raw misses: %+v", s)
	}
}

func TestSafetyMatchesUnboundedHistory(t *testing.T) {
	// An independent reference retains every event in slices, then counts
	// the last second. It has neither ring indices nor a saturated sum.
	type event struct {
		ns int64
		n  uint64
	}
	rng := rand.New(rand.NewSource(20261114))
	s := NewSafety()
	var raw []event
	var episodes []int64
	var lastMiss int64
	var bursts uint64
	beam := false
	now := int64(1e9)
	for step := 0; step < 20000; step++ {
		if rng.Intn(20) == 0 {
			s.Key('B')
			beam = !beam
			if beam {
				raw, episodes, lastMiss = nil, nil, 0
			}
		} else {
			gaps := [...]int64{0, 1, 10e6, 100e6, 100e6 + 1, 250e6, 1e9, 1e9 + 1}
			now += gaps[rng.Intn(len(gaps))]
			n := uint64(rng.Intn(5))
			if step%97 == 0 {
				n = 25
			}
			s.Missed(now, n)
			if n > 0 {
				raw = append(raw, event{now, n})
				for len(raw) > 0 && raw[0].ns < now-1e9 {
					raw = raw[1:]
				}
				if lastMiss == 0 || now-lastMiss > 100e6 {
					episodes = append(episodes, now)
				}
				lastMiss = now
				for len(episodes) > 0 && episodes[0] < now-1e9 {
					episodes = episodes[1:]
				}
				var count uint64
				for _, e := range raw {
					count += e.n
				}
				if count > 24 || len(episodes) >= 4 {
					beam = false
					bursts++
				}
			}
		}
		if s.Beam != beam || s.Bursts != bursts {
			t.Fatalf("step %d at %d: got beam=%t bursts=%d, history wants beam=%t bursts=%d", step, now, s.Beam, s.Bursts, beam, bursts)
		}
	}
}
