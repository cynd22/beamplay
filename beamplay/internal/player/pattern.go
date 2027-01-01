package player

import (
	"beamplay/internal/audio"
	"beamplay/internal/budget"
	"beamplay/internal/calibration"
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/present"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"runtime"
	"sync/atomic"
	"time"
)

// PatternRenderer uploads one immutable field before its refresh loop. It never
// opens media or audio; T4 phase is supplied only by qualified presentation MSC.
type PatternRenderer struct {
	Display    *present.NativeDisplay
	Config     config.Config
	Pattern    calibration.Spec
	Optical    bool
	DecayScene calibration.DecayScene
	decayHz    float64 // actual tube rate from the qualified calibration plan
	// Match runs the T4 optometrist test when Pattern.Name is t4m; results
	// are written to MatchOut on completion or exit.
	Match          *calibration.Staircase
	MatchOut       string
	match          matchState
	safeToClose    atomic.Bool
	firstFrameSeen atomic.Bool
	fatal          atomic.Pointer[Status]
}

func (r *PatternRenderer) CriticalStatus() Status {
	s := Status{FramePresented: r.firstFrameSeen.Load()}
	if f := r.fatal.Load(); f != nil {
		s = *f
		s.FramePresented = r.firstFrameSeen.Load()
	}
	return s
}
func (r *PatternRenderer) report(status chan<- Status, s Status) {
	if s.Fatal {
		copy := s
		r.fatal.Store(&copy)
	}
	offer(status, s)
}
func (r *PatternRenderer) SafeToClose() bool { return r.safeToClose.Load() }
func (r *PatternRenderer) AudioEvents(AudioInput) audio.PlaybackStatus {
	return audio.PlaybackStatus{}
}
func (r *PatternRenderer) Run(ctx context.Context, snapshots *atomic.Pointer[Snapshot], status chan<- Status) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer r.Display.EndRenderThread()
	header := r.Pattern.Header()
	if r.DecayScene != "" {
		if err := r.prepareDecay(); err != nil {
			r.safeToClose.Store(true) // no GPU owners were borrowed
			r.report(status, Status{Message: err.Error(), Fatal: true})
			return
		}
		var err error
		header, err = r.DecayScene.Header()
		if err != nil {
			r.safeToClose.Store(true) // no GPU owners were borrowed
			r.report(status, Status{Message: err.Error(), Fatal: true})
			return
		}
	}
	d, err := gpu.NewBorrowedWithHeader(r.Display.GPUHandle(), header)
	if err != nil {
		r.report(status, Status{Message: err.Error(), Fatal: true})
		return
	}
	var field, target *gpu.Texture
	defer func() {
		if d.Failed() {
			return
		}
		if err := r.Display.AbortFrame(); err != nil {
			r.report(status, Status{Message: err.Error(), Fatal: true})
			return
		}
		d.Finish()
		if d.Failed() {
			return
		}
		if target != nil {
			target.Close()
		}
		if field != nil {
			field.Close()
		}
		r.safeToClose.Store(d.CloseSafely())
	}()
	frame, err := r.Display.Begin()
	if err != nil {
		r.report(status, Status{Message: err.Error(), Fatal: true})
		return
	}
	if ctx.Err() != nil {
		return
	}
	if frame.Flipped {
		r.report(status, Status{Message: "FLIPPED CALIBRATION TARGET", Fatal: true})
		return
	}
	var pixels []float32
	if r.DecayScene != "" {
		pixels, err = r.DecayScene.Build(frame.Width, frame.Height)
	} else {
		pixels, err = r.Pattern.Build(frame.Width, frame.Height)
	}
	if err != nil {
		r.report(status, Status{Message: err.Error(), Fatal: true})
		return
	}
	field, err = d.NewTexture(frame.Width, frame.Height, 32)
	if err == nil {
		err = field.UploadRGBA(pixels)
	}
	if err != nil {
		r.report(status, Status{Message: err.Error(), Fatal: true})
		return
	}
	pixels = nil
	target, err = d.WrapTexture(frame.Texture)
	if err != nil {
		r.report(status, Status{Message: err.Error(), Fatal: true})
		return
	}
	params := gpu.RefreshParameters{FPH: float32(r.Pattern.FPH.Float64()), Gain: 1, PeakNits: float32(r.Pattern.PeakNits), ReferenceNits: float32(r.Pattern.ReferenceNits), AbsolutePQ: r.Pattern.Mapping == budget.PQAbsolute, Encode: true, Dither: true, CountClamps: true}
	if r.Pattern.Name == "t4" || r.Pattern.Name == "t4m" {
		params.Gain = float32(r.Pattern.Gain)
	}
	if r.Match != nil {
		defer r.writeMatch("exit")
	}
	message := r.Pattern.Label()
	if r.DecayScene != "" {
		message = "DECAY CALIBRATION - B ENABLES - ESC QUITS"
	}
	if !r.Optical && r.DecayScene == "" {
		message = "SAFE PREVIEW - LEVELS REDUCED - NOT CALIBRATION / ESC QUITS"
	}
	// Real-time only after the first refresh has compiled the beam and OSD
	// pipelines (RLIMIT_RTTIME: see native_run.go); reset before returning.
	defer present.ThreadPriority(0)
	first := true
	var lastMSC, submitted uint64
	// As in playback: render while a feedback slot is free, wait only when full.
	needWake := false
	for {
		if needWake {
			// Same render-thread Wayland wait as playback (see native_run.go).
			if _, err := r.Display.WaitFeedback(present.FeedbackWait); err != nil {
				time.Sleep(present.FeedbackWait)
			}
			if ctx.Err() != nil {
				return
			}
			needWake = false
		}
		s := snapshots.Load()
		if s == nil {
			needWake = true
			continue
		}
		beam := r.BeamAllowed() && s.Beam && s.TimingReady
		if !first {
			frame, err = r.Display.Begin()
			if err != nil {
				if present.Retry(err) {
					needWake = true
					continue
				}
				r.report(status, Status{Message: err.Error(), Fatal: true})
				return
			}
			if frame.Flipped || frame.Width != field.Width || frame.Height != field.Height {
				r.report(status, Status{Message: "CALIBRATION PIXEL SIZE CHANGED - RESTART", Fatal: true})
				return
			}
			if err = target.Rebind(frame.Texture); err != nil {
				r.report(status, Status{Message: err.Error(), Fatal: true})
				return
			}
		}
		if ctx.Err() != nil {
			return
		}
		msc := FrameTarget(s, submitted, lastMSC)
		params.Beam = beam
		if r.Match != nil {
			message = r.matchStep(s, beam, &params, time.Now())
		}
		params.Phase = float32(r.PatternPhase(msc))
		if r.DecayScene != "" {
			cycle, cycleErr := clock.Cycle(msc, r.Pattern.FPH)
			if cycleErr != nil {
				r.report(status, Status{Message: cycleErr.Error(), Fatal: true})
				return
			}
			position, step := r.DecayScene.Scroll(cycle, r.decayHz)
			params.MatchLevel, params.MatchRatio = float32(position), float32(step)
			params.PhosphorDecay, params.BlackLift = float32(s.DecayValue), float32(r.Config.BlackLift)
		}
		params.TemporalSeed = uint32(msc)
		params.SlotNits = float32(r.SlotNits())
		if err = d.Refresh(target, field, field, field, params); err != nil {
			r.report(status, Status{Message: err.Error(), Fatal: true})
			return
		}
		labelNits := 40.0
		if r.DecayScene != "" {
			labelNits = 2
		}
		code, _ := budget.Encode(math.Min(labelNits, r.Pattern.Ceiling()), r.Pattern.ReferenceNits, r.Pattern.Mapping)
		if err = r.Display.Overlay(frame, &s.OSD, float32(math.Floor(code*1023)/1023)); err == nil {
			if ctx.Err() != nil {
				return
			}
			err = r.Display.Submit()
		}
		if err != nil {
			r.report(status, Status{Message: err.Error(), Fatal: true})
			return
		}
		r.firstFrameSeen.Store(true)
		r.report(status, Status{Message: message, Ready: true, BeamAllowed: r.BeamAllowed(), FramePresented: first, Speed: 1})
		submitted++
		if msc > 0 {
			lastMSC = msc
		}
		if first {
			raiseRenderPriority(r.Config.Diag.RenderPriority)
		}
		first = false
	}
}
func (r *PatternRenderer) PatternPhase(msc uint64) float64 { return clock.Phase(msc, r.Pattern.FPH) }

