package player

import (
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/player/control"
	"beamplay/internal/present"
	"testing"
	"time"
)

// Shrunk sequence: reach EOF, leave its last picture up for 30 s, then
// seek backward 10 s. Elapsed wall time after EOF is not extra video.
func TestEOFWaitThenSeekBack(t *testing.T) {
	const duration = 120.0
	const lastPicture = 119.5
	cfg := config.Default()
	cfg.NominalHz = 240
	r := &NativeRenderer{Config: cfg}
	r.media.Store(&mediaState{message: "END OF FILE - ESC QUITS"})
	p := &pictureState{}
	l := renderLoop{r: r, p: p, loaded: true, started: true, lastMSC: 1000, anchorSeconds: lastPicture,
		fph: clock.New(5, 2), plan: clock.PlanResult{Speed: 1}, meta: media.Metadata{Duration: 120 * time.Second, FrameRate: media.Rate{Num: 24, Den: 1}}}
	_, position, _ := l.advance(&Snapshot{MeasuredHz: 240, ElapsedSeconds: 30}, 1000+30*240, 0)
	for _, path := range []string{"control", "keyboard"} {
		t.Run(path, func(t *testing.T) {
			m := NewModel(cfg)
			m.MediaPTS = position
			m.Message = r.media.Load().message
			if m.seekPosition() != position {
				t.Fatal("fixture has an unfinished seek")
			}
			if path == "control" {
				req := control.Request{Cmd: "seek", By: f(-10)}
				if _, err := m.controlCommand(&req, &controlEnv{started: true, duration: duration}); err != nil {
					t.Fatal(err)
				}
			} else {
				m.Events(present.Events{TimingReady: true, Keys: keyEvents(present.KeyLeft)})
			}
			if m.SeekSeconds != lastPicture-10 {
				t.Fatalf("after holding EOF picture at %.1f s for 30 s, reported position is %.1f s and seek -10 targets %.1f s; want %.1f s", lastPicture, position, m.SeekSeconds, lastPicture-10)
			}
		})
	}
}
