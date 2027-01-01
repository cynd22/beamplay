package subs

import (
	"beamplay/internal/media"
	"encoding/json"
	"testing"
)

// Accepted subtitle indices must round-trip, and successful embedded choices
// must be supported ASS streams.
func FuzzSubtitleSelection(f *testing.F) {
	for _, s := range []string{"null", `"sidecar"`, "0", "1.5", "9223372036854775807", "9007199254740993"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := ParseTrack(json.RawMessage(s))
		if err == nil {
			b, err := TrackIndex(n).MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			got, err := ParseTrack(b)
			if err != nil || got != n {
				t.Fatal("selection round trip failed")
			}
		}
		streams := []media.SubtitleStream{{Index: 0, ASS: true}, {Index: 1, ASS: false}}
		choice, err := Choose(streams, "sidecar.ass", Options{Track: n, HasTrack: true})
		if err == nil && choice.Source == "embedded" && !choice.Stream.ASS {
			t.Fatal("selected unsupported track")
		}
	})
}
