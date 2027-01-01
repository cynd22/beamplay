package player

import (
	"beamplay/internal/media"
	"beamplay/internal/player/control"
	"beamplay/internal/subs"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type advSequencesSubtitleFailure struct {
	fakeControlSource
	native NativeRenderer
	fail   chan struct{}
	eof    bool
}

func (r *advSequencesSubtitleFailure) MediaTracks() *MediaTracks {
	return &MediaTracks{Subtitles: []media.SubtitleStream{{Index: 0, ASS: true}}}
}
func (r *advSequencesSubtitleFailure) SubtitleTrack() int       { return 0 }
func (r *advSequencesSubtitleFailure) SwitchSubtitle(int) error { r.fail <- struct{}{}; return nil }
func (r *advSequencesSubtitleFailure) Start() float64           { return 5 }
func (r *advSequencesSubtitleFailure) Run(ctx context.Context, _ *atomic.Pointer[Snapshot], status chan<- Status) {
	position, generation := 60.0, uint64(0)
	if r.eof {
		position, generation = 120, 1
	}
	r.native.publish(status, Status{Ready: true, BeamAllowed: true, MediaPTS: position, Generation: generation})
	select {
	case <-ctx.Done():
		return
	case <-r.fail:
		if r.eof {
			// The EOF notification emitted by the picture worker omits
			// position/generation even though it sets readiness.
			r.native.publish(status, Status{Message: "END OF FILE - ESC QUITS", Notification: true})
			break
		}
		// Exercise the real request service and its publisher closure.
		// A failed subtitle result has no GPU work or decoder access.
		sw := newSubSwitch(ctx, nil, nil, subs.Config{})
		sw.generation = 1
		sw.done <- subLoad{generation: 1, err: errors.New("selected subtitle file disappeared")}
		worker := pictureWorker{r: &r.native, p: &pictureState{},
			loads: newLoadSwitch(ctx, nil, nil), subSwitcher: sw, status: status}
		worker.p.wanted.Store(int64(60 * time.Second))
		worker.spec.Plan.Beam = true
		worker.serveRequests()
	}
	<-ctx.Done()
}

// Shrunk sequence: play at 60 s, turn the beam on, request a valid subtitle
// track whose background load fails. The old video/track keeps playing;
// its position and beam qualification must remain intact.
func TestSubtitleFailurePreservesPlaybackState(t *testing.T) {
	advSequencesNotificationState(t, false)
}

func TestEOFNotificationPreservesPosition(t *testing.T) {
	advSequencesNotificationState(t, true)
}

func advSequencesNotificationState(t *testing.T, eof bool) {
	cfg := lookLaunch()
	w := &advSequencesRunWindow{}
	w.started = true
	r := &advSequencesSubtitleFailure{fail: make(chan struct{}, 1), eof: eof}
	srv := &ControlServer{in: make(chan controlMsg, 64)}
	cc := &controlConn{out: make(chan []byte, 256)}
	caps := Capabilities{Control: r, Plan: r.Plan, Tracks: r, ControlWindow: w, Fullscreen: w}
	position, prefix, label := 60.0, "SUBTITLES:", "failed subtitle switch"
	if eof {
		position, prefix, label = 120, "END OF FILE", "EOF notification"
		caps.Start = r
	}
	ctl := newControlLoop(srv, caps)
	srv.in <- controlMsg{kind: controlConnect, conn: cc}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { done, err := run(ctx, w, r, caps, cfg, nil, ctl); <-done; result <- err }()
	defer func() {
		cancel()
		select {
		case err := <-result:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(time.Second):
			t.Error("input owner did not stop")
		}
	}()
	readStatus := func(predicate func(map[string]any) bool) map[string]any {
		t.Helper()
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		for {
			select {
			case line := <-cc.out:
				var event map[string]any
				if err := json.Unmarshal(line, &event); err != nil {
					t.Fatal(err)
				}
				if event["ev"] == "status" && predicate(event) {
					return event
				}
			case <-timer.C:
				t.Fatal("status did not arrive")
				return nil
			}
		}
	}
	readStatus(func(st map[string]any) bool { return st["position"] == position && st["beam_ready"] == true })
	srv.in <- controlMsg{kind: controlCommand, conn: cc, req: control.Request{Cmd: "beam", On: b(true), ID: control.Line("beam")}}
	readStatus(func(st map[string]any) bool { return st["beam"] == true })
	if eof {
		r.fail <- struct{}{}
	} else {
		srv.in <- controlMsg{kind: controlCommand, conn: cc, req: control.Request{Cmd: "sub_track", Index: control.Line(0), ID: control.Line("sub")}}
	}
	st := readStatus(func(st map[string]any) bool {
		msg, _ := st["message"].(string)
		return bytes.HasPrefix([]byte(msg), []byte(prefix))
	})
	if st["position"] != position || st["beam"] != true || st["beam_ready"] != true {
		t.Fatalf("%s changed video position=%v beam=%v ready=%v; want position=%g beam=true ready=true", label, st["position"], st["beam"], st["beam_ready"], position)
	}
}
