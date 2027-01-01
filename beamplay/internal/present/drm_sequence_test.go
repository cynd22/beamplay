package present

import (
	"beamplay/internal/testenv"
	"math"
	"testing"
	"time"
)

func sequenceFixture() (*SequenceMatcher, Feedback) {
	m := new(SequenceMatcher)
	for i := uint64(1); i <= 40; i++ {
		m.Add(SequenceSample{i, 1000000000 + int64(i)*4166667, 1})
	}
	return m, Feedback{HardwareClock: true, VSync: true, OutputVerified: true, OutputGeneration: 1, TimestampNS: 1000000000 + 40*4166667}
}
func TestObservedSequenceDiagnosticKeepsZeroProtocolMSC(t *testing.T) {
	m, f := sequenceFixture()
	f.TimestampNS -= 999
	got := m.Associate(f, 1)
	if got.MSC != 0 || got.RecoveredMSC != 40 || got.SequenceSource == "" {
		t.Fatalf("%+v", got)
	}
	w, _ := NewWaylandClock(1)
	if err := w.Observe(got); err != nil {
		t.Fatal(err)
	}
	if _, ready := w.RefreshHz(); ready || w.TargetMSC() != 0 || w.TimingReason() != TimingNoMSC {
		t.Fatal("diagnostic counter enabled beam")
	}
	d := NativeDisplay{Clock: w}
	var e Events
	d.observeFeedback(&e, got)
	d.feedbackStatus(&e, true)
	if e.TimingReady || e.TargetMSC != 0 || e.Feedback.RecoveredMSC != 40 {
		t.Fatalf("%+v", e)
	}
}
func TestObservedSequenceRefusesUnqualifiedAssociation(t *testing.T) {
	for _, kind := range []string{"no vsync", "software clock", "discard", "mode generation", "feedback generation", "outside tolerance", "future", "stale", "invalid", "ambiguous", "stalled probe"} {
		t.Run(kind, func(t *testing.T) {
			m, f := sequenceFixture()
			g := uint32(1)
			switch kind {
			case "no vsync":
				f.VSync = false
			case "software clock":
				f.HardwareClock = false
			case "discard":
				f.Discarded = true
			case "mode generation":
				g = 2
			case "feedback generation":
				f.OutputGeneration = 2
			case "outside tolerance":
				f.TimestampNS -= 1001
			case "future":
				f.TimestampNS += 1001
			case "stale":
				m.Add(SequenceSample{200, f.TimestampNS + 600000000, 1})
			case "stalled probe":
				m.lastSample = time.Now().Add(-time.Second)
			case "invalid":
				m.Invalidate()
			case "ambiguous":
				m.Add(SequenceSample{41, f.TimestampNS + 500, 1})
			}
			if got := m.Associate(f, g); got.RecoveredMSC != 0 || got.SequenceSource != "" {
				t.Fatalf("%+v", got)
			}
		})
	}
}
func TestObservedSequenceHistoryAndGaps(t *testing.T) {
	m, f := sequenceFixture()
	m.Add(SequenceSample{40, f.TimestampNS, 1})
	if m.count != 40 {
		t.Fatal("duplicate was retained")
	}
	m.Add(SequenceSample{44, f.TimestampNS + 4*4166667, 1})
	missing := f
	missing.TimestampNS += 4166667
	if m.Associate(missing, 1).RecoveredMSC != 0 {
		t.Fatal("unobserved sequence extrapolated")
	}
	if m.Associate(f, 1).RecoveredMSC != 40 {
		t.Fatal("gap erased observed sample")
	}
	for i := uint64(45); i < 600; i++ {
		m.Add(SequenceSample{i, 1000000000 + int64(i)*4166667, 1})
	}
	if m.count != 512 || m.Associate(f, 1).RecoveredMSC != 0 {
		t.Fatal("dropped history recovered")
	}
}
func TestObservedSequenceInvalidatesOnDiscontinuity(t *testing.T) {
	for _, s := range []SequenceSample{{41, 1200000000, 2}, {39, 1200000000, 1}, {41, 1, 1}, {0, 1200000000, 1}} {
		m, f := sequenceFixture()
		m.Add(s)
		if m.Associate(f, 1).RecoveredMSC != 0 {
			t.Fatal(s)
		}
	}
}
func TestObservedSequenceAssociationDoesNotAllocateOrBlock(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	m, f := sequenceFixture()
	if n := testing.AllocsPerRun(1000, func() { m.Associate(f, 1) }); n != 0 {
		t.Fatal(n)
	}
	m.mu.Lock()
	got := m.Associate(f, 1)
	m.mu.Unlock()
	if got.RecoveredMSC != 0 {
		t.Fatal("busy matcher not refused")
	}
}

