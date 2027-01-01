package main

import (
	"beamplay/internal/player"
	"beamplay/internal/present"
	"testing"
)

func TestPacingLogMatchesIDAndForcesRows(t *testing.T) {
	p := &presentLog{rows: make(chan presentLogRow, 4)}
	p.RecordPacing(9, player.PacingDecision{ActualSubmitNS: 123, DeferredJobs: 2, DeferredNS: 456})
	for _, id := range []uint64{9, 10} {
		p.record(present.Events{Presented: true, Feedback: present.Feedback{PresentID: id, TimestampNS: 1}})
	}
	x := <-p.rows
	if x.Pacing == nil || x.Pacing.ActualSubmitNS != 123 || x.Pacing.DeferredJobs != 2 {
		t.Fatalf("%+v", x.Pacing)
	}
	if len(p.rows) != 0 {
		t.Fatal("ordinary sampling changed")
	}
	p.RecordPacing(73, player.PacingDecision{})
	if p.pacingFor(9) != nil {
		t.Fatal("ring overwrite returned another ID")
	}
}
