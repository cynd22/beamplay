package present

import (
	"fmt"
	"math/rand"
	"testing"
)

// Direct display (--kms): keys come from the terminal as bytes. Esc alone becomes
// Esc after a deadline; fragmented/unknown sequences are swallowed whole and
// Ctrl+C quits.
func TestTTYKeysDecode(t *testing.T) {
	if !testTTYKeys() {
		t.Fatal("terminal bytes decoded to the wrong keys")
	}
}

const ttyEscapeNS = 30_000_000

func TestTTYNavigationSequences(t *testing.T) {
	type keyCase struct {
		seq, name string
		mods      uint8
	}
	cases := []keyCase{
		{"\x1b[5~", "PageUp", 0}, {"\x1b[6~", "PageDown", 0},
		{"\x1b[1~", "Home", 0}, {"\x1b[4~", "End", 0}, // Linux console
		{"\x1b[7~", "Home", 0}, {"\x1b[8~", "End", 0}, // rxvt
		{"\x1b[H", "Home", 0}, {"\x1b[F", "End", 0}, // normal cursor mode
		{"\x1bOH", "Home", 0}, {"\x1bOF", "End", 0}, // application cursor mode
	}
	for i, name := range []string{"Up", "Down", "Right", "Left"} {
		for _, prefix := range []string{"\x1b[", "\x1bO"} {
			cases = append(cases, keyCase{prefix + string(rune('A'+i)), name, 0})
		}
		for _, modifier := range []struct {
			param string
			mods  uint8
		}{{"2", ModShift}, {"5", ModCtrl}} {
			cases = append(cases, keyCase{"\x1b[1;" + modifier.param + string(rune('A'+i)), name, modifier.mods})
		}
		cases = append(cases, keyCase{"\x1b[" + string(rune('a'+i)), name, ModShift})
		cases = append(cases, keyCase{"\x1bO" + string(rune('a'+i)), name, ModCtrl})
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%q", tc.seq), func(t *testing.T) {
			for split := 0; split <= len(tc.seq); split++ {
				t.Run(fmt.Sprintf("split%d", split), func(t *testing.T) {
					d := newTTYTestDecoder()
					defer d.close()
					var got []InputEvent
					feed := func(b string, now int64) {
						t.Helper()
						events, quit := d.decode([]byte(b), now)
						if quit {
							t.Fatalf("input %q: quit=%v", b, quit)
						}
						got = append(got, events...)
					}
					feed(tc.seq[:split], 0)
					if split < len(tc.seq) && len(got) != 0 {
						t.Fatalf("incomplete prefix emitted %+v", got)
					}
					feed("", 1_000_000)
					feed(tc.seq[split:], 2_000_000)
					feed("", 2*ttyEscapeNS)
					if len(got) != 1 || got[0].Name != tc.name || got[0].Mods != tc.mods {
						t.Fatalf("got %+v, want %s mods=%d", got, tc.name, tc.mods)
					}
					// A separate Esc after each sequence still expires once.
					feed("\x1b", 3*ttyEscapeNS)
					feed("", 4*ttyEscapeNS-1)
					if len(got) != 1 {
						t.Fatalf("Esc emitted before deadline: %+v", got)
					}
					feed("", 4*ttyEscapeNS)
					if len(got) != 2 || got[1].Name != "Escape" {
						t.Fatalf("Esc did not leave: %+v", got)
					}
					// Esc after any incomplete prefix cancels it and can quit;
					// a following complete navigation sequence still works.
					if split < len(tc.seq) {
						got = nil
						feed(tc.seq[:split], 5*ttyEscapeNS)
						feed("\x1b", 5*ttyEscapeNS+1)
						feed("", 6*ttyEscapeNS+1)
						feed(tc.seq, 7*ttyEscapeNS)
						if len(got) != 2 || got[0].Name != "Escape" || got[1].Name != tc.name || got[1].Mods != tc.mods {
							t.Fatalf("Esc recovery: %+v", got)
						}
						// A new sequence's Esc also cancels an old prefix before
						// the deadline, without an extra quit or leaked tail.
						got = nil
						feed(tc.seq[:split], 8*ttyEscapeNS)
						feed(tc.seq, 8*ttyEscapeNS+1)
						if len(got) != 1 || got[0].Name != tc.name || got[0].Mods != tc.mods {
							t.Fatalf("sequence restart: %+v", got)
						}
					}
					if split >= 2 && split < len(tc.seq) {
						// Only lone Esc has a timeout; parameters survive stalls.
						got = nil
						feed(tc.seq[:split], 9*ttyEscapeNS)
						feed("", 100*ttyEscapeNS)
						if len(got) != 0 {
							t.Fatalf("stalled prefix emitted %+v", got)
						}
						feed(tc.seq[split:], 100*ttyEscapeNS+1)
						if len(got) != 1 || got[0].Name != tc.name || got[0].Mods != tc.mods {
							t.Fatalf("stalled sequence: %+v", got)
						}
					}
				})
			}
			// Deliver one byte per poll, the most fragmented possible input.
			d := newTTYTestDecoder()
			defer d.close()
			for i := range tc.seq {
				got, quit := d.decode([]byte{tc.seq[i]}, int64(i)*1_000_000)
				if quit || (i < len(tc.seq)-1 && len(got) != 0) {
					t.Fatalf("byte %d: got %+v quit=%v", i, got, quit)
				}
				if i == len(tc.seq)-1 && (len(got) != 1 || got[0].Name != tc.name || got[0].Mods != tc.mods) {
					t.Fatalf("last byte: %+v", got)
				}
			}
		})
	}
}

