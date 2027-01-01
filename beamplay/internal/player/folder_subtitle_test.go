package player

import (
	"beamplay/internal/media"
	"beamplay/internal/player/control"
	"beamplay/internal/subs"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// The same destination file should choose the same subtitles whether it is
// started fresh or loaded from an unrelated folder. Folder A's remembered
// choice is a UI launch override, not a preference for every future folder.
func TestSubtitleMemoryDoesNotEscapeItsFolder(t *testing.T) {
	for _, name := range []string{"off", "track-one"} {
		t.Run(name, func(t *testing.T) {
			script := fmt.Sprintf(`
import json
from beamplay_ui.track_memory import start_args, load_fields
tracks = {"subtitle_tracks": [
    {"index": 0, "lang": "eng", "title": "Dialogue", "default": True},
    {"index": 1, "lang": "eng", "title": "Commentary"}]}
memory_a = {"sub": {"off": True}} if %q == "off" else {"sub": {"index": 1}}
launch_a, _ = start_args(memory_a, tracks)
launch_b, _ = start_args(None, tracks)
print(json.dumps({"launch_a": launch_a, "launch_b": launch_b,
                  "load_b": dict(cmd="load", path="/series-b/episode.mkv",
                                 **load_fields(None, tracks))}))
`, name)
			var wire struct {
				LaunchA []string        `json:"launch_a"`
				LaunchB []string        `json:"launch_b"`
				LoadB   control.Request `json:"load_b"`
			}
			if err := json.Unmarshal(trackMemoryPython(t, script), &wire); err != nil {
				t.Fatal(err)
			}
			launch := subs.Options{Disabled: slices.Contains(wire.LaunchA, "--no-subs")}
			if i := slices.Index(wire.LaunchA, "--sub-track"); i >= 0 {
				if wire.LaunchA[i+1] != "1" {
					t.Fatal(wire.LaunchA)
				}
				launch.HasTrack, launch.Track = true, 1
			}
			if len(wire.LaunchB) != 0 {
				t.Fatalf("unexpected fresh destination flags: %v", wire.LaunchB)
			}
			lr, err := parseLoad(&wire.LoadB)
			if err != nil {
				t.Fatal(err)
			}
			tracks := &MediaTracks{Subtitles: []media.SubtitleStream{
				{Index: 0, ASS: true, Default: true, Title: "Dialogue"},
				{Index: 1, ASS: true, Title: "Commentary"},
			}}
			fresh, err := subs.Choose(tracks.Subtitles, "", subs.Options{})
			if err != nil || fresh.Source != "embedded" || fresh.Stream.Index != 0 {
				t.Fatalf("invalid fixture's fresh choice: %+v %v", fresh, err)
			}
			loaded, err := subs.Choose(tracks.Subtitles, "", loadSubOptions(launch, lr, tracks, io.Discard))
			if err != nil {
				t.Fatal(err)
			}
			if loaded.Source != fresh.Source || loaded.Stream.Index != fresh.Stream.Index {
				t.Fatalf("folder A launch flags=%v; folder B fresh=%s/%d, after UI load=%s/%d (%s)", wire.LaunchA,
					fresh.Source, fresh.Stream.Index, loaded.Source, loaded.Stream.Index, loaded.Reason)
			}
		})
	}
}

func trackMemoryPython(t *testing.T, script string) []byte {
	t.Helper()
	ui, err := filepath.Abs("../../ui")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-c", script)
	cmd.Env = append(os.Environ(), "PYTHONPATH="+ui, "QT_QPA_PLATFORM=offscreen")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("Python track builders: %v", err)
	}
	return out
}
