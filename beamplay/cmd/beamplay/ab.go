package main

import (
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/player"
	"beamplay/internal/present"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// abLiveKeys may differ between the two presets: the renderer switches them
// at each segment's seek (config.LiveKeys, shared with compare and the
// control socket's look). Every other key must match. In a blind test the
// ignored keys (config.LiveIgnoredKeys) are A's: the beam always starts
// off, and audio is free-running.
var abLiveKeys = config.LiveKeys

type abOptions struct {
	play         playOptions
	a, b         config.Config
	pathA, pathB string
	start, loop  float64
	trials       int
	seed         int64
	out          string
	differing    []string
}

// abMismatch returns differing keys that cannot switch live.
func abMismatch(a, b config.Config) (live, fixed []string) { return config.LiveMismatch(a, b) }

func parseAB(args []string, now time.Time) (abOptions, error) {
	var o abOptions
	fs := flag.NewFlagSet("ab", flag.ContinueOnError)
	pa := fs.String("a", "", "preset A (config file), required")
	pb := fs.String("b", "", "preset B (config file), required")
	start := fs.Float64("start", 0, "segment start in seconds")
	loop := fs.Float64("loop", 8, "segment length in seconds")
	trials := fs.Int("trials", 10, "number of trials")
	out := fs.String("out", "", "results JSON; default $XDG_STATE_HOME/beamplay/ab/ab-<time>.json (~/.local/state if unset), never overwritten")
	fullscreen := fs.Bool("fullscreen", false, "borderless fullscreen on the output (both presets)")
	output := fs.String("output", "", "exact output name (both presets); default from the presets")
	seed := fs.Int64("seed", 0, "RNG seed for the 1/2 assignment; 0 = from the clock (logged either way)")
	noAudio := fs.Bool("no-audio", false, "play without audio")
	timingLog := fs.String("timing-log", "", "per-present JSONL path; never overwrites")
	noSubs := fs.Bool("no-subs", false, "play without subtitles")
	check := fs.Bool("check", false, "validate and print the plan; no window")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() != 1 {
		return o, fmt.Errorf("usage: beamplay ab --a PRESET_A --b PRESET_B [--start S] [--loop S] [--trials N] [--out FILE] [--fullscreen] FILE")
	}
	if *pa == "" || *pb == "" {
		return o, fmt.Errorf("ab requires --a and --b presets")
	}
	if *loop <= 0 || math.IsNaN(*loop) || math.IsInf(*loop, 0) || *start < 0 || math.IsNaN(*start) || math.IsInf(*start, 0) || *trials < 1 || *trials > 1000 {
		return o, fmt.Errorf("ab requires finite --loop > 0, finite --start >= 0 and 1-1000 --trials")
	}
	path := fs.Arg(0)
	if _, err := os.Stat(path); err != nil {
		return o, fmt.Errorf("ab input: %w", err)
	}
	var cfgs [2]config.Config
	for i, p := range []string{*pa, *pb} {
		if _, err := os.Stat(p); err != nil {
			return o, fmt.Errorf("preset %c: %w", 'A'+i, err)
		}
		c, err := config.Load(p)
		if err != nil {
			return o, fmt.Errorf("preset %c (%s): %w", 'A'+i, p, err)
		}
		var first *config.Config
		if i == 1 {
			first = &cfgs[0]
		}
		c = config.ForLaunch(presetOverride(c, *output, *fullscreen, first))
		if err := c.Validate(); err != nil {
			return o, fmt.Errorf("preset %c (%s): %w", 'A'+i, p, err)
		}
		cfgs[i] = c
	}
	live, fixed := abMismatch(cfgs[0], cfgs[1])
	if len(fixed) > 0 {
		return o, fmt.Errorf("presets A and B must agree on %s (only %s can switch live)", strings.Join(fixed, ", "), strings.Join(abLiveKeys, ", "))
	}
	if cfgs[0].Output == "" {
		return o, fmt.Errorf("ab requires an output in the presets or --output")
	}
	d, err := media.Open(path)
	if err != nil {
		return o, err
	}
	duration := d.Metadata().Duration.Seconds()
	d.Close()
	// Playback stops for good at end of file, so the segment (plus a frame
	// of look-ahead) must end inside it.
	if duration > 0 && *start+*loop > duration-0.5 {
		return o, fmt.Errorf("segment %.3f-%.3f s runs past the file's end (%.3f s)", *start, *start+*loop, duration)
	}
	if *seed == 0 {
		*seed = now.UnixNano()
	}
	if *out == "" {
		state := os.Getenv("XDG_STATE_HOME")
		if state == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return o, fmt.Errorf("ab state directory: %w", err)
			}
			state = filepath.Join(home, ".local", "state")
		}
		*out = filepath.Join(state, "beamplay", "ab", "ab-"+now.Format("20060102-150405")+".json")
	}
	o.play = presetPlay(cfgs[0], path, *check, *noAudio, *timingLog, *noSubs)
	o.a, o.b, o.pathA, o.pathB = cfgs[0], cfgs[1], *pa, *pb
	o.start, o.loop, o.trials, o.seed, o.out, o.differing = *start, *loop, *trials, *seed, *out, live
	return o, nil
}

