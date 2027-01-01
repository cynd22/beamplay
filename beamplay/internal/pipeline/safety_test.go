package pipeline

import (
	"testing"
)

func TestSafety(t *testing.T) {
	s := NewSafety()
	if s.Beam {
		t.Fatal("starts on")
	}
	s.Key('B')
	for i := 1; i <= 3; i++ {
		s.Missed(int64(i)*200e6, 1)
	}
	if !s.Beam {
		t.Fatal("three episodes")
	}
	s.Missed(800e6, 1)
	if s.Beam {
		t.Fatal("burst")
	}
	s.Key('B')
	s.Key(27)
	s.Key('B')
	if !s.Quit || s.Beam {
		t.Fatal("quit")
	}
}
func TestMissWindow(t *testing.T) {
	s := NewSafety()
	s.Key('B')
	for i := 0; i < 10; i++ {
		s.Missed(int64(i)*1100000000, 1)
	}
	if !s.Beam {
		t.Fatal("old misses counted")
	}
	s.Missed(20e9, 4)
	if !s.Beam {
		t.Fatal("one stall (a 4-vblank jump) is one episode")
	}
	for i := int64(1); i <= 30; i++ {
		s.Missed(20e9+i*4e6, 1)
	}
	if s.Beam {
		t.Fatal("sustained misses (one long episode) must still disable")
	}
}

func TestStallBurstIsOneEpisode(t *testing.T) {
	s := NewSafety()
	s.Key('B')
	// rt.jsonl t=15.93-15.97: discard, skip, skip, double skip, skip.
	for _, ms := range []int64{0, 8, 20, 33, 40} {
		s.Missed(15930e6+ms*1e6, 1)
	}
	if !s.Beam {
		t.Fatal("a single ~40 ms stall disabled the beam")
	}
}

func TestEscapeIsTerminalFromBeamOn(t *testing.T) {
	s := NewSafety()
	s.Key('B')
	s.Key(27)
	s.Key(' ')
	s.Key('B')
	if !s.Quit || s.Beam || s.Paused {
		t.Fatal(s)
	}
}

func TestBeamEnableStartsFreshMissBurstWindow(t *testing.T) {
	s := NewSafety()
	s.Missed(2e9, 20)
	s.Key('B')
	s.Missed(2e9+200e6, 1)
	if !s.Beam {
		t.Fatal("beam-off warmup cancelled the new beam session")
	}
	for i := int64(2); i <= 4; i++ {
		s.Missed(2e9+i*200e6, 1)
	}
	if s.Beam {
		t.Fatal("fresh four-episode burst failed to disable beam")
	}
	s.Key('B')
	for i := int64(5); i <= 8; i++ {
		s.Missed(2e9+i*200e6, 1)
	}
	if s.Beam {
		t.Fatal("re-enabling bypassed a new burst")
	}
}
