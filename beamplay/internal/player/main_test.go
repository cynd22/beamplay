package player

import (
	"os"
	"testing"
)

// A test that uses the production audio factory must never discover or wait
// for a real device, even when run without scripts/check.sh.
func TestMain(m *testing.M) {
	if err := os.Setenv("SDL_AUDIO_DRIVER", "dummy"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
