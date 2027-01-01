package player

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// FullscreenWindow is implemented by windows that can leave borderless
// fullscreen into a normal window and come back (the control socket's
// fullscreen command). Every method runs on the input thread, the one
// calling PollEvents, which owns the SDL window.
type FullscreenWindow interface {
	StartedFullscreen() bool
	SetFullscreen(on bool, width, height int) error
	// FullscreenSettled: fullscreen at the original pixels again, held long
	// enough that the render thread presents at full size (beam may return).
	FullscreenSettled() bool
}

type screenMode uint8

const (
	screenFull      screenMode = iota // fullscreen, settled: the beam may run
	screenLeaving                     // beam off and paused; the SDL call waits for beam-off presents
	screenWindowed                    // a normal window showing the beam-off still
	screenReturning                   // back to fullscreen requested; waiting for it to settle
)

// leaveFrames: the window leaves fullscreen only once a frame submitted
// after the beam went off is the newest one presented, so the compositor
// never holds (or scales) a strobed beam frame through the transition.
// Frames in flight (at most 6) plus the one being rendered are older.
const leaveFrames = 8

// leaveTimeout bounds that wait when presents stall (nothing new reaches
// the screen then anyway).
const leaveTimeout = 250 * time.Millisecond

const windowedReason = "windowed: beam off"

// returnTimeout bounds a return to fullscreen: if the window is not on the
// beam output at its fullscreen size by then (KWin may put it elsewhere), it goes back to a window
// and says so in the status message.
const returnTimeout = 2 * time.Second

// returnFailedPrefix starts the status message of a failed return.
const returnFailedPrefix = "fullscreen failed: "

func (m *Model) returnFailedReason() string {
	output := m.Config.Output
	if output == "" {
		output = "the beam output"
	}
	return fmt.Sprintf("%swindow not on %s after %.0f s; still windowed", returnFailedPrefix, output, returnTimeout.Seconds())
}

// screenState is the fullscreen <-> window switch. Input thread only.
type screenState struct {
	win         FullscreenWindow // nil: the window cannot switch (opened windowed)
	width       int
	height      int
	mode        screenMode
	restoreBeam bool // the beam was on before leaving: it returns through the B gate
	offID       uint64
	offAt       time.Time
	returnAt    time.Time // when the return to fullscreen was asked for
	calls       int       // SDL switch calls made (diagnostic)
}

// full reports whether the beam may run as far as the window is concerned.
func (s *screenState) full() bool { return s.mode == screenFull }

// fullscreen is the status field: the mode last asked for.
func (s *screenState) fullscreen() bool {
	if s.win == nil {
		return false
	}
	return s.mode == screenFull || s.mode == screenReturning
}

// attachScreen enables the switch when the window opened fullscreen and can
// switch. The window size is the config's width/height, else 1280x720.
func (m *Model) attachScreen(fw FullscreenWindow) {
	if fw == nil || !fw.StartedFullscreen() {
		return
	}
	width, height := m.Config.Width, m.Config.Height
	if width <= 0 || height <= 0 {
		width, height = 1280, 720
	}
	m.screen.win, m.screen.width, m.screen.height = fw, width, height
}

// fullscreenCommand applies the control socket's fullscreen command: on=false
// pauses, takes the beam off (remembering it) and starts leaving; on=true
// starts the return. The SDL calls happen in screenStep.
func (m *Model) fullscreenCommand(on *bool, env *controlEnv) error {
	if m.Safety.Quit {
		return errors.New("quitting")
	}
	if !env.started {
		return errors.New("not started yet")
	}
	want := !m.screen.fullscreen()
	if on != nil {
		want = *on
	}
	if !want {
		m.leaveFullscreen(env.now)
		return nil
	}
	switch {
	case m.screen.win == nil:
		return errors.New("player opened windowed: fullscreen needs a restart")
	case m.screen.mode == screenLeaving:
		m.screen.mode = screenFull // not left yet: nothing to undo
		if m.Safety.Reason == windowedReason {
			m.Safety.Reason = "safe mode: beam off"
		}
	case m.screen.mode == screenWindowed:
		m.screen.mode, m.screen.returnAt = screenReturning, env.now
		if err := m.screen.win.SetFullscreen(true, 0, 0); err != nil {
			m.screen.mode = screenWindowed
			return fmt.Errorf("fullscreen: %w", err)
		}
		m.screen.calls++
		if strings.HasPrefix(m.Safety.Reason, returnFailedPrefix) {
			m.Safety.Reason = windowedReason // trying again
		}
	}
	return nil
}

