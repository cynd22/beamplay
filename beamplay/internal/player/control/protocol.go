// Package control defines the player/UI JSON wire format. It has no socket,
// goroutine, renderer, or presenter dependency; player owns command execution.
package control

import (
	"beamplay/internal/config"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// ProtocolVersion is the hello "version".
const ProtocolVersion = 1

// Request is one shell → player command. Unknown fields are ignored.
type Request struct {
	ID      json.RawMessage `json:"id,omitempty"`
	Cmd     string          `json:"cmd"`
	To      *float64        `json:"to"`
	By      *float64        `json:"by"`
	Level   *float64        `json:"level"`
	Index   json.RawMessage `json:"index"`
	Code    *float64        `json:"code"`
	Paused  *bool           `json:"paused"`
	Muted   *bool           `json:"muted"`
	On      *bool           `json:"on"`
	Auto    bool            `json:"auto,omitempty"` // automatic beam start or restore
	Visible *bool           `json:"visible"`
	Action  string          `json:"action"`
	// tune save (with path, the shader file; name its "# name:" line)
	Name string `json:"name"`
	// load, look, tune save
	Path        string          `json:"path"`
	Start       *float64        `json:"start"`
	AudioTrack  *float64        `json:"audio_track"`
	SubTrack    json.RawMessage `json:"sub_track"` // absent, null (off), "sidecar", load-only "auto", or an index
	AudioOffset *float64        `json:"audio_offset"`
	// source (source.go): a bool or number sets the key, null drops it.
	Deband           json.RawMessage `json:"deband"`
	DebandIterations json.RawMessage `json:"deband_iterations"`
	DebandThreshold  json.RawMessage `json:"deband_threshold"`
	DebandRadius     json.RawMessage `json:"deband_radius"`
	DebandGrain      json.RawMessage `json:"deband_grain"`
	Deflicker        json.RawMessage `json:"deflicker"`
	DeflickerWindow  json.RawMessage `json:"deflicker_window"`
}

// Events (player → shell).

type Reply struct {
	Ev    string          `json:"ev"`
	ID    json.RawMessage `json:"id,omitempty"`
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	// Path is the file a tune save wrote.
	Path string `json:"path,omitempty"`
	// Details answers the details command.
	Details []Detail `json:"details,omitempty"`
}

// Detail is one row of the details page, ready to show.
type Detail struct {
	Section string `json:"section"`
	Name    string `json:"name"`
	Value   string `json:"value"`
}

// PlaylistStep asks the attached library to operate its playlist when the
// direct-mode controls own input.
type PlaylistStep struct {
	Ev        string `json:"ev"`
	Direction int    `json:"direction"`
}

// BeamChoice tells the attached library that the viewer switched the beam in
// the player's own controls, so it never undoes that by itself.
type BeamChoice struct {
	Ev string `json:"ev"`
	On bool   `json:"on"`
}

type Error struct {
	Ev    string `json:"ev"`
	Error string `json:"error"`
}

type Hello struct {
	Ev          string    `json:"ev"`
	Version     int       `json:"version"`
	File        string    `json:"file"`
	Duration    float64   `json:"duration"`
	Position    float64   `json:"position"`
	Presets     []string  `json:"presets"`
	Preset      int       `json:"preset"`
	Chapters    []Chapter `json:"chapters"`
	ControlKeys bool      `json:"control_keys"`
}

// Chapter is one entry of hello's (and inspect --json's) chapters.
type Chapter struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Title string  `json:"title"`
}

// TrackIndex is a track index that encodes as null when negative (none).
// It stays comparable, so status edges still compare with ==.
type TrackIndex int

func (t TrackIndex) MarshalJSON() ([]byte, error) {
	if t < 0 {
		return []byte("null"), nil
	}
	return []byte(strconv.Itoa(int(t))), nil
}

// Status is the status event; its fields are the protocol's.
type Status struct {
	Ev          string  `json:"ev"`
	Position    float64 `json:"position"`
	Duration    float64 `json:"duration"`
	Paused      bool    `json:"paused"`
	EOF         bool    `json:"eof"`
	Beam        bool    `json:"beam"`
	BeamReady   bool    `json:"beam_ready"`
	BeamAuto    bool    `json:"beam_auto"`
	BeamReason  string  `json:"beam_reason"`
	FPH         string  `json:"fph"`
	Decode      string  `json:"decode"`
	SourceRate  string  `json:"source_rate"`
	CRTHz       float64 `json:"crt_hz"`
	PanelHz     float64 `json:"panel_hz"`
	Misses      uint64  `json:"misses"`
	Volume      float64 `json:"volume"`
	Muted       bool    `json:"muted"`
	AudioOffset float64 `json:"audio_offset"`
	// AudioOffsetBase is the configured part of AudioOffset for the open
	// device (its audio_device_offset, else audio_offset_seconds); the rest
	// is the correction (--audio-offset-extra plus nudges).
	AudioOffsetBase float64 `json:"audio_offset_base"`
	// AudioDevice is the open audio device's name ("" before one opens).
	AudioDevice     string        `json:"audio_device"`
	Preset          int           `json:"preset"`
	Tuned           bool          `json:"tuned"`
	Tune            TuneStatus    `json:"tune"`
	WhiteNits       float64       `json:"white_nits"`
	Message         string        `json:"message"`
	SubTrack        SubtitleIndex `json:"sub_track"`
	SidecarSubtitle string        `json:"sidecar_subtitle"`
	AudioTrack      TrackIndex    `json:"audio_track"`
	Fullscreen      bool          `json:"fullscreen"`
	Look            string        `json:"look"`
	Source          SourceStatus  `json:"source"`
}

