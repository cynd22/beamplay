package subs_test

import (
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// This probe also runs unchanged against the pre-feature revision. Hash the
// actual atlas and colour/geometry bytes, not just whether text was drawn.
func TestLegacySubtitleBytes(t *testing.T) {
	// Generate these lines with this same probe on the base revision. Keep
	// the expected file local: libass and installed font versions affect it.
	var expected []string
	if path := os.Getenv("BEAMPLAY_SUBS_BASELINE"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		expected = strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(expected) != 10 {
			t.Fatal("expected 10 pre-feature subtitle fingerprints")
		}
	}
	row := 0
	mkv := subtest.TracksFixture(t)
	_, streams, fonts := streamsOf(t, mkv)
	for _, i := range []int{0, 1} {
		cfg := subs.Config{FrameWidth: 640, FrameHeight: 480, StorageWidth: 320, StorageHeight: 240}
		r, err := subs.LoadTrack(context.Background(), mkv, streams[i], fonts, cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, at := range []time.Duration{0, 600 * time.Millisecond, 1500 * time.Millisecond, 2400 * time.Millisecond, 3 * time.Second} {
			r.Render(at)
			a, w, h, rows, p := r.Overlay()
			data, err := json.Marshal(struct {
				Atlas               []byte
				Width, Height, Rows int
				Parts               []float32
			}{a, w, h, rows, p})
			if err != nil {
				t.Fatal(err)
			}
			line := fmt.Sprintf("legacy stream=%d at=%v sha256=%x", i, at, sha256.Sum256(data))
			t.Log(line)
			if expected != nil && line != expected[row] {
				t.Errorf("pre-feature bytes changed: %s; want %s", line, expected[row])
			}
			row++
		}
		r.Close()
	}
}
