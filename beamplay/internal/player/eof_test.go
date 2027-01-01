package player

import (
	"beamplay/internal/testenv"
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/subs/subtest"
)

// a file that plays to its end (no seek) reports END OF FILE,
// and a seek back clears it. Headless: the real picture worker on a GPU
// device, with this test standing in for the render thread's slot handoff.
func TestPictureWorkerReportsNaturalEOF(t *testing.T) {
	testenv.RequireGPU(t)
	path := phase0Clip(t, "t6_scanlines_480p.mkv")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const w, h = 1280, 720
	p := &pictureState{wake: make(chan struct{}, 1)}
	p.pending.Store(-1)
	for i := range p.slots {
		if p.slots[i].texture, err = d.NewTexture(w, h, 16); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		d.Finish()
		for i := range p.slots {
			p.slots[i].texture.Close()
		}
	}()
	p.wanted.Store(1 << 62) // every frame is due at once: play straight to the end
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	r := &NativeRenderer{Config: c, Path: path}
	ctx, cancel := context.WithCancel(context.Background())
	metadata, setup, status := make(chan renderPlanUpdate, 1), make(chan []pictureSetup, 1), make(chan Status, 64)
	done := make(chan struct{})
	go func() { defer close(done); r.picture(ctx, d, p, w, h, metadata, setup, status) }()
	defer func() { cancel(); <-done }()
	v, err := planVariant(c, (<-metadata).meta, w, h)
	if err != nil {
		t.Fatal(err)
	}
	setup <- []pictureSetup{v.setup}
	wait := func(what string, cond func(Status) bool) {
		t.Helper()
		deadline := time.After(20 * time.Second)
		for {
			if i := p.pending.Swap(-1); i >= 0 { // the render thread takes and retires it
				p.slots[i].state.Store(0)
			}
			p.nudge()
			select {
			case s := <-status:
				if s.Fatal || (s.Message != "" && s.Message[0] == 'M') {
					t.Fatalf("worker failed: %q", s.Message)
				}
				if cond(s) {
					return
				}
			case <-deadline:
				t.Fatalf("no %s", what)
			case <-time.After(time.Millisecond):
				if cond(Status{}) {
					return
				}
			}
		}
	}
	wait("END OF FILE status", func(s Status) bool { return s.Message == "END OF FILE - ESC QUITS" })
	if ms := r.media.Load(); ms == nil || ms.stopBeam {
		t.Fatalf("media state %+v", ms)
	}
	p.wanted.Store(0)
	p.seekNS.Store(0)
	p.seekGeneration.Add(1)
	wait("cleared EOF after seek", func(Status) bool { return r.media.Load() == nil })
}

// a seek exactly to the end, or far past it, used to leave the decoder
// with no frame and the picture worker returned for good, so later seeks did
// nothing. Now each such seek publishes the last frame and reports END OF
// FILE, and a seek back still gets a fresh picture.
func TestPictureWorkerSeekToEndKeepsAPicture(t *testing.T) {
	testenv.RequireGPU(t)
	path := phase0Clip(t, "t6_scanlines_480p.mkv")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const w, h = 1280, 720
	p := &pictureState{wake: make(chan struct{}, 1)}
	p.pending.Store(-1)
	for i := range p.slots {
		if p.slots[i].texture, err = d.NewTexture(w, h, 16); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		d.Finish()
		for i := range p.slots {
			p.slots[i].texture.Close()
		}
	}()
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	r := &NativeRenderer{Config: c, Path: path}
	ctx, cancel := context.WithCancel(context.Background())
	metadata, setup, status := make(chan renderPlanUpdate, 1), make(chan []pictureSetup, 1), make(chan Status, 64)
	done := make(chan struct{})
	go func() { defer close(done); r.picture(ctx, d, p, w, h, metadata, setup, status) }()
	defer func() { cancel(); <-done }()
	meta := (<-metadata).meta
	v, err := planVariant(c, meta, w, h)
	if err != nil {
		t.Fatal(err)
	}
	setup <- []pictureSetup{v.setup}
	if meta.Duration <= time.Second {
		t.Fatalf("fixture duration %v", meta.Duration)
	}
	// picture waits for a picture of the current generation (and, with
	// eof, END OF FILE) and returns that picture's pts.
	picture := func(what string, eof bool) time.Duration {
		t.Helper()
		gen := p.seekGeneration.Load()
		pts, got, sawEOF := time.Duration(-1), false, false
		deadline := time.After(20 * time.Second)
		for !got || (eof && !sawEOF) {
			if i := p.pending.Swap(-1); i >= 0 { // the render thread takes and retires it
				if p.slots[i].generation == gen && !got {
					pts, got = time.Duration(p.slots[i].pts), true
				}
				p.slots[i].state.Store(0)
			}
			p.nudge()
			select {
			case s := <-status:
				if s.Fatal || (s.Message != "" && s.Message[0] == 'M') {
					t.Fatalf("%s: worker failed: %q", what, s.Message)
				}
				sawEOF = sawEOF || s.Message == "END OF FILE - ESC QUITS"
			case <-done:
				t.Fatalf("%s: picture worker returned", what)
			case <-deadline:
				t.Fatalf("%s: no picture (got %t) or no END OF FILE (got %t)", what, got, sawEOF)
			case <-time.After(time.Millisecond):
			}
		}
		return pts
	}
	seek := func(to time.Duration, wanted int64) {
		p.wanted.Store(wanted)
		p.seekNS.Store(int64(to))
		p.seekGeneration.Add(1)
	}
	p.wanted.Store(0)
	picture("first picture", false)
	for _, to := range []time.Duration{meta.Duration, meta.Duration + time.Hour} {
		seek(to, 1<<62)
		if pts := picture("seek to "+to.String(), true); pts < meta.Duration-time.Second || pts > meta.Duration {
			t.Fatalf("seek to %v showed pts %v, want the last frame (duration %v)", to, pts, meta.Duration)
		}
	}
	seek(0, 0)
	if pts := picture("seek back to 0", false); pts > time.Second {
		t.Fatalf("seek back showed pts %v", pts)
	}
}

