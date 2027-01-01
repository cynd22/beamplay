package main

import (
	"beamplay/internal/config"
	"beamplay/internal/player"
	"beamplay/internal/present"
	"reflect"
	"strings"
	"testing"
	"time"
)

// No native resources are opened: wiring must work before rendering starts.
func TestNativeWindowCapabilities(t *testing.T) {
	r := &player.NativeRenderer{}
	d := &present.NativeDisplay{}
	w := &presentLog{NativeDisplay: d}
	called := false
	o := playOptions{ReloadUser: func() (config.Config, string, error) {
		called = true
		return config.Config{WhiteNits: 123}, "", nil
	}}
	caps := windowCapabilities(playCapabilities(r, o), w)
	if got, _, err := caps.LookUserConfig(); err != nil || !called || got.WhiteNits != 123 {
		t.Fatal("play lost its launch config reader")
	}
	assertCapabilities(t, caps, map[string]string{
		"PlaybackBar": "playback bar is opt-in",
		"SlackSweep":  "plain playback does not request a sweep",
		"Playlist":    "single-file playback",
	})
	if caps.Startup != d || caps.ControlWindow != d || caps.Fullscreen != w || caps.LookObserver != w || caps.StateObserver != w {
		t.Fatal("window services bypass the intended display or logging owner")
	}
}

func TestPlaybackBarOptions(t *testing.T) {
	for _, direct := range []bool{false, true} {
		r := &player.NativeRenderer{SlackSweep: player.NewSlackSweep(direct, 3, 0)}
		caps := playCapabilities(r, playOptions{KMS: direct, PlaybackBar: true})
		if caps.SlackSweep != r.SlackSweep {
			t.Fatal("playback bar displaced the sweep schedule")
		}
		if caps.PlaybackBar == nil || caps.PlaybackBar.Direct != direct {
			t.Fatal("bar was not connected to the selected output", direct)
		}
	}
}

func TestNativeDirectCapabilitiesKeepProtocolStubs(t *testing.T) {
	r := &player.NativeRenderer{SlackSweep: player.NewSlackSweep(true, 3, 0)}
	d := &present.NativeDisplay{}
	w := &presentLog{NativeDisplay: d}
	called := false
	o := playOptions{ReloadUser: func() (config.Config, string, error) {
		called = true
		return config.Config{WhiteNits: 123}, "", nil
	}}
	caps := windowCapabilities(playCapabilities(r, o), w)
	if got, _, err := caps.LookUserConfig(); err != nil || !called || got.WhiteNits != 123 {
		t.Fatal("play lost its launch config reader")
	}
	// Direct single-file playback has no playlist. The backend has no desktop
	// cursor, forwarded input or resizable window, but the backend keeps their
	// no-op/error methods. Keep those stubs wired: removing them changes cursor
	// replies, fullscreen status and fullscreen errors for --kms --control.
	assertCapabilities(t, caps, map[string]string{"PlaybackBar": "playback bar is opt-in", "Playlist": "single-file playback"})
	if caps.SlackSweep != r.SlackSweep {
		t.Fatal("direct sweep lost the renderer's schedule")
	}
	if caps.Startup != d || caps.ControlWindow != d || caps.Fullscreen != w || caps.LookObserver != w || caps.StateObserver != w {
		t.Fatal("direct mode lost its startup gate or logging observers")
	}
}

// Reflection makes new fields fail these tests until their wiring and direct
// mode support have been considered, instead of maintaining another key list.
func assertCapabilities(t *testing.T, caps player.Capabilities, absent map[string]string) {
	t.Helper()
	v := reflect.ValueOf(caps)
	seen := 0
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		reason, missing := absent[name]
		if missing {
			seen++
			if reason == "" || !v.Field(i).IsNil() {
				t.Errorf("%s must be absent: %s", name, reason)
			}
		} else if v.Field(i).IsNil() {
			t.Errorf("%s is not wired", name)
		}
	}
	if seen != len(absent) {
		t.Fatal("absent capability list contains an unknown field")
	}
}

func TestPatternDecayCapabilities(t *testing.T) {
	r := &player.PatternRenderer{DecayScene: "horizontal"}
	caps := patternCapabilities(r)
	if caps.Decay != r || caps.Critical != r || caps.Audio != r || caps.Decay.DecayCalibration() != "horizontal" {
		t.Fatal("pattern lost calibration or timing services")
	}
	if got := nativeCapabilities(&player.NativeRenderer{DecaySweep: true}).Decay.DecayCalibration(); got != "clip" {
		t.Fatalf("clip calibration capability = %q", got)
	}
}

