package player

import (
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	"beamplay/internal/audio"
	"beamplay/internal/clock"
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/testenv"
)

// runPictureCadence plays a generated Matroska clip (whole-millisecond
// timestamps) through the real decoder, picture worker, GPU and render loop
// against a display paced by the wall clock.
func runPictureCadence(t *testing.T, rate string, hz, seconds float64) *pictureCadence {
	t.Helper()
	path := mediatest.Clip(t, "cadence", 160, 120, rate, seconds+3, "gray", 440)
	h := startConfiguredFakeRun(t, path, os.Getenv("BEAMPLAY_CADENCE_WINDOW") == "", func(path string) (Audio, error) {
		return NewAudioWithOptions(path, audio.PlaybackOptions{FreeRun: true,
			DeviceFactory: func(f audio.DeviceFormat) (audio.PlaybackDevice, error) {
				return &nullAudioDevice{ratio: f.PlannedSpeed, at: time.Now(), paused: true}, nil
			}})
	}, false, func(f *fakeDisplay, _ *NativeRenderer) { f.profile = true }, hz)
	deadline := time.Now().Add(time.Duration((seconds + 15) * float64(time.Second)))
	for h.r.AudioEvents(AudioInput{}).VideoPTS < seconds {
		if time.Now().After(deadline) {
			t.Fatalf("clip did not play: %s", &h.r.cadence)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return &h.r.cadence
}

// TestMeasurePictureCadence prints the table; BEAMPLAY_CADENCE="24000/1001@239.998".
func TestMeasurePictureCadence(t *testing.T) {
	spec := os.Getenv("BEAMPLAY_CADENCE")
	if spec == "" {
		t.Skip("set BEAMPLAY_CADENCE=RATE@HZ to measure")
	}
	var num, den int
	var hz float64
	if _, err := fmt.Sscanf(spec, "%d/%d@%g", &num, &den, &hz); err != nil {
		t.Fatal(err)
	}
	t.Logf("CADENCE %s: %s", spec, runPictureCadence(t, fmt.Sprintf("%d/%d", num, den), hz, 25))
}

// Every start leaves the film at its own point within a sweep. Whatever that
// point is, whole-millisecond timestamps must not change how many sweeps a
// picture gets. Timestamps alone fail this near a boundary.
func TestPictureDueKeepsPlannedSweeps(t *testing.T) {
	byClock := 0
	for _, tc := range []struct {
		num, den int64
		sweeps   int
		cycleHz  float64
	}{{24000, 1001, 4, 95.9992}, {24000, 1001, 2, 47.9992}, {24000, 1001, 3, 71.95}, {25, 1, 4, 99.9992}, {30000, 1001, 4, 119.94}, {60000, 1001, 1, 59.98}} {
		l := &renderLoop{loaded: true, started: true, plan: clock.PlanResult{Beam: true, Flashes: tc.sweeps}}
		l.meta.FrameRate = media.Rate{Num: tc.num, Den: tc.den}
		frame := 1e9 * float64(tc.den) / float64(tc.num)
		sweep := frame / float64(tc.sweeps) // speed follows the display, so this is exact
		for step := range 40 {
			phase := sweep * (float64(step)/40 - .5)
			for _, clockOnly := range []bool{true, false} {
				l.counted = !clockOnly
				n, last, uneven := 0, uint64(0), 0
				for cycle := uint64(1); n < 400; cycle++ {
					pts := int64(math.Round(float64(n)*frame/1e6)) * 1e6
					if !l.pictureDue(cycle, pts, int64(float64(cycle)*sweep+phase)) {
						continue
					}
					if n > 2 && cycle-last != uint64(tc.sweeps) {
						uneven++
					}
					last, l.pictureCycle = cycle, cycle
					n++
				}
				if clockOnly {
					byClock += uneven
				} else if uneven > 0 {
					t.Errorf("%d/%d, %d sweeps, phase %.2f: %d uneven pictures", tc.num, tc.den, tc.sweeps, phase/sweep, uneven)
				}
			}
		}
	}
	if byClock == 0 {
		t.Error("the timestamp rule never failed: this test no longer covers the fault")
	}
}

// A picture that really is late or early still gets corrected, once.
func TestPictureDueCatchesUp(t *testing.T) {
	l := &renderLoop{loaded: true, started: true, counted: true, pictureCycle: 100, plan: clock.PlanResult{Beam: true, Flashes: 4}}
	l.meta.FrameRate = media.Rate{Num: 24, Den: 1}
	sweep := int64(1_000_000_000 / 96)
	for _, tc := range []struct {
		cycle uint64
		late  int64 // media time past the picture's timestamp
		want  bool
	}{{103, sweep / 2, false}, {103, sweep, true}, {104, -sweep / 2, true}, {104, -sweep, false}, {105, -sweep / 2, true}} {
		if got := l.pictureDue(tc.cycle, 1e9, 1e9+tc.late); got != tc.want {
			t.Errorf("cycle %d, %d ns late: due %t", tc.cycle, tc.late, got)
		}
	}
	l.plan.Flashes = 0 // pulldown, variable rate: timestamps only
	if l.pictureDue(104, 1e9, 1e9-1) || !l.pictureDue(101, 1e9, 1e9) {
		t.Error("a plan without a fixed count must follow timestamps")
	}
}

func TestNativeRunPicturesLastTheirPlannedSweeps(t *testing.T) {
	skipPacedUnderRace(t)
	testenv.QuietMachine(t)
	c := runPictureCadence(t, "24000/1001", 239.998, 8)
	t.Log(c)
	uneven, total := uint64(0), uint64(0)
	for n := range c.held {
		v := c.held[n].Load()
		total += v
		if n != 4 {
			uneven += v
		}
	}
	// Start-up may settle once; a stalled machine may delay another.
	if total < 150 || uneven > 3 || c.skipped.Load() > 0 {
		t.Fatalf("uneven pictures: %s", c)
	}
}
