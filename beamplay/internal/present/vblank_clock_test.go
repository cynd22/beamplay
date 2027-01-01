package present

import (
	"beamplay/internal/testenv"
	"math"
	"os"
	"strings"
	"testing"
)

func vblankSample(index uint64, hz float64) Feedback {
	return Feedback{MSC: 999999, PresentID: index * 7, TimestampNS: int64(math.Round(float64(index) * 1e9 / hz)), RefreshNS: uint32(math.Round(1e9 / hz)), HardwareClock: true, VSync: true}
}
func TestVblankDerivedAndGaps(t *testing.T) {
	c, _ := NewVblankClock(1e9 / 240)
	for i := uint64(1); i <= 100; i++ {
		if i == 40 || i == 41 {
			continue
		}
		f := vblankSample(i, 239.98)
		f.TimestampNS += int64(i%3) - 1
		if err := c.Observe(f); err != nil {
			t.Fatal(err)
		}
	}
	hz, ok := c.RefreshHz()
	if !ok || math.Abs(hz-239.98) > 0.00001 || c.LastIndex() != 100 || c.Missed() != 2 || c.TargetMSC() != 101 {
		t.Fatalf("hz=%v ok=%v index=%v missed=%v", hz, ok, c.LastIndex(), c.Missed())
	}
	if c.PhaseSource() != "hardware-timestamp" {
		t.Fatal(c.PhaseSource())
	}
}
func TestVblankKernelPriorityAndHandoffs(t *testing.T) {
	c, _ := NewVblankClock(1e9 / 240)
	for i := uint64(1); i <= 40; i++ {
		if err := c.Observe(vblankSample(i, 240)); err != nil {
			t.Fatal(err)
		}
	}
	for i := uint64(41); i <= 50; i++ {
		f := vblankSample(i, 240)
		f.RecoveredMSC = 1000 + i
		if err := c.Observe(f); err != nil {
			t.Fatal(err)
		}
		if c.LastIndex() != i {
			t.Fatal("promotion jumped phase", c.LastIndex())
		}
	}
	for i := uint64(51); i <= 60; i++ {
		f := vblankSample(i, 240)
		if i >= 56 {
			f.RecoveredMSC = 2000 + i
		}
		if err := c.Observe(f); err != nil {
			t.Fatal(err)
		}
		if c.LastIndex() != i {
			t.Fatal("handoff jumped phase", c.LastIndex())
		}
	}
	c2, _ := NewVblankClock(1e9 / 240)
	f := vblankSample(1, 240)
	f.RecoveredMSC = 500
	f.OutputVerified = false
	if err := c2.Observe(f); err != nil {
		t.Fatal(err)
	}
	if c2.LastIndex() != 500 || c2.PhaseSource() != "kernel-drm" {
		t.Fatal("exact DRM association not preferred")
	}
}
func TestVblankResidualBoundaryAndRequalification(t *testing.T) {
	for _, tc := range []struct {
		fraction float64
		reset    bool
	}{{.25, false}, {.25001, true}} {
		c, _ := NewVblankClock(4e6)
		for i := uint64(1); i <= 32; i++ {
			f := vblankSample(i, 250)
			if err := c.Observe(f); err != nil {
				t.Fatal(err)
			}
		}
		f := vblankSample(33, 250)
		f.TimestampNS += int64(tc.fraction * 4e6)
		if err := c.Observe(f); err != nil {
			t.Fatal(err)
		}
		if (c.Discontinuities() != 0) != tc.reset {
			t.Fatalf("fraction %v discontinuities %v", tc.fraction, c.Discontinuities())
		}
		if tc.reset {
			if c.TargetMSC() != 0 || !c.Annotate(f).Discontinuity {
				t.Fatal("resync not visible or qualified too early")
			}
			for i := uint64(34); i <= 65; i++ {
				f := vblankSample(i, 250)
				f.TimestampNS += int64(tc.fraction * 4e6)
				if err := c.Observe(f); err != nil {
					t.Fatal(err)
				}
			}
			if c.TargetMSC() == 0 {
				t.Fatal("failed to requalify")
			}
		}
	}
}
func TestVblankWrongOutputStickyAndFlags(t *testing.T) {
	c, _ := NewVblankClock(1e9 / 240)
	for i := uint64(1); i <= 32; i++ {
		f := vblankSample(i, 240)
		_ = c.Observe(f)
	}
	f := vblankSample(33, 240)
	f.VSync = false
	if err := c.Observe(f); err != nil || c.TargetMSC() != 0 {
		t.Fatal("missing vsync must nonfatally disqualify")
	}
	for i := uint64(34); i <= 65; i++ {
		_ = c.Observe(vblankSample(i, 240))
	}
	if c.TargetMSC() == 0 {
		t.Fatal("failed to recover flags")
	}
	f = vblankSample(66, 144)
	if c.Observe(f) != errVblankOutput {
		t.Fatal("HDMI rate accepted")
	}
	if c.Observe(vblankSample(67, 240)) != errVblankOutput || c.TargetMSC() != 0 {
		t.Fatal("wrong output latch recovered")
	}
}

