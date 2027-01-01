package player

import (
	"fmt"
	"math"
	"math/rand"
	"time"
)

// Blind A/B test: two presets (variants A=0 and B=1) take turns on the same
// segment [Start, Start+Loop). Each trial assigns them to labels "1" and "2"
// at random; the pair plays once, then keeps looping with a prompt until the
// viewer answers 1, 2 or 0 (no preference). R replays the pair from "1".
//
// The session is pure input-thread state: Model.abStep feeds it keys, the
// beam state and the renderer's media position, and turns its seek requests
// into seek generations. The renderer only reads Snapshot.Variant/Blank.

const (
	// abHold is black (paused, blanked) before each segment so the eye does
	// not compare across a cut, as the T4 match test's blank does.
	abHold = 500 * time.Millisecond
	// abLabel is how long "1"/"2" stays on screen after a segment starts.
	abLabel = 1500 * time.Millisecond
	// abWarmup bounds the wait for auto-beam before trial 1 starts anyway
	// (each trial then records beam_off).
	abWarmup = 15 * time.Second
	// abSlack ends a segment whose media position never reaches the end
	// (stall, media error) so the test cannot hang.
	abSlack = 5 * time.Second
)

type abPhase int

const (
	abWarming abPhase = iota // blank, waiting for the beam before trial 1
	abHolding                // blank and paused before a segment
	abPlaying
	abDone
)

// ABTrial is one answered (or abandoned) trial in the results file.
type ABTrial struct {
	Trial int `json:"trial"`
	// Order is the variant shown as "1" and as "2", e.g. ["B","A"].
	Order   [2]string `json:"order"`
	Pressed string    `json:"pressed"` // "1", "2" or "0"; "" if unanswered
	Choice  string    `json:"choice"`  // "A", "B" or "none"
	// Seconds is from the end of the first full pair (the prompt) to the
	// answer; TotalSeconds from the trial's first segment to the answer.
	Seconds      float64 `json:"seconds"`
	TotalSeconds float64 `json:"total_seconds"`
	Replays      int     `json:"replays"`
	Segments     int     `json:"segments"`
	// BeamOff is true if the beam was off at any time while a segment of
	// this trial played (auto-beam re-arms after a missed-present burst).
	BeamOff bool `json:"beam_off"`
	// Timeouts counts segments ended by the wall clock, not media time.
	Timeouts int `json:"timeouts,omitempty"`
}

type ABSession struct {
	Start, Loop float64
	Trials      int
	Seed        int64
	Results     []ABTrial
	rng         *rand.Rand
	phase       abPhase
	order       [2]int // variant shown as "1" and "2"
	showing     int    // 0 = "1", 1 = "2"
	pairSeen    bool
	current     ABTrial
	begun       time.Time
	trialStart  time.Time
	promptStart time.Time
	holdUntil   time.Time
	labelUntil  time.Time
	segStart    time.Time
	segGen      uint64
}

// NewABSession starts in the warm-up phase; the caller seeks to Start.
func NewABSession(start, loop float64, trials int, seed int64) *ABSession {
	return &ABSession{Start: start, Loop: loop, Trials: trials, Seed: seed, rng: rand.New(rand.NewSource(seed))}
}

type abInput struct {
	now        time.Time
	keys       uint32
	beam       bool // beam actually on (snapshot Beam)
	mediaReady bool
	mediaGen   uint64
	mediaPTS   float64
}

// begin records the warm-up start; the caller has seeked to Start.
func (a *ABSession) begin(now time.Time, gen uint64) {
	a.begun, a.segGen, a.phase = now, gen, abWarming
}

// seeked records the seek generation a requested segment plays under.
func (a *ABSession) seeked(gen uint64) { a.segGen = gen }

func (a *ABSession) startSegment(now time.Time) {
	a.phase = abHolding
	a.holdUntil = now.Add(abHold)
	a.labelUntil = a.holdUntil.Add(abLabel)
	a.current.Segments++
}

func (a *ABSession) startTrial(now time.Time) {
	a.order = [2]int{0, 1}
	if a.rng.Intn(2) == 1 {
		a.order = [2]int{1, 0}
	}
	a.showing, a.pairSeen, a.trialStart = 0, false, now
	a.current = ABTrial{Trial: len(a.Results) + 1, Order: [2]string{variantName(a.order[0]), variantName(a.order[1])}}
	a.startSegment(now)
}

