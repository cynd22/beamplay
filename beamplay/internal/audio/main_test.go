package audio

import (
	"os"
	"testing"
)

// Keep every test, including filtered/shuffled bare go test runs, away from
// PipeWire/Bluetooth device discovery. This does not affect player builds.
func TestMain(m *testing.M) {
	if err := os.Setenv("SDL_AUDIO_DRIVER", "dummy"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
