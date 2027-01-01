package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"testing"
	"time"
)

// A valid JSON number can exceed the signed nanosecond range used by the
// picture worker. Reject it or bound it before acknowledging the request.
func TestControlTimeArgumentsFitDecoder(t *testing.T) {
	t.Run("load start", func(t *testing.T) {
		req, err := control.DecodeRequest([]byte(`{"cmd":"load","path":"/tmp/movie.mkv","start":1e20}`))
		if err != nil {
			t.Fatal(err)
		}
		lr, err := parseLoad(&req)
		if err != nil {
			return
		}
		ns := int64(lr.Start * float64(time.Second))
		if ns < 0 {
			t.Fatalf("load accepts positive start=%g, decoder receives negative nanoseconds=%d", lr.Start, ns)
		}
	})
	t.Run("seek with unknown duration", func(t *testing.T) {
		req, err := control.DecodeRequest([]byte(`{"cmd":"seek","to":1e20}`))
		if err != nil {
			t.Fatal(err)
		}
		m := NewModel(config.Default())
		if _, err := m.controlCommand(&req, &controlEnv{started: true}); err != nil {
			return
		}
		ns := int64(m.SeekSeconds * float64(time.Second))
		if ns < 0 {
			t.Fatalf("seek succeeds at seconds=%g, decoder receives negative nanoseconds=%d", m.SeekSeconds, ns)
		}
	})
}
