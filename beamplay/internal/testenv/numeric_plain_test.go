//go:build !race

package testenv

import "testing"

func TestNumericPolicyInPlainBuild(t *testing.T) {
	r := &recorder{}
	SkipNumericRace(r)
	if r.skipped != false {
		t.Fatalf("numeric skip=%t in plain build", r.skipped)
	}
}
