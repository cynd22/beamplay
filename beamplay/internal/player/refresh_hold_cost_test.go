//go:build perfprobe

package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/present"
	"beamplay/internal/subs"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// Real render loop and picture owner, with a paced 4K offscreen sink. Unlike
// fakeDisplay's correctness fixture, Submit neither reads pixels nor waits
// for GPU completion. Native swapchain/feedback locks are not represented.
type holdDisplay struct{ *fakeDisplay }

func (f *holdDisplay) Begin() (present.NativeFrame, error) { return f.BeginAt(0, 0) }
func (f *holdDisplay) BeginAt(int64, uint64) (present.NativeFrame, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pending) >= 3 {
		return present.NativeFrame{}, errFakeCapacity
	}
	return present.NativeFrame{Texture: f.target.NativeHandle(), Width: f.target.Width, Height: f.target.Height}, nil
}
func (f *holdDisplay) Submit() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.submitted++
	if f.epoch.IsZero() {
		f.epoch = time.Now()
	}
	raster := uint64(time.Since(f.epoch).Seconds()*f.hz) + 1
	f.raster = max(f.raster+1, raster)
	f.pending = append(f.pending, present.Feedback{PresentID: f.submitted, TimestampNS: 1e9 + int64(math.Round(float64(f.raster)*1e9/f.hz)), RefreshNS: uint32(math.Round(1e9 / f.hz)), HardwareClock: true, VSync: true, OutputVerified: true})
	return nil
}

func holdClip(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	srt := filepath.Join(dir, "line.srt")
	if err := os.WriteFile(srt, []byte("1\n00:00:00,000 --> 00:00:30,000\nOffscreen lock measurement\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "hold.mkv")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "color=c=gray:s=1920x1080:r=24:d=30", "-i", srt, "-map", "0:v", "-map", "1:s", "-c:v", "ffv1", "-threads", "2", "-pix_fmt", "yuv420p", "-c:s", "srt", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v\n%s", err, out)
	}
	return path
}

