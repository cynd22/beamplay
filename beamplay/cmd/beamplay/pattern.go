package main

import (
	"beamplay/internal/budget"
	"beamplay/internal/calibration"
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/player"
	"beamplay/internal/present"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func pattern(args []string) error {
	fs := flag.NewFlagSet("pattern", flag.ContinueOnError)
	output := fs.String("output", "", "exact target output name")
	cfg := fs.String("config", "", "configuration path")
	check := fs.Bool("check", false, "validate only; no window, GPU or audio")
	timingLog := fs.String("timing-log", "", "write every raw presentation and phase-source sample")
	optical := fs.Bool("calibrate", true, "full test levels up to 0.95 x peak; --calibrate=false for a <=80 nit preview")
	white := fs.Float64("white-nits", 80, "preview slot ceiling when --calibrate=false, at most 80 nits")
	peak := fs.Float64("peak-nits", 0, "measured display peak, required")
	ref := fs.Float64("reference-nits", 0, "measured compositor reference, required")
	hz := fs.Float64("refresh", 0, "nominal mode Hz, required; never substitutes for hardware timing")
	mapping := fs.String("pq-mapping", "", "relative or absolute PQ hypothesis; defaults to config")
	width := fs.Int("width", 1280, "window pixels")
	height := fs.Int("height", 720, "window pixels")
	fph := fs.Uint64("fph", 4, "T4 exact integer refreshes per CRT cycle")
	scene := fs.String("scene", "field", "decay picture: field, horizontal or vertical")
	clip := fs.String("clip", "", "decay calibration on your own clip instead of a generated scene")
	look := fs.String("look", "", "shader for decay clip calibration")
	crtHz := fs.Float64("crt-hz", 96, "decay tube rate: 96 or 120 Hz")
	start := fs.Float64("start", 0, "decay clip start in seconds")
	fullscreen := fs.Bool("fullscreen", false, "borderless fullscreen on the output")
	out := fs.String("out", "", "t4m results JSON; default t4-match-<time>.json, never overwritten")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("pattern requires t1, t2, t4, t4m or decay")
	}
	if *cfg == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		*cfg = filepath.Join(base, "beamplay", "config.toml")
	}
	c, err := config.Load(*cfg)
	if err != nil {
		return err
	}
	if *output != "" {
		c.Output = *output
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "fullscreen" {
			c.Fullscreen = *fullscreen
		}
	})
	c.Width, c.Height = *width, *height
	c.Beam = false
	if *peak != 0 {
		c.PeakNits = *peak
	}
	if *ref != 0 {
		c.ReferenceNits = *ref
	}
	if *hz != 0 {
		c.NominalHz = *hz
	}
	if *mapping != "" {
		c.PQMapping = *mapping
	}
	if fs.Arg(0) == "decay" {
		return decayPattern(decayOptions{Config: c, ConfigPath: *cfg, Check: *check, TimingLog: *timingLog, Scene: calibration.DecayScene(*scene), Clip: *clip, Look: *look, CRTHz: *crtHz, Start: *start, White: *white, Fullscreen: *fullscreen})
	}
	c.Mask, c.Scanlines = false, false
	c.WhiteNits = min(80, *white)
	if c.Output == "" || c.NominalHz <= 0 {
		return fmt.Errorf("pattern requires explicit/configured output and nominal refresh")
	}
	if c.PQMapping != "relative" && c.PQMapping != "absolute" {
		return fmt.Errorf("pq-mapping must be relative or absolute")
	}
	m := budget.PQRelative
	if c.PQMapping == "absolute" {
		m = budget.PQAbsolute
	}
	spec := calibration.Spec{Name: fs.Arg(0), PeakNits: c.PeakNits, ReferenceNits: c.ReferenceNits, Mapping: m, FPH: clock.New(*fph, 1), Gain: .7}
	if err = spec.Validate(); err != nil {
		return err
	}
	if err = c.Validate(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "event=pattern_start pattern=%q optical=%t peak_nits=%.3f ceiling_nits=%.3f fph=%q beam=false timing=hardware_feedback_required escape=immediate_quit\n", spec.Name, *optical, spec.PeakNits, spec.Ceiling(), spec.FPH.String())
	var match *calibration.Staircase
	if spec.Name == "t4m" {
		if *out == "" {
			*out = "t4-match-" + time.Now().Format("20060102-150405") + ".json"
		}
		if _, err := os.Stat(*out); err == nil {
			return fmt.Errorf("t4m results %s already exists; choose another --out", *out)
		}
		match = calibration.NewStaircase(calibration.MatchFractions[:], spec.FPH.Float64(), time.Now().UnixNano())
		fmt.Fprintf(os.Stderr, "event=t4_match_start out=%q levels=%v\n", *out, calibration.MatchFractions)
	}
	return launchDisplay(playOptions{Config: c, ConfigPath: *cfg, Check: *check, NoAudio: true, TimingLog: *timingLog}, func(d *present.NativeDisplay, c config.Config) (displayRenderer, player.Capabilities) {
		r := &player.PatternRenderer{Display: d, Config: c, Pattern: spec, Optical: *optical, Match: match, MatchOut: *out}
		return r, patternCapabilities(r)
	})
}
