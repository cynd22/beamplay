package audio

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fileFallbackDecoder struct {
	modelDecoder
	track int
	shut  atomic.Bool
}

func (d *fileFallbackDecoder) Track() int { return d.track }
func (d *fileFallbackDecoder) Close()     { d.shut.Store(true); d.modelDecoder.Close() }

// Shrunk sequence: a file switch has prepared B's decoder; a request for
// another B track fails before the owner takes that file switch. Failure
// must leave B's prepared audio in place, rather than play A under B.
func TestFailedTrackCannotAbandonFileAudio(t *testing.T) {
	for _, started := range []bool{false, true} {
		t.Run(map[bool]string{false: "startup owner delayed", true: "playing owner delayed"}[started], func(t *testing.T) {
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			old := &fileFallbackDecoder{track: 1}
			next := &fileFallbackDecoder{track: 0}
			trackFailed := make(chan struct{})
			ownerHeld := make(chan struct{})
			p, err := NewPlayback("/old.mkv", PlaybackOptions{
				TickInterval: time.Millisecond,
				FreeRun:      true,
				OnConfigLine: func(string) {
					if started {
						close(ownerHeld)
						<-gate
					}
				},
				DecoderFactory: func(string) (PCMDecoder, error) {
					if !started {
						<-gate
					}
					return old, nil
				},
				TrackDecoderFactory: func(path string, track int) (PCMDecoder, error) {
					if path != "/new.mkv" || track != 1 {
						t.Errorf("unexpected track open %s/%d", path, track)
					}
					close(trackFailed)
					return nil, errors.New("new track cannot be decoded")
				},
				DeviceFactory: func(DeviceFormat) (PlaybackDevice, error) { return &modelDevice{paused: true}, nil },
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				release()
				select {
				case <-p.CloseAsync():
				case <-time.After(time.Second):
					t.Error("audio shutdown stalled")
				}
			}()
			if started {
				p.UpdateClock(Clock{MediaPTS: 1, PlannedSpeed: 1, Generation: 1})
				deadline := time.Now().Add(time.Second)
				for !p.Status().Ready && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				if !p.Status().Ready {
					release()
					t.Fatal("initial file did not become ready")
				}
				p.Nudge(.01)
				select {
				case <-ownerHeld:
				case <-time.After(time.Second):
					release()
					t.Fatal("owner did not reach scheduling barrier")
				}
			}
			if err := p.SwitchFile("/new.mkv", next, 0, 2); err != nil {
				t.Fatal(err)
			}
			if err := p.SwitchTrack(1); err != nil {
				t.Fatal(err)
			}
			select {
			case <-trackFailed:
			case <-time.After(time.Second):
				t.Fatal("track request did not finish")
			}
			p.UpdateClock(Clock{MediaPTS: 5, PlannedSpeed: 1, Generation: 2})
			release()
			deadline := time.Now().Add(time.Second)
			var st PlaybackStatus
			for time.Now().Before(deadline) {
				st = p.Status()
				if st.Generation == 2 && st.Ready && !st.Paused {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if st.Generation != 2 || !st.Ready || st.Paused {
				t.Fatalf("owner did not process new clock: %+v", st)
			}
			if next.shut.Load() || st.Track != 0 || !old.shut.Load() {
				t.Fatalf("file B is current, but its prepared decoder was closed=%v; audio still reports A's track=%d (B wants 0), old decoder closed=%v", next.shut.Load(), st.Track, old.shut.Load())
			}
		})
	}
}
