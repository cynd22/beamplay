package calibration

import (
	"math"
	"math/rand"
)

// T4 match ("optometrist") test: one pulsed and one steady patch, the viewer
// answers which looks brighter, and an adaptive staircase per level converges
// on the steady/pulsed ratio that looks equal (the point of subjective
// equality, PSE). PSE 1.0 means the panel adds strobed light linearly; below
// 1 means pulses look dimmer than their energy (compressed), above 1 brighter.

// MatchFractions are pulse amplitudes as fractions of the slot ceiling. Low
// levels are included because a seam that does not change with brightness
// points away from near-peak compression.
var MatchFractions = [...]float64{.05, .1, .25, .5, .75, .95}

type Answer int

const (
	AnswerLeft Answer = iota
	AnswerRight
	AnswerSame
)

func (a Answer) String() string {
	switch a {
	case AnswerLeft:
		return "left"
	case AnswerRight:
		return "right"
	default:
		return "same"
	}
}

const (
	startOffset    = 0.3   // log2: first trial ×1.23 or ×0.81
	startStep      = 0.2   // log2 ≈ 15%
	minStep        = 0.025 // log2 ≈ 1.7%
	maxLogRatio    = 1.5
	doneReversals  = 6
	maxLevelTrials = 30
	// reliableReversals real (non-"same") reversals make a level's PSE usable.
	reliableReversals = 4
	pseReversals      = 4
)

type Trial struct {
	Ratio      float64 `json:"ratio"`
	PulsedLeft bool    `json:"pulsed_left"`
	Answer     string  `json:"answer"`
}

type Level struct {
	Fraction  float64   `json:"fraction"`
	Trials    []Trial   `json:"trials"`
	Reversals []float64 `json:"reversals"`
	Done      bool      `json:"done"`
	// PSE is the geometric mean of the last reversal ratios; with too few
	// reversals it falls back to the ratios answered "same".
	PSE      float64 `json:"pse_ratio"`
	Reliable bool    `json:"reliable"`
	sames    []float64
	sameDir  int
	logRatio float64
	step     float64
	lastDir  int
	maxLog   float64
}

type Staircase struct {
	Levels     []Level
	current    int
	pulsedLeft bool
	rng        *rand.Rand
}

// NewStaircase starts each level above or below equality at random. maxRatio
// bounds the steady patch so it never exceeds the slot ceiling (fph/fraction).
func NewStaircase(fractions []float64, fph float64, seed int64) *Staircase {
	s := &Staircase{rng: rand.New(rand.NewSource(seed))}
	for _, f := range fractions {
		l := Level{Fraction: f, step: startStep, maxLog: math.Min(maxLogRatio, math.Log2(fph/f))}
		l.logRatio = startOffset
		if s.rng.Intn(2) == 0 {
			l.logRatio = -startOffset
		}
		l.logRatio = math.Min(l.logRatio, l.maxLog)
		s.Levels = append(s.Levels, l)
	}
	s.pick()
	return s
}

func (s *Staircase) pick() {
	var open []int
	for i := range s.Levels {
		if !s.Levels[i].Done {
			open = append(open, i)
		}
	}
	if len(open) == 0 {
		s.current = -1
		return
	}
	s.current = open[s.rng.Intn(len(open))]
	s.pulsedLeft = s.rng.Intn(2) == 0
}

// Current is the trial on screen: level fraction, steady/pulsed energy ratio
// and which side pulses. ok is false once every level has finished.
func (s *Staircase) Current() (fraction, ratio float64, pulsedLeft, ok bool) {
	if s.current < 0 {
		return 0, 0, false, false
	}
	l := &s.Levels[s.current]
	return l.Fraction, math.Exp2(l.logRatio), s.pulsedLeft, true
}

func (s *Staircase) Done() bool { return s.current < 0 }

// Progress counts finished levels.
func (s *Staircase) Progress() (done, total int) {
	for _, l := range s.Levels {
		if l.Done {
			done++
		}
	}
	return done, len(s.Levels)
}

// Answer records which side looked brighter and moves to the next trial.
func (s *Staircase) Answer(a Answer) {
	if s.current < 0 {
		return
	}
	l := &s.Levels[s.current]
	ratio := math.Exp2(l.logRatio)
	l.Trials = append(l.Trials, Trial{Ratio: ratio, PulsedLeft: s.pulsedLeft, Answer: a.String()})
	if a == AnswerSame {
		// Keep moving the way the staircase was heading until a real answer
		// arrives, so it crosses the "same" zone and brackets both of its
		// edges; no reversal is counted and the step is unchanged.
		l.sames = append(l.sames, ratio)
		dir := l.lastDir
		if dir == 0 {
			dir = l.sameDir
		}
		if dir == 0 {
			dir = 1
			if l.logRatio > 0 {
				dir = -1
			}
		}
		l.sameDir = dir
		l.logRatio = math.Max(-maxLogRatio, math.Min(l.maxLog, l.logRatio+float64(dir)*l.step))
	} else {
		pulsedBrighter := (a == AnswerLeft) == s.pulsedLeft
		dir := -1 // steady looked brighter: lower it
		if pulsedBrighter {
			dir = 1
		}
		if l.lastDir != 0 && dir != l.lastDir {
			l.Reversals = append(l.Reversals, ratio)
			l.step = math.Max(l.step/2, minStep)
		}
		l.lastDir = dir
		l.logRatio = math.Max(-maxLogRatio, math.Min(l.maxLog, l.logRatio+float64(dir)*l.step))
	}
	if len(l.Reversals) >= doneReversals || len(l.Trials) >= maxLevelTrials {
		l.Done = true
	}
	l.Reliable = len(l.Reversals) >= reliableReversals
	l.PSE = pse(l.Reversals)
	if len(l.Reversals) < 2 && len(l.sames) > 0 {
		l.PSE = pse(l.sames)
	}
	s.pick()
}

func pse(reversals []float64) float64 {
	if len(reversals) == 0 {
		return 0
	}
	tail := reversals[max(0, len(reversals)-pseReversals):]
	sum := 0.0
	for _, r := range tail {
		sum += math.Log2(r)
	}
	return math.Exp2(sum / float64(len(tail)))
}