// Edge is the part of a status whose change sends one immediately
// (position, measured panel rate and the miss count only go at 10 Hz).
func (s Status) Edge() Status {
	s.Position, s.PanelHz, s.Misses = 0, 0, 0
	return s
}

// Loaded is the loaded event: the file a load swapped in.
type Loaded struct {
	Ev       string    `json:"ev"`
	File     string    `json:"file"`
	Duration float64   `json:"duration"`
	Position float64   `json:"position"`
	Chapters []Chapter `json:"chapters"`
}

type Key struct {
	Ev     string   `json:"ev"`
	Key    string   `json:"key"`
	Mods   []string `json:"mods"`
	Repeat bool     `json:"repeat"`
}

type Mouse struct {
	Ev          string  `json:"ev"`
	Kind        string  `json:"kind"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	Button      int     `json:"button"`
	DX          float64 `json:"dx"`
	DY          float64 `json:"dy"`
	TimestampNS uint64  `json:"timestamp_ns,omitempty"`
}

type Exit struct {
	Ev     string `json:"ev"`
	Reason string `json:"reason"`
	Error  string `json:"error"`
}

// Line encodes one event or request with its trailing newline. An encoding
// failure becomes the same error event the socket has always sent.
func Line(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		b, _ = json.Marshal(Error{Ev: "error", Error: err.Error()})
	}
	return append(b, '\n')
}

// TuneStatus is status `tune`: the exact effective values of the knobs.
type TuneStatus struct {
	BeamSigma     float64 `json:"beam_sigma"`
	BeamBloom     float64 `json:"beam_bloom"`
	BeamHSigma    float64 `json:"beam_h_sigma"`
	MaskSize      float64 `json:"mask_size"`
	MaskStrength  float64 `json:"mask_strength"`
	PhosphorDecay float64 `json:"phosphor_decay"`
	BlackLift     float64 `json:"black_lift"`
	WhiteNits     float64 `json:"white_nits"`
	FlashBalance  float64 `json:"flash_balance"`
}

// SourceStatus is status `source`: the source fixes in effect (the look's
// value where the layer sets none), which keys the layer sets, and why the
// deband is not running when it should ("" = it runs, or is off).
type SourceStatus struct {
	Deband           bool      `json:"deband"`
	DebandIterations int       `json:"deband_iterations"`
	DebandThreshold  float64   `json:"deband_threshold"`
	DebandRadius     float64   `json:"deband_radius"`
	DebandGrain      float64   `json:"deband_grain"`
	Deflicker        float64   `json:"deflicker"`
	DeflickerWindow  float64   `json:"deflicker_window"`
	Set              SourceSet `json:"set"`
	DebandError      string    `json:"deband_error"`
}

// SourceSet is the keys a source layer sets, bit i = config.SourceKeys[i]
// (comparable, so status edges still compare with ==); JSON is the list.
type SourceSet uint8

func (s SourceSet) MarshalJSON() ([]byte, error) {
	keys := []string{}
	for i, k := range config.SourceKeys {
		if s&(1<<i) != 0 {
			keys = append(keys, k)
		}
	}
	return json.Marshal(keys)
}

// SubtitleIndex is an embedded subtitle index, -1 off, or -2 for a sidecar.
// It is separate from the subtitle renderer so the wire package stays pure.
type SubtitleIndex int

func (t SubtitleIndex) MarshalJSON() ([]byte, error) {
	if t == -2 {
		return []byte(`"sidecar"`), nil
	}
	if t < 0 {
		return []byte("null"), nil
	}
	return []byte(strconv.Itoa(int(t))), nil
}

// DecodeRequest accepts one command. Unknown fields are ignored; syntax and
// type errors are returned unchanged for the socket's "bad json" reply.
func DecodeRequest(line []byte) (Request, error) {
	var req Request
	err := json.Unmarshal(line, &req)
	// encoding/json includes Go type names in type errors. Keep the original
	// request name in wire errors even though the exported type moved packages.
	// Syntax errors and other error text pass through unchanged.
	var typeError *json.UnmarshalTypeError
	if errors.As(err, &typeError) {
		text := strings.ReplaceAll(err.Error(), "control.Request", "player.controlRequest")
		text = strings.ReplaceAll(text, "Go struct field Request.", "Go struct field controlRequest.")
		err = errors.New(text)
	}
	return req, err
}
