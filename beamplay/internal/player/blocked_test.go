package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFeedbackBlockLoggedOnceAcrossLoad(t *testing.T) {
	log, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	old := os.Stderr
	os.Stderr = log
	defer func() { os.Stderr = old }()

	m := NewModel(config.Default())
	m.MediaReady, m.BeamAllowed = true, true
	m.Events(present.Events{TimingReady: true, Keys: keyEvents('b')})
	if !m.Safety.Beam {
		t.Fatal("qualified beam did not enable")
	}
	m.Events(present.Events{FeedbackFailed: true})
	reason := m.Blocked
	if !strings.Contains(reason, "RESTART PLAYER") || m.Safety.Beam {
		t.Fatal("feedback failure did not block the beam with restart instructions")
	}
	fl := &fakeLoader{events: make(chan LoadEvent, 2)}
	l := controlLoop{loader: fl}
	if err := l.loadCommand(&m, &control.Request{Path: "/media/next.mkv"}, true); err != nil {
		t.Fatal(err)
	}
	fl.events <- LoadEvent{Seq: 1, Phase: LoadOpened}
	fl.events <- LoadEvent{Seq: 1, Phase: LoadSwapped, File: "/media/next.mkv"}
	l.loadStep(&m)
	if m.SeekGeneration != 1 || len(fl.commits) != 1 {
		t.Fatal("load did not commit")
	}
	for range 3 {
		// Even apparently healthy feedback after a load cannot prove the
		// native display recovered from the failure that latched the block.
		m.Events(present.Events{TimingReady: true, Keys: keyEvents('b')})
		if m.Blocked != reason || m.Safety.Beam || m.beamReady() || m.beamReason() != reason || m.osdMessage(time.Now()) != reason {
			t.Fatal("load or B cleared the block or hid its reason")
		}
	}
	s := m.Snapshot()
	st := m.controlStatus(&s, &controlEnv{}, time.Now())
	if st.Beam || st.BeamReady || st.BeamReason != reason {
		t.Fatalf("status lost the block: %+v", st)
	}
	m.Events(present.Events{FeedbackFailed: true, Keys: keyEvents(present.KeyEscape, 'b')})
	if !m.Safety.Quit || m.Safety.Beam {
		t.Fatal("Esc did not win over B during a persistent feedback failure")
	}
	got, err := os.ReadFile(log.Name())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(got), "event=beam_blocked ") != 1 || !strings.Contains(string(got), reason) {
		t.Fatalf("block log: %q", got)
	}
}

func TestOutputBlockKeepsSpecificReason(t *testing.T) {
	m := NewModel(config.Default())
	reason := "WRONGOUTPUT: feedback refresh interval is zero; restart player"
	m.Events(present.Events{PropertiesChanged: true, PropertiesReason: reason})
	m.Events(present.Events{Keys: keyEvents('b')})
	if m.Safety.Beam || !strings.Contains(m.beamReason(), reason) || !strings.Contains(m.osdMessage(time.Now()), reason) {
		t.Fatal("output block lost the specific clock reason")
	}
}
