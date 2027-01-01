package player

import (
	"beamplay/internal/gpu"
	"beamplay/internal/picture"
	"beamplay/internal/testenv"
	"context"
	"math"
	"runtime"
	"testing"
	"time"
)

func newParkState() *pictureState {
	p := &pictureState{wake: make(chan struct{}, 1)}
	p.slotRing.init()
	for i := range p.slots {
		p.hold(i)
	}
	return p
}

// The picture worker sleeps until the render thread's nudge finds its
// condition met (frame due, seek, pause change, free slot, empty mailbox),
// not before; Esc (ctx) ends a park at once; with no nudges at all it still
// returns after parkLimit.
func TestParkWakesOnlyOnItsCondition(t *testing.T) {
	type wait struct {
		name   string
		paused bool
		due    int64
		what   int32
		set    func(p *pictureState) // the render thread's update that satisfies it
	}
	for _, w := range []wait{
		{"frame due", false, 1000, 0, func(p *pictureState) { p.wanted.Store(1000) }},
		{"seek", false, math.MaxInt64, 0, func(p *pictureState) { p.seekGeneration.Store(1) }},
		{"unpause", true, math.MaxInt64, 0, func(p *pictureState) { p.paused.Store(false) }},
		{"free slot", false, math.MaxInt64, parkSlot, func(p *pictureState) { p.release(p.snapshot(), [3]int{0, 1, 2}) }},
		{"mailbox", false, math.MaxInt64, parkMailbox, func(p *pictureState) { p.take(2) }},
	} {
		t.Run(w.name, func(t *testing.T) {
			p := newParkState()
			p.paused.Store(w.paused)
			p.wanted.Store(999)
			if w.what == parkMailbox {
				p.ready(2, 0, 0)
				p.publish(2)
			}
			returned := make(chan time.Time, 1)
			go func() {
				p.park(context.Background(), 0, w.paused, w.due, w.what)
				returned <- time.Now()
			}()
			for !p.parked.Load() {
				runtime.Gosched()
			}
			// Refreshes that don't meet the condition leave it parked.
			for range 50 {
				p.nudge()
			}
			select {
			case <-returned:
				t.Fatal("woke before its condition held")
			case <-time.After(5 * time.Millisecond):
			}
			w.set(p)
			nudged := time.Now()
			p.nudge()
			select {
			case at := <-returned:
				if d := at.Sub(nudged); d > 5*time.Millisecond {
					t.Fatalf("woke %v after the nudge", d)
				}
			case <-time.After(parkLimit / 2):
				t.Fatal("nudge did not wake the worker")
			}
		})
	}
	// Already met when parking: returns without waiting for a nudge.
	p := newParkState()
	p.wanted.Store(10)
	start := time.Now()
	if !p.park(context.Background(), 0, false, 10, 0) || time.Since(start) > 5*time.Millisecond {
		t.Fatal("a met condition still parked")
	}
	// Cancellation ends the park at once and reports it.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- p.park(ctx, 0, false, math.MaxInt64, 0) }()
	for !p.parked.Load() {
		runtime.Gosched()
	}
	cancel()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("cancelled park reported ok")
		}
	case <-time.After(5 * time.Millisecond):
		t.Fatal("cancel did not end the park")
	}
	// Safety net: no render thread at all.
	start = time.Now()
	p.park(context.Background(), 0, false, math.MaxInt64, 0)
	if d := time.Since(start); d < parkLimit/2 || d > 10*parkLimit {
		t.Fatalf("unnudged park lasted %v, want ~%v", d, parkLimit)
	}
}

// picture.Wait blocks on the GPU fence until real work completes, and Esc
// ends a wait on a texture that never reports idle.
func TestWaitPictureFenceAndCancel(t *testing.T) {
	testenv.RequireGPU(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const w, h = 3840, 2160
	a, err := d.NewTexture(w, h, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := d.NewTexture(w, h, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	a.Clear(.5, .5, .5, 1)
	for i := range 6 {
		src, dst := a, b
		if i%2 == 1 {
			src, dst = b, a
		}
		if err := d.LookBlur(dst, src, i%4 < 2, 8, 1); err != nil {
			t.Fatal(err)
		}
	}
	polls := 0
	if err := picture.Wait(context.Background(), d, func() (bool, error) { polls++; return a.PollIdle() }); err != nil {
		t.Fatal(err)
	}
	if idle, err := a.PollIdle(); err != nil || !idle {
		t.Fatalf("picture.Wait returned before idle: %t %v", idle, err)
	}
	if polls > 3 {
		t.Fatalf("%d polls: the fence wait did not cover the work", polls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(10 * time.Millisecond); cancel() }()
	start := time.Now()
	if err := picture.Wait(ctx, d, func() (bool, error) { return false, nil }); err != context.Canceled {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatalf("cancel took %v", time.Since(start))
	}
}

// a cancelled wait reports the cancellation even when the work is
// already done at the first poll. Before the fix picture.Wait polled first
// and returned nil, so picture.RenderAV's cancelled result depended on GPU speed.
// The poll here is ready at once, which is the case that used to flake;
// no device is needed because a ready poll never reaches the fence.
func TestWaitPictureCancelledWhenAlreadyDone(t *testing.T) {
	ready := func() (bool, error) { return true, nil }
	if err := picture.Wait(context.Background(), nil, ready); err != nil {
		t.Fatalf("live wait on finished work: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := picture.Wait(ctx, nil, ready); err != context.Canceled {
		t.Fatalf("cancelled wait on finished work: %v, want context.Canceled", err)
	}
}

// while paused the render thread takes the first picture of a new
// generation (a paused seek, look or subtitle redraw shows), and nothing
// after it. While playing the choice is exactly the old condition.
func TestTakePicturePausedFirstOnly(t *testing.T) {
	old := func(paused, started bool, slotGen, gen uint64, pts, wanted int64) bool {
		return !paused && slotGen == gen && (!started || pts <= wanted)
	}
	for _, started := range []bool{false, true} {
		for _, slotGen := range []uint64{4, 5} {
			for _, pts := range []int64{90, 100, 110} {
				const gen, wanted = 5, 100
				if got, want := takePicture(false, started, slotGen, gen, pts <= wanted), old(false, started, slotGen, gen, pts, wanted); got != want {
					t.Errorf("playing started=%t slot gen %d pts %d: take %t, old loop %t", started, slotGen, pts, got, want)
				}
				// Paused: the generation's first picture (any pts), never a later one.
				if got, want := takePicture(true, started, slotGen, gen, pts <= wanted), !started && slotGen == gen; got != want {
					t.Errorf("paused started=%t slot gen %d pts %d: take %t, want %t", started, slotGen, pts, got, want)
				}
			}
		}
	}
}
