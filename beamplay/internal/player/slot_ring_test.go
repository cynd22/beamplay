package player

import (
	"beamplay/internal/testenv"
	"context"
	"fmt"
	"math"
	"runtime"
	"testing"
	"time"
)

func TestSlotRingClaimPublishTake(t *testing.T) {
	var r slotRing
	r.init()
	if !r.mailboxEmpty() || !r.hasFree() || r.peek() != -1 {
		t.Fatal("initial ring is not free with an empty mailbox")
	}
	for i := range r.slots {
		slot, index := r.claim()
		if index != i || slot != &r.slots[i] {
			t.Fatalf("claim %d: got %p, %d", i, slot, index)
		}
	}
	if slot, index := r.claim(); slot != nil || index != -1 || r.hasFree() {
		t.Fatal("claimed a slot while all six were occupied")
	}
	r.ready(0, 123, 7)
	if !r.mailboxEmpty() {
		t.Fatal("ready slot appeared before publication")
	}
	if !r.publish(0) {
		t.Fatal("publication into empty mailbox failed")
	}
	r.ready(1, 456, 8)
	if r.publish(1) || r.peek() != 0 {
		t.Fatal("second publication overwrote the mailbox")
	}
	if r.take(1) || !r.take(0) || !r.mailboxEmpty() {
		t.Fatal("take did not consume only the observed mailbox entry")
	}
	if r.slots[0].pts != 123 || r.slots[0].generation != 7 || r.hasFree() {
		t.Fatal("taken slot lost its metadata or became free before release")
	}
	if !r.publish(1) || !r.take(1) {
		t.Fatal("ready slot could not retry publication after the take")
	}
	// A seek can abandon an unpublished ready slot, or a preparing slot.
	r.ready(2, 789, 9)
	r.abandon(2)
	r.abandon(3)
	for _, want := range []int{2, 3} {
		if _, got := r.claim(); got != want {
			t.Fatalf("abandoned slot: claim %d, want %d", got, want)
		}
	}
}

func TestSlotRingReleaseRetainsHistoryAndMailbox(t *testing.T) {
	var r slotRing
	r.init()
	for i := 0; i < 4; i++ {
		_, index := r.claim()
		r.ready(index, int64(i), 1)
		if !r.publish(index) || !r.take(index) {
			t.Fatal("prepare held slot")
		}
	}
	_, index := r.claim()
	r.ready(index, 4, 1)
	if !r.publish(index) {
		t.Fatal("publish")
	}
	prior := r.snapshot()
	r.release(prior, [3]int{0, 1, 2})
	for i, want := range []uint32{slotHeld, slotHeld, slotHeld, slotFree, slotReady, slotFree} {
		if got := r.slots[i].state.Load(); got != want {
			t.Errorf("slot %d state %d, want %d", i, got, want)
		}
	}
}

func TestSlotRingStalePublicationAfterSnapshot(t *testing.T) {
	for _, publishAfterDrop := range []bool{false, true} {
		t.Run(fmt.Sprintf("publishAfterDrop=%t", publishAfterDrop), func(t *testing.T) {
			var r slotRing
			r.init()
			r.hold(0)
			prior := r.snapshot()
			if publishAfterDrop {
				r.dropStale(2)
			}
			_, index := r.claim()
			r.ready(index, 100, 1)
			if !r.publish(index) {
				t.Fatal("publish")
			}
			if !publishAfterDrop {
				r.dropStale(2)
			}
			r.release(prior, [3]int{0, 0, 0})
			if r.slots[index].state.Load() == slotFree {
				t.Fatal("released a publication absent from the prior snapshot")
			}
			if publishAfterDrop {
				// Next refresh drops it, but its prior state is still ready.
				prior = r.snapshot()
				r.dropStale(2)
				r.release(prior, [3]int{0, 0, 0})
			}
			if !r.mailboxEmpty() || r.slots[index].state.Load() != slotHeld {
				t.Fatal("stale publication was not retired into held state")
			}
			r.release(r.snapshot(), [3]int{0, 0, 0})
			if r.slots[index].state.Load() != slotFree {
				t.Fatal("stale slot was not released on the following refresh")
			}
		})
	}
}

// The payload fields are deliberately non-atomic: -race checks that mailbox
// publication and deferred slot reuse protect both directions of the handoff.
// The worker uses the real park/nudge conditions without a GPU or display.
func TestSlotRingProducerConsumer(t *testing.T) {
	const count = 20000
	p := &pictureState{wake: make(chan struct{}, 1)}
	p.slotRing.init()
	p.hold(0)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	done := make(chan error, 1)
	go func() {
		for seq := 1; seq <= count; seq++ {
			var slot *pictureSlot
			var index int
			for slot == nil {
				if ctx.Err() != nil {
					done <- ctx.Err()
					return
				}
				slot, index = p.claim()
				if slot == nil {
					p.park(ctx, 0, false, math.MaxInt64, parkSlot)
				}
			}
			p.ready(index, int64(seq), uint64(seq)*17)
			for !p.publish(index) {
				if !p.park(ctx, 0, false, math.MaxInt64, parkMailbox) {
					done <- ctx.Err()
					return
				}
			}
		}
		done <- nil
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	history := [3]int{0, 0, 0}
	for next := 1; next <= count; {
		if ctx.Err() != nil {
			t.Fatalf("consumer stopped at %d: %v", next, ctx.Err())
		}
		prior := p.snapshot()
		if index := p.peek(); index >= 0 {
			if !p.take(index) {
				t.Fatal("sole consumer could not take observed publication")
			}
			if got := &p.slots[index]; got.pts != int64(next) || got.generation != uint64(next)*17 {
				t.Fatalf("publication %d: pts=%d generation=%d", next, got.pts, got.generation)
			}
			history[2], history[1], history[0] = history[1], history[0], index
			next++
		}
		p.release(prior, history)
		p.nudge()
		runtime.Gosched()
	}
}

func TestSlotRingRotateNoAllocations(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	p := &pictureState{}
	p.slotRing.init()
	p.hold(0)
	p.wanted.Store(math.MaxInt64)
	l := &renderLoop{r: &NativeRenderer{}, p: p, started: true, generation: 1}
	var cycle uint64
	allocs := testing.AllocsPerRun(1000, func() {
		cycle++
		_, index := p.claim()
		if index < 0 {
			panic("no free slot")
		}
		generation := uint64(1)
		if cycle%5 == 0 {
			generation = 0 // include stale retirement as well as normal takes
		}
		p.ready(index, int64(cycle), generation)
		if !p.publish(index) {
			panic("mailbox occupied")
		}
		l.rotate(&Snapshot{}, cycle, 0)
	})
	if allocs != 0 {
		t.Fatalf("claim/publish/rotate: %g allocations, want zero", allocs)
	}
}
