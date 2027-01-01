package player

import (
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"testing"
)

// look.go promises that the old picture does not use the new look's budget
// while its first replacement picture is still being prepared.
func TestLookWhiteWaitsForPictureAdoption(t *testing.T) {
	old := loadTestConfig()
	old.WhiteNits = 40
	next := old
	next.WhiteNits = 80
	r := &NativeRenderer{Config: old}
	p := &pictureState{}
	p.slotRing.init()
	p.hold(0) // retained old-look picture
	l := renderLoop{r: r, p: p, cfg: &old, cfgs: []config.Config{old}, fph: clock.New(5, 2), scanTransmission: 1, started: true}
	m := NewModel(old)
	before := m.state()
	_, want, _, ok := l.beam(&before, 1, &old, &old, 1)
	if !ok {
		t.Fatal("old budget failed")
	}
	set := &lookSet{path: "new", cfgs: []config.Config{next}}
	m.applyLook(set, next, false)
	pending := m.state()
	l.newGeneration(&pending)
	// No new picture is in the mailbox, so rotate still retains the old one.
	l.rotate(&pending, 1, 0)
	if l.cfg.WhiteNits != 40 || l.adopt.pending != set {
		t.Fatal("test lost pending old-picture state")
	}
	_, got, _, ok := l.beam(&pending, 2, l.cfg, l.cfg, 1)
	if !ok {
		t.Fatal("pending budget failed")
	}
	if got.SlotNits != want.SlotNits {
		t.Fatalf("old picture budget changed from %g to %g nits before new look was adopted (pending white=%g)", want.SlotNits, got.SlotNits, pending.WhiteNits)
	}
}

func TestLookWhiteKeepsTuningUntilAdoption(t *testing.T) {
	old := loadTestConfig()
	next := old
	next.WhiteNits = 80
	r := &NativeRenderer{Config: old}
	p := &pictureState{}
	l := renderLoop{r: r, p: p, cfg: &old, fph: clock.New(5, 2), started: true}
	s := Snapshot{WhiteNits: 55}
	_, want, _, ok := l.beam(&s, 1, &old, &old, 1)
	if !ok {
		t.Fatal("tuned budget failed")
	}
	set := &lookSet{cfgs: []config.Config{next}}
	l.adopt.seek(set)
	s.WhiteNits = 80
	_, got, _, ok := l.beam(&s, 2, &old, &old, 1)
	if !ok || got.SlotNits != want.SlotNits {
		t.Fatal("pending look lost old white tuning")
	}
	l.adopt.take()
	_, got, _, ok = l.beam(&s, 3, &next, &next, 1)
	if !ok || got.SlotNits <= want.SlotNits {
		t.Fatal("adopted look did not apply new white")
	}
	s.WhiteNits = 90
	_, tuned, _, ok := l.beam(&s, 4, &next, &next, 1)
	if !ok || tuned.SlotNits <= got.SlotNits {
		t.Fatal("live white tuning stopped after adoption")
	}
}
