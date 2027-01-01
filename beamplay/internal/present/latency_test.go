package present

import "testing"

func TestMatchedMonotonicSubmissionLatency(t *testing.T) {
	f := Feedback{PresentID: 81, MSC: 1001, SubmitNS: 9_000_000_000, SubmitReturnNS: 9_000_100_000, PresentCallNS: 9_000_500_000, TimestampNS: 9_010_000_000, HardwareClock: true}
	if latency, err := SubmissionLatency(f); err != nil || latency != 10_000_000 {
		t.Fatal(latency, err)
	}
	// A driver call returning after the picture becomes visible is valid.
	f.SubmitReturnNS = f.TimestampNS + 1_000_000
	if _, err := SubmissionLatency(f); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Feedback){func(f *Feedback) { f.HardwareClock = false }, func(f *Feedback) { f.Discarded = true }, func(f *Feedback) { f.PresentID = 0 }, func(f *Feedback) { f.SubmitNS = 0 }, func(f *Feedback) { f.TimestampNS = f.PresentCallNS - 1 }} {
		bad := f
		change(&bad)
		if _, err := SubmissionLatency(bad); err == nil {
			t.Fatal(bad)
		}
	}
}
func TestNativeSubmitHooksUseExactPFNsAndThreadScope(t *testing.T) {
	f, ok := testNativeSubmitHooks()
	if !ok {
		t.Fatal("native forwarding/TLS fixture failed")
	}
	if f.PresentID != 99 {
		t.Fatal(f)
	}
	if latency, err := SubmissionLatency(f); err != nil || latency < 1234567 {
		t.Fatal(f, latency, err)
	}
}

func TestWakeLatency(t *testing.T) {
	f := Feedback{WakeScanoutNS: 5_000_000_000, RenderBeginNS: 5_000_300_000, PresentReturnNS: 5_000_900_000}
	if b, p, ok := WakeLatency(f); !ok || b != 300_000 || p != 900_000 {
		t.Fatal(b, p, ok)
	}
	// A wake measured before its scanout is a clock bug and must stay
	// visible as a negative value, not be clamped or dropped.
	f.RenderBeginNS = 4_999_000_000
	f.PresentReturnNS = 4_999_100_000
	if b, _, ok := WakeLatency(f); !ok || b != -1_000_000 {
		t.Fatal(b, ok)
	}
	for _, change := range []func(*Feedback){func(f *Feedback) { f.WakeScanoutNS = 0 }, func(f *Feedback) { f.RenderBeginNS = 0 }, func(f *Feedback) { f.PresentReturnNS = f.RenderBeginNS - 1 }} {
		bad := f
		change(&bad)
		if _, _, ok := WakeLatency(bad); ok {
			t.Fatal(bad)
		}
	}
}