func TestPhysicalModePixels(t *testing.T) {
	if !testPhysicalModePixels() {
		t.Fatal("logical SDL mode was not converted to physical pixels")
	}
}

func TestFeedbackOutputIdentity(t *testing.T) {
	if !testFeedbackOutputIdentity() {
		t.Fatal("exact output binding identity failed")
	}
}

func TestObservedSequenceProvesOutputWithoutSyncOutput(t *testing.T) {
	m, f := sequenceFixture()
	f.OutputVerified = false
	f.OutputGeneration = 0
	got := m.Associate(f, 1)
	if !got.OutputVerified || got.RecoveredMSC != 40 || got.MSC != f.MSC {
		t.Fatalf("%+v", got)
	}
}
func TestObservedKernelPeriod(t *testing.T) {
	m := new(SequenceMatcher)
	for i := uint64(0); i < 40; i++ {
		m.Add(SequenceSample{9000000000000 + i*3, 900000000000000000 + int64(i)*12501042, 1})
	}
	period, ok := m.PeriodNS()
	if !ok || period < 4167013 || period > 4167015 {
		t.Fatal(period, ok)
	}
	m.Invalidate()
	if _, ok = m.PeriodNS(); ok {
		t.Fatal("invalidated period accepted")
	}
}

func TestObservedKernelPeriodUnavailable(t *testing.T) {
	for _, kind := range []string{"short", "stale", "busy"} {
		t.Run(kind, func(t *testing.T) {
			m, _ := sequenceFixture()
			switch kind {
			case "short":
				m = new(SequenceMatcher)
				m.Add(SequenceSample{1, 1000, 1})
			case "stale":
				m.lastSample = time.Now().Add(-time.Second)
			case "busy":
				m.mu.Lock()
				defer m.mu.Unlock()
			}
			if _, ok := m.PeriodNS(); ok {
				t.Fatal("unavailable hardware history accepted")
			}
		})
	}
}

// Pairwise covariance is independent of the production centered-mean fit.
func independentKernelPeriod(m *SequenceMatcher) float64 {
	var xx, xy float64
	for i := 0; i < m.count; i++ {
		for j := 0; j < i; j++ {
			a, b := m.samples[i], m.samples[j]
			var x float64
			if a.MSC >= b.MSC {
				x = float64(a.MSC - b.MSC)
			} else {
				x = -float64(b.MSC - a.MSC)
			}
			y := float64(a.TimestampNS - b.TimestampNS)
			xx += x * x
			xy += x * y
		}
	}
	return xy / xx
}
func TestObservedKernelPeriodCacheWrapDrift(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	m := new(SequenceMatcher)
	for i := uint64(1); i <= 1100; i++ {
		m.Add(SequenceSample{9000000000000 + i, 900000000000000000 + int64(i)*4166667 + int64(i*i)*5, 1})
		if i != 40 && i != 600 && i != 1100 {
			continue
		}
		if m.periodCached {
			t.Fatal("accepted event kept cached fit")
		}
		got, ok := m.PeriodNS()
		want := independentKernelPeriod(m)
		if !ok || math.Abs(got-want) > 1e-4 {
			t.Fatal(i, got, want, ok)
		}
		if !m.periodCached {
			t.Fatal("fit was not cached")
		}
		if n := testing.AllocsPerRun(100, func() { m.PeriodNS() }); n != 0 {
			t.Fatal(n)
		}
		last := m.samples[(m.next+len(m.samples)-1)%len(m.samples)]
		m.lastSample = time.Now().Add(-time.Second)
		if _, ok := m.PeriodNS(); ok {
			t.Fatal("cached stale fit accepted")
		}
		m.Add(last)
		if !m.periodCached {
			t.Fatal("duplicate invalidated fit")
		}
		if after, ok := m.PeriodNS(); !ok || after != got {
			t.Fatal("duplicate did not refresh fit freshness", after, ok)
		}
	}
	last := m.samples[(m.next+len(m.samples)-1)%len(m.samples)]
	last.Generation++
	m.Add(last)
	if _, ok := m.PeriodNS(); ok {
		t.Fatal("cached fit survived generation invalidation")
	}
}
