package player

import (
	"beamplay/internal/clock"
	"testing"
)

// Guard the sampled clock inputs: a wrong modular inverse can quietly test
// different hand-off positions while leaving a freshly generated table green.
func TestGoldenCaseCoverage(t *testing.T) {
	phases := map[clock.Rational]map[uint64]bool{}
	off := 0
	for _, c := range goldenCases() {
		if !c.beam {
			off++
			continue
		}
		p := clock.PhaseNumerator(c.msc, c.fph)
		if c.msc >= c.fph.Num {
			t.Fatalf("%s: MSC outside first repeat", c.name)
		}
		if phases[c.fph] == nil {
			phases[c.fph] = map[uint64]bool{}
		}
		if phases[c.fph][p] {
			t.Fatalf("%s: duplicate phase %d", c.name, p)
		}
		phases[c.fph][p] = true
	}
	if off != 1 || len(phases) != 4 {
		t.Fatalf("%d beam-off cases, %d ratios", off, len(phases))
	}
	for r, ps := range phases {
		if r.Num != 2001 {
			if uint64(len(ps)) != r.Num {
				t.Errorf("%s: %d phases, want complete repeat of %d", r, len(ps), r.Num)
			}
			continue
		}
		if len(ps) != 16 || !ps[0] || !ps[2000] || !ps[1] || !ps[999] || !ps[1000] || !ps[1001] || !ps[1999] {
			t.Error("2.001 sample must include 16 distinct phases, both ends and top/middle/bottom hand-offs")
		}
	}
}