func variantName(v int) string { return string(rune('A' + v)) }

// step advances the session; true means the caller must seek to Start and
// report the new generation with seeked.
func (a *ABSession) step(in abInput) bool {
	switch a.phase {
	case abDone:
		return false
	case abWarming:
		if in.beam || in.now.Sub(a.begun) >= abWarmup {
			a.startTrial(in.now)
			return true
		}
		return false
	}
	if in.keys&keyR != 0 {
		a.current.Replays++
		a.showing = 0
		a.startSegment(in.now)
		return true
	}
	if a.pairSeen {
		pressed := ""
		switch {
		case in.keys&keyOne != 0 && in.keys&keyTwo == 0:
			pressed = "1"
		case in.keys&keyTwo != 0 && in.keys&keyOne == 0:
			pressed = "2"
		case in.keys&keyZero != 0 && in.keys&(keyOne|keyTwo) == 0:
			pressed = "0"
		}
		if pressed != "" {
			a.answer(pressed, in.now)
			if len(a.Results) >= a.Trials {
				a.phase = abDone
				return false
			}
			a.startTrial(in.now)
			return true
		}
	}
	if a.phase == abHolding {
		if in.now.Before(a.holdUntil) {
			return false
		}
		a.phase, a.segStart = abPlaying, in.now
	}
	if !in.beam {
		a.current.BeamOff = true
	}
	ended := in.mediaGen == a.segGen && in.mediaPTS >= a.Start+a.Loop
	if !ended && in.now.Sub(a.segStart) >= time.Duration((a.Loop+abSlack.Seconds())*float64(time.Second)) {
		ended = true
		a.current.Timeouts++
	}
	if !ended {
		return false
	}
	a.showing ^= 1
	if a.showing == 0 && !a.pairSeen {
		a.pairSeen, a.promptStart = true, in.now
	}
	a.startSegment(in.now)
	return true
}

func (a *ABSession) answer(pressed string, now time.Time) {
	t := a.current
	t.Pressed = pressed
	switch pressed {
	case "1":
		t.Choice = variantName(a.order[0])
	case "2":
		t.Choice = variantName(a.order[1])
	default:
		t.Choice = "none"
	}
	t.Seconds = now.Sub(a.promptStart).Seconds()
	t.TotalSeconds = now.Sub(a.trialStart).Seconds()
	a.Results = append(a.Results, t)
}

// Variant is the preset on screen (0 = A, 1 = B); A while warming up.
func (a *ABSession) Variant() int {
	if a.phase == abWarming {
		return 0
	}
	return a.order[a.showing]
}

// Blank reports black output: warm-up and the hold before each segment.
func (a *ABSession) Blank() bool { return a.phase == abWarming || a.phase == abHolding }

// Paused holds media time: during the hold, and in warm-up once the first
// frame is up (so a long wait for the beam cannot run into the file's end).
func (a *ABSession) Paused(mediaReady bool) bool {
	return a.phase == abHolding || (a.phase == abWarming && mediaReady)
}
func (a *ABSession) Done() bool { return a.phase == abDone }

// text is the blind OSD: labels and prompt, never the variant names.
func (a *ABSession) text() string {
	switch a.phase {
	case abWarming:
		return "AB TEST: WAITING FOR BEAM\nB TOGGLES BEAM"
	case abDone:
		return "AB TEST DONE"
	}
	head := fmt.Sprintf("TRIAL %d/%d   -- %d --", len(a.Results)+1, a.Trials, a.showing+1)
	if !a.pairSeen {
		return head + "\n"
	}
	return head + "\nBETTER: 1 OR 2   NO PREFERENCE: 0   R REPLAYS"
}

func (a *ABSession) osdVisible(now time.Time) bool {
	return a.phase == abWarming || a.pairSeen || now.Before(a.labelUntil)
}

// ABSummary counts preferences; PValue is the exact two-sided binomial test
// of A vs B preferences against 50/50, ignoring "no preference" answers.
type ABSummary struct {
	A        int     `json:"a"`
	B        int     `json:"b"`
	None     int     `json:"none"`
	Answered int     `json:"answered"`
	PValue   float64 `json:"p_value"`
}