func TestVblankBlockReasonLoggedOnce(t *testing.T) {
	for _, refresh := range []uint32{0, 16666667} {
		log, err := os.CreateTemp(t.TempDir(), "stderr")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { log.Close() })
		old := os.Stderr
		os.Stderr = log
		t.Cleanup(func() { os.Stderr = old })
		c, _ := NewVblankClock(1e9 / 240)
		d := NativeDisplay{Clock: c}
		f := vblankSample(1, 240)
		f.RefreshNS = refresh
		var out Events
		d.observeFeedback(&out, f)
		if !c.WrongOutput() || !out.FeedbackFailed || !out.PropertiesChanged || out.PropertiesReason != c.TimingReason() || out.TimingReason != c.TimingReason() {
			t.Fatalf("block not surfaced: %+v", out)
		}
		if refresh == 0 && !strings.Contains(out.TimingReason, "interval is zero") {
			t.Fatal(out.TimingReason)
		}
		reason := c.TimingReason()
		c.Requalify("new file")
		_ = c.SetExpectedPeriodNS(1e9 / 240)
		for i := uint64(2); i <= 64; i++ {
			if c.Observe(vblankSample(i, 240)) != errVblankOutput || c.TimingReason() != reason || c.TargetMSC() != 0 {
				t.Fatal("block recovered or lost its reason")
			}
		}
		os.Stderr = old
		got, err := os.ReadFile(log.Name())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(got), "event=timing_blocked ") != 1 || !strings.Contains(string(got), reason) {
			t.Fatalf("block log: %q", got)
		}
	}
}
func TestVblankOverflowNonmonotonicAndMissedPersistence(t *testing.T) {
	c, _ := NewVblankClock(4e6)
	f := vblankSample(1, 250)
	f.RecoveredMSC = math.MaxUint64 - 2
	_ = c.Observe(f)
	f = vblankSample(3, 250)
	f.RecoveredMSC = math.MaxUint64
	_ = c.Observe(f)
	if c.Missed() != 1 {
		t.Fatal(c.Missed())
	}
	f = vblankSample(4, 250)
	_ = c.Observe(f)
	if c.Discontinuities() != 1 || c.Missed() != 1 {
		t.Fatal("overflow must resync preserving misses")
	}
	_ = c.Observe(f)
	if c.Discontinuities() != 2 {
		t.Fatal("nonmonotonic timestamp did not resync")
	}
}
func TestVblankNoAlloc(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	c, _ := NewVblankClock(4e6)
	i := uint64(0)
	alloc := testing.AllocsPerRun(1000, func() {
		i++
		if err := c.Observe(vblankSample(i, 250)); err != nil {
			panic(err)
		}
		_, _ = c.RefreshHz()
		_ = c.TargetMSC()
	})
	if alloc != 0 {
		t.Fatal(alloc)
	}
}
func TestVblankInvalidPeriod(t *testing.T) {
	for _, p := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if _, err := NewVblankClock(p); err == nil {
			t.Fatal(p)
		}
	}
}

func TestVblankRefreshIdentityBoundary(t *testing.T) {
	for _, tc := range []struct {
		refresh uint32
		refused bool
	}{{4000000, false}, {4004000, false}, {3996000, false}, {4004001, true}, {3995999, true}, {0, true}} {
		c, _ := NewVblankClock(4e6)
		f := vblankSample(1, 250)
		f.RefreshNS = tc.refresh
		err := c.Observe(f)
		if (err == errVblankOutput) != tc.refused || c.WrongOutput() != tc.refused {
			t.Fatalf("refresh=%d err=%v refused=%v", tc.refresh, err, c.WrongOutput())
		}
	}
}
func TestVblankExpectedPeriodIndependentOfRegression(t *testing.T) {
	c, _ := NewVblankClock(4e6)
	// Even a consistent hardware presentation regression cannot rewrite the
	// selected output's independent refresh identity.
	for i := uint64(1); i <= 40; i++ {
		f := vblankSample(i, 250.2)
		f.RefreshNS = 4000000
		if err := c.Observe(f); err != nil {
			t.Fatal(err)
		}
	}
	hz, ok := c.RefreshHz()
	if !ok || math.Abs(hz-250.2) > 0.0001 {
		t.Fatal(hz, ok)
	}
	f := vblankSample(41, 250.2)
	f.RefreshNS = 3993000
	if c.Observe(f) != errVblankOutput {
		t.Fatal("regression replaced independent identity")
	}
	c2, _ := NewVblankClock(4e6)
	if err := c2.SetExpectedPeriodNS(1e9 / 240); err != nil {
		t.Fatal(err)
	}
	if err := c2.Observe(vblankSample(1, 240)); err != nil {
		t.Fatal(err)
	}
	if err := c2.SetExpectedPeriodNS(math.NaN()); err == nil {
		t.Fatal("invalid expected period accepted")
	}
	if err := c2.Observe(vblankSample(2, 250)); err != errVblankOutput {
		t.Fatal("new independent period not used", err)
	}
}
