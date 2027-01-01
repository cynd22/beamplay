package player

import (
	"fmt"
	"strings"
	"time"
)

// compareState is an open (not blind) preset comparison: number keys 1-9
// pick a preset, the OSD always names the one on screen.
type compareState struct {
	names   []string
	white   []float64
	current int
}

// StartSource is implemented by renderers that begin at a set position.
type StartSource interface{ Start() float64 }

// CompareSource is implemented by renderers switching between named presets.
type CompareSource interface {
	CompareSet() (names []string, white []float64)
}

// selectPreset switches to the requested preset number. The renderer changes
// variant only at a new seek generation, so re-seek to where we are.
func (m *Model) selectPreset(k int) {
	c := m.compare
	if c == nil {
		return
	}
	if k < 1 || k > len(c.names) || k-1 == c.current {
		return
	}
	c.current = k - 1
	m.SeekGeneration++
	m.SeekSeconds = max(0, m.MediaPTS)
}

func (m *Model) compareApply(s *Snapshot) {
	c := m.compare
	if c == nil {
		return
	}
	s.Variant = c.current
	if c.current < len(c.white) && c.white[c.current] > 0 {
		s.WhiteNits = c.white[c.current]
	}
}

func (m *Model) compareOSDText(s Snapshot) string {
	c := m.compare
	mode := "BEAM OFF"
	if s.Beam {
		mode = "BEAM ON"
	}
	if m.Safety.Paused {
		mode += " PAUSED"
	}
	reason := ""
	if m.Safety.Reason != "" && m.Safety.Reason != "safe mode: beam off" {
		reason = " " + m.Safety.Reason
	}
	keys := fmt.Sprintf("1-%d", len(c.names))
	if len(c.names) == 1 {
		keys = "1"
	}
	name := strings.ToUpper(c.names[c.current])
	if s.TuneActive {
		name += " (TUNED)"
	}
	line3 := m.tune.recent(time.Now())
	return fmt.Sprintf("%d %s\n%s SWITCH  %s  W %.0F  ESC QUITS%s\n%s", c.current+1, name, keys, mode, s.WhiteNits, reason, line3)
}