func (a *ABSession) Summary() ABSummary {
	var s ABSummary
	for _, t := range a.Results {
		switch t.Choice {
		case "A":
			s.A++
		case "B":
			s.B++
		case "none":
			s.None++
		}
	}
	s.Answered = len(a.Results)
	s.PValue = BinomialTwoSided(s.A, s.B)
	return s
}

// BinomialTwoSided is the exact two-sided sign-test p-value for a vs b
// successes at p = 0.5: twice the smaller tail, capped at 1.
func BinomialTwoSided(a, b int) float64 {
	n := a + b
	if n == 0 {
		return 1
	}
	k := min(a, b)
	tail := 0.0
	for i := 0; i <= k; i++ {
		lg, _ := math.Lgamma(float64(n + 1))
		li, _ := math.Lgamma(float64(i + 1))
		lr, _ := math.Lgamma(float64(n - i + 1))
		tail += math.Exp(lg - li - lr - float64(n)*math.Ln2)
	}
	return math.Min(1, 2*tail)
}

// ABPreset records one variant's file and resolved key values.
type ABPreset struct {
	Path   string         `json:"path"`
	Values map[string]any `json:"values"`
}

// ABReport is the results file.
type ABReport struct {
	Status  string   `json:"status"` // complete, quit or error: ...
	Written string   `json:"written"`
	File    string   `json:"file"`
	Start   float64  `json:"start"`
	Loop    float64  `json:"loop"`
	Trials  int      `json:"trials_planned"`
	Seed    int64    `json:"seed"`
	A       ABPreset `json:"a"`
	B       ABPreset `json:"b"`
	// Differing lists the keys that differ between A and B (switched live).
	Differing []string  `json:"differing_keys"`
	Results   []ABTrial `json:"trials"`
	Summary   ABSummary `json:"summary"`
	Note      string    `json:"note"`
}

// Report builds the results file contents for the session so far.
func (a *ABSession) Report(status, file string, pa, pb ABPreset, differing []string, now time.Time) ABReport {
	results := a.Results
	if results == nil {
		results = []ABTrial{}
	}
	return ABReport{Status: status, Written: now.Format(time.RFC3339), File: file, Start: a.Start, Loop: a.Loop, Trials: a.Trials, Seed: a.Seed, A: pa, B: pb, Differing: differing, Results: results, Summary: a.Summary(),
		Note: "order = variant shown as 1 and 2; choice = preferred variant. p_value: exact two-sided binomial (sign) test of A vs B, no-preference answers excluded. beam_off: the beam was off during part of that trial."}
}

// attachAB starts a session: seek to the segment, blank, wait for the beam.
func (m *Model) attachAB(a *ABSession, now time.Time) {
	m.ab = a
	m.SeekGeneration++
	m.SeekSeconds = a.Start
	a.begin(now, m.SeekGeneration)
}

// abStep runs the session for one input poll and quits when it completes.
func (m *Model) abStep(keys uint32, now time.Time) {
	a := m.ab
	if a == nil || a.Done() || m.Safety.Quit {
		return
	}
	in := abInput{now: now, keys: keys, beam: m.state().Beam, mediaReady: m.MediaReady, mediaGen: m.mediaGeneration, mediaPTS: m.MediaPTS}
	if a.step(in) {
		m.SeekGeneration++
		m.SeekSeconds = a.Start
		a.seeked(m.SeekGeneration)
	}
	if a.Done() {
		m.Message = "AB TEST DONE"
		m.Safety.Key(27)
	}
}

// abApply makes a snapshot blind-test aware: variant, blanking, the hold's
// pause and the variant's own white level.
func (m *Model) abApply(s *Snapshot) {
	a := m.ab
	if a == nil {
		return
	}
	s.AB = true
	s.Variant = a.Variant()
	s.Blank = a.Blank()
	s.Paused = s.Paused || a.Paused(m.MediaReady)
	if s.Variant < len(m.abWhite) && m.abWhite[s.Variant] > 0 {
		s.WhiteNits = m.abWhite[s.Variant]
	}
}

func (m *Model) abOSDText(s Snapshot) string {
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
	return fmt.Sprintf("%s\n%s  ESC QUITS%s", m.ab.text(), mode, reason)
}

// ABSource is implemented by renderers that run a blind A/B session. White
// returns each variant's requested white level.
type ABSource interface {
	ABSession() (*ABSession, [2]float64)
}
