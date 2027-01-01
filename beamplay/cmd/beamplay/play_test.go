package main

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/player"
	"beamplay/internal/present"
	"beamplay/internal/probe"
	"beamplay/internal/subs"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// No GPU/device is opened: Refresh validates these Go uniforms before the C
// dispatcher. This also covers a zero/malformed probe result after the config's
// reference_nits=0 sentinel has been resolved, and float64-to-float32 overflow
// or underflow. The brightness budget computes physical nits, not this divisor.
func TestOutputReferenceNitsValidationWithoutGPU(t *testing.T) {
	d := &gpu.Device{}
	tex := &gpu.Texture{Width: 8, Height: 8}
	for _, absolute := range []bool{false, true} {
		for _, reference := range []float32{0, -1, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
			p := gpu.RefreshParameters{Encode: true, AbsolutePQ: absolute, Gain: 1, SlotNits: 100, PeakNits: 400, ReferenceNits: reference}
			if err := d.Refresh(tex, tex, tex, tex, p); err == nil || err.Error() != "invalid beam/mask/output uniforms" {
				t.Fatalf("reference=%g absolute=%t passed Go validation: %v", reference, absolute, err)
			}
		}
	}
}

// Parsing never initializes SDL, Vulkan or audio, never writes the config
// unless --save is given, and the beam always starts off.
func TestPlayFlagsAndExplicitSave(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "clip \uf029.mkv")
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Beam = true
	if err := config.Save(path, c); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	o, err := parsePlay([]string{"--config", path, "--output", "DP-1", "--white-nits", "247", "--audio-offset-seconds", "-0.2", "--check", input})
	if err != nil {
		t.Fatal(err)
	}
	if !o.Check || o.Save || o.Config.Beam || o.Config.WhiteNits != 247 || o.Config.AudioOffsetSeconds != -.2 || o.Path != input {
		t.Fatal(o)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("parsing rewrote the config without --save")
	}
	if o, err = parsePlay([]string{"--config", path, "--output", "DP-1", "--save", "--check", input}); err != nil || !o.Save {
		t.Fatal(o, err)
	}
}

// --audio-offset-extra is a correction on top of the device's offset: it
// never changes the config offsets and is never saved.
func TestPlayAudioOffsetExtra(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "clip.mkv")
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("output = \"DP-1\"\naudio_offset_seconds = 0.1\naudio_device_offset.\"BT\" = 0.2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	o, err := parsePlay([]string{"--config", path, "--audio-offset-extra", "-0.03", "--save", "--check", input})
	if err != nil || o.AudioOffsetExtra != -.03 || o.Config.AudioOffsetSeconds != .1 || o.Config.AudioDeviceOffsets["BT"] != .2 {
		t.Fatalf("extra %v config %+v err %v", o.AudioOffsetExtra, o.Config.AudioDeviceOffsets, err)
	}
	for _, bad := range []string{"11", "-10.5", "NaN"} {
		if _, err := parsePlay([]string{"--config", path, "--audio-offset-extra", bad, "--check", input}); err == nil {
			t.Errorf("--audio-offset-extra %s accepted", bad)
		}
	}
}

// Volume is capped at 100 %: --volume and an old config's 1.5 both clamp to
// 1, never an error.
func TestPlayVolumeClampsToUnity(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "clip.mkv")
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("output = \"DP-1\"\nvolume = 1.5\n"), 0600); err != nil {
		t.Fatal(err)
	}
	o, err := parsePlay([]string{"--config", path, "--check", input})
	if err != nil || o.Config.Volume != 1 {
		t.Fatalf("config volume 1.5: %v err %v, want 1", o.Config.Volume, err)
	}
	for _, tc := range [][2]string{{"1.5", "1"}, {"0.4", "0.4"}, {"-1", "0"}} {
		o, err = parsePlay([]string{"--config", path, "--volume", tc[0], "--check", input})
		if err != nil || fmt.Sprint(o.Config.Volume) != tc[1] || fmt.Sprint(o.UserConfig.Volume) != tc[1] {
			t.Fatalf("--volume %s: %v / %v err %v, want %s", tc[0], o.Config.Volume, o.UserConfig.Volume, err, tc[1])
		}
	}
}

