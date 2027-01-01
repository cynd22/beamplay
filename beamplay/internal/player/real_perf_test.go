package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/picture"
	"beamplay/internal/present"
	"beamplay/internal/subs/subtest"
	"beamplay/internal/testenv"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// These opt-in measurements read a caller-supplied file without copying it or
// printing its name/tags. Use a generic local symlink if native error messages
// might expose its name. No window, audio device or real presentation is used.
// All modes include normal media opening/probes. "picture" runs the real
// source-frame chain to a completed 4K field; "upload" isolates upload/colour/
// scaling to the same tube rectangle; "decode" needs no GPU.
func TestRealSourceFrameProfile(t *testing.T) {
	path := os.Getenv("BEAMPLAY_REAL_FILE")
	if path == "" {
		t.Skip("set BEAMPLAY_REAL_FILE to an anonymous local clip alias")
	}
	mode := os.Getenv("BEAMPLAY_REAL_MODE")
	if mode == "" {
		mode = "picture"
	}
	if mode != "picture" && mode != "upload" && mode != "decode" {
		t.Fatal("mode must be picture, upload or decode")
	}
	frames := 360
	if s := os.Getenv("BEAMPLAY_REAL_FRAMES"); s != "" {
		var err error
		frames, err = strconv.Atoi(s)
		if err != nil || frames < 1 || frames > 10000 {
			t.Fatal("invalid BEAMPLAY_REAL_FRAMES")
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	start := time.Now()
	dec, err := media.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	openMS := float64(time.Since(start)) / float64(time.Millisecond)
	meta := dec.Metadata()
	label := fmt.Sprintf("local %dx%d %s", meta.Width, meta.Height, meta.Codec)
	var d *gpu.Device
	var textures *picture.Textures
	var slots [3]pictureSlot
	var setup pictureSetup
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if mode != "decode" {
		testenv.RequireGPU(t)
		d, err = gpu.New()
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		cache := loadShaderCache(d, os.Getenv("BEAMPLAY_REAL_CACHE"))
		defer cache.save(d)
		base := config.Default()
		base.NominalHz, base.PeakNits, base.ReferenceNits = 240, 400, 270
		cfg, err := lookPreset("../../presets/sd480.toml", base, base)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Deband = os.Getenv("BEAMPLAY_REAL_DEBAND") == "1"
		if os.Getenv("BEAMPLAY_REAL_DEFLICKER") == "1" {
			cfg.Deflicker = 1
		}
		v, err := planVariant(cfg, meta, 3840, 2160)
		if err != nil {
			t.Fatal(err)
		}
		setup = v.setup
		textures, err = picture.NewTextures(d, []pictureSetup{setup}, 3840, 2160)
		if err != nil {
			t.Fatal(err)
		}
		defer textures.Close()
		for i := range slots {
			if slots[i].texture, err = d.NewTexture(3840, 2160, 16); err != nil {
				t.Fatal(err)
			}
			defer slots[i].texture.Close()
			if slots[i].halo, err = d.NewTexture((3840+look.Downsample-1)/look.Downsample, (2160+look.Downsample-1)/look.Downsample, 16); err != nil {
				t.Fatal(err)
			}
			defer slots[i].halo.Close()
		}
		defer d.Finish()
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	rows := make([]realFrameTiming, 0, frames)
	hash := sha256.New()
	for i := 0; i < frames+24; i++ {
		t0 := time.Now()
		f, err := dec.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		t1 := time.Now()
		slot := &slots[i%len(slots)]
		if mode != "decode" {
			native := textures.Natives[0]
			textures.Looks.FrameAt(f.Metadata().Timestamp)
			if mode == "picture" {
				err = drawPicture(ctx, d, slot.texture, slot.halo, textures.Looks, setup, 0, native, textures.BlurFor(setup, native), f.AVFrame(), nil, nil)
			} else {
				wn := setup.Window
				err = picture.RenderAV(ctx, d, native, f.AVFrame(), wn.Left, wn.Top, wn.Width, wn.Height, nil, gpu.Deband(setup.Deband))
			}
			if err != nil {
				f.Close()
				t.Fatal(err)
			}
		}
		t2 := time.Now()
		if mode == "picture" {
			err = picture.Wait(ctx, d, func() (bool, error) {
				idle, err := slot.texture.PollIdle()
				if idle && err == nil {
					idle, err = slot.halo.PollIdle()
				}
				return idle, err
			})
			if err != nil {
				f.Close()
				t.Fatal(err)
			}
		}
		f.Close()
		t3 := time.Now()
		if i >= 24 {
			rows = append(rows, realFrameTiming{StartNS: int64(t0.Sub(start)), DecodeNS: int64(t1.Sub(t0)), DrawNS: int64(t2.Sub(t1)), CompleteNS: int64(t3.Sub(t2)), TotalNS: int64(t3.Sub(t0))})
		}
		if mode == "picture" && os.Getenv("BEAMPLAY_REAL_HASH") == "1" && i%48 == 24 {
			pixels, err := slot.texture.Readback()
			if err != nil {
				t.Fatal(err)
			}
			if err := binary.Write(hash, binary.LittleEndian, pixels); err != nil {
				t.Fatal(err)
			}
		}
	}
	runtime.ReadMemStats(&after)
	if len(rows) == 0 {
		t.Fatal("clip too short for 24 warmup frames")
	}
	for _, stage := range []string{"decode", "draw", "complete", "total"} {
		values := make([]int64, len(rows))
		for i, r := range rows {
			values[i] = map[string]int64{"decode": r.DecodeNS, "draw": r.DrawNS, "complete": r.CompleteNS, "total": r.TotalNS}[stage]
		}
		t.Logf("profile %s mode=%s stage=%s %s", label, mode, stage, realDistribution(values))
	}
	t.Logf("profile %s mode=%s open_ms=%.3f cadence=%s frames=%d allocations=%d gc=%d gc_pause_ms=%.3f hash=%x",
		label, mode, openMS, meta.Cadence, len(rows), after.Mallocs-before.Mallocs, after.NumGC-before.NumGC, float64(after.PauseTotalNs-before.PauseTotalNs)/1e6, hash.Sum(nil))
	if path := os.Getenv("BEAMPLAY_REAL_TIMINGS"); path != "" {
		data, err := json.Marshal(struct {
			Label, Mode, StartedUTC string
			OpenMS                  float64
			Frames                  []realFrameTiming
		}{label, mode, start.UTC().Format(time.RFC3339Nano), openMS, rows})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

type realFrameTiming struct {
	StartNS, DecodeNS, DrawNS, CompleteNS, TotalNS int64
}

func realDistribution(values []int64) string {
	slices.Sort(values)
	q := func(p float64) float64 { return float64(values[min(int(float64(len(values))*p), len(values)-1)]) / 1e6 }
	var sum int64
	var buckets [7]int
	limits := [...]int64{250000, 1000000, 4000000, 8000000, 16000000, 32000000}
	for _, v := range values {
		sum += v
		i := 0
		for i < len(limits) && v > limits[i] {
			i++
		}
		buckets[i]++
	}
	return fmt.Sprintf("n=%d mean_ms=%.3f p50_ms=%.3f p95_ms=%.3f p99_ms=%.3f p999_ms=%.3f max_ms=%.3f buckets_ms=[.25,1,4,8,16,32,+Inf] counts=%v", len(values), float64(sum)/float64(len(values))/1e6, q(.5), q(.95), q(.99), q(.999), q(1), buckets)
}

// TestRealControlLatency runs the real owners against a paced offscreen display
// and a silent clocked audio sink. First picture means renderer submission;
// compositor scanout and physical audio-device startup are outside this test.
func TestRealControlLatency(t *testing.T) {
	path := os.Getenv("BEAMPLAY_REAL_FILE")
	if os.Getenv("BEAMPLAY_LATENCY_SYNTHETIC") == "1" {
		path = controlLatencyFixture(t)
	}
	if path == "" {
		t.Skip("set BEAMPLAY_REAL_FILE to an anonymous local clip alias")
	}
	start := time.Now()
	h, socket := startRealProfileRun(t, path)
	h.until("first submitted picture", func() bool { return h.r.ready(0, 0) })
	t.Logf("latency startup_first_picture_ms=%.3f", float64(time.Since(start))/1e6)
	h.until("audio startup", func() bool { return h.r.AudioEvents(AudioInput{}).Ready })
	t.Logf("latency startup_audio_ready_ms=%.3f", float64(time.Since(start))/1e6)
	start = time.Now()
	h.edit(func(f *fakeDisplay) { f.keys = keyEvents(present.KeyRight) })
	h.until("seek picture", func() bool { return h.r.ready(1, 10) })
	t.Logf("latency seek_picture_ms=%.3f", float64(time.Since(start))/1e6)

	h.until("seek audio ready", func() bool { a := h.r.AudioEvents(AudioInput{}); return a.Ready && !a.Paused && a.Generation == 1 })
	t.Logf("latency seek_audio_ready_ms=%.3f", float64(time.Since(start))/1e6)
	old := h.r.AudioEvents(AudioInput{}).Restarts
	holder := h.r.controlAudio.Load()
	sw, ok := holder.player.(trackSwitcher)
	if !ok {
		t.Fatal("audio owner cannot switch tracks")
	}
	track := 0
	if tracks := h.r.MediaTracks(); tracks != nil && len(tracks.Audio) > 1 {
		track = 1
	}
	start = time.Now()
	if err := sw.SwitchTrack(track); err != nil {
		t.Fatal(err)
	}
	h.until("audio track ready", func() bool {
		a := h.r.AudioEvents(AudioInput{})
		return a.Track == track && a.Restarts > old && a.Ready && !a.Paused
	})
	t.Logf("latency audio_track_ready_ms=%.3f track=%d", float64(time.Since(start))/1e6, track)
	if tracks := h.r.MediaTracks(); tracks != nil && len(tracks.Subtitles) > 1 {
		for _, track := range []int{1, 0, 1} {
			start = time.Now()
			if err := h.r.SwitchSubtitle(track); err != nil {
				t.Fatal(err)
			}
			h.until("subtitle track installed", func() bool { return h.r.SubtitleTrack() == track })
			t.Logf("latency subtitle_track_installed_ms=%.3f track=%d", float64(time.Since(start))/1e6, track)
		}
	}
	next := os.Getenv("BEAMPLAY_REAL_NEXT")
	if next == "" {
		next = path
	}
	client := dialControl(t, socket)
	client.next("hello")
	request, err := json.Marshal(map[string]any{"cmd": "load", "path": next, "start": 0, "id": 1})
	if err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	client.send(string(request))
	if reply := client.next("reply"); reply["ok"] != true {
		t.Fatalf("load reply: %v", reply)
	}
	t.Logf("latency next_file_open_ms=%.3f", float64(time.Since(start))/1e6)
	client.next("loaded")
	h.until("next file first picture", func() bool { return h.r.ready(2, 0) && h.r.MediaFile() == next })
	t.Logf("latency next_file_picture_ms=%.3f", float64(time.Since(start))/1e6)
}

// Request-to-install latency, plus request-to-redrawn-still while paused.
// Uses generated two-track subtitles and the real picture/control workers.
func TestRealSubtitleLatency(t *testing.T) {
	if os.Getenv("BEAMPLAY_LATENCY_SYNTHETIC") != "1" {
		t.Skip("set BEAMPLAY_LATENCY_SYNTHETIC=1")
	}
	path := controlLatencyFixture(t)
	h, socket := startRealProfileRun(t, path)
	h.until("first picture", func() bool { return h.r.ready(0, 0) })
	h.until("audio ready", func() bool { return h.r.AudioEvents(AudioInput{}).Ready })
	var client *controlClient
	if os.Getenv("BEAMPLAY_SUBTITLE_AFTER_LOAD") == "1" {
		client = dialControl(t, socket)
		client.next("hello")
		request, err := json.Marshal(map[string]any{"cmd": "load", "path": path, "start": 0, "id": 1})
		if err != nil {
			t.Fatal(err)
		}
		client.send(string(request))
		if reply := client.next("reply"); reply["ok"] != true {
			t.Fatalf("load: %v", reply)
		}
		client.next("loaded")
		h.until("loaded first picture", func() bool { return h.r.ready(1, 0) })
	}
	paused := os.Getenv("BEAMPLAY_SUBTITLE_PAUSED") == "1"
	if paused {
		if client == nil {
			client = dialControl(t, socket)
			client.next("hello")
		}
		client.send(`{"cmd":"pause","paused":true,"id":2}`)
		if reply := client.next("reply"); reply["ok"] != true {
			t.Fatalf("pause: %v", reply)
		}
		h.until("audio paused", func() bool { return h.r.AudioEvents(AudioInput{}).Paused })
	}
	snapshot := func() Status {
		h.r.mu.Lock()
		defer h.r.mu.Unlock()
		return h.r.latest
	}
	for _, track := range []int{1, 0, 1, -1} {
		before := snapshot()
		start := time.Now()
		if err := h.r.SwitchSubtitle(track); err != nil {
			t.Fatal(err)
		}
		h.until("subtitle installed", func() bool { return h.r.SubtitleTrack() == track })
		t.Logf("subtitle_latency paused=%t track=%d installed_ms=%.3f", paused, track, float64(time.Since(start))/1e6)
		if paused {
			h.until("redrawn still", func() bool {
				s := snapshot()
				return s.Ready && s.Generation > before.Generation
			})
			t.Logf("subtitle_latency paused=true track=%d picture_ms=%.3f", track, float64(time.Since(start))/1e6)
		}
	}
}

func startRealProfileRun(t *testing.T, path string) (*fakeRun, string) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	f := newFakeDisplay(t, false)
	f.target.Close()
	var err error
	f.target, err = f.d.NewTexture(3840, 2160, 16)
	if err != nil {
		t.Fatal(err)
	}
	f.width, f.height, f.profile, f.paced = 3840, 2160, true, true
	factory := func(path string) (Audio, error) {
		return NewAudioWithOptions(path, audio.PlaybackOptions{FreeRun: true,
			DeviceFactory: func(format audio.DeviceFormat) (audio.PlaybackDevice, error) {
				return &nullAudioDevice{ratio: format.PlannedSpeed, at: time.Now(), paused: true}, nil
			}})
	}
	cfg := loadTestConfig()
	cfg.NominalHz = f.NominalHz()
	cfg, err = lookPreset("../../presets/sd480.toml", cfg, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Diag.RenderPriority = 0
	cfg.Diag.AutoBeam = false
	cfg.PeakNits, cfg.ReferenceNits = 400, 270
	r := &runRecorder{NativeRenderer: &NativeRenderer{
		Display: f, Config: cfg, Path: path, AudioFactory: factory,
		ShaderCachePath: os.Getenv("BEAMPLAY_REAL_CACHE"),
		Looks:           os.Getenv("BEAMPLAY_REAL_LOOKS") == "1",
	}}
	ctx, cancel := context.WithCancel(context.Background())
	h := &fakeRun{t: t, f: f, r: r, result: make(chan error, 1)}
	// Match the native command's explicit services; the fake display observes
	// snapshots instead of presentLog. It has no look-log observer.
	caps := Capabilities{
		AB: r, Compare: r, Decay: r, Tune: r, LookOrigin: r, SourceOrigin: r, Start: r,
		Critical: r, Audio: r, Control: r, Loader: r, Look: r, Tracks: r, Redraw: r,
		DebandFailure: r.DebandFailure, Diagnostics: r.Diagnostics,
		RefreshTiming: r.TakeRefreshTiming, Plan: r.Plan, TimingFacts: r.TimingFacts, MediaFile: r.MediaFile,
		Startup: f, StateObserver: f, ControlWindow: f, Fullscreen: f,
		DefaultCursorVisible: f.DefaultCursorVisible,
	}
	socket := controlSocketPath(t)
	server, err := ListenControl(socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	go func() { done, err := RunControlled(ctx, f, r, caps, cfg, nil, server); <-done; h.result <- err }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-h.result:
		case <-time.After(10 * time.Second):
			t.Error("Run did not retire after cancellation")
			return
		}
		if !r.SafeToClose() {
			t.Error("Run did not retire borrowed GPU")
			return
		}
		f.Close()
	})
	return h, socket
}

// Synthetic tracks complement real clips which contain only one audio track
// and no subtitles. Fixture generation is outside all measured intervals.
func controlLatencyFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	var captions []string
	for i := 0; i < 2; i++ {
		path := filepath.Join(dir, fmt.Sprintf("caption-%d.ass", i))
		text := strings.Replace(subtest.Script, "0:00:01.00,0:00:02.00", "0:00:00.00,0:00:30.00", 1)
		if i == 1 {
			text = strings.ReplaceAll(text, "0000FF", "FF0000")
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		captions = append(captions, path)
	}
	path := filepath.Join(dir, "synthetic-tracks.mkv")
	cmd := exec.Command("ffmpeg", "-v", "error", "-nostdin",
		"-f", "lavfi", "-i", "color=c=gray:s=320x240:r=24:d=30",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=30",
		"-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000:duration=30",
		"-i", captions[0], "-i", captions[1], "-map", "0:v", "-map", "1:a", "-map", "2:a", "-map", "3:s", "-map", "4:s",
		"-c:v", "libx264", "-preset", "ultrafast", "-threads", "1", "-c:a", "aac", "-c:s", "ass",
		"-disposition:s:0", "default", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("synthetic track fixture: %v %s", err, out)
	}
	return path
}
