package config_test

import (
	"beamplay/internal/config"
	"beamplay/internal/config/settingsref"
	"os"
	"testing"
)

func TestSettingsReferenceIsCurrent(t *testing.T) {
	got, err := os.ReadFile("../../../docs/settings.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != settingsref.Markdown(config.Keys()) {
		t.Fatal("docs/settings.md is stale; run cd beamplay && go generate ./internal/config")
	}
}
