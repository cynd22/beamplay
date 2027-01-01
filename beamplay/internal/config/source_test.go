package config

import (
	"slices"
	"strings"
	"testing"
)

// The source keys are look keys that switch live (a source change is a
// live look switch), and every one is a config key.
func TestSourceKeysAreLiveLookKeys(t *testing.T) {
	values := Values(Default())
	for _, k := range SourceKeys {
		if _, ok := values[k]; !ok {
			t.Errorf("%s: not a config key", k)
		}
		if IsUserKey(k) || !slices.Contains(LiveKeys, k) {
			t.Errorf("%s: must be a live look key", k)
		}
	}
}

func TestParseSource(t *testing.T) {
	s, err := ParseSource("deband=true, deband_threshold=64,deflicker=.5")
	if err != nil {
		t.Fatal(err)
	}
	if s.String() != "deband=true,deband_threshold=64,deflicker=0.5" {
		t.Fatalf("spelled %q", s.String())
	}
	if s, err := ParseSource(""); err != nil || len(s) != 0 {
		t.Fatalf("empty: %v %v", s, err)
	}
	for _, tc := range []struct{ text, err string }{
		{"white_nits=90", "white_nits: not a source key"},
		{"deband", "expected key=value"},
		{"deband=maybe", "deband: "},
		{"deband_iterations=2.5", "deband_iterations: "},
	} {
		if _, err := ParseSource(tc.text); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%q: %v", tc.text, err)
		}
	}
}

// Apply lays the layer over a look and validates the ranges; With makes a
// changed copy (nil drops a key); WithSourceOf takes the layer off again.
func TestSourceApply(t *testing.T) {
	look := Default()
	look.WhiteNits, look.Deflicker, look.DebandGrain = 150, .2, 8
	s, _ := ParseSource("deband=1,deflicker=0.6")
	c, err := s.Apply(look)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Deband || c.Deflicker != .6 || c.WhiteNits != 150 || c.DebandGrain != 8 {
		t.Fatalf("applied %+v", c)
	}
	if got, err := (Source{}).Apply(look); err != nil || got.Deflicker != .2 {
		t.Fatal("empty layer changed the look")
	}
	off := s.With(map[string]*string{"deflicker": nil})
	if off.String() != "deband=true" || s.String() != "deband=true,deflicker=0.6" {
		t.Fatalf("With: %q (original %q)", off.String(), s.String())
	}
	bad := s.With(map[string]*string{"deband_iterations": ptr("9")})
	if _, err := bad.Apply(look); err == nil || !strings.Contains(err.Error(), "deband_iterations must be 1-4") {
		t.Fatalf("range: %v", err)
	}
	back, err := WithSourceOf(c, look)
	if err != nil || back.Deband || back.Deflicker != .2 || back.WhiteNits != 150 {
		t.Fatalf("WithSourceOf %+v %v", back, err)
	}
	if v, err := SourceValue("deflicker", " 0.50 "); err != nil || v != "0.5" {
		t.Fatalf("SourceValue %q %v", v, err)
	}
}

func ptr(s string) *string { return &s }

// A saved shader leaves the source fixes to the layers around it: source
// keys equal to the config under it are not written; one an old shader
// turned on is kept, and so is an explicit off over a config.toml that
// turns it on (dropping it would let the shader inherit the on).
func TestSaveLookLeavesSourceKeys(t *testing.T) {
	dir := t.TempDir()
	plain := Default()
	plain.WhiteNits = 140
	if err := SaveLook(dir+"/plain.toml", "", plain, Default()); err != nil {
		t.Fatal(err)
	}
	text, _, _ := ReadText(dir + "/plain.toml")
	for _, k := range SourceKeys {
		if strings.Contains(text, k+" =") {
			t.Errorf("%s written at its default", k)
		}
	}
	if !strings.Contains(text, "white_nits = 140") {
		t.Fatal("look keys missing")
	}
	old := plain
	old.Deband, old.DebandThreshold = true, 64
	if err := SaveLook(dir+"/old.toml", "", old, Default()); err != nil {
		t.Fatal(err)
	}
	text, _, _ = ReadText(dir + "/old.toml")
	if !strings.Contains(text, "deband = true") || !strings.Contains(text, "deband_threshold = 64") || strings.Contains(text, "deband_grain") {
		t.Fatalf("old shader's deband not kept:\n%s", text)
	}
	// config.toml turns deband on; this shader says off: the off is kept,
	// and the shader loads over that config.toml with deband off.
	user := Default()
	user.Deband, user.Deflicker = true, .4
	off := plain
	if err := SaveLook(dir+"/off.toml", "", off, user); err != nil {
		t.Fatal(err)
	}
	text, _, _ = ReadText(dir + "/off.toml")
	if !strings.Contains(text, "deband = false") || !strings.Contains(text, "deflicker = 0") {
		t.Fatalf("explicit off dropped:\n%s", text)
	}
	if got, err := Layer(user, text); err != nil || got.Deband || got.Deflicker != 0 {
		t.Fatalf("reloaded over config.toml: deband %v deflicker %g %v", got.Deband, got.Deflicker, err)
	}
	// The same value as config.toml's: left to config.toml, not baked in.
	same := plain
	same.Deband = true
	if err := SaveLook(dir+"/same.toml", "", same, user); err != nil {
		t.Fatal(err)
	}
	if text, _, _ = ReadText(dir + "/same.toml"); strings.Contains(text, "deband =") {
		t.Fatalf("config.toml's deband baked into the shader:\n%s", text)
	}
}
