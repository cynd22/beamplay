package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Run the real Python UI command builders, without a window or player process.
// The fake socket records bytes only; Go below executes the actual server loop.
func sliderPython(t *testing.T, script string) []byte {
	t.Helper()
	ui, err := filepath.Abs("../../ui")
	if err != nil {
		t.Fatal(err)
	}
	preamble := `
import os, sys
os.environ["QT_QPA_PLATFORM"] = "offscreen"
sys.path.insert(0, sys.argv[1])
`
	cmd := exec.Command("python3", "-I", "-c", preamble+script, ui)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("UI command generator: %v\n%s", err, stderr.String())
	}
	return out
}

func sliderUI(t *testing.T, script string) []control.Request {
	t.Helper()
	out := sliderPython(t, script)
	var requests []control.Request
	for _, line := range bytes.Split(bytes.TrimSpace(out), []byte{'\n'}) {
		req, err := control.DecodeRequest(line)
		if err != nil {
			t.Fatalf("UI output %q: %v", line, err)
		}
		requests = append(requests, req)
	}
	return requests
}

func TestSliderTuneSliderReachesRequestedValue(t *testing.T) {
	requests := sliderUI(t, `
from types import SimpleNamespace
from beamplay_ui.player_client import PlayerClient
from beamplay_ui.overlay_tune import TuneMixin, TuneState
from beamplay_ui.keymap import tune_code

class Signal:
    def emit(self, *args): pass
class Socket:
    def write(self, data): sys.stdout.buffer.write(data)
    def flush(self): pass
session = SimpleNamespace(_connected=True, _sock=Socket(), _next_id=1,
                          _callbacks={}, commandSent=Signal(), commandDone=Signal())
session.client = PlayerClient(session)
class Slider(TuneMixin):
    def run(self, action): self._run_tune(tune_code(action), True)
    def _tune_reply(self, *args): pass
slider = Slider()
slider.session = session
slider.tuneChanged = Signal()
slider._tune_state = TuneState()
slider._tune_state.value[3] = 1.0
slider.tuneTo(3, 8.0)
`)
	if len(requests) != 7 {
		t.Fatalf("slider generated %d commands, expected seven 1-pixel steps", len(requests))
	}
	cfg := config.Default()
	cfg.MaskSize = 1
	m := NewModel(cfg)
	m.tune = newTuneState([]config.Config{cfg})
	cc := &controlConn{out: make(chan []byte, 256)}
	srv := &ControlServer{in: make(chan controlMsg, 64)}
	l := &controlLoop{srv: srv, cur: cc}
	for _, req := range requests {
		srv.in <- controlMsg{kind: controlCommand, conn: cc, req: req}
	}
	var events present.Events
	now := time.Unix(100, 0)
	tick := l.step(&m, &events, true, now)
	m.applyActions(tick.actions, now)
	for range requests {
		var reply control.Reply
		if err := json.Unmarshal(<-cc.out, &reply); err != nil || !reply.OK {
			t.Fatalf("slider command refused: %+v, %v", reply, err)
		}
	}
	if got := m.tune.vals[0].MaskSize; got != 8 {
		t.Fatalf("slider target=8, all %d commands replied ok, actual grille size=%g", len(requests), got)
	}
}
