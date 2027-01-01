package player

import (
	"beamplay/internal/player/control"
	"strings"
	"testing"
)

// Cancel a pending leave before any window call. Starting with the beam
// off matters: otherwise restoring it happens to clear the stale reason.
func TestCancelFullscreenLeaveClearsWindowedReason(t *testing.T) {
	p := advSequencesNew()
	for _, on := range []bool{false, true} {
		replies := p.tick(control.Request{Cmd: "fullscreen", On: b(on), ID: control.Line(on)})
		if len(replies) != 1 || !replies[0].OK {
			t.Fatalf("fullscreen on=%v: %+v", on, replies)
		}
	}
	if len(p.screen.got()) != 0 {
		t.Fatal("fixture actually left fullscreen instead of cancelling")
	}
	s := p.m.state()
	st := p.m.controlStatus(&s, &controlEnv{}, p.now)
	if !st.Fullscreen || !st.BeamReady {
		t.Fatalf("fixture is not back in qualified fullscreen: %+v", st)
	}
	if strings.Contains(st.BeamReason, "windowed") || strings.Contains(st.Message, "windowed") {
		t.Fatalf("cancelled leave is fullscreen=%v ready=%v, but reports beam_reason=%q message=%q", st.Fullscreen, st.BeamReady, st.BeamReason, st.Message)
	}
}
