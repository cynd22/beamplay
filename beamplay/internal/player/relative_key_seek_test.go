package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"testing"
)

func TestPlayerRelativeSeeksAccumulateBeforeLanding(t *testing.T) {
	for _, input := range []string{"keyboard", "socket"} {
		t.Run(input, func(t *testing.T) {
			m := NewModel(config.Default())
			m.MediaPTS = 100
			for range 2 {
				if input == "keyboard" {
					m.Events(present.Events{Keys: keyEvents(present.KeyRight)})
				} else {
					by := 10.0
					if _, err := m.controlCommand(&control.Request{Cmd: "seek", By: &by}, &controlEnv{duration: 600}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if m.SeekGeneration != 2 || m.SeekSeconds != 120 {
				t.Fatalf("two +10 s requests from 100 before decoding landed: generation=%d target=%g, want 120", m.SeekGeneration, m.SeekSeconds)
			}
		})
	}
}
