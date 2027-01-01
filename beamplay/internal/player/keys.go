package player

import "beamplay/internal/present"

// These bits belong to the player's A/B, compare and tune state machines.
// Only the plain-player key binding layer reads these bits.
const (
	keyOne  = 8
	keyTwo  = 16
	keyZero = 32
	keyR    = 64
)

// Tune codes match tune.go. R remains the A/B replay key; the existing
// plain-player grille-up key is T (code 7), even though the UI binds R.
var tuneKeys = [128]uint8{
	'q': 1, 'a': 2, 'w': 3, 's': 4, 'e': 5, 'd': 6, 't': 7, 'g': 8,
	'y': 9, 'h': 10, 'u': 11, 'j': 12, 'i': 13, 'k': 14, 'o': 15, 'l': 16,
	'x': 17, 'z': 18, 'p': 19, '\b': 20,
}

type keyActions struct {
	keys                  uint32
	seekDelta, audioNudge float64
}

// keyBindings keeps the old plain-player batch semantics: repeats do nothing,
// each toggle/seek direction counts once, and the last digit/tuning code wins.
// Modifiers do not change plain bindings. The terminal decoder swallows control
// bytes/sequences before they reach here; modified F-keys have no binding.
func keyBindings(e *present.Events) keyActions {
	var out keyActions
	if e.Escape || e.WindowClose {
		out.keys = 1
	}
	var left, right, earlier, later bool
	for _, event := range e.Keys {
		if event.Repeat {
			continue
		}
		key := event.Key
		switch key {
		case present.KeyEscape:
			out.keys |= 1
		case ' ':
			out.keys |= 2
		case 'b':
			out.keys |= 4
		case present.KeyLeft:
			left = true
		case present.KeyRight:
			right = true
		case '-':
			earlier = true
		case '=':
			later = true
		case '0', present.KeyKP0:
			out.keys |= keyZero
		case 'r':
			out.keys |= keyR
		}
		digit := int32(0)
		switch {
		case key >= '1' && key <= '9':
			digit = key - '0'
		case key >= present.KeyKP1 && key <= present.KeyKP9:
			digit = key - present.KeyKP1 + 1
		}
		if digit != 0 {
			out.keys = out.keys&^(15<<16) | uint32(digit)<<16
			if digit == 1 {
				out.keys |= keyOne
			} else if digit == 2 {
				out.keys |= keyTwo
			}
		}
		if key >= 0 && key < int32(len(tuneKeys)) {
			if code := tuneKeys[key]; code != 0 {
				out.keys = out.keys&^(31<<20) | uint32(code)<<20
			}
		}
	}
	if left {
		out.seekDelta -= 10
	}
	if right {
		out.seekDelta += 10
	}
	if earlier {
		out.audioNudge -= .01
	}
	if later {
		out.audioNudge += .01
	}
	return out
}

// AudioInput is the player's request to the audio owner, after UI binding
// ownership has been applied. A device change is a raw backend notification.
type AudioInput struct {
	DeviceChanged bool
	Nudge         float64
}

func audioInput(devices present.AudioDeviceEvents, keys keyActions) AudioInput {
	// SDL converts format changes; capture devices cannot affect playback.
	// Reopening for either used to loop and silence sound.
	return AudioInput{DeviceChanged: devices&(present.AudioPlaybackAdded|present.AudioPlaybackRemoved) != 0, Nudge: keys.audioNudge}
}

// intents translates the plain-player key batch to named model actions.
// Socket requests construct these actions directly, without key codes.
func (k keyActions) intents() modelActions {
	return modelActions{presetNumber: int(k.keys>>16) & 15, tuneCode: int(k.keys>>20) & 31}
}
