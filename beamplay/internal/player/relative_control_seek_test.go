package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"testing"
)

// Relative requests received before a decoded picture lands must compose.
func TestControlRelativeSeeksCompose(t *testing.T) {
	for _, commands := range [][]string{
		{`{"cmd":"seek","by":10}`, `{"cmd":"seek","by":10}`},
		{`{"cmd":"seek","to":60}`, `{"cmd":"seek","by":10}`},
	} {
		m := NewModel(config.Default())
		m.MediaPTS = 50
		env := controlEnv{started: true, duration: 300}
		for _, line := range commands {
			req, err := control.DecodeRequest([]byte(line))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.controlCommand(&req, &env); err != nil {
				t.Fatal(err)
			}
		}
		if m.SeekSeconds != 70 {
			t.Errorf("requests %v: seek target=%g, want 70 (generation %d)", commands, m.SeekSeconds, m.SeekGeneration)
		}
	}
}
