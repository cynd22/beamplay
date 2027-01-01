package player

import (
	"errors"
	"testing"
	"time"

	"beamplay/internal/config"
	"beamplay/internal/player/control"
)

func TestSlowApprovalBelongsToCommittedFilm(t *testing.T) {
	m := NewModel(config.Default())
	m.TimingReady, m.MediaReady, m.BeamAllowed = true, true, true
	m.setBeamHz(25)
	m.beamKey()
	fl := &fakeLoader{events: make(chan LoadEvent, 2)}
	l := controlLoop{loader: fl, pending: &pendingLoad{seq: 1}}
	fl.events <- LoadEvent{Seq: 1, Phase: LoadFailed, Err: errors.New("cannot open")}
	l.loadStep(&m)
	m.SeekGeneration++ // a seek or a look, still this film
	m.setBeamHz(25.01)
	if !m.state().Beam {
		t.Fatal("failed load or seek undid B")
	}
	l.pending = &pendingLoad{seq: 2}
	fl.events <- LoadEvent{Seq: 2, Phase: LoadOpened, File: "/new.mkv"}
	l.loadStep(&m)
	if m.beamReady() || m.state().Beam {
		t.Error("next film has beam on or ready before its first plan")
	}
	m.Safety.Beam = false
	m.beamKey()
	if m.state().Beam {
		t.Error("old picture approved the new film")
	}
	fl.events <- LoadEvent{Seq: 2, Phase: LoadSwapped, File: "/new.mkv"}
	l.loadStep(&m)
	m.mediaGeneration = m.SeekGeneration
	m.setBeamHz(25)
	if m.state().Beam || m.beamReason() != m.slowBeamReason() {
		t.Errorf("new film after swap: beam=%v reason=%q", m.state().Beam, m.beamReason())
	}
	m.beamKey()
	if !m.state().Beam {
		t.Error("fresh B refused")
	}
}

func TestAutomaticBeamChecksPlanOnArrival(t *testing.T) {
	req, err := control.DecodeRequest([]byte(`{"cmd":"beam","auto":true,"on":true}`))
	if err != nil {
		t.Fatal(err)
	}
	m := NewModel(config.Default())
	m.TimingReady, m.MediaReady, m.BeamAllowed = true, true, true
	m.setBeamHz(49.5)
	m.beamKey()
	m.setBeamHz(49.4)
	if m.Safety.Beam {
		t.Error("crossed slow threshold without B")
	}
	m.setBeamHz(25)
	auto := func() error { _, err := m.controlCommand(&req, &controlEnv{started: true}); return err }
	if auto() == nil || m.Safety.Beam {
		t.Fatal("stale automatic start accepted")
	}
	m.beamKey()
	m.Safety.Beam = false // timing drop
	m.setBeamHz(25.2)
	if err := auto(); err != nil || !m.Safety.Beam {
		t.Fatalf("approved restore refused: %v", err)
	}
	m.setBeamHz(25.4)
	if m.Safety.Beam || auto() == nil {
		t.Fatal("automatic restore moved the approved rate")
	}
}

func TestFullscreenRestoreCannotApproveSlowRate(t *testing.T) {
	m := NewModel(config.Default())
	m.TimingReady, m.MediaReady, m.BeamAllowed = true, true, true
	win := &fakeScreen{started: true}
	m.attachScreen(win)
	m.setBeamHz(72)
	m.beamKey()
	now := time.Unix(1800000000, 0)
	m.leaveFullscreen(now)
	now = now.Add(5 * time.Second)
	m.screenStep(now, true, false)
	m.setBeamHz(25)
	on := true
	if err := m.fullscreenCommand(&on, &controlEnv{started: true, now: now}); err != nil {
		t.Fatal(err)
	}
	win.settled.Store(true)
	m.screenStep(now, true, false)
	m.screenStep(now, true, false)
	if !m.screen.full() || m.Safety.Beam {
		t.Fatal("fullscreen approved 25 Hz")
	}
}
