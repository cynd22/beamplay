package player

import (
	"beamplay/internal/config"
	"beamplay/internal/present"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

// abDriver feeds a session the way Model.abStep does, with a fake clock and
// a fake renderer position that advances only while a segment plays.
type abDriver struct {
	t   *testing.T
	a   *ABSession
	now time.Time
	gen uint64
	pts float64
}

func newABDriver(t *testing.T, trials int, seed int64) *abDriver {
	d := &abDriver{t: t, a: NewABSession(10, 2, trials, seed), now: time.Unix(1000, 0), gen: 1}
	d.a.begin(d.now, d.gen)
	return d
}

func (d *abDriver) step(keys uint32, beam bool) bool {
	seek := d.a.step(abInput{now: d.now, keys: keys, beam: beam, mediaReady: true, mediaGen: d.gen, mediaPTS: d.pts})
	if seek {
		d.gen++
		d.pts = d.a.Start
		d.a.seeked(d.gen)
	}
	return seek
}

// play runs one segment to its end: hold, then media time to Start+Loop.
func (d *abDriver) play() {
	d.t.Helper()
	d.now = d.now.Add(abHold)
	if d.step(0, true) {
		d.t.Fatal("segment ended during its hold")
	}
	if d.a.Blank() || d.a.phase != abPlaying {
		d.t.Fatalf("phase %d after hold", d.a.phase)
	}
	d.now = d.now.Add(time.Second)
	d.pts = d.a.Start + 1
	if d.step(0, true) {
		d.t.Fatal("segment ended early")
	}
	d.now = d.now.Add(time.Second)
	d.pts = d.a.Start + d.a.Loop
	if !d.step(0, true) {
		d.t.Fatal("segment did not end at Start+Loop")
	}
}

func TestABTrialSequence(t *testing.T) {
	d := newABDriver(t, 2, 42)
	if !d.a.Blank() || d.a.Paused(false) || !d.a.Paused(true) {
		t.Fatal("warm-up must be blank, play until the first frame, then hold")
	}
	if d.step(0, false) {
		t.Fatal("trial started before the beam")
	}
	if !d.step(0, true) {
		t.Fatal("beam on did not start trial 1")
	}
	first := d.a.order
	if d.a.Variant() != first[0] || !d.a.Blank() || !d.a.Paused(true) {
		t.Fatal("segment 1 must start blank and paused with order[0]")
	}
	// Answers before the pair has been seen are ignored.
	if d.step(keyOne, true) || len(d.a.Results) != 0 {
		t.Fatal("answer accepted before the pair")
	}
	d.play()
	if d.a.Variant() != first[1] || d.a.pairSeen {
		t.Fatal("second segment must show order[1]")
	}
	d.play()
	if !d.a.pairSeen || d.a.Variant() != first[0] {
		t.Fatal("after the pair the loop restarts at 1 with the prompt")
	}
	// A stale position from an old generation never ends a segment.
	d.now = d.now.Add(abHold)
	d.step(0, true)
	d.gen--
	d.pts = 99
	if d.step(0, true) {
		t.Fatal("stale generation ended the segment")
	}
	d.gen++
	d.pts = d.a.Start
	d.now = d.now.Add(3 * time.Second)
	if !d.step(keyTwo, true) {
		t.Fatal("answer did not start trial 2")
	}
	r := d.a.Results[0]
	if r.Pressed != "2" || r.Choice != variantName(first[1]) || r.Order != [2]string{variantName(first[0]), variantName(first[1])} {
		t.Fatalf("trial 1 result %+v", r)
	}
	if r.Seconds < 3 || r.Seconds > 4 || r.TotalSeconds <= r.Seconds || r.Segments != 3 || r.BeamOff {
		t.Fatalf("trial 1 timing %+v", r)
	}
	// Trial 2: R replays from 1, beam drop is recorded, 0 = no preference.
	d.play()
	if !d.step(keyR, true) || d.a.showing != 0 || d.a.current.Replays != 1 {
		t.Fatal("R did not replay the pair from 1")
	}
	d.now = d.now.Add(abHold)
	d.step(0, true)
	d.step(0, false)
	d.play()
	d.play()
	if d.step(keyZero, true) || !d.a.Done() {
		t.Fatal("last answer must finish the session without a seek")
	}
	r = d.a.Results[1]
	if r.Choice != "none" || r.Replays != 1 || !r.BeamOff {
		t.Fatalf("trial 2 result %+v", r)
	}
	if d.step(keyOne, true) || len(d.a.Results) != 2 {
		t.Fatal("answers after done")
	}
}

func TestABSegmentTimeout(t *testing.T) {
	d := newABDriver(t, 1, 1)
	d.step(0, true)
	d.now = d.now.Add(abHold)
	d.step(0, true)
	d.now = d.now.Add(time.Duration((d.a.Loop+abSlack.Seconds())*float64(time.Second)) + time.Millisecond)
	if !d.step(0, true) || d.a.current.Timeouts != 1 || d.a.showing != 1 {
		t.Fatal("stalled segment did not time out to the next")
	}
}

func TestABWarmupTimeoutStartsWithoutBeam(t *testing.T) {
	d := newABDriver(t, 1, 1)
	d.now = d.now.Add(abWarmup)
	if !d.step(0, false) || d.a.phase != abHolding {
		t.Fatal("warm-up never gave up waiting for the beam")
	}
}

// Same seed, same orders; across many trials both orders occur about
// equally often.
func TestABRandomOrderSeededAndBalanced(t *testing.T) {
	orders := func(seed int64, n int) []int {
		a := NewABSession(0, 1, n, seed)
		var out []int
		for range n {
			a.startTrial(time.Unix(0, 0))
			out = append(out, a.order[0])
			if a.order[0] == a.order[1] {
				t.Fatal("both labels show one variant")
			}
		}
		return out
	}
	x, y := orders(7, 2000), orders(7, 2000)
	aFirst := 0
	for i := range x {
		if x[i] != y[i] {
			t.Fatal("same seed gave different orders")
		}
		if x[i] == 0 {
			aFirst++
		}
	}
	if aFirst < 900 || aFirst > 1100 {
		t.Fatalf("A shown first %d/2000", aFirst)
	}
}

func TestBinomialTwoSided(t *testing.T) {
	for _, c := range []struct {
		a, b int
		p    float64
	}{{0, 0, 1}, {5, 5, 1}, {10, 0, 2.0 / 1024}, {0, 10, 2.0 / 1024}, {8, 2, 2 * 56.0 / 1024}, {1, 0, 1}} {
		if got := BinomialTwoSided(c.a, c.b); math.Abs(got-c.p) > 1e-12 {
			t.Errorf("p(%d,%d) = %g, want %g", c.a, c.b, got, c.p)
		}
	}
}

func TestABReportJSON(t *testing.T) {
	a := NewABSession(12.5, 8, 3, 99)
	a.Results = []ABTrial{{Trial: 1, Order: [2]string{"B", "A"}, Pressed: "1", Choice: "B"}, {Trial: 2, Order: [2]string{"A", "B"}, Pressed: "0", Choice: "none"}}
	pa := ABPreset{Path: "a.toml", Values: config.Values(config.Default())}
	rep := a.Report("quit", "clip.mkv", pa, pa, []string{"white_nits"}, time.Unix(0, 0))
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	summary := back["summary"].(map[string]any)
	if back["seed"].(float64) != 99 || back["start"].(float64) != 12.5 || summary["b"].(float64) != 1 || summary["none"].(float64) != 1 || summary["p_value"].(float64) != 1 {
		t.Fatalf("report %s", b)
	}
	if back["a"].(map[string]any)["values"].(map[string]any)["white_nits"].(float64) != 120 {
		t.Fatalf("preset values missing: %s", b)
	}
	empty := NewABSession(0, 1, 1, 1).Report("quit", "f", pa, pa, nil, time.Unix(0, 0))
	if b, _ := json.Marshal(empty); !json.Valid(b) || empty.Results == nil {
		t.Fatal("empty report must list zero trials, not null")
	}
}

// The input model drives seeks and puts the variant's white level, blanking
// and the hold's pause into every snapshot; arrow seeks are disabled.
func TestModelABSnapshot(t *testing.T) {
	m := NewModel(config.Default())
	a := NewABSession(30, 4, 2, 5)
	m.abWhite = [2]float64{100, 150}
	now := time.Unix(50, 0)
	m.attachAB(a, now)
	s := m.Snapshot()
	if s.SeekGeneration != 1 || s.SeekSeconds != 30 || !s.AB || !s.Blank || s.Variant != 0 || s.WhiteNits != 100 {
		t.Fatalf("warm-up snapshot %+v", s)
	}
	m.Events(present.Events{Keys: keyEvents(present.KeyRight)})
	if m.SeekGeneration != 1 {
		t.Fatal("arrow seek moved the A/B segment")
	}
	m.MediaReady, m.BeamAllowed, m.TimingReady = true, true, true
	m.Safety.Key('B')
	m.abStep(0, now)
	s = m.state()
	if s.SeekGeneration != 2 || !s.Paused || !s.Blank || s.Variant != a.order[0] || s.WhiteNits != m.abWhite[a.order[0]] {
		t.Fatalf("trial 1 snapshot %+v", s)
	}
	m.abStep(0, now.Add(abHold))
	s = m.state()
	if s.Paused || s.Blank {
		t.Fatalf("segment still held: %+v", s)
	}
	if text := m.osdText(s); text == "" || containsVariantName(text) {
		t.Fatalf("OSD must be blind: %q", text)
	}
	m.mediaGeneration, m.MediaPTS = 2, 34
	m.abStep(0, now.Add(time.Second))
	if s = m.state(); s.SeekGeneration != 3 || s.Variant != a.order[1] || s.WhiteNits != m.abWhite[a.order[1]] {
		t.Fatalf("second segment snapshot %+v", s)
	}
	// Finishing every trial quits; Esc state is the normal quit path.
	a.pairSeen = true
	m.abStep(keyOne, now.Add(2*time.Second))
	a.pairSeen = true
	m.abStep(keyTwo, now.Add(3*time.Second))
	if !a.Done() || !m.Safety.Quit || m.state().Beam {
		t.Fatal("completed session did not quit with the beam off")
	}
}

func containsVariantName(s string) bool {
	padded := " " + strings.ReplaceAll(s, "\n", " ") + " "
	for _, w := range []string{" A ", " B ", "VARIANT", "PRESET"} {
		if strings.Contains(padded, w) {
			return true
		}
	}
	return false
}
