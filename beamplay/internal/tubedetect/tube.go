// Package tubedetect estimates real vertical picture detail, not file height.
// Detection is conservative: overrides win, and uncalibrated or insufficient
// evidence falls back to the native height (BUILD_SPEC §4.2).
package tubedetect

import (
	"errors"
	"math"
	"sort"
)

var Standards = [...]int{240, 288, 480, 576, 720}

type Options struct {
	Override, MinimumSamples int
	ThresholdDB              float64
	Calibrated               bool
}
type Result struct {
	TubeLines      int
	Source, Reason string
	Samples        int
	WorstPSNR      map[int]float64
	Scanlines      bool
}
type Detector struct {
	Height  int
	options Options
	samples int
	bins    [4]int
	worst   map[int]float64
}

func New(height int, o Options) (*Detector, error) {
	if height < 1 || height > 16384 || o.Override < 0 || o.Override > 16384 || o.MinimumSamples < 0 || math.IsNaN(o.ThresholdDB) || math.IsInf(o.ThresholdDB, 0) || o.ThresholdDB < 0 {
		return nil, errors.New("tubedetect: invalid configuration")
	}
	if o.MinimumSamples < 8 {
		o.MinimumSamples = 8
	}
	return &Detector{Height: height, options: o, worst: make(map[int]float64)}, nil
}

// ObservePSNR accepts independently measured round trips, including FFmpeg's
// Lanczos+PSNR calibration output. position is normalized within the file.
func (d *Detector) ObservePSNR(position float64, metrics map[int]float64) error {
	if position < 0 || position > 1 || math.IsNaN(position) || math.IsInf(position, 0) {
		return errors.New("tubedetect: invalid sample position")
	}
	for _, lines := range Standards {
		if lines >= d.Height {
			continue
		}
		db, ok := metrics[lines]
		if !ok || math.IsNaN(db) || math.IsInf(db, -1) || db < 0 {
			return errors.New("tubedetect: incomplete or invalid PSNR metrics")
		}
	}
	for _, lines := range Standards {
		if lines >= d.Height {
			continue
		}
		db := metrics[lines]
		old, ok := d.worst[lines]
		if !ok || db < old {
			d.worst[lines] = db
		}
	}
	bin := int(position * 4)
	if bin == 4 {
		bin = 3
	}
	d.bins[bin]++
	d.samples++
	return nil
}
func (d *Detector) Result() Result {
	result := Result{TubeLines: d.Height, Source: "file-height", Reason: "detection needs calibrated multi-scene evidence", Samples: d.samples, WorstPSNR: make(map[int]float64)}
	for k, v := range d.worst {
		result.WorstPSNR[k] = v
	}
	if d.options.Override > 0 {
		result.TubeLines = d.options.Override
		result.Source = "override"
		result.Reason = "per-file or series tube override"
	} else if d.options.Calibrated && d.options.ThresholdDB > 0 && d.samples >= d.options.MinimumSamples && d.bins[0] > 0 && d.bins[1] > 0 && d.bins[2] > 0 && d.bins[3] > 0 {
		result.Reason = "worst sampled detail exceeds calibrated threshold"
		for _, lines := range Standards {
			if lines >= d.Height {
				continue
			}
			if d.worst[lines] >= d.options.ThresholdDB {
				result.TubeLines = lines
				result.Source = "detected"
				result.Reason = "lowest standard count preserving worst-frame luma"
				break
			}
		}
	}
	result.Scanlines = result.TubeLines <= 576
	return result
}

// Calibrate finds a threshold only when known SD/HD evidence has a margin.
// The expected count's PSNR must pass; every lower or incorrect HD count must
// fail. A result is specific to the sampled evidence and resize kernel.
type CalibrationCase struct {
	Name          string
	ExpectedLines int
	WorstPSNR     map[int]float64
}

func Calibrate(cases []CalibrationCase, minimumMarginDB float64) (float64, error) {
	if len(cases) < 2 || minimumMarginDB < 0 || math.IsNaN(minimumMarginDB) {
		return 0, errors.New("tubedetect: insufficient calibration")
	}
	pass, failure := math.Inf(1), math.Inf(-1)
	haveSD, haveHD := false, false
	for _, c := range cases {
		if c.ExpectedLines <= 576 {
			haveSD = true
			db, ok := c.WorstPSNR[c.ExpectedLines]
			if !ok || math.IsNaN(db) {
				return 0, errors.New("tubedetect: missing known-SD metric")
			}
			pass = math.Min(pass, db)
		} else {
			haveHD = true
		}
		counts := make([]int, 0, len(c.WorstPSNR))
		for lines := range c.WorstPSNR {
			counts = append(counts, lines)
		}
		sort.Ints(counts)
		for _, lines := range counts {
			if lines >= c.ExpectedLines {
				continue
			}
			db := c.WorstPSNR[lines]
			if math.IsNaN(db) {
				return 0, errors.New("tubedetect: invalid calibration metric")
			}
			failure = math.Max(failure, db)
		}
	}
	if !haveSD || !haveHD || !finite(pass) || !finite(failure) || pass <= failure || pass-failure < minimumMarginDB {
		return 0, errors.New("tubedetect: evidence cannot separate SD from true HD")
	}
	return (pass + failure) / 2, nil
}
func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
