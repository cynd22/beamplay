package main

import (
	"beamplay/internal/probe"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestDisplayCommandsRejectIncompleteInputsBeforeNativeInitialization(t *testing.T) {
	for _, args := range [][]string{nil, {"play", "--safe", "--output", "DP-1", "file.mkv"}, {"pattern", "checker-1px"}, {"file.mkv"}} {
		e := run(args)
		if e == nil || strings.Contains(e.Error(), "present:") || strings.Contains(e.Error(), "Vulkan instance") {
			t.Fatal(args, e)
		}
	}
}

// --help (and -h, help) prints the command list and succeeds; the list names
// every command run dispatches.
func TestHelpListsEveryCommand(t *testing.T) {
	for _, a := range []string{"-h", "--help", "help"} {
		if err := run([]string{a}); err != nil {
			t.Fatalf("%s: %v", a, err)
		}
	}
	for _, c := range []string{"probe", "inspect", "config", "tube", "play", "pattern", "ab", "compare"} {
		if !strings.Contains(usage, " "+c+" ") {
			t.Errorf("usage misses %q", c)
		}
	}
}

func TestProbeJSONOutputs(t *testing.T) {
	var b bytes.Buffer
	report := probe.Report{Outputs: []probe.Output{{Name: "DP-1", Width: 3840, Height: 2160, NominalHz: 240, Scale: 1.45, HDR: "enabled", ReferenceNits: 270, PeakNits: 400, VRR: "incapable"}}}
	if err := writeProbeJSON(&b, report); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	outs, _ := got["outputs"].([]any)
	if len(outs) != 1 || got["errors"] == nil {
		t.Fatalf("%s", b.String())
	}
	o := outs[0].(map[string]any)
	if o["name"] != "DP-1" || o["hdr"] != "enabled" || o["nominal_hz"] != 240.0 || o["peak_nits"] != 400.0 || o["width"] != 3840.0 {
		t.Fatalf("output %v", o)
	}
	b.Reset()
	if err := writeProbeJSON(&b, probe.Report{Errors: []string{"no kscreen"}}); err != nil || !strings.Contains(b.String(), `"outputs":[]`) {
		t.Fatalf("empty report %q %v", b.String(), err)
	}
}