func ab(args []string) error {
	o, err := parseAB(args, time.Now())
	if err != nil {
		return err
	}
	session := player.NewABSession(o.start, o.loop, o.trials, o.seed)
	fmt.Fprintf(os.Stderr, "event=ab_start file=%q start=%.3f loop=%.3f trials=%d seed=%d out=%q differing=%q\n", o.play.Path, o.start, o.loop, o.trials, o.seed, o.out, strings.Join(o.differing, ","))
	if len(o.differing) == 0 {
		fmt.Fprintln(os.Stderr, "event=ab_warning reason=\"presets A and B are identical\"")
	}
	runErr := launchDisplay(o.play, func(display *present.NativeDisplay, c config.Config) (displayRenderer, player.Capabilities) {
		variants := presetVariants([]config.Config{o.a, o.b}, c)
		r := &player.NativeRenderer{ShaderCachePath: nativeShaderCachePath(), Display: display, Config: c, Path: o.play.Path, Subtitles: o.play.Subtitles, Variants: variants, AB: session, AudioFactory: audioFactory(c, o.play.NoAudio, o.play.AudioOffsetExtra)}
		return r, nativeCapabilities(r)
	})
	if o.play.Check {
		return runErr
	}
	status := "quit"
	switch {
	case runErr != nil:
		status = "error: " + runErr.Error()
	case session.Done():
		status = "complete"
	}
	if path, err := writeABReport(o, session, status, time.Now()); err != nil {
		fmt.Fprintf(os.Stderr, "event=ab_write_failed path=%q err=%q\n", o.out, err)
	} else {
		s := session.Summary()
		fmt.Fprintf(os.Stderr, "event=ab_written status=%q path=%q a=%d b=%d none=%d p_value=%.4f\n", status, path, s.A, s.B, s.None, s.PValue)
	}
	return runErr
}

// writeABReport writes the results (even with no answers: the file records
// the attempt) under createTimingLog's never-overwrite naming.
func writeABReport(o abOptions, s *player.ABSession, status string, now time.Time) (string, error) {
	fullPath, err := filepath.Abs(o.play.Path)
	if err != nil {
		return "", err
	}
	// Keep the existing file field, without recording the media's directories.
	// Hash the absolute path so relative and absolute invocations agree.
	hash := sha256.Sum256([]byte(fullPath))
	file := fmt.Sprintf("%s [sha256:%x]", filepath.Base(fullPath), hash[:6])
	// Media errors can repeat the input path in the status field as well.
	if strings.HasPrefix(status, "error: ") {
		status = strings.NewReplacer(fullPath, file, o.play.Path, file).Replace(status)
	}
	report := s.Report(status, file, player.ABPreset{Path: o.pathA, Values: config.Values(o.a)}, player.ABPreset{Path: o.pathB, Values: config.Values(o.b)}, o.differing, now)
	b, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(o.out), 0o700); err != nil {
		return o.out, err
	}
	f, path, err := createTimingLog(o.out, now)
	if err != nil {
		return path, err
	}
	_, err = f.Write(append(b, '\n'))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return path, err
}
