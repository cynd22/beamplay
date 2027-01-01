package main

import (
	"beamplay/internal/tubedetect"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
)

func tube(args []string) error {
	fs := flag.NewFlagSet("tube", flag.ContinueOnError)
	samples := fs.Int("samples", 12, "frames sampled across wholefile,8–256")
	override := fs.Int("tube-lines", 0, "explicit per-file/series count")
	threshold := fs.Float64("threshold-db", 0, "threshold calibrated for this exact luma/resize kernel")
	calibrated := fs.Bool("calibrated", false, "confirm representative multi-scene calibration, not a single excerpt")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("tube requires FILE")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	a, e := tubedetect.Analyze(ctx, fs.Arg(0), tubedetect.AnalyzeOptions{Samples: *samples, Override: *override, ThresholdDB: *threshold, Calibrated: *calibrated})
	if e != nil {
		return e
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(a)
}
