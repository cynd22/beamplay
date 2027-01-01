package subs_test

import (
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Distinct simultaneous captions must survive FFmpeg's ASS conversion.
func TestSimultaneousTextEventsSurvive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "overlap.srt")
	script := ""
	for j, i := range []int{3, 10} {
		script += fmt.Sprintf("%d\n00:00:01,000 --> 00:00:03,000\nDistinct caption %d\n\n", j+1, i)
	}
	if err := os.WriteFile(path, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := subs.LoadTrack(context.Background(), path, media.SubtitleStream{Stream: 0, Text: true, Codec: "subrip"}, nil, loadCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got := r.Events(); got != 2 {
		t.Fatalf("loaded %d of 2 distinct simultaneous captions; conversion must preserve every event", got)
	}
}