func TestTTYUnknownNavigationSequences(t *testing.T) {
	for _, seq := range []string{
		// Ctrl+Alt+function keys are consumed as complete sequences.
		"\x1b[1;7P", "\x1b[1;7Q", "\x1b[1;7R", "\x1b[1;7S",
		"\x1b[15;7~", "\x1b[17;7~", "\x1b[18;7~", "\x1b[19;7~",
		"\x1b[20;7~", "\x1b[21;7~", "\x1b[23;7~", "\x1b[24;7~",
		"\x1b[1;3B", "\x1b[1;4B", "\x1b[1;7B", "\x1b[1;8B", // Alt stays swallowed
		"\x1b[1;0B", "\x1b[1;9B", "\x1b[1;22B", "\x1b[01;2B", "\x1b[;2B",
		"\x1b[1;2;B", "\x1b[1;2 B", "\x1b[1;\x002B", "\x1b[?1;2B",
		"\x1b[999999999999999999999999999999999999999999999999999999999B",
		"\x1b[3~", "\x1b[9~", "\x1b[5;2~", "\x1b[1;2H", "\x1b[1;2F",
		"\x1bO1;2B", "\x1bNB", "\x1b[[B", "\x1b[1;2b", "\x1b" + "b", "\x02",
	} {
		for split := 0; split <= len(seq); split++ {
			d := newTTYTestDecoder()
			for i, chunk := range []string{seq[:split], seq[split:], ""} {
				got, quit := d.decode([]byte(chunk), int64(i)*1_000_000)
				if len(got) != 0 || quit {
					t.Errorf("%q split %d chunk %d: %+v quit=%v", seq, split, i, got, quit)
				}
			}
			// A fresh literal b after the final must still enable the beam.
			got, quit := d.decode([]byte("b"), 4_000_000)
			if len(got) != 1 || got[0].Name != "B" || quit {
				t.Errorf("literal b after %q: %+v quit=%v", seq, got, quit)
			}
			d.close()
		}
	}
}

// The framing oracle checks whether every literal b/B should be outside a
// sequence. It catches leaked tails and swallowed literals, but a framing mistake
// shared with the decoder could pass. The second oracle below only uses the
// current byte, distance from Esc and elapsed time: it cannot check longer
// sequence tails, but does not depend on that framing model.
func checkTTYBeamBytes(t *testing.T, data []byte) {
	t.Helper()
	d := newTTYTestDecoder()
	defer d.close()
	const (
		plain = iota
		escape
		csiStart
		control
		controlString
	)
	state, deadline, now := plain, int64(0), int64(0)
	lastEsc, lastEscNS := -1, int64(0)
	for i, b := range data {
		now += 1_000_000
		if i%31 == 0 { // include input stalls and expired lone Esc
			now += ttyEscapeNS
		}
		if state == escape && now >= deadline {
			state = plain
		}
		wantBeam := state == plain && (b == 'b' || b == 'B')
		if b == 0x1b {
			state, deadline = escape, now+ttyEscapeNS
		} else {
			switch state {
			case escape:
				switch {
				case b == '[':
					state = csiStart
				case b == 'O' || b == 'N' || (b >= 0x20 && b <= 0x2f):
					state = control
				case b == ']' || b == 'P' || b == 'X' || b == '^' || b == '_':
					state = controlString
				default:
					state = plain
				}
			case csiStart:
				state = control
				if b != '[' && b >= 0x40 && b <= 0x7e {
					state = plain
				}
			case control:
				if b >= 0x40 && b <= 0x7e {
					state = plain
				}
			case controlString:
				if b == 7 {
					state = plain
				}
			}
		}
		got, _ := d.decode([]byte{b}, now)
		beamKey := false
		for _, e := range got {
			beamKey = beamKey || e.Name == "B"
		}
		if b == 0x1b {
			lastEsc, lastEscNS = i, now
		}
		if beamKey {
			// Even the shortest swallowed sequence (Esc plus one byte) must
			// finish before a literal beam key can follow it: at least two
			// bytes after Esc. An expired lone Esc permits the next byte.
			if b != 0x62 && b != 0x42 {
				t.Fatalf("beam from non-b/B byte %d (%#x) in %x", i, b, data)
			}
			if lastEsc >= 0 && i-lastEsc < 2 && now-lastEscNS < ttyEscapeNS {
				t.Fatalf("beam too soon after Esc at byte %d in %x", i, data)
			}
		}
		if beamKey != wantBeam {
			t.Fatalf("byte %d (%#x) in %x: beamKey=%v wantBeam=%v", i, b, data, beamKey, wantBeam)
		}
	}
}

