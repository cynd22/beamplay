package player

import (
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"encoding/json"
	"time"
)

// In-memory input poll shared by the sequence regressions.
type sequenceControl struct {
	m      Model
	l      *controlLoop
	cc     *controlConn
	screen *fakeScreen
	now    time.Time
}

func advSequencesNew() *sequenceControl {
	p := &sequenceControl{m: NewModel(lookLaunch()), cc: &controlConn{out: make(chan []byte, 256)}, screen: &fakeScreen{started: true}, now: time.Unix(100, 0)}
	p.m.attachScreen(p.screen)
	p.m.TimingReady, p.m.MediaReady, p.m.BeamAllowed = true, true, true
	p.l = &controlLoop{srv: &ControlServer{in: make(chan controlMsg, 64)}, cur: p.cc, looker: &fakeLooker{events: make(chan LookEvent, 4)}}
	return p
}
func (p *sequenceControl) tick(req control.Request) []control.Reply {
	p.l.srv.in <- controlMsg{kind: controlCommand, conn: p.cc, req: req}
	e := present.Events{}
	tick := p.l.step(&p.m, &e, true, p.now)
	p.m.applyActions(tick.actions, p.now)
	var replies []control.Reply
	for len(p.cc.out) > 0 {
		var r control.Reply
		_ = json.Unmarshal(<-p.cc.out, &r)
		if r.Ev == "reply" {
			replies = append(replies, r)
		}
	}
	return replies
}

type advSequencesRunWindow struct {
	fakeControlWindow
	fakeScreen
}

func (*advSequencesRunWindow) PollEvents() (present.Events, error) {
	return present.Events{TimingReady: true, MeasuredHz: 240}, nil
}
