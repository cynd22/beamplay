// Package pipeline keeps the beam, pause and quit safety state independent of
// media and GPU work so the input owner can withdraw the beam immediately.
// The player supplies timing/media qualification and feeds missed presents here.
// From beamplay/, run go test ./internal/pipeline (no GPU or display needed).
// Passing tests pins startup-off, Esc and the sliding missed-refresh limits.
// These state tests do not establish physical scanout or viewing comfort.
package pipeline

// Safety is the beam/pause/quit state, owned by the input thread (Model).
type Safety struct {
	Beam, Paused, Quit bool
	Reason             string
	// Bursts counts every time the miss-burst limit trips, whether or not the
	// beam was on at that moment. Automatic beam-on compares it with the value
	// it saw when it armed: Reason cannot serve, because a timing loss can
	// turn the beam off first and then overwrite a burst reason every step.
	Bursts     uint64
	missed     [4]int64 // episode start times (ring)
	count      int      // episodes this beam session
	lastMissNS int64
	// Recent Missed calls (time, count), newest at raw[(rawNext-1)%len]; the
	// raw limit sums those within the last second (sliding, not tumbling).
	// rawLimit+1 slots suffice: a full ring inside one second already holds
	// more than rawLimit misses.
	raw     [rawLimit + 1]rawMiss
	rawNext int
}

type rawMiss struct {
	ns int64
	n  uint64
}

// A compositor stall shows up as several missed vblanks within a few tens of
// ms; misses closer than episodeGap to the previous one are one episode. The
// beam turns off after 4 episodes in a second, or if more than rawLimit
// vblanks are missed within any one second (sustained failure is one long
// episode).
const (
	episodeGap = 100e6
	rawLimit   = 24
)

func NewSafety() Safety { return Safety{Reason: "safe mode: beam off"} }
func (s *Safety) Key(k rune) {
	if k == 27 {
		s.Quit = true
		s.Beam = false
		return
	}
	if s.Quit {
		return
	}
	switch k {
	case ' ':
		s.Paused = !s.Paused
	case 'b', 'B':
		s.Beam = !s.Beam
		if s.Beam {
			// A fresh beam session must not inherit beam-off warmup bursts.
			// The clock's lifetime miss diagnostics remain unchanged.
			s.count, s.lastMissNS = 0, 0
			s.raw, s.rawNext = [rawLimit + 1]rawMiss{}, 0
			s.Reason = ""
		} else {
			s.Reason = "beam off"
		}
	}
}

func (s *Safety) Missed(nowNS int64, n uint64) {
	if n == 0 {
		return
	}
	s.raw[s.rawNext%len(s.raw)] = rawMiss{nowNS, n}
	s.rawNext++
	var recent uint64
	for _, r := range s.raw {
		if r.n > 0 && nowNS-r.ns <= 1e9 && recent <= rawLimit {
			recent += min(r.n, rawLimit+1)
		}
	}
	newEpisode := s.lastMissNS == 0 || nowNS-s.lastMissNS > episodeGap
	s.lastMissNS = nowNS
	if newEpisode {
		s.missed[s.count%4] = nowNS
		s.count++
	}
	if (s.count >= 4 && nowNS-s.missed[s.count%4] <= 1e9) || recent > rawLimit {
		s.Beam = false
		s.Reason = "missed present burst: beam disabled"
		s.Bursts++
	}
}
