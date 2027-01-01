package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"encoding/json"
	"math"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Capture the real UI's slider-release commands, then deliver that burst to
// the real control loop. No socket, renderer, GPU or visible window is needed.
// Every slider step must survive a single control poll.
func TestQmlSliderTargetSurvivesControlPoll(t *testing.T) {
	tests, err := filepath.Abs(filepath.Join("..", "..", "ui", "tests"))
	if err != nil {
		t.Fatal(err)
	}
	python := `
import json, sys
sys.path.insert(0, sys.argv[1])
from helpers import qapp, spin, tmpdir
from overlay_harness import Harness
from test_overlay import StubSession
from PySide6.QtCore import QPoint, QPointF, Qt
from PySide6.QtTest import QTest
qapp()
session = StubSession()
h = Harness(session, tmpdir())
win = None
try:
    session.connect_()
    session.set_status(tune={"beam_sigma": 0.26})
    h.overlay.set_tune(True)
    win, errors = h.load_preview(1920, 1080, tune=True)
    assert not errors, errors
    win.show()
    spin(lambda: False, timeout=0.1)
    find = h.engine.evaluate('''
        (function find(item) {
            if (item.objectName === "tune_beam_sigma") return item;
            for (const child of item.children) {
                const hit = find(child);
                if (hit) return hit;
            }
            return null;
        })
    ''')
    slider = find.call([h.engine.newQObject(win.contentItem())]).toQObject()
    assert slider is not None
    p = slider.mapToScene(QPointF(slider.width() * 0.8, slider.height() / 2))
    p = QPoint(round(p.x()), round(p.y()))
    QTest.mouseClick(win, Qt.LeftButton, Qt.NoModifier, p)
    print(json.dumps({"requests": session.cmds("tune"),
                      "shown": h.overlay.tuneRows[0]["value"]}))
finally:
    if win is not None:
        win.hide()
        win.deleteLater()
    h.close()
`
	data, err := exec.Command("python3", "-I", "-c", python, tests).CombinedOutput()
	if strings.Contains(string(data), "No module named 'PySide6.QtTest'") {
		t.Skip("PySide6.QtTest is not installed")
	}
	if err != nil {
		t.Fatalf("capture UI commands: %v\n%s", err, data)
	}
	var captured struct {
		Requests []control.Request `json:"requests"`
		Shown    float64           `json:"shown"`
	}
	if err := json.Unmarshal(data, &captured); err != nil {
		t.Fatalf("decode UI commands: %v\n%s", err, data)
	}
	if len(captured.Requests) != 8 || math.Abs(captured.Shown-.42) > 1e-9 {
		t.Fatalf("unexpected slider capture: %s", data)
	}
	cfg := config.Default()
	cfg.BeamSigma = .26
	m := NewModel(cfg)
	m.tune = newTuneState([]config.Config{cfg})
	conn := &controlConn{out: make(chan []byte, 256)}
	server := &ControlServer{in: make(chan controlMsg, 64)}
	loop := &controlLoop{srv: server, cur: conn}
	for _, req := range captured.Requests {
		server.in <- controlMsg{kind: controlCommand, conn: conn, req: req}
	}
	now := time.Unix(100, 0)
	events := present.Events{}
	tick := loop.step(&m, &events, true, now)
	for range captured.Requests {
		var reply control.Reply
		if err := json.Unmarshal(<-conn.out, &reply); err != nil || !reply.OK {
			t.Fatalf("slider request refused: %+v, %v", reply, err)
		}
	}
	m.applyActions(tick.actions, now)
	got := m.Snapshot().Tune.BeamSigma
	if math.Abs(got-captured.Shown) > 1e-9 {
		t.Fatalf("slider requested and displayed %.2f, player applied %.2f after %d successful step replies",
			captured.Shown, got, len(captured.Requests))
	}
}
