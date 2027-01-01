package main

import (
	"beamplay/internal/config"
	"beamplay/internal/player"
	"beamplay/internal/present"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type compareOptions struct {
	play    playOptions
	presets []config.Config
	names   []string
	start   float64
	skipped []string
}

// parseCompare: beamplay compare [flags] PRESET... FILE. Presets that can't
// switch live against the first (see abLiveKeys) are skipped with a reason.
func parseCompare(args []string) (compareOptions, error) {
	var o compareOptions
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	start := fs.Float64("start", 0, "start position in seconds")
	fullscreen := fs.Bool("fullscreen", false, "borderless fullscreen on the output (all presets)")
	output := fs.String("output", "", "exact output name; default from the presets")
	noAudio := fs.Bool("no-audio", false, "play without audio")
	noSubs := fs.Bool("no-subs", false, "play without subtitles")
	timingLog := fs.String("timing-log", "", "per-present JSONL path; never overwrites")
	check := fs.Bool("check", false, "validate and print the plan; no window")
	pulldown := fs.Bool("pulldown", false, "pulldown cadence for every preset (needs --crt-hz)")
	crtHz := fs.Float64("crt-hz", -1, "CRT rate for every preset (e.g. 120 for 30p sources); default: each preset's own")
	control := fs.String("control", "", "control socket path for a UI shell (see ui/PROTOCOL.md)")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if *start < 0 || math.IsNaN(*start) || math.IsInf(*start, 0) {
		return o, fmt.Errorf("--start must be finite and >= 0")
	}
	if fs.NArg() < 2 {
		return o, fmt.Errorf("usage: beamplay compare [--start S] [--fullscreen] PRESET... FILE (1-9 presets)")
	}
	path := fs.Arg(fs.NArg() - 1)
	if _, err := os.Stat(path); err != nil {
		return o, fmt.Errorf("compare input: %w", err)
	}
	for _, p := range fs.Args()[:fs.NArg()-1] {
		if _, err := os.Stat(p); err != nil {
			return o, fmt.Errorf("preset %s: %w", p, err)
		}
		c, err := config.Load(p)
		if err != nil {
			return o, fmt.Errorf("preset %s: %w", p, err)
		}
		var first *config.Config
		if len(o.presets) > 0 {
			first = &o.presets[0]
		}
		c = presetOverride(c, *output, *fullscreen, first)
		if *crtHz >= 0 {
			c.CRTHz = *crtHz
		}
		if *pulldown {
			c.Pulldown = true
		}
		name := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
		if first != nil {
			if _, fixed := abMismatch(*first, config.ForLaunch(c)); len(fixed) > 0 {
				o.skipped = append(o.skipped, fmt.Sprintf("%s (differs from %s in %s)", name, o.names[0], strings.Join(fixed, ", ")))
				continue
			}
		}
		c = config.ForLaunch(c)
		if err := c.Validate(); err != nil {
			return o, fmt.Errorf("preset %s: %w", p, err)
		}
		if len(o.presets) == 9 {
			o.skipped = append(o.skipped, name+" (only keys 1-9)")
			continue
		}
		o.presets, o.names = append(o.presets, c), append(o.names, name)
	}
	if o.presets[0].Output == "" {
		return o, fmt.Errorf("compare requires an output in the presets or --output")
	}
	o.play = presetPlay(o.presets[0], path, *check, *noAudio, *timingLog, *noSubs)
	o.play.Control = *control
	o.start = *start
	return o, nil
}

func compare(args []string) error {
	o, err := parseCompare(args)
	if err != nil {
		return err
	}
	for i, n := range o.names {
		fmt.Fprintf(os.Stderr, "event=compare_preset key=%d name=%q\n", i+1, n)
	}
	for _, s := range o.skipped {
		fmt.Fprintf(os.Stderr, "event=compare_skipped preset=%q\n", s)
	}
	return launchDisplay(o.play, func(display *present.NativeDisplay, c config.Config) (displayRenderer, player.Capabilities) {
		variants := presetVariants(o.presets, c)
		r := &player.NativeRenderer{ShaderCachePath: nativeShaderCachePath(), Display: display, Config: c, Path: o.play.Path, Subtitles: o.play.Subtitles, Variants: variants, CompareNames: o.names, StartSeconds: o.start, AudioFactory: audioFactory(c, o.play.NoAudio, o.play.AudioOffsetExtra)}
		return r, nativeCapabilities(r)
	})
}