// These entry points all use nativeCapabilities, with fixed preset/calibration
// configs rather than the normal play command's launch-config reader.
func TestNativePresetCapabilities(t *testing.T) {
	for _, entry := range []string{"ab", "compare", "decay clip"} {
		for _, mode := range []string{"window", "direct"} {
			t.Run(entry+"/"+mode, func(t *testing.T) {
				r := &player.NativeRenderer{}
				w := &presentLog{NativeDisplay: &present.NativeDisplay{}}
				assertCapabilities(t, windowCapabilities(nativeCapabilities(r), w), map[string]string{
					"Playlist":       "single-file comparison or calibration",
					"LookUserConfig": "this entry point uses fixed explicit configs",
					"PlaybackBar":    "playback bar is opt-in", "PanelPointer": "no player panel", "Panel": "normal playback only",
					"SlackSweep": "timing slack is measured only in ordinary playback",
				})
			})
		}
	}
}

func TestPatternCapabilitiesEveryField(t *testing.T) {
	// Pattern and synthetic decay share this wiring in either display mode.
	for _, entry := range []string{"pattern", "decay"} {
		for _, mode := range []string{"window", "direct"} {
			t.Run(entry+"/"+mode, func(t *testing.T) {
				caps := windowCapabilities(patternCapabilities(&player.PatternRenderer{}), &presentLog{NativeDisplay: &present.NativeDisplay{}})
				assertCapabilities(t, caps, map[string]string{
					"Playlist": "synthetic picture",
					"AB":       "synthetic picture", "Compare": "synthetic picture", "Tune": "synthetic picture",
					"LookOrigin": "synthetic picture", "SourceOrigin": "synthetic picture", "Start": "synthetic picture",
					"Control": "synthetic picture", "Loader": "synthetic picture", "Look": "synthetic picture",
					"Tracks": "synthetic picture", "Redraw": "synthetic picture", "DebandFailure": "synthetic picture",
					"Diagnostics": "synthetic picture", "RefreshTiming": "synthetic picture", "Plan": "synthetic picture", "TimingFacts": "synthetic picture",
					"PlaybackBar": "playback bar is opt-in", "PanelPointer": "no player panel", "Panel": "normal playback only", "MediaFile": "synthetic picture", "LookUserConfig": "synthetic picture has no launch look config",
					"SlackSweep": "timing slack is measured only in ordinary playback",
				})
			})
		}
	}
}

func TestConsolePlaylistCapability(t *testing.T) {
	list := &player.Playlist{}
	caps := windowCapabilities(playCapabilities(&player.NativeRenderer{}, playOptions{Playlist: list, PlaybackBar: true}), &presentLog{NativeDisplay: &present.NativeDisplay{}})
	if caps.Playlist != list {
		t.Fatal("console list missing from input-thread capabilities")
	}
	assertCapabilities(t, caps, map[string]string{
		"SlackSweep":     "playlist playback does not allow a sweep",
		"LookUserConfig": "this test does not supply a launch config reader",
	})
}

func TestConsolePlaylistRejectsSlackSweep(t *testing.T) {
	dir := t.TempDir()
	clip := writePreset(t, dir, "clip.mkv", "parser-only input")
	cfg := writePreset(t, dir, "config.toml", "output = \"DP-1\"\n")
	for _, flags := range [][]string{{"--slack-sweep"}, {"--slack-sweep-for", "5m"}} {
		t.Run(flags[0], func(t *testing.T) {
			args := append([]string{"--config", cfg}, flags...)
			o, err := parsePlay(append(args, clip))
			if err != nil {
				t.Fatal(err)
			}
			o.Playlist = &player.Playlist{}
			if err := playFile(o); err == nil || !strings.Contains(err.Error(), "--slack-sweep cannot be used with list play") {
				t.Fatalf("playlist sweep must fail before probing or opening a display: %v", err)
			}
		})
	}
}

func TestPlayAudioOptionsKeepShortQueueAdvance(t *testing.T) {
	c := config.Default()
	c.NominalHz = 240
	c.AudioOffsetSeconds = .012
	c.AudioDeviceOffsets = map[string]float64{"test": .02}
	c.AudioLang = "jpn,eng"
	for _, depth := range []int{1, 2, 3} {
		c.PresentQueue = depth
		opts := playAudioOptions(c, -.004)
		wantAdvance := time.Duration(float64(3-depth) / 240 * float64(time.Second))
		if opts.VideoAdvance != wantAdvance || opts.DeviceOffset != .012 || opts.OffsetExtra != -.004 ||
			!reflect.DeepEqual(opts.DeviceOffsets, c.AudioDeviceOffsets) || opts.Languages != c.AudioLang ||
			!opts.FreeRun || opts.DriftCorrection != c.AudioDriftCorrection || opts.InitialTrack != nil {
			t.Fatalf("queue %d: shared launch and playlist audio options lost settings: %+v", depth, opts)
		}
	}
}