// both a paused seek at/past the end and a subtitle redraw of the
// paused final picture must report EOF before the worker parks again.
func TestPictureWorkerPausedEOF(t *testing.T) {
	testenv.RequireGPU(t)
	for _, scenario := range []string{"seek to end", "seek past end", "subtitle redraw"} {
		t.Run(scenario, func(t *testing.T) {
			mkv := subtest.TracksFixture(t)
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			d, err := gpu.New()
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			const w, h = 1280, 720
			p := &pictureState{wake: make(chan struct{}, 1)}
			p.pending.Store(-1)
			for i := range p.slots {
				if p.slots[i].texture, err = d.NewTexture(w, h, 16); err != nil {
					t.Fatal(err)
				}
			}
			defer func() {
				d.Finish()
				for i := range p.slots {
					p.slots[i].texture.Close()
				}
			}()
			c := config.Default()
			c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
			r := &NativeRenderer{Config: c, Path: mkv}
			ctx, cancel := context.WithCancel(context.Background())
			metadata, setup, status := make(chan renderPlanUpdate, 1), make(chan []pictureSetup, 1), make(chan Status, 64)
			done := make(chan struct{})
			go func() { defer close(done); r.picture(ctx, d, p, w, h, metadata, setup, status) }()
			defer func() { cancel(); <-done }()
			meta := (<-metadata).meta
			v, err := planVariant(c, meta, w, h)
			if err != nil {
				t.Fatal(err)
			}
			setup <- []pictureSetup{v.setup}
			generation, pts := uint64(0), int64(-1)
			eofMessages := 0
			await := func(what string, cond func() bool) {
				t.Helper()
				deadline := time.NewTimer(5 * time.Second)
				defer deadline.Stop()
				for !cond() {
					if i := p.pending.Swap(-1); i >= 0 {
						generation, pts = p.slots[i].generation, p.slots[i].pts
						p.slots[i].state.Store(0)
					}
					p.nudge()
					select {
					case s := <-status:
						if s.Fatal || strings.HasPrefix(s.Message, "MEDIA") {
							t.Fatalf("worker failed: %s", s.Message)
						}
						if s.Message == "END OF FILE - ESC QUITS" {
							eofMessages++
						}
					case <-done:
						t.Fatal("worker returned")
					case <-deadline.C:
						t.Fatalf("no %s (generation %d, pts %v, EOF messages %d, media %+v)", what, generation, time.Duration(pts), eofMessages, r.media.Load())
					case <-time.After(time.Millisecond):
					}
				}
			}
			eof := func() bool {
				s := r.media.Load()
				return s != nil && s.message == "END OF FILE - ESC QUITS" && !s.stopBeam
			}
			await("first picture", func() bool { return pts >= 0 })
			m := NewModel(c)
			if scenario == "subtitle redraw" {
				p.wanted.Store(1 << 62)
				await("natural EOF", func() bool { return eof() && eofMessages == 1 })
				p.paused.Store(true)
				m.Safety.Paused = true
				for _, track := range []int{1, -1} {
					if err := r.SwitchSubtitle(track); err != nil {
						t.Fatal(err)
					}
					var gen uint64
					var seconds float64
					await("subtitle redraw request", func() bool {
						var ok bool
						gen, seconds, ok = r.TakeRedraw()
						return ok
					})
					m.redrawStill(gen, seconds)
					p.seekNS.Store(int64(m.SeekSeconds * float64(time.Second)))
					p.seekGeneration.Store(m.SeekGeneration)
					previousMessages := eofMessages
					await("paused redraw EOF", func() bool { return generation == m.SeekGeneration && eof() && eofMessages == previousMessages+1 })
				}
			} else {
				p.paused.Store(true)
				target := meta.Duration
				if scenario == "seek past end" {
					target += time.Hour
				}
				p.seekNS.Store(int64(target))
				p.wanted.Store(int64(target))
				p.seekGeneration.Store(1)
				await("paused seek EOF", func() bool { return generation == 1 && eof() && eofMessages == 1 })
				if time.Duration(pts) < meta.Duration-time.Second || time.Duration(pts) > meta.Duration {
					t.Fatalf("wrong last picture: %v", time.Duration(pts))
				}
			}
			// A paused seek back still clears EOF and draws the first frame.
			oldGeneration := p.seekGeneration.Load()
			p.wanted.Store(0)
			p.seekNS.Store(0)
			p.seekGeneration.Store(oldGeneration + 1)
			await("EOF cleared after paused seek back", func() bool { return generation == oldGeneration+1 && r.media.Load() == nil })
			if !p.paused.Load() {
				t.Fatal("EOF handling unpaused playback")
			}
			if pts > int64(time.Second) {
				t.Fatalf("seek back showed %v", time.Duration(pts))
			}
		})
	}
}