// leaveFullscreen: paused, beam off now (the snapshot this tick carries it).
func (m *Model) leaveFullscreen(now time.Time) {
	m.Safety.Paused = true
	if m.Safety.Beam {
		m.screen.restoreBeam = true
	}
	m.Safety.Beam = false
	if m.screen.win == nil { // opened windowed: pause and beam off only
		m.Safety.Reason = "beam off"
		return
	}
	m.Safety.Reason = windowedReason
	if m.screen.mode == screenLeaving || m.screen.mode == screenWindowed {
		return
	}
	// From screenReturning the window is already being made fullscreen: it
	// leaves again after the same beam-off wait (the beam is not on there).
	m.screen.mode, m.screen.offID, m.screen.offAt = screenLeaving, m.presentID, now
}

// screenStep runs once per input tick, after the events and commands: it
// makes the SDL call to leave once the beam-off frames are on screen, ends a
// return once the window settled at full size, and then brings the beam back
// through the B gate if it was on before. beamTaken: the viewer or the shell
// pressed B or sent beam this tick, which cancels the automatic return.
func (m *Model) screenStep(now time.Time, started, beamTaken bool) {
	s := &m.screen
	if beamTaken {
		s.restoreBeam = false
	}
	if s.win == nil {
		return
	}
	switch s.mode {
	case screenLeaving:
		m.Safety.Beam = false
		if m.presentID < s.offID+leaveFrames && now.Sub(s.offAt) < leaveTimeout {
			return
		}
		s.mode = screenWindowed
		s.calls++
		if err := s.win.SetFullscreen(false, s.width, s.height); err != nil {
			s.mode = screenFull
			m.Message = "WINDOW SWITCH FAILED: " + err.Error()
			fmt.Fprintf(os.Stderr, "event=fullscreen on=false err=%q\n", err)
			return
		}
		fmt.Fprintf(os.Stderr, "event=fullscreen on=false width=%d height=%d wait_presents=%d\n", s.width, s.height, m.presentID-s.offID)
	case screenWindowed:
		m.Safety.Beam = false
	case screenReturning:
		m.Safety.Beam = false
		if !s.win.FullscreenSettled() {
			if now.Sub(s.returnAt) < returnTimeout {
				return
			}
			// Not on the beam output (or not at its size) in time: back to
			// a window rather than fullscreen on the wrong monitor. The
			// display guard stays off (windowed), so nothing exits.
			s.mode = screenWindowed
			s.calls++
			err := s.win.SetFullscreen(false, s.width, s.height)
			m.Safety.Reason = m.returnFailedReason()
			fmt.Fprintf(os.Stderr, "event=fullscreen on=true settled=false timeout_s=%.1f leave_err=%v\n", returnTimeout.Seconds(), err)
			return
		}
		s.mode = screenFull
		if m.Safety.Reason == windowedReason || strings.HasPrefix(m.Safety.Reason, returnFailedPrefix) {
			m.Safety.Reason = "safe mode: beam off"
		}
		fmt.Fprintf(os.Stderr, "event=fullscreen on=true settled=true restore_beam=%t\n", s.restoreBeam)
	case screenFull:
		if s.restoreBeam && started && !m.Safety.Quit && !m.Safety.Beam && m.beamReady() {
			s.restoreBeam = false
			m.toggleBeam(true)
			fmt.Fprintf(os.Stderr, "event=fullscreen beam_restored=%t\n", m.Safety.Beam)
		}
	}
}
