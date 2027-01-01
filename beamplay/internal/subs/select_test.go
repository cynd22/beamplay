package subs

import (
	"beamplay/internal/media"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Two subtitle layouts: a signs-only track flagged
// default first, the full dialogue track later, a PGS bitmap track in between in the second layout.
var signsFirst = []media.SubtitleStream{
	{Index: 0, Stream: 3, Codec: "ass", ASS: true, Default: true, Title: "Signs & Songs - ENG (ASS)"},
	{Index: 1, Stream: 4, Codec: "ass", ASS: true, Title: "Dialog - ENG (ASS)"},
}
var mixedTracks = []media.SubtitleStream{
	{Index: 0, Stream: 3, Codec: "ass", ASS: true, Default: true, Title: "S&S"},
	{Index: 1, Stream: 4, Codec: "hdmv_pgs_subtitle", Bitmap: true},
	{Index: 2, Stream: 5, Codec: "ass", ASS: true, Forced: true, Title: "Dialog - ENG"},
}
var bitmapDefault = []media.SubtitleStream{
	{Index: 0, Stream: 2, Codec: "hdmv_pgs_subtitle", Bitmap: true, Default: true},
	{Index: 1, Stream: 3, Codec: "ass", ASS: true},
	{Index: 2, Stream: 4, Codec: "ass", ASS: true, Default: true},
}

func TestChooseOrder(t *testing.T) {
	cases := []struct {
		name    string
		streams []media.SubtitleStream
		sidecar string
		opts    Options
		source  string
		stream  int
		err     bool
	}{
		{"dialogue over signs default", signsFirst, "", Options{}, "embedded", 4, false},
		{"mixed tracks dialogue over S&S default", mixedTracks, "", Options{}, "embedded", 5, false},
		{"signs-only file falls back to default", []media.SubtitleStream{{Index: 0, Stream: 3, ASS: true, Title: "Signs"}, {Index: 1, Stream: 4, ASS: true, Default: true, Title: "Songs"}}, "", Options{}, "embedded", 4, false},
		{"default skips bitmap", bitmapDefault, "", Options{}, "embedded", 4, false},
		{"first ASS without default", []media.SubtitleStream{{Index: 0, Stream: 2, Codec: "hdmv_pgs_subtitle", Bitmap: true}, {Index: 1, Stream: 3, ASS: true}, {Index: 2, Stream: 4, ASS: true}}, "", Options{}, "embedded", 3, false},
		{"track flag", signsFirst, "", Options{Track: 1, HasTrack: true}, "embedded", 4, false},
		{"track zero is explicit", signsFirst[1:], "", Options{Track: 0, HasTrack: true}, "embedded", 4, false},
		{"mixed tracks dialog", mixedTracks, "", Options{Track: 2, HasTrack: true}, "embedded", 5, false},
		{"track beats sidecar", signsFirst, "/x/a.ass", Options{Track: 1, HasTrack: true}, "embedded", 4, false},
		{"bitmap track refused", mixedTracks, "", Options{Track: 1, HasTrack: true}, "none", 0, true},
		{"track out of range", signsFirst, "", Options{Track: 2, HasTrack: true}, "none", 0, true},
		{"sidecar beats embedded", signsFirst, "/x/a.ass", Options{}, "file", 0, false},
		{"explicit file", signsFirst, "/x/a.ass", Options{File: "/y/b.ass"}, "file", 0, false},
		{"no-subs beats all", signsFirst, "/x/a.ass", Options{Disabled: true, File: "/y/b.ass", Track: 1, HasTrack: true}, "none", 0, false},
		{"bitmap only", mixedTracks[1:2], "", Options{}, "none", 0, false},
		{"nothing", nil, "", Options{}, "none", 0, false},
	}
	for _, c := range cases {
		got, err := Choose(c.streams, c.sidecar, c.opts)
		if (err != nil) != c.err {
			t.Errorf("%s: err %v", c.name, err)
			continue
		}
		if got.Source != c.source || (c.source == "embedded" && got.Stream.Stream != c.stream) {
			t.Errorf("%s: got %+v", c.name, got)
		}
		if c.name == "explicit file" && got.File != "/y/b.ass" {
			t.Errorf("explicit file lost: %+v", got)
		}
		if got.Source != "none" && got.Reason == "" {
			t.Errorf("%s: choice has no reason", c.name)
		}
	}
	if d := Describe(mixedTracks); !strings.Contains(d, `2:ass::"Dialog - ENG":forced`) {
		t.Errorf("describe: %s", d)
	}
}

func TestFindSidecar(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "Show - S01E01.mkv")
	touch := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	touch("Show - S01E01.mkv")
	if got := FindSidecar(video); got != "" {
		t.Fatalf("no sidecar expected, got %q", got)
	}
	touch("Show - S01E02.ass")     // other episode
	touch("show - s01e01.ass")     // basename case differs
	touch("Show - S01E01.en.ass")  // not the same basename
	touch("Show - S01E01.mkv.ass") // not the same basename
	if got := FindSidecar(video); got != "" {
		t.Fatalf("near-miss names must not match, got %q", got)
	}
	touch("Show - S01E01.SSA")
	if got := FindSidecar(video); got != filepath.Join(dir, "Show - S01E01.SSA") {
		t.Fatalf("ssa (any case) expected, got %q", got)
	}
	touch("Show - S01E01.ass")
	if got := FindSidecar(video); got != filepath.Join(dir, "Show - S01E01.ass") {
		t.Fatalf(".ass preferred, got %q", got)
	}
}

