package player

import (
	"beamplay/internal/config"
	"os"
	"testing"
)

func layerPreset(t *testing.T, name string) config.Config {
	t.Helper()
	text, err := os.ReadFile("../../presets/" + name + ".toml")
	if err != nil {
		t.Fatal(err)
	}
	base := config.Default()
	base.NominalHz, base.PeakNits, base.ReferenceNits = 240, 400, 270
	c, err := config.Layer(base, string(text))
	if err != nil {
		t.Fatal(name, err)
	}
	return c
}