func TestTTYKeysRandomStreams(t *testing.T) {
	r := rand.New(rand.NewSource(195))
	for range 256 {
		data := make([]byte, 1024)
		_, _ = r.Read(data)
		checkTTYBeamBytes(t, data)
		// Also bias toward escapes, modifiers and beam-like final bytes.
		alphabet := []byte("\x1b[ON;0123456789~ABCDHFabcdBb\x02\x03\x07]P_\\")
		for i := range data {
			data[i] = alphabet[r.Intn(len(alphabet))]
		}
		checkTTYBeamBytes(t, data)
	}
}

func FuzzTTYKeysNeverEnableBeam(f *testing.F) {
	for _, seed := range []string{"bB\x02", "\x1b[B\x1b[1;2Bb", "\x1b[1;5B\x1bOB", "\x1b[[B", "\x1b[999999999B", "\x1b]B123\x1b\\b", "\x1b\x1b[5~\x1b"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(checkTTYBeamBytes)
}

// Direct display: a hardware-timed feedback's kernel sequence becomes the
// clock's vblank identity; a discarded or untimed one never does.
func TestKMSFeedbackUsesKernelSequence(t *testing.T) {
	f := kmsFeedback(Feedback{MSC: 5000, TimestampNS: 1, HardwareClock: true, VSync: true})
	if f.RecoveredMSC != 5000 || f.SequenceSource != "kms-sampled" {
		t.Fatalf("recovered=%d source=%q", f.RecoveredMSC, f.SequenceSource)
	}
	for _, in := range []Feedback{{MSC: 5000, Discarded: true, HardwareClock: true}, {MSC: 5000}, {HardwareClock: true}} {
		if out := kmsFeedback(in); out.RecoveredMSC != 0 || out.SequenceSource != "" {
			t.Fatalf("%+v gained a sequence", in)
		}
	}
	// Two refreshes one apart, then one skipped: the clock counts exactly it.
	c, err := NewVblankClock(1e9 / 240)
	if err != nil {
		t.Fatal(err)
	}
	period := int64(4166667)
	for i, seq := range []uint64{100, 101, 103, 104} {
		f := kmsFeedback(Feedback{MSC: seq, TimestampNS: 1_000_000_000 + int64(seq-100)*period, RefreshNS: uint32(period), HardwareClock: true, VSync: true})
		if err := c.Observe(f); err != nil {
			t.Fatalf("feedback %d: %v", i, err)
		}
	}
	if c.Missed() != 1 || c.PhaseSource() != "kernel-drm" {
		t.Fatalf("missed=%d source=%q", c.Missed(), c.PhaseSource())
	}
}

func TestKMSFeedbackRecoveryAndAttribution(t *testing.T) {
	if !testKMSFeedback() {
		t.Fatal("sample recovery or attribution cross-check failed")
	}
}

func TestKMSTerminalSetupAndRestoration(t *testing.T) {
	if !testKMSTerminal() {
		t.Fatal("terminal setup failure or independent restoration failed")
	}
}

func TestTTYControlBytesCannotBecomeBeamKey(t *testing.T) {
	for control := byte(0); control < 32; control++ {
		d := newTTYTestDecoder()
		got, quit := d.decode([]byte{control}, 0)
		expired, _ := d.decode(nil, ttyEscapeNS)
		for _, key := range append(got, expired...) {
			if key.Key == 'b' || key.Name == "B" {
				t.Errorf("control byte %#x became B: %+v", control, key)
			}
		}
		if quit != (control == 3) {
			t.Errorf("control byte %#x quit=%v", control, quit)
		}
		// Both literal forms still reach the player as SDL's lowercase keycode.
		for _, literal := range []byte{'b', 'B'} {
			keys, quit := d.decode([]byte{literal}, 2*ttyEscapeNS)
			if len(keys) != 1 || keys[0].Key != 'b' || keys[0].Name != "B" || quit {
				t.Errorf("literal %q after %#x: %+v quit=%v", literal, control, keys, quit)
			}
		}
		d.close()
	}
}
