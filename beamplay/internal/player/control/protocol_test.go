package control

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// These are shared with ui/tests/test_protocol.py. Exercise the real wire
// encoder and structs, including optional fields and custom track encoders.
// Regenerate deliberately: BEAMPLAY_UPDATE_FIXTURES=1 go test ./internal/player/control -run '^TestControlProtocolFixtures$'
func TestControlProtocolFixtures(t *testing.T) {
	fixtures := protocolMessages()
	dir := filepath.Join("..", "..", "..", "ui", "tests", "protocol")
	for name, msg := range fixtures {
		t.Run(name, func(t *testing.T) {
			var pretty bytes.Buffer
			if err := json.Indent(&pretty, bytes.TrimSpace(Line(msg)), "", "  "); err != nil {
				t.Fatal(err)
			}
			got := append(pretty.Bytes(), '\n')
			path := filepath.Join(dir, name+".json")
			if os.Getenv("BEAMPLAY_UPDATE_FIXTURES") == "1" {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s differs from the player wire message; review the protocol change, then regenerate with BEAMPLAY_UPDATE_FIXTURES=1\nwant:\n%sgot:\n%s", path, want, got)
			}
		})
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != len(fixtures) {
		t.Errorf("found %d JSON fixtures, want %d; remove stale fixtures", len(paths), len(fixtures))
	}
}

// protocolMessages supplies the original shared sample values to both byte
// compatibility and UI fixture checks.
func protocolMessages() map[string]any {
	chapters := []Chapter{{Start: 0, End: 60, Title: "Intro"}}
	hello := Hello{
		Ev: "hello", Version: ProtocolVersion, File: "/media/episode.mkv",
		Duration: 100, Position: 12.5, Presets: []string{"sd480"},
		Chapters: chapters, ControlKeys: true,
	}
	status := Status{
		Ev: "status", Position: 12.5, Duration: 100, BeamReady: true, BeamAuto: true,
		FPH: "5/2", CRTHz: 96, PanelHz: 240, Misses: 2, Volume: 0.75,
		Decode: "software", SourceRate: "24000/1001",
		AudioOffset: 0.2, AudioOffsetBase: 0.1, AudioDevice: "Test speakers",
		Tuned: true, WhiteNits: 110, SidecarSubtitle: "/media/episode.ass", Fullscreen: true,
		Look: "/looks/sd480.toml",
		Tune: TuneStatus{BeamSigma: 0.3, BeamBloom: 0.1, BeamHSigma: 0.5,
			MaskSize: 3, MaskStrength: 0.5, PhosphorDecay: 0.2, BlackLift: 0.1, WhiteNits: 110},
		Source: SourceStatus{Deband: true, DebandIterations: 2, DebandThreshold: 48,
			DebandRadius: 16, DebandGrain: 32, Deflicker: 0.8, DeflickerWindow: 0.5,
			Set: 1, DebandError: "shader"},
	}
	noTracks := status
	noTracks.AudioTrack, noTracks.SubTrack = -1, -1
	sidecar := status
	sidecar.SubTrack = -2
	emptyHello := hello
	emptyHello.Chapters, emptyHello.Presets = []Chapter{}, []string{}
	return map[string]any{
		"hello": hello, "hello_empty": emptyHello,
		"status": status, "status_no_tracks": noTracks, "status_sidecar": sidecar,
		"reply":       Reply{Ev: "reply", ID: json.RawMessage(`7`), OK: true},
		"reply_error": Reply{Ev: "reply", ID: json.RawMessage(`"request"`), Error: "no chapters"},
		"reply_saved": Reply{Ev: "reply", ID: json.RawMessage(`7`), OK: true, Path: "/looks/custom.toml"},
		"reply_no_id": Reply{Ev: "reply", OK: true},
		"error":       Error{Ev: "error", Error: "busy"},
		"loaded": Loaded{Ev: "loaded", File: "/media/next.mkv", Duration: 100,
			Position: 12.5, Chapters: chapters},
		"key": Key{Ev: "key", Key: "Space", Mods: []string{"shift"}, Repeat: true},
		"mouse": Mouse{Ev: "mouse", Kind: "down", X: 100, Y: 200, Button: 1,
			TimestampNS: 123456789},
		"mouse_untimed": Mouse{Ev: "mouse", Kind: "wheel", X: 100, Y: 200, DY: -1},
		"exit":          Exit{Ev: "exit", Reason: "quit"},
		"exit_error":    Exit{Ev: "exit", Reason: "error", Error: "decoder failed"},
	}
}

// Moved from TestControlStatusFields; these checks need only a wire value.
func TestStatusEdges(t *testing.T) {
	st := Status{Ev: "status", Position: 12.5, Misses: 3, PanelHz: 239.96}
	// Edges ignore position and counters; a pause is an edge.
	moved := st
	moved.Position, moved.Misses, moved.PanelHz = 13, 4, 240
	if moved.Edge() != st.Edge() {
		t.Fatal("position counted as an edge")
	}
	moved.Paused = true
	if moved.Edge() == st.Edge() {
		t.Fatal("pause not an edge")
	}
}
