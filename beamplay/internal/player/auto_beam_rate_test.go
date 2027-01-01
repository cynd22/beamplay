package player

import (
	"strings"
	"testing"
	"time"

	"beamplay/internal/audio"
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/media/mediatest"
)

// The planner finds a cadence for 25 fps on a 144 Hz panel, but it is a 25 Hz
// flash. Nothing may start that except the viewer.
func TestAutoBeamLeavesSlowRatesToTheViewer(t *testing.T) {
	for _, tc := range []struct {
		fps, panel float64
		auto       bool
	}{
		{25, 144, false}, {24, 120, false}, {24, 60, false}, {30, 60, false},
		{50, 100, true}, {25, 120, true}, {24, 144, true}, {60, 120, true},
		{24, 240, true}, {50, 240, true}, {60, 240, true}, {24, 360, true}, {24, 480, true},
	} {
		p, err := clock.Plan(clock.New(uint64(tc.fps), 1), tc.panel*.9995, tc.panel, 0)
		if err != nil || !p.Beam {
			t.Fatalf("%g fps on %g Hz: %+v %v", tc.fps, tc.panel, p, err)
		}
		m := NewModel(config.Default())
		m.TimingReady, m.MediaReady, m.BeamAllowed = true, true, true
		m.setBeamHz(p.CRTHz)
		if m.autoBeamRate() != tc.auto {
			t.Errorf("%g fps on %g Hz flashes at %.2f Hz: automatic beam %t, want %t", tc.fps, tc.panel, p.CRTHz, !tc.auto, tc.auto)
		}
		if !tc.auto && !strings.Contains(m.beamReason(), "press B") {
			t.Errorf("%g fps on %g Hz: reason %q", tc.fps, tc.panel, m.beamReason())
		}
		if m.beamKey(); !m.Safety.Beam {
			t.Errorf("%g fps on %g Hz: B refused", tc.fps, tc.panel)
		}
	}
}

func TestBeamDoesNotCarryIntoSlowRate(t *testing.T) {
	m := NewModel(config.Default())
	m.TimingReady, m.MediaReady, m.BeamAllowed = true, true, true
	m.setBeamHz(72)
	m.beamKey()
	m.setBeamHz(72.01)
	if !m.Safety.Beam {
		t.Fatal("measured drift turned the beam off")
	}
	m.setBeamHz(25)
	if m.Safety.Beam {
		t.Fatal("a 72 Hz beam carried on at 25 Hz")
	}
	m.beamKey()
	m.setBeamHz(25.01)
	if !m.Safety.Beam {
		t.Fatal("the viewer's own choice was undone")
	}
}

// The whole player: --auto-beam on a 25 fps file and a 144 Hz display.
func TestNativeRunAutoBeamWaitsForB(t *testing.T) {
	skipPacedUnderRace(t)
	path := mediatest.Clip(t, "auto-beam-slow", 160, 120, "25", 6, "white", 440)
	h := startFakeRunAudioConfig(t, path, false, func(path string) (Audio, error) {
		return NewAudioWithOptions(path, audio.PlaybackOptions{FreeRun: true,
			DeviceFactory: func(f audio.DeviceFormat) (audio.PlaybackDevice, error) {
				return &nullAudioDevice{ratio: f.PlannedSpeed, at: time.Now(), paused: true}, nil
			}})
	}, true, 144)
	pts := func() float64 { return h.r.AudioEvents(AudioInput{}).VideoPTS }
	h.until("two and a half seconds of video", func() bool {
		if h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) {
			t.Fatal("auto-beam started a 25 Hz flash")
		}
		return pts() > 2.5 && h.state(func(f *fakeDisplay) bool { return f.snapshot.TimingReady })
	})
	h.edit(func(f *fakeDisplay) { f.keys = keyEvents('b') })
	h.until("B turns it on", func() bool { return h.state(func(f *fakeDisplay) bool { return f.snapshot.Beam }) })
	h.quit("")
}
