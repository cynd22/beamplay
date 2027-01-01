// Package subs renders ASS/SSA subtitles with libass into a coverage atlas
// that the GPU picture stage composites before the CRT signal stages.
// Everything here runs on the picture owner thread, never per refresh.
package subs

import (
	"beamplay/internal/media"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// SidecarTrack is the internal identity of the external script; wire values
// use "sidecar" so it cannot be mistaken for off (-1).
const SidecarTrack = -2

// TrackIndex is an embedded index, -1 off, or SidecarTrack.
type TrackIndex int

func (t TrackIndex) MarshalJSON() ([]byte, error) {
	if t == SidecarTrack {
		return []byte(`"sidecar"`), nil
	}
	if t < 0 {
		return []byte("null"), nil
	}
	return []byte(strconv.Itoa(int(t))), nil
}

// ParseTrack accepts the subtitle selection used by control commands.
func ParseTrack(raw json.RawMessage) (int, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return -1, nil
	}
	var name string
	if json.Unmarshal(raw, &name) == nil && name == "sidecar" {
		return SidecarTrack, nil
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil && n >= 0 && n < float64(int(^uint(0)>>1)) && n == float64(int(n)) {
		return int(n), nil
	}
	return -1, fmt.Errorf("subtitle selection must be a track index, sidecar or null")
}

// ExternalFile returns the explicit --sub script, else the same-name sidecar.
// It also lists the script when subtitles start off or on an embedded track.
func ExternalFile(video string, o Options) string {
	if o.File != "" {
		return o.File
	}
	return FindSidecar(video)
}

// Options are the user's subtitle choices (--no-subs, --sub, --sub-track).
type Options struct {
	Disabled bool
	// Track, when HasTrack, is an index among the file's subtitle streams.
	// The zero value picks automatically.
	Track    int
	HasTrack bool
	// File is an explicit external .ass/.ssa script.
	File string
	// Restyling preferences are copied from the launch config by the player.
	Style, Font string
}

// Choice is the subtitle source to render.
type Choice struct {
	Source string // "none", "embedded" or "file"
	Stream media.SubtitleStream
	File   string
	Reason string
}

// Choose applies, in order: --no-subs; --sub FILE; --sub-track N; a sidecar
// script next to the video; the first ASS track flagged default; the first
// ASS track. Bitmap tracks (PGS, VobSub) are listed but not rendered yet.
func Choose(streams []media.SubtitleStream, sidecar string, o Options) (Choice, error) {
	switch {
	case o.Disabled:
		return Choice{Source: "none", Reason: "--no-subs"}, nil
	case o.File != "":
		return Choice{Source: "file", File: o.File, Reason: "--sub"}, nil
	case o.HasTrack && o.Track == SidecarTrack:
		if sidecar == "" {
			return Choice{Source: "none"}, fmt.Errorf("no sidecar subtitle")
		}
		return Choice{Source: "file", File: sidecar, Reason: "--sub-track sidecar"}, nil
	case o.HasTrack:
		if o.Track < 0 || o.Track >= len(streams) {
			return Choice{Source: "none"}, fmt.Errorf("--sub-track %d: file has %d subtitle tracks", o.Track, len(streams))
		}
		s := streams[o.Track]
		if !s.ASS {
			return Choice{Source: "none"}, fmt.Errorf("--sub-track %d is %s; only ASS/SSA subtitles are rendered", o.Track, s.Codec)
		}
		return Choice{Source: "embedded", Stream: s, Reason: "--sub-track"}, nil
	case sidecar != "":
		return Choice{Source: "file", File: sidecar, Reason: "sidecar next to video"}, nil
	}
	// Fansub releases often flag a signs-only track default (meant for the
	// dub) and keep dialogue on another; with original-language audio the
	// dialogue track is what you want.
	for _, pass := range []struct {
		wantDefault bool
		reason      string
	}{{true, "first full-dialogue ASS track flagged default"}, {false, "first full-dialogue ASS track"}} {
		for _, s := range streams {
			if s.ASS && !SignsOnly(s.Title) && (!pass.wantDefault || s.Default) {
				return Choice{Source: "embedded", Stream: s, Reason: pass.reason}, nil
			}
		}
	}
	for _, s := range streams {
		if s.ASS && s.Default {
			return Choice{Source: "embedded", Stream: s, Reason: "first ASS track flagged default"}, nil
		}
	}
	for _, s := range streams {
		if s.ASS {
			return Choice{Source: "embedded", Stream: s, Reason: "first ASS track"}, nil
		}
	}
	reason := "no subtitle tracks"
	if len(streams) > 0 {
		reason = "no ASS/SSA tracks (bitmap subtitles not supported yet)"
	}
	return Choice{Source: "none", Reason: reason}, nil
}

// FindSidecar returns an .ass or .ssa file with the video's basename in the
// same directory (extension case ignored), or "".
func FindSidecar(video string) string {
	dir, name := filepath.Split(video)
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if dir == "" {
		dir = "."
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, ext := range []string{".ass", ".ssa"} {
		for _, e := range entries {
			n := e.Name()
			if !e.IsDir() && len(n) == len(base)+len(ext) && strings.HasPrefix(n, base) && strings.EqualFold(n[len(base):], ext) {
				return filepath.Join(dir, e.Name())
			}
		}
	}
	return ""
}

// Describe lists the tracks for the log: index:codec:lang:"title" plus flags.
func Describe(streams []media.SubtitleStream) string {
	parts := make([]string, 0, len(streams))
	for _, s := range streams {
		p := fmt.Sprintf("%d:%s:%s:%q", s.Index, s.Codec, s.Language, s.Title)
		if s.Default {
			p += ":default"
		}
		if s.Forced {
			p += ":forced"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ",")
}

// SignsOnly reports whether a track title marks a signs/songs-only track
// ("Signs & Songs", "S&S", "Signs", "Songs", "Forced").
func SignsOnly(title string) bool {
	t := strings.ToLower(title)
	if strings.Contains(t, "dialog") || strings.Contains(t, "full") {
		return false
	}
	for _, k := range []string{"sign", "song", "s&s", "forced"} {
		if strings.Contains(t, k) {
			return true
		}
	}
	return false
}
