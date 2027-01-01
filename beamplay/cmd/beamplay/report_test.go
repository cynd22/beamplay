package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"beamplay/internal/probe"
)

func TestReportUsesTheNewestLogAndHidesTheFilm(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	logs := filepath.Join(dir, "beamplay", "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"event=old\n", "# file: /films/Private Film.mkv\nevent=newest path=\"/films/Private Film.mkv\"\n"} {
		p := filepath.Join(logs, []string{"player-1.log", "player-2.log"}[i])
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2027, 1, 1, i, 0, 0, 0, time.UTC)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "report.txt")
	if err := reportCmd([]string{"--no-gpu", "--out", out}, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{"event=newest", "beamplay ", "Monitors (kernel)", "Read it through"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "Private Film") || strings.Contains(got, "event=old") {
		t.Errorf("wrong log or a film name:\n%s", got)
	}
}

func TestDirectModeChoosesTheHDRMonitorUnlessOneIsNamed(t *testing.T) {
	old := onlyHDRMonitor
	t.Cleanup(func() { onlyHDRMonitor = old })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	onlyHDRMonitor = func() (probe.Connector, error) { return probe.Connector{Name: "HDMI-A-2"}, nil }
	film := filepath.Join(t.TempDir(), "film.mkv")
	if err := os.WriteFile(film, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	base := []string{"--kms", "--reference-nits", "200", "--peak-nits", "400"}
	o, err := parsePlay(append(append([]string{}, base...), film))
	if err != nil || o.Config.Output != "HDMI-A-2" {
		t.Fatalf("output %q, %v", o.Config.Output, err)
	}
	o, err = parsePlay(append(append([]string{}, base...), "--output", "DP-9", film))
	if err != nil || o.Config.Output != "DP-9" {
		t.Fatalf("named output replaced by %q, %v", o.Config.Output, err)
	}
	// A window is placed by the desktop's rules, so it still needs a name.
	if _, err = parsePlay([]string{film}); err == nil || !strings.Contains(err.Error(), "beamplay monitors") {
		t.Fatal(err)
	}
}

func TestReportDescribesTheProcessorAndMemory(t *testing.T) {
	cpu := cpuText("processor\t: 0\nmodel name\t: Example CPU 9 9950X\nprocessor\t: 1\nmodel name\t: other\n")
	if !strings.HasPrefix(cpu, "Example CPU 9 9950X, ") || !strings.HasSuffix(cpu, " threads") {
		t.Error(cpu)
	}
	if got := memoryText("MemTotal:       65766336 kB\nMemFree: 1 kB\nMemAvailable:   33554432 kB\n"); got != "63 GiB, 32 GiB of it free to use now" {
		t.Error(got)
	}
	if got := loadText("2.34 3.22 4.63 3/2210 123\n", 16); !strings.HasPrefix(got, "2.34, 3.22, 4.63 programs") || !strings.HasSuffix(got, "16 threads") {
		t.Error(got)
	}
	if memoryText("") != "" || loadText("", 4) != "" {
		t.Error("made something up from nothing")
	}
}
