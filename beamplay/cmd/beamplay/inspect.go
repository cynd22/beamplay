package main

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

// inspectJSON is the `inspect --json` object (ui/PROTOCOL.md section 2).
type inspectJSON struct {
	Path            string           `json:"path"`
	Duration        float64          `json:"duration"`
	Start           float64          `json:"start"`
	Width           int              `json:"width"`
	Height          int              `json:"height"`
	FrameRate       string           `json:"frame_rate"`
	VFR             bool             `json:"vfr"`
	Codec           string           `json:"codec"`
	FieldOrder      string           `json:"field_order"`
	Color           inspectColor     `json:"color"`
	AudioTracks     []inspectAudio   `json:"audio_tracks"`
	SubtitleTracks  []inspectSub     `json:"subtitle_tracks"`
	SidecarSubtitle *string          `json:"sidecar_subtitle"`
	Chosen          inspectSelected  `json:"chosen"`
	Chapters        []inspectChapter `json:"chapters"`
}
type inspectChapter struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Title string  `json:"title"`
}
type inspectColor struct {
	Primaries string `json:"primaries"`
	Transfer  string `json:"transfer"`
	Matrix    string `json:"matrix"`
	Range     string `json:"range"`
}
type inspectAudio struct {
	Index    int    `json:"index"`
	Lang     string `json:"lang"`
	Title    string `json:"title"`
	Codec    string `json:"codec"`
	Channels int    `json:"channels"`
	Default  bool   `json:"default"`
}
type inspectSub struct {
	Index     int    `json:"index"`
	Lang      string `json:"lang"`
	Title     string `json:"title"`
	Codec     string `json:"codec"`
	Default   bool   `json:"default"`
	Forced    bool   `json:"forced"`
	Bitmap    bool   `json:"bitmap"`
	SignsOnly bool   `json:"signs_only"`
}
type inspectSelected struct {
	AudioTrack    *int            `json:"audio_track"`
	SubtitleTrack subs.TrackIndex `json:"subtitle_track"`
}

// fieldOrderNames follows FFmpeg's AVFieldOrder.
var fieldOrderNames = []string{"unknown", "progressive", "tt", "bb", "tb", "bt"}

// inspect handles `inspect FILE` (metadata JSON, unchanged) and
// `inspect --json [--config PATH] FILE` (the UI's stable schema).
func inspect(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the stable UI schema (ui/PROTOCOL.md)")
	cfgPath := fs.String("config", "", "configuration file for chosen tracks; default $XDG_CONFIG_HOME/beamplay/config.toml")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		if *asJSON {
			return inspectFail(stdout, errors.New("inspect requires FILE"))
		}
		return fmt.Errorf("inspect requires FILE")
	}
	path := fs.Arg(0)
	if !*asJSON {
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		d, e := media.Open(abs)
		if e != nil {
			return e
		}
		defer d.Close()
		// Subtitle tracks go to stderr so stdout stays the metadata JSON.
		if streams, e := d.SubtitleStreams(); e == nil {
			fmt.Fprintf(stderr, "subtitle_tracks=%s sidecar=%q\n", subs.Describe(streams), subs.FindSidecar(path))
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(d.Metadata())
	}
	out, err := inspectFile(path, *cfgPath)
	if err != nil {
		return inspectFail(stdout, err)
	}
	return writeJSON(stdout, out)
}

func inspectFail(stdout io.Writer, err error) error {
	writeJSON(stdout, map[string]string{"error": err.Error()})
	return err
}

func inspectFile(path, cfgPath string) (inspectJSON, error) {
	if cfgPath == "" {
		p, err := defaultConfigPath()
		if err != nil {
			return inspectJSON{}, err
		}
		cfgPath = p
	}
	c, err := config.Load(cfgPath)
	if err != nil {
		return inspectJSON{}, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return inspectJSON{}, err
	}
	d, err := media.Open(abs)
	if err != nil {
		return inspectJSON{}, err
	}
	defer d.Close()
	m := d.Metadata()
	out := inspectJSON{
		Path: abs, Duration: m.Duration.Seconds(), Start: m.Start.Seconds(),
		Width: m.Width, Height: m.Height, FrameRate: m.FrameRate.String(),
		VFR: m.Cadence == media.Variable, Codec: m.Codec, FieldOrder: "unknown",
		Color:          inspectColor{Primaries: m.Color.Primaries, Transfer: m.Color.Transfer, Matrix: m.Color.Matrix, Range: m.Color.Range},
		AudioTracks:    []inspectAudio{},
		SubtitleTracks: []inspectSub{},
		Chapters:       []inspectChapter{},
		Chosen:         inspectSelected{SubtitleTrack: -1},
	}
	if m.FieldOrder >= 0 && m.FieldOrder < len(fieldOrderNames) {
		out.FieldOrder = fieldOrderNames[m.FieldOrder]
	}
	chapters, err := d.Chapters()
	if err != nil {
		return inspectJSON{}, err
	}
	for _, c := range chapters {
		out.Chapters = append(out.Chapters, inspectChapter{Start: c.Start, End: c.End, Title: c.Title})
	}
	audioStreams, err := d.AudioStreams()
	if err != nil {
		return inspectJSON{}, err
	}
	for _, a := range audioStreams {
		out.AudioTracks = append(out.AudioTracks, inspectAudio{Index: a.Index, Lang: a.Language, Title: a.Title, Codec: a.Codec, Channels: a.Channels, Default: a.Default})
	}
	subStreams, err := d.SubtitleStreams()
	if err != nil {
		return inspectJSON{}, err
	}
	for _, s := range subStreams {
		out.SubtitleTracks = append(out.SubtitleTracks, inspectSub{Index: s.Index, Lang: s.Language, Title: s.Title, Codec: s.Codec, Default: s.Default, Forced: s.Forced, Bitmap: s.Bitmap, SignsOnly: subs.SignsOnly(s.Title)})
	}
	// Subtitles: the same choice play makes with no subtitle flags.
	sidecar := subs.FindSidecar(abs)
	if sidecar != "" {
		out.SidecarSubtitle = &sidecar
		out.Chosen.SubtitleTrack = subs.SidecarTrack
	}
	if choice, err := subs.Choose(subStreams, sidecar, subs.Options{}); err == nil && choice.Source == "embedded" {
		i := choice.Stream.Index
		out.Chosen.SubtitleTrack = subs.TrackIndex(i)
	}
	// Audio: open the decoder play would open, so the choice is FFmpeg's and
	// the shim's, not a reimplementation.
	if len(audioStreams) > 0 {
		if dec, err := audio.OpenDecoder(abs, c.AudioLang); err == nil {
			stream := chosenAudioStream(dec.Stream())
			dec.Close()
			for _, a := range audioStreams {
				if a.Stream == stream {
					i := a.Index
					out.Chosen.AudioTrack = &i
				}
			}
		}
	}
	return out, nil
}

// chosenAudioStream parses audio.Decoder.Stream ("1 jpn") to the container
// stream index, or -1.
func chosenAudioStream(s string) int {
	f, _, _ := strings.Cut(s, " ")
	n, err := strconv.Atoi(f)
	if err != nil {
		return -1
	}
	return n
}
