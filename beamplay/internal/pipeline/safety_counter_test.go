package pipeline

import "testing"

// The reference keeps all samples, independently of Safety's fixed rings.
// Sliding miss accounting must match a complete event history across 32-bit
// counter boundaries.
func checkSafetyOracle(t testing.TB, script []byte, origin int64, counter int) {
	t.Helper()
	s := NewSafety()
	s.Key('B')
	s.count, s.rawNext = counter, counter
	type sample struct{ at, n int64 }
	var samples []sample
	var episodes []int64
	now, previous := origin, int64(0)
	wantBeam := true
	for i := 0; i+1 < len(script) && i < 1024; i += 2 {
		now += (int64(script[i]) + 1) * 1e6
		n := int64(script[i+1] % 27)
		if n == 0 {
			continue
		}
		samples = append(samples, sample{now, n})
		if previous == 0 || now-previous > 100e6 {
			episodes = append(episodes, now)
		}
		previous = now
		var raw, events int64
		for _, v := range samples {
			if now-v.at <= 1e9 {
				raw += v.n
			}
		}
		for _, at := range episodes {
			if now-at <= 1e9 {
				events++
			}
		}
		if raw > 24 || events >= 4 {
			wantBeam = false
		}
		s.Missed(now, uint64(n))
		if s.Beam != wantBeam {
			t.Fatalf("at %d ns, counter %d: beam %t want %t (recent misses %d, episodes %d)", now, counter, s.Beam, wantBeam, raw, events)
		}
	}
}

// Ring counters crossing 32-bit boundaries and large time origins still agree
// with complete sliding histories. This adds counter-origin coverage beyond
// the mutation history test.
func TestSafetyPast32BitCounters(t *testing.T) {
	script := make([]byte, 1024)
	for i := range script {
		script[i] = byte(i*37 + 11)
	}
	for _, counter := range []int{0, 1<<31 - 2, 1<<32 - 2} {
		for _, origin := range []int64{24 * 3600 * 1e9, 365 * 24 * 3600 * 1e9} {
			checkSafetyOracle(t, script, origin, counter)
		}
	}
}

// Ring counters crossing 32-bit boundaries and large time origins still agree
// with complete sliding histories. This adds counter-origin coverage beyond
// the mutation history test.
func FuzzSafetySlidingArithmetic(f *testing.F) {
	f.Add([]byte{1, 1, 255, 2, 10, 24, 100, 1})
	f.Add([]byte{0, 25, 255, 0, 255, 1})
	f.Fuzz(func(t *testing.T, script []byte) {
		checkSafetyOracle(t, script, 24*3600*1e9, 1<<32-2)
	})
}
