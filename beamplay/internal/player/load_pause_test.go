package player

import (
	"testing"
)

// A load publishes black and then decoded content under the same generation.
// Pausing after black must still let the file's first real picture replace it.
func TestPausedLoadReplacesTransitionBlack(t *testing.T) {
	p := &pictureState{wake: make(chan struct{}, 1)}
	p.slotRing.init()
	p.hold(0)
	l := renderLoop{r: &NativeRenderer{}, p: p, generation: 1}
	s := &Snapshot{SeekGeneration: 1}
	p.ready(1, 0, 1) // publishBlack's transition picture
	p.slots[1].transition = true
	p.publish(1)
	l.rotate(s, 1, 0)
	if l.ring[0] != 1 {
		t.Fatal("transition black was not taken")
	}
	s.Paused = true  // owner pauses after the transition black lands
	p.ready(2, 0, 1) // deliver's first decoded picture
	p.publish(2)
	for cycle := uint64(2); cycle < 20; cycle++ {
		l.rotate(s, cycle, 0)
	}
	if l.ring[0] != 2 {
		t.Fatalf("paused load keeps transition black in slot %d; decoded slot 2 remains pending=%d after 18 cycles", l.ring[0], p.peek())
	}
}
