package player

import (
	"beamplay/internal/config"
	"beamplay/internal/present"
	"beamplay/internal/testenv"
	"testing"
)

func keyEvents(keys ...int32) []present.KeyEvent {
	events := make([]present.KeyEvent, len(keys))
	for i, key := range keys {
		events[i].Key = key
	}
	return events
}

func TestPlainKeyBindings(t *testing.T) {
	cases := []struct {
		key  int32
		want keyActions
	}{
		{present.KeyEscape, keyActions{keys: 1}}, {' ', keyActions{keys: 2}},
		{'b', keyActions{keys: 4}}, {present.KeyLeft, keyActions{seekDelta: -10}},
		{present.KeyRight, keyActions{seekDelta: 10}}, {'-', keyActions{audioNudge: -.01}},
		{'=', keyActions{audioNudge: .01}}, {'0', keyActions{keys: keyZero}},
		{present.KeyKP0, keyActions{keys: keyZero}}, {'r', keyActions{keys: keyR}},
	}
	for i, key := range "qawsedtgyhujikolxzp\b" {
		cases = append(cases, struct {
			key  int32
			want keyActions
		}{key, keyActions{keys: uint32(i+1) << 20}})
	}
	for i, keypad := range []int32{present.KeyKP1, present.KeyKP2, present.KeyKP3, present.KeyKP4, present.KeyKP5, present.KeyKP6, present.KeyKP7, present.KeyKP8, present.KeyKP9} {
		bits := uint32(i+1) << 16
		if i == 0 {
			bits |= keyOne
		}
		if i == 1 {
			bits |= keyTwo
		}
		cases = append(cases, struct {
			key  int32
			want keyActions
		}{int32('1' + i), keyActions{keys: bits}}, struct {
			key  int32
			want keyActions
		}{keypad, keyActions{keys: bits}})
	}
	for _, tc := range cases {
		for _, mods := range []uint8{0, present.ModShift, present.ModCtrl, present.ModAlt | present.ModCtrl} {
			e := present.Events{Keys: []present.KeyEvent{{Key: tc.key, Mods: mods}}}
			if got := keyBindings(&e); got != tc.want {
				t.Errorf("key %d mods %d: %+v want %+v", tc.key, mods, got, tc.want)
			}
			e.Keys[0].Repeat = true
			if got := keyBindings(&e); got != (keyActions{}) {
				t.Errorf("repeat %d: %+v", tc.key, got)
			}
		}
	}
	// SDL's F1..F12 codes, including virtual-terminal switching chords, stay unbound.
	for key := int32(0x4000003a); key <= 0x40000045; key++ {
		if got := keyBindings(&present.Events{Keys: []present.KeyEvent{{Key: key, Mods: present.ModCtrl | present.ModAlt}}}); got != (keyActions{}) {
			t.Fatal(got)
		}
	}
}

func TestKeyCodesKeepLastInPoll(t *testing.T) {
	for _, tc := range []struct {
		keys []int32
		want uint32
	}{
		{[]int32{'1', '2'}, keyOne | keyTwo | 2<<16},
		{[]int32{'q', 'a'}, 2 << 20},
		{[]int32{'9', '6'}, 6 << 16},
		{[]int32{'p', 'b', ' '}, 19<<20 | 4 | 2},
		{[]int32{'l', 'o'}, 15 << 20},
		{[]int32{'1', '0'}, 1<<16 | keyOne | keyZero},
	} {
		if got := keyBindings(&present.Events{Keys: keyEvents(tc.keys...)}).keys; got != tc.want {
			t.Errorf("%v: %#x want %#x", tc.keys, got, tc.want)
		}
	}
	got := keyBindings(&present.Events{Keys: keyEvents(present.KeyLeft, present.KeyLeft, '-', '-', 'b', 'b', ' ', ' ')})
	if got != (keyActions{keys: 6, seekDelta: -10, audioNudge: -.01}) {
		t.Fatal(got)
	}
	got = keyBindings(&present.Events{Keys: keyEvents(present.KeyLeft, present.KeyRight, '-', '=')})
	if got != (keyActions{}) {
		t.Fatal(got)
	}
}

func TestEscapeOutsideRingWins(t *testing.T) {
	for _, e := range []present.Events{
		{Escape: true, Keys: keyEvents('b', ' ')},
		{WindowClose: true, Keys: keyEvents('b', ' ')},
	} {
		m := NewModel(config.Default())
		m.MediaReady, m.BeamAllowed = true, true
		e.TimingReady = true
		m.Events(e)
		if !m.Safety.Quit || m.Safety.Beam || m.Safety.Paused {
			t.Fatal(m.Safety)
		}
	}
}

func TestKeyBindingsNoAllocations(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	e := present.Events{Keys: keyEvents('1', '2', 'q', 'a', present.KeyLeft, '-', 'b')}
	if n := testing.AllocsPerRun(1000, func() { _ = keyBindings(&e) }); n != 0 {
		t.Fatal(n)
	}
}

func TestAudioDeviceReopenPolicy(t *testing.T) {
	for _, tc := range []struct {
		kind   present.AudioDeviceEvents
		reopen bool
	}{
		{0, false}, {present.AudioPlaybackAdded, true}, {present.AudioPlaybackRemoved, true},
		{present.AudioPlaybackFormatChanged, false}, {present.AudioRecordingAdded, false},
		{present.AudioRecordingRemoved, false}, {present.AudioRecordingFormatChanged, false},
		{present.AudioPlaybackRemoved | present.AudioRecordingAdded, true},
	} {
		e := present.Events{AudioDevices: tc.kind, Keys: keyEvents('=')}
		if got := audioInput(e.AudioDevices, keyBindings(&e)); got != (AudioInput{DeviceChanged: tc.reopen, Nudge: .01}) {
			t.Errorf("kind %d: %+v", tc.kind, got)
		}
		e = controlFilter(e)
		if got := audioInput(e.AudioDevices, keyBindings(&e)); got != (AudioInput{DeviceChanged: tc.reopen}) {
			t.Errorf("controlled kind %d: %+v", tc.kind, got)
		}
	}
}

func BenchmarkKeyBindingsQuiet(b *testing.B) {
	var e present.Events
	b.ReportAllocs()
	for b.Loop() {
		_ = keyBindings(&e)
	}
}
