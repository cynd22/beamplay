package player

import (
	"beamplay/internal/gpu"
	"sync/atomic"
)

const (
	slotFree uint32 = iota
	slotPreparing
	slotReady
	slotHeld
)

type pictureSlot struct {
	state      atomic.Uint32
	texture    *gpu.Texture
	halo       *gpu.Texture // halation image of texture (nil: no variant halates)
	pts        int64
	generation uint64
	transition bool // black handoff, not a decoded picture
}

// slotRing owns the six picture slots and their single-slot mailbox. It has
// one producer (the picture worker) and one consumer (the render thread).
// Initialise it before either starts; it must not be copied afterwards.
//
// The producer claims free -> preparing, finishes GPU work, then marks ready
// before publishing the index. The mailbox CAS publishes pts/generation as
// well as the completed texture. A failed publish leaves the ready slot with
// the producer, which may retry or abandon it after a seek.
//
// The consumer takes ready -> held, or does the same for a stale generation
// without displaying it. Held slots stay unavailable until no history entry
// retains them. GPU completion is still checked by the producer before reuse.
// All state/mailbox operations retain the original sequentially consistent
// Go atomics; no locks or allocations are needed for a handoff.
type slotRing struct {
	slots   [6]pictureSlot
	pending atomic.Int32 // -1 empty, otherwise a ready slot's index
}

func (r *slotRing) init() { r.pending.Store(-1) }

// claim scans in the original order. A nil slot means the worker must park.
func (r *slotRing) claim() (*pictureSlot, int) {
	for i := range r.slots {
		if r.slots[i].state.CompareAndSwap(slotFree, slotPreparing) {
			return &r.slots[i], i
		}
	}
	return nil, -1
}

func (r *slotRing) ready(index int, pts int64, generation uint64) {
	s := &r.slots[index]
	s.pts, s.generation, s.transition = pts, generation, false
	s.state.Store(slotReady)
}

func (r *slotRing) publish(index int) bool {
	return r.pending.CompareAndSwap(-1, int32(index))
}

// abandon is producer-only, for a claimed/ready slot not in the mailbox.
func (r *slotRing) abandon(index int) { r.slots[index].state.Store(slotFree) }

// hold also seeds the initial black history slot, before the worker starts.
func (r *slotRing) hold(index int) { r.slots[index].state.Store(slotHeld) }

// peek lets the consumer check generation and due time before taking. Only
// this consumer removes mailbox entries, so the metadata stays stable until
// it takes/drops the entry and subsequently releases the slot.
func (r *slotRing) peek() int { return int(r.pending.Load()) }

func (r *slotRing) take(index int) bool {
	if r.pending.CompareAndSwap(int32(index), -1) {
		r.hold(index)
		return true
	}
	return false
}

func (r *slotRing) dropStale(generation uint64) {
	if index := r.pending.Load(); index >= 0 && r.slots[index].generation != generation {
		if r.pending.CompareAndSwap(index, -1) {
			r.hold(int(index))
		}
	}
}

// snapshot must precede take/dropStale. Releasing only slots already held
// at that point protects a producer publishing after the snapshot (A6).
func (r *slotRing) snapshot() (prior [6]uint32) {
	for i := range prior {
		prior[i] = r.slots[i].state.Load()
	}
	return prior
}

func (r *slotRing) release(prior [6]uint32, history [3]int) {
	pending := int(r.pending.Load())
	for i, state := range prior {
		if state == slotHeld && i != history[0] && i != history[1] && i != history[2] && i != pending {
			r.slots[i].state.Store(slotFree)
		}
	}
}

func (r *slotRing) hasFree() bool {
	for i := range r.slots {
		if r.slots[i].state.Load() == slotFree {
			return true
		}
	}
	return false
}

func (r *slotRing) mailboxEmpty() bool { return r.pending.Load() == -1 }
