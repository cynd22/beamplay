package present

import (
	"beamplay/internal/testenv"
	"runtime"
	"slices"
	"testing"
)

func pollTestDisplay(t testing.TB) *NativeDisplay {
	t.Helper()
	runtime.LockOSThread()
	d := newPollTestDisplay()
	if d == nil {
		runtime.UnlockOSThread()
		t.Fatal("SDL event-only fixture failed")
	}
	t.Cleanup(func() { d.closePollTestDisplay(); runtime.UnlockOSThread() })
	return d
}

func TestPollRawKeysAndForwarding(t *testing.T) {
	d := pollTestDisplay(t)
	if !testPollKey('2', ModShift|ModCtrl, false) || !testPollKey('q', 0, true) || !testPollKey('1', 0, false) {
		t.Fatal("push failed")
	}
	e, err := d.PollEvents()
	want := []KeyEvent{{Key: '2', Mods: ModShift | ModCtrl}, {Key: '1'}}
	if err != nil || !slices.Equal(e.Keys, want) || e.Escape || e.WindowClose {
		t.Fatalf("raw input %+v, %v", e, err)
	}
	if e, err := d.PollEvents(); err != nil || len(e.Keys) != 0 {
		t.Fatalf("stale input %+v %v", e.Keys, err)
	}
	d.SetInputForward(true)
	if !testPollKey('b', ModAlt, true) || !testPollKey(KeyEscape, 0, false) {
		t.Fatal("push failed")
	}
	e, err = d.PollEvents()
	if err != nil || !slices.Equal(e.Keys, []KeyEvent{{Key: KeyEscape}}) || !e.Escape {
		t.Fatalf("forwarded keys %+v %v", e.Keys, err)
	}
	var input [InputCapacity]InputEvent
	n := d.DrainInput(input[:])
	if n != 2 || input[0].Name != "B" || input[0].Mods != ModAlt || !input[0].Repeat || input[1].Name != "Escape" {
		t.Fatalf("forwarded %+v", input[:n])
	}
	d.SetInputForward(false)
	if !testPollKey('b', 0, false) {
		t.Fatal("push failed")
	}
	e, err = d.PollEvents()
	if err != nil || !slices.Equal(e.Keys, []KeyEvent{{Key: 'b'}}) {
		t.Fatalf("plain input after forwarding %+v %v", e.Keys, err)
	}
}

func TestPollEscapeSurvivesFullForwardedRing(t *testing.T) {
	d := pollTestDisplay(t)
	d.SetInputForward(true)
	for range InputCapacity {
		if !testPollKey('x', 0, false) {
			t.Fatal("push failed")
		}
	}
	if !testPollKey(KeyEscape, 0, false) {
		t.Fatal("push failed")
	}
	e, err := d.PollEvents()
	if err != nil || !e.Escape || len(e.Keys) != InputCapacity+1 {
		t.Fatalf("full ring: escape=%v keys=%d err=%v", e.Escape, len(e.Keys), err)
	}
}

func TestPollRawAudioDeviceKinds(t *testing.T) {
	d := pollTestDisplay(t)
	for _, recording := range []bool{false, true} {
		for kind := range 3 {
			if !testPollAudio(kind, recording) {
				t.Fatal("push failed")
			}
			e, err := d.PollEvents()
			bit := kind
			if recording {
				bit += 3
			}
			if err != nil || e.AudioDevices != AudioDeviceEvents(1<<bit) {
				t.Fatalf("kind=%d recording=%v: devices=%d err=%v", kind, recording, e.AudioDevices, err)
			}
		}
	}
}

// The pre-refactor poll allocates one C feedback scratch record (even when
// empty). Raw keys must not add Go buffers or key-name strings to that baseline.
func TestInputPollAllocations(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	d := pollTestDisplay(t)
	for _, withKey := range []bool{false, true} {
		if n := testing.AllocsPerRun(1000, func() {
			if withKey && !testPollKey('b', 0, false) {
				panic("push failed")
			}
			e, err := d.PollEvents()
			if err != nil || (len(e.Keys) != 0) != withKey {
				panic("unexpected input or error")
			}
		}); n != 1 {
			t.Fatalf("withKey=%v: poll allocated %g objects; baseline is 1", withKey, n)
		}
	}
}

func BenchmarkQuietPoll(b *testing.B) {
	d := pollTestDisplay(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = d.PollEvents()
	}
}

func TestPollOversizedPlainKeyBurstKeepsOrderAndReusesStorage(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	d := pollTestDisplay(t)
	feed := func() {
		for i := range 3 * InputCapacity {
			if !testPollKey(int32('a'+i%26), 0, false) {
				t.Fatal("push failed")
			}
		}
		if !testPollKey('9', 0, false) || !testPollKey('q', 0, false) {
			t.Fatal("push failed")
		}
	}
	check := func() {
		e, err := d.PollEvents()
		if err != nil || len(e.Keys) != 3*InputCapacity+2 {
			t.Fatalf("burst len=%d err=%v", len(e.Keys), err)
		}
		for i, k := range e.Keys[:3*InputCapacity] {
			if k.Key != int32('a'+i%26) {
				t.Fatalf("key %d: %+v", i, k)
			}
		}
		if e.Keys[len(e.Keys)-2].Key != '9' || e.Keys[len(e.Keys)-1].Key != 'q' {
			t.Fatal("lost tail keys")
		}
	}
	feed()
	check()
	if n := testing.AllocsPerRun(10, func() { feed(); check() }); n != 1 {
		t.Fatalf("retained burst buffers added allocations: %g", n)
	}
}

func TestPollRawKeysSurviveForwardingOwnershipChange(t *testing.T) {
	d := pollTestDisplay(t)
	d.SetInputForward(true)
	if !testPollKey('b', 0, false) {
		t.Fatal("push failed")
	}
	e, err := d.PollEvents()
	// This is what a disconnect in this control tick does: clearing the UI
	// queue must not erase the raw keys that the plain player can now apply.
	d.SetInputForward(false)
	if err != nil || !slices.Equal(e.Keys, []KeyEvent{{Key: 'b'}}) {
		t.Fatalf("raw keys lost on disconnect: %+v %v", e.Keys, err)
	}
	var input [InputCapacity]InputEvent
	if n := d.DrainInput(input[:]); n != 0 {
		t.Fatalf("forwarded queue not cleared: %d", n)
	}
	if !testPollKey(' ', 0, false) {
		t.Fatal("push failed")
	}
	e, err = d.PollEvents()
	d.SetInputForward(true)
	if err != nil || !slices.Equal(e.Keys, []KeyEvent{{Key: ' '}}) {
		t.Fatalf("raw keys lost on connect: %+v %v", e.Keys, err)
	}
}
