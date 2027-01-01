package present

import (
	"sync"
	"time"
)

// SequenceMatcher associates exact observed DP-1 hardware events. The protocol
// MSC remains untouched; RecoveredMSC is eligible for the derived vblank clock.
type SequenceMatcher struct {
	mu            sync.Mutex
	samples       [512]SequenceSample
	count, next   int
	generation    uint32
	invalid       bool
	invalidReason string
	lastSample    time.Time
	periodNS      float64
	periodCached  bool
}
type SequenceSample struct {
	MSC         uint64
	TimestampNS int64
	Generation  uint32
}

func (m *SequenceMatcher) Add(s SequenceSample) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.invalid {
		return
	}
	// CPU monotonic time only refuses a stalled probe; it never sets phase.
	m.lastSample = time.Now()
	if s.MSC == 0 || s.TimestampNS <= 0 || s.Generation == 0 {
		m.invalid = true
		m.periodCached = false
		return
	}
	if m.count > 0 {
		last := m.samples[(m.next+len(m.samples)-1)%len(m.samples)]
		if s.Generation != last.Generation {
			m.invalid = true
			m.periodCached = false
			return
		}
		if s.MSC == last.MSC && s.TimestampNS == last.TimestampNS {
			return
		}
		if s.MSC <= last.MSC || s.TimestampNS <= last.TimestampNS {
			m.invalid = true
			m.periodCached = false
			return
		}
	}
	m.periodCached = false
	m.generation = s.Generation
	m.samples[m.next] = s
	m.next = (m.next + 1) % len(m.samples)
	if m.count < len(m.samples) {
		m.count++
	}
}
func (m *SequenceMatcher) InvalidateReason(reason string) {
	m.mu.Lock()
	m.invalid = true
	m.periodCached = false
	m.invalidReason = reason
	m.mu.Unlock()
}
func (m *SequenceMatcher) Invalidate() {
	m.mu.Lock()
	m.invalid = true
	m.periodCached = false
	m.mu.Unlock()
}
func (m *SequenceMatcher) Associate(f Feedback, generation uint32) Feedback {
	if f.Discarded || !f.HardwareClock || !f.VSync || f.TimestampNS <= 0 {
		f.SequenceStatus = "hardware presentation timestamp unavailable"
		return f
	}
	// Input polling must not wait behind a probe or an ioctl.
	if !m.mu.TryLock() {
		f.SequenceStatus = "DRM diagnostic matcher busy"
		return f
	}
	defer m.mu.Unlock()
	if m.invalid {
		f.SequenceStatus = "DRM mapping/mode/VRR/sample invalidated"
		if m.invalidReason != "" {
			f.SequenceStatus = m.invalidReason
		}
		return f
	}
	if m.count == 0 {
		f.SequenceStatus = "DRM observed history unavailable"
		return f
	}
	if time.Since(m.lastSample) > 100*time.Millisecond {
		f.SequenceStatus = "DRM probe stale"
		return f
	}
	if generation != m.generation || (f.OutputGeneration != 0 && f.OutputGeneration != generation) {
		f.SequenceStatus = "DRM output generation changed"
		return f
	}
	latest := m.samples[(m.next+len(m.samples)-1)%len(m.samples)].TimestampNS
	if f.TimestampNS > latest+1000 || latest-f.TimestampNS > 500000000 {
		f.SequenceStatus = "feedback outside observed DRM history"
		return f
	}
	var found uint64
	for i := 0; i < m.count; i++ {
		s := m.samples[i]
		delta := s.TimestampNS - f.TimestampNS
		if delta >= -1000 && delta <= 1000 {
			if found != 0 {
				f.SequenceStatus = "ambiguous DRM timestamp match"
				return f
			}
			found = s.MSC
		}
	}
	f.SequenceStatus = "no observed DRM timestamp match"
	if found != 0 {
		f.SequenceStatus = "matched observed DP-1 DRM sequence"
		f.OutputVerified = true
		f.OutputGeneration = generation
		f.RecoveredMSC = found
		f.SequenceSource = "drm-observed-timestamp-match"
	}
	return f
}

// PeriodNS measures only the qualified connector's observed kernel history.
// Centering differences before regression avoids precision loss at long uptime.
// TryLock keeps feedback processing independent of the sampler worker. Cache
// the fit until a distinct kernel event arrives, rather than refitting on every
// input poll; duplicate samples still refresh the probe freshness check.
func (m *SequenceMatcher) PeriodNS() (float64, bool) {
	if !m.mu.TryLock() {
		return 0, false
	}
	defer m.mu.Unlock()
	if m.invalid || m.count < 8 || time.Since(m.lastSample) > 100*time.Millisecond {
		return 0, false
	}
	if m.periodCached {
		return m.periodNS, m.periodNS > 0
	}
	base := m.samples[(m.next+len(m.samples)-m.count)%len(m.samples)]
	var sx, sy float64
	for i := 0; i < m.count; i++ {
		s := m.samples[i]
		sx += float64(s.MSC - base.MSC)
		sy += float64(s.TimestampNS - base.TimestampNS)
	}
	mx, my := sx/float64(m.count), sy/float64(m.count)
	var xx, xy float64
	for i := 0; i < m.count; i++ {
		s := m.samples[i]
		x := float64(s.MSC-base.MSC) - mx
		y := float64(s.TimestampNS-base.TimestampNS) - my
		xx += x * x
		xy += x * y
	}
	m.periodCached = true
	m.periodNS = 0
	if xx <= 0 || xy <= 0 {
		return 0, false
	}
	m.periodNS = xy / xx
	return m.periodNS, true
}
