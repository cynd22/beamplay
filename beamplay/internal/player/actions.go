package player

import "time"

// modelActions are the preset and tuning intents deferred to the end of a
// poll. Zero means no request; presetNumber is one-based, as on the keyboard.
// The control protocol's preset index is translated at its boundary.
type modelActions struct {
	presetNumber int
	tuneCode     int
}

// merge preserves the existing batch rule: requests of each kind combine
// with bitwise OR, rather than applying every request or keeping the last.
// For example, preset indices 0 and 1 together select number 3. This odd
// behaviour is retained so extracting intents does not change the player.
func (a *modelActions) merge(next modelActions) {
	a.presetNumber |= next.presetNumber
	a.tuneCode |= next.tuneCode
}

// applyActions runs after A/B handling and before redraw/quit, including
// when a quit command was received in the same poll. A preset is selected
// before tuning, so a tuning request changes the newly selected preset.
func (m *Model) applyActions(a modelActions, now time.Time) {
	m.selectPreset(a.presetNumber)
	m.selectDecay(a.presetNumber)
	m.applyTune(a.tuneCode, now)
}
