//go:build race

package testenv

import "testing"

func TestNumericPolicyInRaceBuild(t *testing.T) {
	r := &recorder{}
	SkipNumericRace(r)
	if r.skipped != true {
		t.Fatalf("numeric skip=%t in race build", r.skipped)
	}
}
