package tubedetect

import (
	"beamplay/internal/media"
	"context"
	"fmt"
	"io"
	"math"
	"time"
)

type AnalyzeOptions struct {
	Samples     int
	Override    int
	ThresholdDB float64
	Calibrated  bool
}
type Analysis struct {
	Result
	FileHeight, Width  int
	DurationSeconds    float64
	Kernel             string
	SampleTimesSeconds []float64
	SamplePSNR         []map[int]float64
}

// Analyze decodes in process on the media worker, never through FFmpeg CLI
// pipes. Calibrated must describe this exact resize/luma measurement on a
// representative whole source; a scene-only excerpt defaults to file height.
func Analyze(ctx context.Context, path string, o AnalyzeOptions) (Analysis, error) {
	if e := ctx.Err(); e != nil {
		return Analysis{}, e
	}
	if o.Samples == 0 {
		o.Samples = 12
	}
	if o.Samples < 8 || o.Samples > 256 {
		return Analysis{}, fmt.Errorf("tubedetect: sample count must be8–256")
	}
	decoder, e := media.Open(path)
	if e != nil {
		return Analysis{}, e
	}
	defer decoder.Close()
	metadata := decoder.Metadata()
	detector, e := New(metadata.Height, Options{Override: o.Override, MinimumSamples: o.Samples, ThresholdDB: o.ThresholdDB, Calibrated: o.Calibrated})
	if e != nil {
		return Analysis{}, e
	}
	analysis := Analysis{FileHeight: metadata.Height, Width: metadata.Width, DurationSeconds: metadata.Duration.Seconds(), Kernel: "Go vertical-only antialiased Lanczos3, normalized source-plane luma"}
	if o.Override > 0 {
		analysis.Result = detector.Result()
		return analysis, nil
	}
	if metadata.Duration <= 0 {
		analysis.Result = detector.Result()
		analysis.Result.Reason = "unknown duration: insufficient whole-source sample coverage"
		return analysis, nil
	}
	for i := 0; i < o.Samples; i++ {
		if e := ctx.Err(); e != nil {
			return Analysis{}, e
		}
		position := (float64(i) + .5) / float64(o.Samples)
		target := time.Duration(position * float64(metadata.Duration))
		if e := decoder.Seek(target); e != nil {
			return Analysis{}, e
		}
		frame, e := decoder.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return Analysis{}, e
		}
		pixels, width, height, e := frame.Luma()
		timestamp := frame.Metadata().Timestamp
		frame.Close()
		if e != nil {
			return Analysis{}, e
		}
		g := Gray{width, height, pixels}
		metrics := make(map[int]float64)
		for _, lines := range Standards {
			if lines >= height {
				continue
			}
			if e := ctx.Err(); e != nil {
				return Analysis{}, e
			}
			db, e := RoundTripPSNR(g, lines)
			if e != nil {
				return Analysis{}, e
			}
			if math.IsInf(db, 1) {
				db = 999
			}
			metrics[lines] = db
		}
		if e := detector.ObservePSNR(position, metrics); e != nil {
			return Analysis{}, e
		}
		analysis.SampleTimesSeconds = append(analysis.SampleTimesSeconds, timestamp.Seconds())
		analysis.SamplePSNR = append(analysis.SamplePSNR, metrics)
	}
	analysis.Result = detector.Result()
	return analysis, nil
}