// The gentle T4 preview qualifies the same beam clock as optical calibration;
// only its brightness ceiling differs. Startup beam state remains input-owned.
func (r *PatternRenderer) BeamAllowed() bool {
	return r.DecayScene != "" || r.Pattern.Name == "t4" || r.Pattern.Name == "t4m"
}
func (r *PatternRenderer) SlotNits() float64 {
	if !r.Optical {
		ceiling := 80.0
		if r.Config.WhiteNits > 0 {
			ceiling = math.Min(ceiling, r.Config.WhiteNits)
		}
		return math.Min(ceiling, r.Pattern.Ceiling())
	}
	return r.Pattern.Ceiling()
}

type matchState struct {
	started, written bool
	answers          [3]uint64
	blankUntil       time.Time
	trials           int
	message          string
	key              [3]float64
}

// matchBlank separates trials with black so the eye cannot compare steps.
const matchBlank = 300 * time.Millisecond

// matchStep consumes at most one answer per input change, ignoring answers
// while the beam is off or during the blank, and sets the trial uniforms.
func (r *PatternRenderer) matchStep(s *Snapshot, beam bool, params *gpu.RefreshParameters, now time.Time) string {
	m := &r.match
	if !m.started {
		m.started, m.answers = true, s.Answers
	}
	if s.Answers != m.answers {
		var pressed []calibration.Answer
		for i := range s.Answers {
			if s.Answers[i] > m.answers[i] {
				pressed = append(pressed, calibration.Answer(i))
			}
		}
		m.answers = s.Answers
		if len(pressed) == 1 && beam && now.After(m.blankUntil) && !r.Match.Done() {
			r.Match.Answer(pressed[0])
			m.trials++
			m.blankUntil = now.Add(matchBlank)
			if r.Match.Done() {
				r.writeMatch("complete")
			}
		}
	}
	params.MatchLevel, params.MatchRatio, params.MatchSwap = 0, 0, false
	done, total := r.Match.Progress()
	text := "T4 MATCH: PRESS B TO START - BEAM OFF SHOWS BOTH STEADY"
	key := [3]float64{-1, float64(done), 0}
	switch {
	case r.Match.Done():
		text, key = "T4 MATCH DONE - RESULTS SAVED - ESC QUITS", [3]float64{-2, 0, 0}
	case !beam:
		// Both sides steady at the current level so the image does not jump.
		f, _, _, _ := r.Match.Current()
		params.MatchLevel, params.MatchRatio = float32(f), 1
	case now.Before(m.blankUntil):
		key = [3]float64{-3, float64(done), float64(m.trials)}
	default:
		f, ratio, pulsedLeft, _ := r.Match.Current()
		params.MatchLevel, params.MatchRatio, params.MatchSwap = float32(f), float32(ratio), !pulsedLeft
		key = [3]float64{float64(m.trials), float64(done), float64(total)}
	}
	if key != m.key || m.message == "" {
		m.key = key
		if key[0] >= 0 || key[0] == -3 {
			text = fmt.Sprintf("T4 MATCH %d/%d LEVELS  TRIAL %d - BRIGHTER: ARROW KEY, SAME: SPACE", done, total, m.trials+1)
		}
		m.message = text
	}
	return m.message
}

