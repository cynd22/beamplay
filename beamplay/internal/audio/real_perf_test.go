package audio

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"testing"
	"time"
)

// Opt-in real-file decode/seek measurement. Use an anonymous symlink: no media
// name or metadata is printed. Decoded PCM blocks are hashed outside the
// timed decode section; no samples are saved and no audio device is opened.
func TestRealAudioProfile(t *testing.T) {
	path := os.Getenv("BEAMPLAY_REAL_FILE")
	if path == "" {
		t.Skip("set BEAMPLAY_REAL_FILE to an anonymous local clip alias")
	}
	start := time.Now()
	d, err := OpenDecoder(path, "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	openMS := float64(time.Since(start)) / 1e6
	hash := sha256.New()
	var rows []int64
	var seeks []float64
	for _, target := range []float64{-1, 10.125, 2.75, 0} {
		start = time.Now()
		if target >= 0 {
			if err := d.Seek(target); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i < 1500; i++ {
			before := time.Now()
			block, err := d.Next()
			took := time.Since(before).Nanoseconds()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if target == -1 {
				rows = append(rows, took)
			}
			if target >= 0 && block.PTS+block.Duration() > target {
				seeks = append(seeks, float64(time.Since(start))/1e6)
				// Include the first block reaching the requested point in the fingerprint.
				fmt.Fprintf(hash, "%d/%d/%d/%x:", block.Frames, block.Rate, block.Channels, math.Float64bits(block.PTS))
				if err := binary.Write(hash, binary.LittleEndian, block.samples()); err != nil {
					t.Fatal(err)
				}
				block.Close()
				break
			}
			fmt.Fprintf(hash, "%d/%d/%d/%x:", block.Frames, block.Rate, block.Channels, math.Float64bits(block.PTS))
			if err := binary.Write(hash, binary.LittleEndian, block.samples()); err != nil {
				t.Fatal(err)
			}
			block.Close()
		}
	}
	fingerprint := fmt.Sprintf("%x", hash.Sum(nil))
	if want := os.Getenv("BEAMPLAY_REAL_AUDIO_HASH"); want != "" && fingerprint != want {
		t.Fatalf("PCM/PTS mismatch: %s", fingerprint)
	}
	var total int64
	for _, v := range rows {
		total += v
	}
	sorted := slices.Clone(rows)
	slices.Sort(sorted)
	if len(sorted) == 0 {
		t.Fatal("no audio blocks")
	}
	at := func(p float64) float64 { return float64(sorted[min(int(float64(len(sorted))*p), len(sorted)-1)]) / 1e3 }
	t.Logf("audio_profile open_ms=%.3f n=%d mean_us=%.3f p50_us=%.3f p95_us=%.3f p99_us=%.3f max_us=%.3f seek_ms=%v hash=%s", openMS, len(rows), float64(total)/float64(len(rows))/1e3, at(.5), at(.95), at(.99), at(1), seeks, fingerprint)
	if out := os.Getenv("BEAMPLAY_REAL_TIMINGS"); out != "" {
		data, err := json.Marshal(struct {
			OpenMS float64
			NextNS []int64
			SeekMS []float64
			Hash   string
		}{openMS, rows, seeks, fingerprint})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(out, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// Measures the real restart pump with real demux/decode and an immediate,
// silent model device. The wall clock advances while preroll is decoded, and
// ticks stay 10 ms apart as in Playback. Physical device delays are excluded.
func TestRealAudioRestartLatency(t *testing.T) {
	path := os.Getenv("BEAMPLAY_REAL_FILE")
	if path == "" {
		t.Skip("set BEAMPLAY_REAL_FILE to an anonymous local clip alias")
	}
	d, err := OpenDecoder(path, "")
	if err != nil {
		t.Fatal(err)
	}
	sink := &modelDevice{backend: .02, paused: true}
	var target float64
	var generation uint64
	var epoch time.Time
	current := func() Clock {
		return Clock{MediaPTS: target + time.Since(epoch).Seconds(), PlannedSpeed: 1, Generation: generation}
	}
	p := playbackPump{decoder: d, freeRun: true, queueTarget: .08, status: PlaybackStatus{HasAudio: true, Paused: true},
		factory: func(DeviceFormat) (PlaybackDevice, error) { return sink, nil }, clockNow: func() (Clock, bool) { return current(), true }}
	defer p.close()
	var rows []float64
	var maxSteps []float64
	for _, targetS := range []float64{0, 10.125, 2.75, 10.125, 2.75, 10.125, 2.75} {
		target, generation, epoch = targetS, generation+1, time.Now()
		before := p.status.Restarts
		last := epoch
		maxStep := time.Duration(0)
		ticks := 0
		for p.status.Restarts == before {
			now := time.Now()
			sink.advance(now.Sub(last).Seconds())
			last = now
			start := time.Now()
			if err := p.step(current(), .01, false); err != nil {
				t.Fatal(err)
			}
			maxStep = max(maxStep, time.Since(start))
			ticks++
			if time.Since(epoch) > 3*time.Second {
				t.Fatalf("restart timeout: %+v", p.status)
			}
			if p.status.Restarts == before {
				time.Sleep(10 * time.Millisecond)
			}
		}
		elapsed := float64(time.Since(epoch)) / 1e6
		heard := sink.end - sink.queue - sink.backend
		if math.Abs(current().MediaPTS-heard) > .005 || !p.status.Ready || p.status.Paused {
			t.Fatalf("restart alignment: clock=%g heard=%g status=%+v", current().MediaPTS, heard, p.status)
		}
		rows = append(rows, elapsed)
		maxSteps = append(maxSteps, float64(maxStep)/1e6)
		t.Logf("restart_profile target=%.3f latency_ms=%.3f ticks=%d max_step_ms=%.3f offset_ms=%.3f", targetS, elapsed, ticks, float64(maxStep)/1e6, p.status.AVOffsetSeconds*1000)
	}
	if out := os.Getenv("BEAMPLAY_REAL_TIMINGS"); out != "" {
		data, err := json.Marshal(struct{ RestartMS, MaxStepMS []float64 }{rows, maxSteps})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(out, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
