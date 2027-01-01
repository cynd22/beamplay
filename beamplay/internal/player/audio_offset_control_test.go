package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"
)

// The regular control fake publishes Status synchronously. Real Playback
// applies Nudge atomically but publishes Status on its worker's next tick.
// Hold that worker to replay two commands within the publication interval.
func TestAbsoluteAudioOffsetUsesLatestRequest(t *testing.T) {
	for _, tc := range []struct {
		name     string
		requests []control.Request
		want     float64
	}{
		{"nudge then reset", []control.Request{{Cmd: "audio_offset", By: f(.1)}, {Cmd: "audio_offset", To: f(0)}}, 0},
		{"two absolute targets", []control.Request{{Cmd: "audio_offset", To: f(.1)}, {Cmd: "audio_offset", To: f(.2)}}, .2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := make(chan struct{})
			a, err := NewAudioWithOptions("/fake/film.mkv", audio.PlaybackOptions{
				TickInterval:   time.Millisecond,
				DecoderFactory: func(string) (audio.PCMDecoder, error) { <-gate; return nil, audio.ErrNoAudio },
				OnConfigLine:   func(string) {},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				select {
				case <-a.CloseAsync():
				case <-time.After(time.Second):
					t.Error("audio teardown did not finish")
				}
			}()
			m := NewModel(config.Default())
			env := controlEnv{audio: a, started: true}
			for _, req := range tc.requests {
				if _, err := m.controlCommand(&req, &env); err != nil {
					close(gate)
					t.Fatal(err)
				}
			}
			close(gate)
			deadline := time.Now().Add(time.Second)
			for !a.Status().Ready && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			st := a.Status()
			if !st.Ready {
				t.Fatal("audio worker did not publish its state")
			}
			if math.Abs(st.DeviceOffset-tc.want) > 1e-9 {
				t.Fatalf("successful commands produced audio offset %.3f s, want final absolute target %.3f s", st.DeviceOffset, tc.want)
			}
		})
	}
}

// Match Playback's delayed status publication while keeping its immediate
// atomic nudge semantics. The real-owner reproductions above independently
// check that this scheduling fake models the production boundary correctly.
type advSeqLaggedAudio struct {
	fakeControlAudio
	published float64
}

func (a *advSeqLaggedAudio) Status() audio.PlaybackStatus {
	return audio.PlaybackStatus{DeviceOffset: a.published}
}

type advSeqOffsetOp struct {
	kind  int
	value float64
}

func (o advSeqOffsetOp) String() string {
	return fmt.Sprintf("%s(%g)", []string{"by", "to", "publish", "pause", "status"}[o.kind], o.value)
}
func advSeqOffsetReplay(ops []advSeqOffsetOp) string {
	m := NewModel(config.Default())
	a := &advSeqLaggedAudio{}
	env := controlEnv{audio: a, started: true}
	want := 0.0
	for i, op := range ops {
		req := control.Request{}
		switch op.kind {
		case 0:
			req.Cmd = "audio_offset"
			req.By = f(op.value)
			want = math.Max(-10, math.Min(10, want+op.value))
		case 1:
			req.Cmd = "audio_offset"
			req.To = f(op.value)
			want = math.Max(-10, math.Min(10, op.value))
		case 2:
			a.published = a.offset
			s := m.state()
			got := m.controlStatus(&s, &env, time.Now()).AudioOffset
			if math.Abs(got-want) > 1e-9 {
				return fmt.Sprintf("step=%d published offset=%g want=%g", i, got, want)
			}
			continue
		case 3:
			req.Cmd = "pause"
		case 4:
			req.Cmd = "status"
		}
		if _, err := m.controlCommand(&req, &env); err != nil {
			return err.Error()
		}
	}
	return ""
}
func TestRandomAudioOffsetPublication(t *testing.T) {
	const seed = 0x20261114
	r := rand.New(rand.NewSource(seed))
	ops := make([]advSeqOffsetOp, 4096)
	for i := range ops {
		ops[i] = advSeqOffsetOp{kind: r.Intn(5), value: float64(r.Intn(41)-20) / 100}
	}
	failure := advSeqOffsetReplay(ops)
	if failure == "" {
		return
	}
	var last int
	if _, err := fmt.Sscanf(failure, "step=%d", &last); err == nil {
		ops = ops[:last+1]
	}
	original := append([]advSeqOffsetOp(nil), ops...)
	for size := len(ops) / 2; size >= 1; size /= 2 {
		for i := 0; i+size <= len(ops); {
			candidate := append(append([]advSeqOffsetOp{}, ops[:i]...), ops[i+size:]...)
			if got := advSeqOffsetReplay(candidate); got != "" {
				ops = candidate
			} else {
				i++
			}
		}
	}
	t.Fatalf("seed=%d failed: %s\noriginal failing prefix: %v\nshrunk to %d steps: %v\nreplay: %s", seed, failure, original, len(ops), ops, advSeqOffsetReplay(ops))
}