func reportHolds(t *testing.T, phase string, samples []gpu.PerfSample, dropped uint64) {
	t.Helper()
	if dropped != 0 {
		t.Fatalf("probe overflow: %d", dropped)
	}
	groups := map[string][]gpu.PerfSample{}
	for _, s := range samples {
		groups[s.Site] = append(groups[s.Site], s)
	}
	var names []string
	for name := range groups {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		rows := groups[name]
		holds, waits := make([]uint64, len(rows)), make([]uint64, len(rows))
		over1, over4 := 0, 0
		for i, row := range rows {
			holds[i], waits[i] = row.HoldNS, row.WaitNS
			if row.HoldNS > 1000000 {
				over1++
			}
			if row.HoldNS > 4166667 {
				over4++
			}
		}
		slices.Sort(holds)
		slices.Sort(waits)
		if holds[len(holds)-1] < 50000 && waits[len(waits)-1] < 50000 {
			continue
		}
		q := func(a []uint64, p float64) float64 { return float64(a[int(float64(len(a)-1)*p)]) / 1e6 }
		t.Logf("phase=%s site=%s n=%d hold_ms p50=%.6f p95=%.6f p99=%.6f max=%.6f over1=%d over4=%d wait_ms p50=%.6f p95=%.6f p99=%.6f max=%.6f", phase, name, len(rows), q(holds, .5), q(holds, .95), q(holds, .99), q(holds, 1), over1, over4, q(waits, .5), q(waits, .95), q(waits, .99), q(waits, 1))
	}
	if dir := os.Getenv("BEAMPLAY_HOLD_DUMP"); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		file, err := os.Create(filepath.Join(dir, phase+".tsv"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		fmt.Fprintln(file, "site\tbegin_ns\twait_ns\thold_ns")
		for _, s := range samples {
			fmt.Fprintf(file, "%s\t%d\t%d\t%d\n", s.Site, s.BeginNS, s.WaitNS, s.HoldNS)
		}
	}
}

func TestRefreshHoldCost(t *testing.T) {
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional lock-hold measurement")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f := &holdDisplay{newFakeDisplay(t, false)}
	f.target.Close()
	var err error
	f.target, err = f.d.NewTexture(3840, 2160, 16)
	if err != nil {
		t.Fatal(err)
	}
	f.paced = true
	t.Logf("formats:\n%s", f.d.PerfFormats())
	base := config.Default()
	base.Width, base.Height, base.NominalHz, base.PeakNits, base.ReferenceNits = 3840, 2160, f.hz, 1000, 203
	cfg, err := lookPreset("../../presets/sd480.toml", base, base)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Diag.RenderPriority = 0
	r := &NativeRenderer{Display: f, Config: cfg, Path: holdClip(t), Looks: true, Subtitles: subs.Options{Disabled: true}, AudioFactory: func(string) (Audio, error) { return nil, audio.ErrNoAudio }, ShaderCachePath: os.Getenv("BEAMPLAY_HOLD_CACHE")}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var snapshots atomic.Pointer[Snapshot]
	s := Snapshot{WhiteNits: cfg.WhiteNits, MeasuredHz: f.hz}
	initial := s
	snapshots.Store(&initial)
	status := make(chan Status, 1024)
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx, &snapshots, status) }()
	defer func() {
		cancel()
		select {
		case <-done:
			if r.SafeToClose() {
				f.Close()
			} else {
				t.Error("unsafe GPU retirement")
			}
		case <-time.After(10 * time.Second):
			t.Error("renderer failed to stop")
		}
	}()
	var latest Status
	start := time.Now()
	pump := func() {
		for draining := true; draining; {
			select {
			case v := <-status:
				latest = v
				if v.Fatal {
					t.Fatal(v.Message)
				}
			default:
				draining = false
			}
		}
		e, err := f.PollEvents()
		if err != nil {
			t.Fatal(err)
		}
		s.MSC, s.TimingReady, s.ElapsedSeconds = e.TargetMSC, e.TimingReady, time.Since(start).Seconds()
		if e.Presented {
			s.PresentID = e.Feedback.PresentID
		}
		copy := s
		snapshots.Store(&copy)
		time.Sleep(time.Millisecond)
	}
	until := func(label string, condition func() bool) {
		deadline := time.Now().Add(15 * time.Second)
		for !condition() {
			if time.Now().After(deadline) {
				t.Fatalf("timeout %s: status=%+v critical=%+v", label, latest, r.CriticalStatus())
			}
			pump()
		}
	}
	until("initial playback", func() bool { return latest.Ready && latest.MediaPTS >= .3 && s.TimingReady })
	phase := func(name string, action func()) {
		gpu.PerfProbeReset()
		if action != nil {
			action()
		}
		end := time.Now().Add(750 * time.Millisecond)
		for time.Now().Before(end) {
			pump()
		}
		rows, lost := gpu.PerfProbeDrain()
		reportHolds(t, name, rows, lost)
	}
	look := func(lines int) {
		next := cfg
		next.TubeLines = lines
		if _, err := r.SwitchLook(fmt.Sprintf("probe-%d.toml", lines), next); err != nil {
			t.Fatal(err)
		}
		var ev LookEvent
		until("look prepared", func() bool {
			select {
			case ev = <-r.LookEvents():
				return true
			default:
				return false
			}
		})
		if ev.Err != nil || ev.Set == nil {
			t.Fatalf("look: %+v", ev)
		}
		s.Look, s.SeekSeconds, s.SeekGeneration = ev.Set, latest.MediaPTS, s.SeekGeneration+1
		until("look adopted", func() bool { return latest.Ready && latest.Generation == s.SeekGeneration })
	}
	phase("steady", nil)
	phase("seek", func() {
		s.SeekSeconds, s.SeekGeneration = 1.5, s.SeekGeneration+1
		until("seek", func() bool { return latest.Ready && latest.Generation == s.SeekGeneration })
	})
	phase("subtitle-first", func() {
		if err := r.SwitchSubtitle(0); err != nil {
			t.Fatal(err)
		}
		until("subtitle", func() bool { return r.SubtitleTrack() == 0 })
	})
	phase("subtitle-off", func() {
		if err := r.SwitchSubtitle(-1); err != nil {
			t.Fatal(err)
		}
	})
	phase("look576-first", func() { look(576) })
	phase("look480-return", func() { look(480) })
	phase("look576-repeat", func() { look(576) })
	phase("subtitle-repeat", func() {
		if err := r.SwitchSubtitle(0); err != nil {
			t.Fatal(err)
		}
	})
	phase("steady-after", nil)
}
