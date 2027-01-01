package player

import (
	"beamplay/internal/config"
	"strings"
	"testing"
)

func TestCompareDigitSwitchesPresetAndNamesIt(t *testing.T) {
	m := NewModel(config.Default())
	m.compare = &compareState{names: []string{"sd480", "trinitron-tv", "late-night"}, white: []float64{194, 180, 90}}
	m.MediaPTS = 42
	gen := m.SeekGeneration
	m.selectPreset(3)
	s := m.Snapshot()
	if s.Variant != 2 || s.WhiteNits != 90 || m.SeekGeneration != gen+1 || m.SeekSeconds != 42 {
		t.Fatalf("variant %d white %g gen %d seek %g", s.Variant, s.WhiteNits, m.SeekGeneration, m.SeekSeconds)
	}
	if text := m.osdText(s); !strings.HasPrefix(text, "3 LATE-NIGHT") {
		t.Fatalf("osd %q", text)
	}
	m.selectPreset(3) // same preset: no re-seek
	m.selectPreset(9) // out of range: ignored
	if m.SeekGeneration != gen+1 || m.Snapshot().Variant != 2 {
		t.Fatal("repeat or out-of-range key switched")
	}
}
