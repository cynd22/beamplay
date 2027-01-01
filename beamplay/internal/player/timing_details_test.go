package player

import (
	"strings"
	"testing"
	"time"

	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
)

func detailValue(t *testing.T, rows []control.Detail, name string) string {
	t.Helper()
	for _, r := range rows {
		if r.Name == name {
			return r.Value
		}
	}
	t.Fatalf("no row %q in %+v", name, rows)
	return ""
}

func TestMissesAreCountedOverTheLastMinuteOnly(t *testing.T) {
	var h missHistory
	start := time.Unix(1_800_000_000, 0)
	h.add(start, 5, true)
	h.add(start.Add(30*time.Second), 2, false)
	h.add(start.Add(30*time.Second+500*time.Millisecond), 1, true)
	for _, c := range []struct {
		after time.Duration
		want  int64
	}{{30 * time.Second, 8}, {59 * time.Second, 8}, {60 * time.Second, 3}, {89 * time.Second, 3}, {90 * time.Second, 0}, {time.Hour, 0}} {
		if got := h.lastMinute(start.Add(c.after)); got != c.want {
			t.Errorf("after %v: %d, want %d", c.after, got, c.want)
		}
	}
	// A minute later the same slot is reused, not added to.
	h.add(start.Add(60*time.Second), 4, true)
	if got := h.lastMinute(start.Add(60 * time.Second)); got != 7 {
		t.Errorf("reused slot: %d, want 7", got)
	}
	if h.withBeam != 10 || h.longest != 5 {
		t.Errorf("with beam %d, longest %d", h.withBeam, h.longest)
	}
}

func TestTimingDetailsSayWhatIsKnownAndWhatIsNot(t *testing.T) {
	m := NewModel(config.Config{Output: "DP-3", PresentQueue: 3})
	now := time.Unix(1_800_000_000, 0)
	rows := m.timingDetails(&control.Status{BeamReason: "media not ready"}, nil, TimingFacts{}, now)
	for name, want := range map[string]string{
		"Panel refresh": "Not measured yet", "Beam sweeps": "Unknown", "Even motion": "Nothing counted yet",
		"Missed refreshes": "None", "Beam": "Off · media not ready", "Shown through": "Window, through the desktop · DP-3",
	} {
		if got := detailValue(t, rows, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}

	m.TimingReady, m.MeasuredHz, m.PhaseSource, m.missed = true, 239.997, "kernel-drm", 1234
	m.misses.add(now.Add(-14*time.Second), 3, true)
	rows = m.timingDetails(&control.Status{Beam: true}, &PlanInfo{CRTHz: 95.9992, Flashes: 4, FPH: "5/2"}, TimingFacts{Direct: true, Even: 6020, Uneven: 1, Interrupted: 2}, now)
	for name, want := range map[string]string{
		"Shown through": "Direct display, no desktop · DP-3", "Beam": "On",
		"Beam sweeps":         "96 per second · 4 for each picture · 5/2 refreshes each",
		"Panel refresh":       "239.997 Hz measured · one every 4.17 ms",
		"Missed refreshes":    "1,234 · 3 with the beam on · last 14 s ago · most at once 3",
		"Missed, last minute": "3",
		"Even motion":         "6,020 of 6,021 pictures got their planned sweeps · 2 cut by a miss or pause",
		"Refresh times from":  "kernel-drm",
	} {
		if got := detailValue(t, rows, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestDetailsCommandAnswersWithTimingFirst(t *testing.T) {
	m := NewModel(config.Default())
	env := controlEnv{now: time.Now(), file: "/films/a.mkv"}
	if _, err := m.controlCommand(&control.Request{Cmd: "details"}, &env); err != nil {
		t.Fatal(err)
	}
	if len(env.details) < 15 || env.details[0].Section != "Timing" || detailValue(t, env.details, "File") != "/films/a.mkv" {
		t.Fatalf("%+v", env.details)
	}
	line := string(control.Line(control.Reply{Ev: "reply", OK: true, Details: env.details}))
	if !strings.Contains(line, `"details":[{"section":"Timing","name":"Shown through"`) {
		t.Fatal(line)
	}
}

func TestMissesThatTurnTheBeamOffCountAsBeamOnMisses(t *testing.T) {
	m := NewModel(config.Default())
	m.Safety.Beam, m.TimingReady = true, true
	m.Events(present.Events{Missed: 5, TimingReady: false, TimingReason: "lost"})
	if m.Safety.Beam || m.misses.withBeam != 5 {
		t.Fatalf("beam %t, %d counted with the beam on, want 5", m.Safety.Beam, m.misses.withBeam)
	}
}

func TestRefusedPriorityIsShown(t *testing.T) {
	m := NewModel(config.Default())
	for want, f := range map[string]TimingFacts{"Refused": {PriorityGiven: true, PriorityRefused: true}, "Given": {PriorityGiven: true}, "Not asked": {}} {
		if got := detailValue(t, m.timingDetails(&control.Status{}, nil, f, time.Unix(1_800_000_000, 0)), "System priority"); !strings.HasPrefix(got, want) {
			t.Errorf("%+v: %q, want %s", f, got, want)
		}
	}
}

func TestVaryingSweepsAreNotShownAsZero(t *testing.T) {
	m := NewModel(config.Default())
	rows := m.timingDetails(&control.Status{}, &PlanInfo{CRTHz: 60, FPH: "4"}, TimingFacts{}, time.Unix(1_800_000_000, 0))
	if got := detailValue(t, rows, "Beam sweeps"); strings.Contains(got, " 0 ") || !strings.Contains(got, "varies") {
		t.Error(got)
	}
	if got := detailValue(t, rows, "Even motion"); !strings.Contains(got, "Not counted") {
		t.Error(got)
	}
}
