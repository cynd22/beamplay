package testenv

import "testing"

type recorder struct{ skipped bool }

func (*recorder) Helper()       {}
func (r *recorder) Skip(...any) { r.skipped = true }

func TestResourcesRequireExplicitSwitch(t *testing.T) {
	for _, value := range []string{"", "0", "true", "1"} {
		t.Setenv("BEAMPLAY_NO_GPU", value)
		for _, require := range []func(test){RequireGPU, RequireLocalSocket} {
			r := &recorder{}
			require(r)
			if r.skipped != (value == "1") {
				t.Fatalf("switch %q: skip=%t", value, r.skipped)
			}
		}
	}
}

func TestSanitizerRequiresExplicitSwitch(t *testing.T) {
	for _, value := range []string{"", "0", "true", "1"} {
		t.Setenv("BEAMPLAY_SANITIZE", value)
		r := &recorder{}
		SkipUnderSanitizer(r, "instrumentation changes allocation counts")
		if r.skipped != (value == "1") {
			t.Fatalf("switch %q: skip=%t", value, r.skipped)
		}
	}
}