func TestPlaySubtitleFlags(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "clip.mkv")
	script := filepath.Join(dir, "other.ass")
	path := filepath.Join(dir, "config.toml")
	for _, f := range []string{input, script} {
		if err := os.WriteFile(f, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	base := []string{"--config", path, "--output", "DP-1", "--check"}
	parse := func(extra ...string) playOptions {
		t.Helper()
		o, err := parsePlay(append(append(append([]string{}, base...), extra...), input))
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	if o := parse(); o.Subtitles.Disabled || o.Subtitles.HasTrack || o.Subtitles.File != "" {
		t.Fatalf("default must pick automatically: %+v", o.Subtitles)
	}
	if o := parse("--sub-track", "0"); !o.Subtitles.HasTrack || o.Subtitles.Track != 0 {
		t.Fatalf("--sub-track 0 must be explicit: %+v", o.Subtitles)
	}
	if o := parse("--sub-track", "sidecar"); !o.Subtitles.HasTrack || o.Subtitles.Track != subs.SidecarTrack {
		t.Fatalf("--sub-track sidecar: %+v", o.Subtitles)
	}
	if o := parse("--sub", script, "--no-subs"); o.Subtitles.File != script || !o.Subtitles.Disabled {
		t.Fatalf("%+v", o.Subtitles)
	}
	if _, err := parsePlay(append(append([]string{}, base...), "--sub", filepath.Join(dir, "missing.ass"), input)); err == nil {
		t.Fatal("missing --sub file accepted")
	}
}

func TestPlayCheckNeverCallsNativeConstructorOrRenderer(t *testing.T) {
	c := config.Default()
	c.Output = "DP-1"
	c.ReferenceNits, c.PeakNits, c.NominalHz = 270, 400, 240
	err := launchDisplayWith(playOptions{Config: c, Check: true}, func(*present.NativeDisplay, config.Config) (displayRenderer, player.Capabilities) {
		t.Fatal("renderer created by --check")
		return nil, player.Capabilities{}
	}, func() probe.Report { return probe.Report{} }, func(present.NativeOptions) (*present.NativeDisplay, error) {
		t.Fatal("native window created by --check")
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPlayRejectsMissingOutputBeforeNativeInitialization(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "clip.mkv")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := parsePlay([]string{"--config", filepath.Join(dir, "missing.toml"), input}); err == nil {
		t.Fatal("implicit primary output permitted")
	}
}

// ab and compare are watched by a person: the beam comes on automatically
// once and is never re-armed after a miss burst.
func TestPresetPlayAutoBeamOnce(t *testing.T) {
	o := presetPlay(config.Default(), "x.mkv", false, false, "", false)
	if !o.Config.Diag.AutoBeam || !o.Config.Diag.AutoBeamOnce {
		t.Fatalf("diag %+v", o.Config.Diag)
	}
}

// Direct mode has no desktop brightness probe or implicit peak. Injected
// EDID and open functions check startup logging without terminal/GPU access.
func TestKMSBrightnessIsExplicitAndLogged(t *testing.T) {
	oldPeak := kmsPeakNits
	t.Cleanup(func() { kmsPeakNits = oldPeak })
	kmsPeakNits = func(string) (float64, error) { return 465.5, nil }
	t.Setenv("BEAMPLAY_DRM_SEQUENCE_DIAGNOSTICS", os.Getenv("BEAMPLAY_DRM_SEQUENCE_DIAGNOSTICS"))
	c := config.Default()
	c.Output = "DP-1"
	factory := func(*present.NativeDisplay, config.Config) (displayRenderer, player.Capabilities) {
		t.Fatal("renderer created")
		return nil, player.Capabilities{}
	}
	readProbe := func() probe.Report { t.Fatal("KMS queried desktop"); return probe.Report{} }
	for _, peak := range []float64{0, 375} {
		c.ReferenceNits, c.PeakNits = 250, peak
		log, err := os.CreateTemp(t.TempDir(), "stderr")
		if err != nil {
			t.Fatal(err)
		}
		saved := os.Stderr
		defer func() { os.Stderr = saved }()
		defer log.Close()
		os.Stderr = log
		opened := false
		stop := errors.New("injected open stop")
		err = launchDisplayWith(playOptions{Config: c, KMS: true}, factory, readProbe, func(o present.NativeOptions) (*present.NativeDisplay, error) {
			opened = true
			if !o.KMS || o.PeakNits != peak {
				t.Errorf("open options: %+v", o)
			}
			return nil, stop
		})
		os.Stderr = saved
		log.Close()
		out, readErr := os.ReadFile(log.Name())
		if readErr != nil {
			t.Fatal(readErr)
		}
		if peak == 0 {
			if err == nil || opened {
				t.Fatal("missing peak accepted")
			}
		} else if !errors.Is(err, stop) || !opened || !strings.Contains(string(out), "event=kms_brightness configured_peak_nits=375.000 ceiling_nits=356.250 monitor_verified=false") {
			t.Fatalf("err=%v opened=%t log=%s", err, opened, out)
		}
	}
}

// Priority belongs to the Vulkan device created by the display, not the
// borrowed renderer. Exercise the real launch wiring without opening a window.
func TestPlayPassesGPUPriorityToDisplayWithoutOpeningWindow(t *testing.T) {
	for _, priority := range []string{"default", "high", "realtime"} {
		c := config.Default()
		c.GPUPriority = priority
		c.Output = "DP-1"
		c.ReferenceNits, c.PeakNits, c.NominalHz = 270, 400, 240
		stop := errors.New("stop before opening display")
		err := launchDisplayWith(playOptions{Config: c}, func(*present.NativeDisplay, config.Config) (displayRenderer, player.Capabilities) {
			t.Fatal("renderer opened")
			return nil, player.Capabilities{}
		}, func() probe.Report { return probe.Report{} }, func(o present.NativeOptions) (*present.NativeDisplay, error) {
			if o.GPUPriority != priority {
				t.Fatalf("got %q want %q", o.GPUPriority, priority)
			}
			return nil, stop
		})
		if !errors.Is(err, stop) {
			t.Fatal(err)
		}
	}
}