func TestColorMatrix(t *testing.T) {
	apply := func(m [12]float32, rgb [3]float64) [3]float64 {
		var out [3]float64
		for r := 0; r < 3; r++ {
			out[r] = float64(m[4*r])*rgb[0] + float64(m[4*r+1])*rgb[1] + float64(m[4*r+2])*rgb[2] + float64(m[4*r+3])
		}
		return out
	}
	for _, c := range []struct {
		header       int
		matrix, rng  string
		identityWant bool
	}{
		{ycbcrBT601TV, "smpte170m", "tv", true}, // untagged SD -> 601
		{ycbcrBT709TV, "bt709", "tv", true},     // tagged HD
		{ycbcrNone, "bt709", "tv", true},
		{ycbcrDefault, "smpte170m", "tv", true},
		{ycbcrBT601TV, "gbr", "pc", true},
		{ycbcrBT601TV, "bt709", "tv", false},
		{ycbcrDefault, "bt709", "tv", false},
	} {
		m, note := ColorMatrix(c.header, c.matrix, c.rng)
		if (m == identity) != c.identityWant {
			t.Errorf("header %d video %s: identity=%t (%s)", c.header, c.matrix, m == identity, note)
		}
		// Neutral greys are matrix-independent with equal levels.
		for _, g := range []float64{0, .5, 1} {
			out := apply(m, [3]float64{g, g, g})
			for _, v := range out {
				if math.Abs(v-g) > 1e-5 {
					t.Errorf("header %d video %s: grey %g -> %v", c.header, c.matrix, g, out)
				}
			}
		}
	}
	// Red typeset against a 601 decode, shown on 709-decoded video: the
	// converted colour has the same Y'CbCr under 709 as red under 601, so
	// in particular its 709 luma equals red's 601 luma.
	m, _ := ColorMatrix(ycbcrBT601TV, "bt709", "tv")
	out := apply(m, [3]float64{1, 0, 0})
	y601 := .299*1.0 + .587*0 + .114*0
	y709 := .2126*out[0] + .7152*out[1] + .0722*out[2]
	if math.Abs(y601-y709) > 1e-4 {
		t.Errorf("luma not preserved across matrices: %v (601 %g, 709 %g)", out, y601, y709)
	}
}

func TestSubtitleSelectionJSON(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{{"null", -1}, {" null ", -1}, {"", -1}, {`"sidecar"`, SidecarTrack}, {"0", 0}, {"1.0", 1}, {"2e0", 2}} {
		got, err := ParseTrack([]byte(tc.raw))
		if err != nil || got != tc.want {
			t.Errorf("parse %q = %d, %v; want %d", tc.raw, got, err, tc.want)
		}
		raw, err := TrackIndex(got).MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		again, err := ParseTrack(raw)
		if err != nil || again != got {
			t.Fatalf("round trip %s: %d %v", raw, again, err)
		}
	}
	for _, raw := range []string{`"x"`, `"0"`, "true", "-1", "-2", "0.1", "1e40", "[]", "{}"} {
		if got, err := ParseTrack([]byte(raw)); err == nil {
			t.Errorf("accepted %q as %d", raw, got)
		}
	}
}
