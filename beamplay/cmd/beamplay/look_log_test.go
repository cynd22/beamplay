package main

import (
	"beamplay/internal/present"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Exercise the launch layering and both log formats without creating a window.
func TestLaunchLookSettingsLog(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "clip.mkv")
	cfg := filepath.Join(dir, "config.toml")
	shader := filepath.Join(dir, "my shader.toml")
	for path, body := range map[string]string{
		input:  "",
		cfg:    "output = \"DP-1\"\nphosphor_decay = 0.1\nblack_lift = 0.2\nfph_slew = 0.003\ncrt_hz = 120\ngain = 0.7\nwhite_nits = 150\nmin_flash = 0.1\nseam_soften = 0.2\ntube_lines = 480\nmask = false\nmask_type = \"rgb\"\n",
		shader: "phosphor_decay = 0.25\nblack_lift = 0\nfph_slew = 0\ncrt_hz = 96\ngain = 1\nwhite_nits = 200\nmin_flash = 0\nseam_soften = 0\ntube_lines = 576\nmask = true\nmask_type = \"slot\"\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ withLook, timingOpen bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		t.Run(fmt.Sprintf("look=%t/timing=%t", tc.withLook, tc.timingOpen), func(t *testing.T) {
			args := []string{"--config", cfg, "--white-nits", "99"}
			path := "none"
			want := lookSettings{Path: path, PhosphorDecay: .1, BlackLift: .2, FPHSlew: .003, CRTHz: 120, Gain: .7, WhiteNits: 99, MinFlash: .1, SeamSoften: .2, TubeLines: 480, Mask: false, MaskType: "rgb"}
			if tc.withLook {
				args = append(args, "--look", shader)
				path = shader
				want = lookSettings{Path: path, PhosphorDecay: .25, BlackLift: 0, FPHSlew: 0, CRTHz: 96, Gain: 1, WhiteNits: 99, MinFlash: 0, SeamSoften: 0, TubeLines: 576, Mask: true, MaskType: "slot"}
			}
			o, err := parsePlay(append(args, input))
			if err != nil {
				t.Fatal(err)
			}
			stderr, err := os.CreateTemp(dir, "stderr-")
			if err != nil {
				t.Fatal(err)
			}
			defer stderr.Close()
			old := os.Stderr
			os.Stderr = stderr
			defer func() { os.Stderr = old }()
			var timing bytes.Buffer
			p := newPresentLog(nil, &timing, tc.timingOpen)
			p.LookChanged(o.LookPath, o.Config)
			// Ordinary feedback must not repeat the settings event.
			p.record(present.Events{})
			close(p.rows)
			<-p.done
			os.Stderr = old
			line, err := os.ReadFile(stderr.Name())
			if err != nil {
				t.Fatal(err)
			}
			expected := fmt.Sprintf("event=look_settings path=%q phosphor_decay=%g black_lift=%g fph_slew=%g crt_hz=%g gain=%g white_nits=%g min_flash=%g seam_soften=%g tube_lines=%d mask=%t mask_type=%q\n",
				path, want.PhosphorDecay, want.BlackLift, want.FPHSlew, want.CRTHz, want.Gain, want.WhiteNits, want.MinFlash, want.SeamSoften, want.TubeLines, want.Mask, want.MaskType)
			if string(line) != expected {
				t.Fatalf("stderr:\n%s\nwant:\n%s", line, expected)
			}
			if !tc.timingOpen {
				if timing.Len() != 0 {
					t.Fatalf("unexpected JSON without a timing file: %s", timing.String())
				}
				return
			}
			var row struct {
				Event string
				Look  map[string]any
			}
			decoder := json.NewDecoder(&timing)
			if err := decoder.Decode(&row); err != nil {
				t.Fatal(err)
			}
			wantJSON, _ := json.Marshal(want)
			var wantMap map[string]any
			if err := json.Unmarshal(wantJSON, &wantMap); err != nil {
				t.Fatal(err)
			}
			if row.Event != "look_settings" || !reflect.DeepEqual(row.Look, wantMap) || decoder.More() {
				t.Fatalf("timing log: %s", timing.String())
			}
		})
	}
}
