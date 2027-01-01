package present

/*
#include "native.h"
*/
import "C"

import (
	"sync"
	"time"
)

type sequenceProbe struct {
	matcher SequenceMatcher
	stop    chan struct{}
	once    sync.Once
}

func startSequenceProbe(handle *C.bp_display) *sequenceProbe {
	native := C.bp_display_drm_open(handle)
	if native == nil {
		return nil
	}
	generation := uint32(C.bp_display_output_generation(handle))
	p := &sequenceProbe{stop: make(chan struct{})}
	// The worker exclusively owns the independent fd; closing SDL never closes
	// beneath an ioctl. Cancel is nonblocking even if the kernel stalls.
	go func() {
		defer C.bp_drm_close(native)
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		nextAudit := time.Now().Add(100 * time.Millisecond)
		for {
			select {
			case <-p.stop:
				return
			case now := <-ticker.C:
				if !now.Before(nextAudit) {
					if C.bp_drm_check(native) == 0 {
						p.matcher.InvalidateReason(C.GoString(C.bp_drm_reason(native)))
						return
					}
					nextAudit = now.Add(100 * time.Millisecond)
				}
				var seq C.uint64_t
				var ns C.int64_t
				if C.bp_drm_sample(native, &seq, &ns) == 0 {
					p.matcher.InvalidateReason(C.GoString(C.bp_drm_reason(native)))
					return
				}
				p.matcher.Add(SequenceSample{uint64(seq), int64(ns), generation})
			}
		}
	}()
	return p
}
func (p *sequenceProbe) close() {
	if p != nil {
		p.once.Do(func() { close(p.stop) })
	}
}
