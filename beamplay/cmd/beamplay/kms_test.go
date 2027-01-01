package main

import (
	"beamplay/internal/config"
	"beamplay/internal/kmshost"
	"beamplay/internal/present"
	"beamplay/internal/probe"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func kmsFixture(t *testing.T) (input, cfg string) {
	dir := t.TempDir()
	input = filepath.Join(dir, "a.mkv")
	cfg = filepath.Join(dir, "config.toml")
	os.WriteFile(input, nil, 0o600)
	c := config.Default()
	c.Output = "DP-1"
	if err := config.Save(cfg, c); err != nil {
		t.Fatal(err)
	}
	return input, cfg
}

func desktop(peak float64) func() probe.Report {
	return func() probe.Report {
		return probe.Report{Outputs: []probe.Output{{Name: "DP-2", ReferenceNits: 80, PeakNits: 1000}, {Name: "DP-1", ReferenceNits: 270, PeakNits: peak}}}
	}
}

// kms-send adds the desktop's values; a peak from the flags or config never
// goes above the desktop's, and a later flag cannot override the bound.
func TestKMSPlayArgsBoundPeak(t *testing.T) {
	input, cfg := kmsFixture(t)
	var log bytes.Buffer
	got, err := kmsPlayArgs([]string{"--config", cfg, "--control", "/run/c.sock", input}, desktop(400), &log)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--reference-nits", "270", "--peak-nits", "400", "--config", cfg, "--control", "/run/c.sock", input}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	got, err = kmsPlayArgs([]string{"--config", cfg, "--peak-nits", "2000", "--reference-nits", "300", input}, desktop(400), &log)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got[:4], []string{"--reference-nits", "300", "--peak-nits", "400"}) || strings.Contains(strings.Join(got[4:], " "), "nits") {
		t.Fatalf("%v", got)
	}
	if !strings.Contains(log.String(), "event=kms_send_peak_bound requested=2000.0 desktop=400.0") {
		t.Fatal(log.String())
	}
	// A lower peak asked for stays.
	got, _ = kmsPlayArgs([]string{"--config", cfg, "--peak-nits", "350", input}, desktop(400), &log)
	if got[3] != "350" {
		t.Fatal(got)
	}
}

// No desktop values for the output: no direct mode (nothing to bound by),
// and a bad play flag fails before anything is sent.
func TestKMSSendRefuses(t *testing.T) {
	input, cfg := kmsFixture(t)
	if _, err := kmsPlayArgs([]string{"--config", cfg, input}, desktop(0), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "no brightness for output DP-1") {
		t.Fatal(err)
	}
	if _, err := kmsPlayArgs([]string{"--config", cfg, "--output", "HDMI-A-1", input}, desktop(400), &bytes.Buffer{}); err == nil {
		t.Fatal("unknown output accepted")
	}
	if _, err := kmsPlayArgs([]string{"--config", cfg, "--no-such-flag", input}, desktop(400), &bytes.Buffer{}); err == nil {
		t.Fatal("bad flag accepted")
	}
	// Usage and no host.
	var out bytes.Buffer
	// The console service takes a single file as well as a list: the request
	// gets as far as play's own flag check, on the desktop.
	if err := kmsSendWith([]string{"--start-service", "--", "--no-such-flag", input}, desktop(400), &out); err == nil || !strings.Contains(err.Error(), "no-such-flag") {
		t.Fatal(err)
	}
	if err := kmsSendWith([]string{"--start-service", "--check"}, desktop(400), &out); err == nil || !strings.Contains(err.Error(), "--start-service needs") {
		t.Fatal(err)
	}
	out.Reset()
	if err := kmsSendWith(nil, desktop(400), &out); err == nil {
		t.Fatal("no args accepted")
	}
	rt, _ := os.MkdirTemp("", "k") // short: a unix socket path has 108 bytes
	defer os.RemoveAll(rt)
	t.Setenv("XDG_RUNTIME_DIR", rt)
	err := kmsSendWith([]string{"--", "--config", cfg, input}, desktop(400), &out)
	var code exitCode
	if !errors.As(err, &code) || int(code) != kmshost.ExitNoHost || !strings.Contains(out.String(), "no kms-host is running") {
		t.Fatal(err, out.String())
	}
	out.Reset()
	err = kmsSendWith([]string{"--check"}, desktop(400), &out)
	if !errors.As(err, &code) || int(code) != kmshost.ExitNoHost {
		t.Fatal(err)
	}
}

// play --kms bounds the peak by the monitor's EDID and refuses to start
// without one.
func TestKMSPeakBoundInPlayer(t *testing.T) {
	var log bytes.Buffer
	if p, r := boundKMSNits(&log, 10000, 270, 465.5); p != 465.5 || r != 270 || !strings.Contains(log.String(), "event=kms_peak_bound") {
		t.Fatal(p, r, log.String())
	}
	if p, r := boundKMSNits(&log, 300, 400, 465.5); p != 300 || r != 300 {
		t.Fatal(p, r)
	}
	old := kmsPeakNits
	defer func() { kmsPeakNits = old }()
	kmsPeakNits = func(string) (float64, error) { return 0, errors.New("no EDID") }
	c := config.Default()
	c.Output, c.ReferenceNits, c.PeakNits = "DP-1", 270, 400
	opened := false
	err := launchDisplayWith(playOptions{Config: c, KMS: true, Check: true}, nil, desktop(400), func(present.NativeOptions) (*present.NativeDisplay, error) {
		opened = true
		return nil, errors.New("no")
	})
	if err == nil || !strings.Contains(err.Error(), "cannot bound the peak brightness: no EDID") || opened {
		t.Fatal(err, opened)
	}
}