type matchReport struct {
	Status        string              `json:"status"`
	Written       string              `json:"written"`
	FPH           string              `json:"fph"`
	Gain          float64             `json:"gain"`
	SlotNits      float64             `json:"slot_nits"`
	PeakNits      float64             `json:"peak_nits"`
	ReferenceNits float64             `json:"reference_nits"`
	Mapping       string              `json:"mapping"`
	Optical       bool                `json:"optical"`
	Note          string              `json:"note"`
	Levels        []calibration.Level `json:"levels"`
}

func (r *PatternRenderer) writeMatch(status string) {
	if r.Match == nil || r.MatchOut == "" || r.match.written || r.match.trials == 0 {
		return
	}
	r.match.written = true
	report := matchReport{Status: status, Written: time.Now().Format(time.RFC3339), FPH: r.Pattern.FPH.String(), Gain: r.Pattern.Gain, SlotNits: r.SlotNits(), PeakNits: r.Pattern.PeakNits, ReferenceNits: r.Pattern.ReferenceNits, Mapping: string(r.Pattern.Mapping), Optical: r.Optical,
		Note:   "staircase v2 (same = keep moving, reliable needs 4 real reversals). pse_ratio = steady/pulsed energy that looked equal; 1 = linear, <1 pulses look dimmer than their energy, >1 brighter. Level fraction is pulse amplitude / slot_nits.",
		Levels: r.Match.Levels}
	b, err := json.MarshalIndent(report, "", "  ")
	if err == nil {
		err = os.WriteFile(r.MatchOut, append(b, '\n'), 0o644)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "event=t4_match_write_failed path=%q err=%q\n", r.MatchOut, err)
		return
	}
	fmt.Fprintf(os.Stderr, "event=t4_match_written status=%s path=%q\n", status, r.MatchOut)
}
