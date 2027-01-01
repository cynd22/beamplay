package crt

import (
	"beamplay/internal/config"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestGeneratedArtifactsCurrent(t *testing.T) {
	for path, want := range Artifacts() {
		got, err := os.ReadFile(filepath.Join("../..", path))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is stale; run (cd beamplay && go generate ./internal/crt)", path)
		}
	}
}

func TestFeatureKeyCoverage(t *testing.T) {
	owners := map[string]string{}
	known := map[string]bool{}
	for _, key := range config.Keys() {
		known[key.Name] = true
	}
	for _, f := range Features {
		for _, key := range f.Keys {
			if !known[key] {
				t.Errorf("%s owns unknown config key %s", f.Name, key)
			}
			if prev := owners[key]; prev != "" {
				t.Errorf("%s belongs to %s and %s", key, prev, f.Name)
			}
			owners[key] = f.Name
		}
		if f.Doc.Idea == "" || f.Doc.Why == "" || f.Doc.Where == "" || f.Doc.Run == "" || f.Doc.Check == "" || f.Doc.Unknown == "" {
			t.Errorf("%s is missing a documentation field", f.Name)
		}
	}
	for _, key := range config.Keys() {
		if key.Look && !key.Legacy && owners[key.Name] == "" {
			t.Errorf("look key %s has no feature", key.Name)
		}
	}
	for _, f := range Features {
		for _, s := range f.SharedKeys {
			if s.Reason == "" || owners[s.Key] == "" || owners[s.Key] == f.Name {
				t.Errorf("%s has invalid shared key %+v", f.Name, s)
			}
		}
	}
}

var comments = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
var rawSlot = regexp.MustCompile(`\b[pq][0-9]+(?:\.[xyzw]+)?\b`)
var alias = regexp.MustCompile(`\bU_[A-Z0-9_]+\b`)

func TestUniformOwnershipAndShaderCoverage(t *testing.T) {
	slots := map[string]string{}
	names := map[string]Uniform{}
	aliases := map[string]string{}
	for _, f := range Features {
		for _, u := range f.Uniforms {
			if u.Slot < 0 || u.Slot+u.Width > 40 || u.Width < 1 || u.Width > 4 || u.Slot/4 != (u.Slot+u.Width-1)/4 {
				t.Errorf("invalid layout %+v", u)
			}
			if _, ok := names[u.Name]; ok {
				t.Errorf("duplicate packing name %s", u.Name)
			}
			names[u.Name] = u
			if prev := aliases[u.GLSL]; prev != "" {
				t.Errorf("duplicate GLSL alias %s", u.GLSL)
			}
			aliases[u.GLSL] = u.Name
			for i := 0; i < u.Width; i++ {
				slot := fmt.Sprintf("%s:%d", u.Pass, u.Slot+i)
				if prev := slots[slot]; prev != "" {
					t.Errorf("slot %s belongs to %s and %s", slot, prev, f.Name)
				}
				slots[slot] = f.Name
			}
		}
	}
	for _, f := range Features {
		for _, name := range f.Uses {
			if _, ok := names[name]; !ok {
				t.Errorf("%s refers to missing uniform %s", f.Name, name)
			}
		}
	}
	// Include the calibration wrappers: match is a mode that reuses the mask
	// slots only when the mask is off. All look entry points share the assembled look header.
	paths, err := filepath.Glob("../../shaders/*.glsl")
	if err != nil {
		t.Fatal(err)
	}
	paths = append(paths, "../calibration/pattern.go", "../calibration/decay.go")
	used := map[string]bool{}
	for _, path := range paths {
		if filepath.Base(path) == "uniforms.glsl" {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		code := comments.ReplaceAllString(string(b), "")
		if raw := rawSlot.FindString(code); raw != "" {
			t.Errorf("%s reads unnamed uniform %s", path, raw)
		}
		for _, name := range alias.FindAllString(code, -1) {
			if aliases[name] == "" {
				t.Errorf("%s uses unowned uniform %s", path, name)
			}
			used[name] = true
		}
	}
	for _, u := range names {
		if !used[u.GLSL] && !u.HostOnly {
			t.Errorf("uniform %s is never read by a shader", u.Name)
		}
	}
	// Host-only values still have named packing and an actual C consumer.
	shim, err := os.ReadFile("../gpu/shim.c")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range names {
		if u.HostOnly && !strings.Contains(string(shim), fmt.Sprintf("p[BP_%s]", u.GLSL)) {
			t.Errorf("host uniform %s has no C consumer", u.Name)
		}
	}
}

// Calibration emits its own GLSL at runtime. Every named input in that source
// must be owned by the descriptor or explicitly listed as a shared read there.
func TestDecayCalibrationInputOwnership(t *testing.T) {
	var calibration Feature
	byName := map[string]string{}
	for _, f := range Features {
		for _, u := range f.Uniforms {
			byName[u.Name] = u.GLSL
		}
		if f.Name == "Decay calibration" {
			calibration = f
		}
	}
	if calibration.Name == "" {
		t.Fatal("missing decay calibration descriptor")
	}
	allowed := map[string]bool{}
	for _, u := range calibration.Uniforms {
		allowed[u.GLSL] = true
	}
	for _, name := range calibration.Uses {
		allowed[byName[name]] = true
	}
	data, err := os.ReadFile("../calibration/decay.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range alias.FindAllString(comments.ReplaceAllString(string(data), ""), -1) {
		if !allowed[input] {
			t.Errorf("calibration reads %s without an owner/use in decay_calibration.feature", input)
		}
	}
}
