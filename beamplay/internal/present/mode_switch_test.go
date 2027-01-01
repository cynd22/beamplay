package present

import (
	"fmt"
	"testing"
)

// Fullscreen <-> window switch (control socket "fullscreen"): the pixel-size
// changes our own switch causes never read as an output change (which exits
// the player), the swapchain may follow the window only then, and once the
// window is back at its fullscreen pixels and settled, the restart-on-change
// guard is back in force. Pure fixture; no SDL, Vulkan or window.
func TestModeSwitchIsNotAnOutputChange(t *testing.T) {
	if !testModeSwitch() {
		t.Fatal("fullscreen/window switch misread as an output change, or the guard did not return")
	}
}

// KWin put the windowed player on the other monitor and the display
// check exited it. Windowed, any display is tolerated; the return asks for
// fullscreen on the beam output explicitly (position on it, then the
// desktop-mode fullscreen request) and only settles there. Pure fixture
// (recorded window calls, no SDL window).
func TestWindowSwitchToleratesOtherDisplayAndTargetsBeamOutput(t *testing.T) {
	calls, ok := testWindowSwitch()
	// SDL_WINDOWPOS_CENTERED_DISPLAY(3) = 0x2FFF0000 | 3.
	want := fmt.Sprintf("resizable 0;pump;position %x,%x;mode 0;fullscreen 1;", 0x2FFF0003, 0x2FFF0003)
	if calls != want {
		t.Errorf("return to fullscreen made %q, want %q", calls, want)
	}
	if !ok {
		t.Fatal("windowed display change misread as an output change, the return settled off the beam output, or the guard did not return")
	}
}

// Away (windowed), feedback from a 60 Hz monitor never reaches the clock:
// no WRONGOUTPUT latch, no failure or output change, no beam phase. Back
// on the beam output the clock requalifies from scratch (TimingReady false
// until then), and the index and miss count carry on.
func TestAwayFeedbackBypassesTheClock(t *testing.T) {
	c, err := NewVblankClock(1e9 / 240)
	if err != nil {
		t.Fatal(err)
	}
	d := &NativeDisplay{Clock: c}
	poll := func(fs ...Feedback) Events {
		var out Events
		for _, f := range fs {
			d.observeFeedback(&out, f)
		}
		d.feedbackStatus(&out, true)
		return out
	}
	var batch []Feedback
	for i := uint64(1); i <= 60; i++ {
		batch = append(batch, vblankSample(i, 240))
	}
	if e := poll(batch...); !e.TimingReady || e.TargetMSC != 61 {
		t.Fatalf("not qualified on the beam output: %+v", e.TimingReason)
	}
	d.setAway(true)
	batch = batch[:0]
	for i := uint64(1); i <= 30; i++ {
		f := vblankSample(i, 60) // the other monitor
		f.TimestampNS += 1e9
		f.PresentID = 1000 + i
		batch = append(batch, f)
	}
	e := poll(batch...)
	if e.FeedbackFailed || e.PropertiesChanged || c.WrongOutput() {
		t.Fatalf("60 Hz feedback while away tripped the clock: %+v", e)
	}
	if !e.Presented || e.Feedback.PresentID != 1030 || e.TargetMSC != 0 || e.Missed != 0 {
		t.Fatalf("away events: presented %t id %d target %d missed %d", e.Presented, e.Feedback.PresentID, e.TargetMSC, e.Missed)
	}
	d.setAway(false)
	if e := poll(); e.TimingReady {
		t.Fatal("timing still qualified after coming back")
	}
	batch = batch[:0]
	for i := uint64(1); i <= 60; i++ {
		f := vblankSample(i, 240)
		f.TimestampNS += 3e9
		batch = append(batch, f)
	}
	e = poll(batch...)
	if !e.TimingReady || e.FeedbackFailed || e.PropertiesChanged || c.LastIndex() != 120 || e.Missed != 0 {
		t.Fatalf("did not requalify: ready %t reason %q index %d missed %d", e.TimingReady, e.TimingReason, c.LastIndex(), e.Missed)
	}
	// Not away, a foreign rate still latches WRONGOUTPUT (restart-only).
	if e := poll(vblankSample(500, 60)); !e.FeedbackFailed || !e.PropertiesChanged || !c.WrongOutput() {
		t.Fatal("fullscreen foreign-rate feedback no longer refused")
	}
	d.setAway(true)
	d.setAway(false)
	if !c.WrongOutput() {
		t.Fatal("a round trip cleared WRONGOUTPUT")
	}
}
