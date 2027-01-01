package main

import (
	"beamplay/internal/audio"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/player"
	"beamplay/internal/present"
	"beamplay/internal/probe"
	"beamplay/internal/subs"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type playOptions struct {
	Playlist                          *player.Playlist
	InitialAudio                      *int
	parent                            context.Context // optional console list lifetime across display teardown
	Config                            config.Config
	Path, ConfigPath, Guest, GuestLUT string
	Check, NoAudio, Save              bool
	SlackSweep                        bool
	SlackSweepFor                     time.Duration
	TimingLog                         string
	Subtitles                         subs.Options
	// Control is the control socket path (ui/PROTOCOL.md); "" = none.
	Control string
	// Start is the start position in seconds (play --start).
	Start float64
	// LookPath is the shader file layered over the config (play --look; ""
	// = none); UserConfig is the config (and flags) under it.
	LookPath   string
	UserConfig config.Config
	ReloadUser func() (config.Config, string, error)
	// AudioOffsetExtra is added to the device's offset (play
	// --audio-offset-extra; never saved).
	AudioOffsetExtra float64
	// Source is the source layer over the look (play --source; never
	// saved) and SourceFree the launch config without it.
	Source     config.Source
	SourceFree config.Config
	// KMS presents straight to the output with no compositor (play --kms;
	// text VT only, docs/kms.md).
	KMS         bool
	PlaybackBar bool
}

func parsePlay(args []string) (playOptions, error) {
	var o playOptions
	fs := flag.NewFlagSet("play", flag.ContinueOnError)
	fs.BoolVar(&o.PlaybackBar, "playback-bar", false, "show player-drawn playback controls on input")
	cfgPath := fs.String("config", "", "configuration file; default $XDG_CONFIG_HOME/beamplay/config.toml")
	output := fs.String("output", "", "exact beam output name, required unless configured")
	save := fs.Bool("save", false, "write this run's config file + flags back to --config (probed display values are never saved)")
	white := fs.Float64("white-nits", 0, "requested physical white; always limited to headroom")
	reference := fs.Float64("reference-nits", 0, "calibrated compositor SDR reference override")
	peak := fs.Float64("peak-nits", 0, "calibrated display peak override")
	refresh := fs.Float64("refresh", 0, "nominal mode override; actual beam timing still hardware feedback")
	width := fs.Int("width", 0, "window width (not fullscreen)")
	height := fs.Int("height", 0, "window height (not fullscreen)")
	tube := fs.Int("tube-lines", 0, "per-file tube detail override")
	queue := fs.Int("present-queue", 0, "maximum frames waiting to be shown, 1-6 (default 3); try 1 or 2 for lower latency in direct mode")
	scanFit := fs.String("scanline-fit", "", "scanline picture fit: integer (default, may border), fill (fractional rows, fills screen) or overscan (crops edges)")
	fullscreen := fs.Bool("fullscreen", false, "borderless fullscreen on the output at native pixels (width/height ignored)")
	audioTrack := fs.Int("audio-track", -1, "audio track N, counting the file's audio tracks from 0 (overrides --audio-lang)")
	audioLang := fs.String("audio-lang", "", "audio language preference, comma-separated ISO 639 (default jpn,ja; falls back to the file's default track)")
	decay := fs.Float64("phosphor-decay", 0, "phosphor-like fade after each flash, time constant in refreshes (0-0.5); 0 = upstream square pulse")
	lift := fs.Float64("black-lift", 0, "steady light added to the whole picture in nits (0-5), like CRT glass")
	minFlash := fs.Float64("min-flash", 0, "shortest beam flash in refreshes; dim pixels glow longer and fainter (0 = upstream pulse)")
	balance := fs.Float64("flash-balance", 0, "experimental: give a pixel's three colour channels the same flash timing (0-1; 1 = no colour fringe on moving saturated colours); 0 = upstream per-channel flash lengths")
	soften := fs.Float64("seam-soften", 0, "experimental: ramp beam hand-off over this many refreshes (0-1); 0 = upstream hard edge")
	slew := fs.Float64("fph-slew", 0.001, "roll the band seam on whole-number ratios (upstream LCD saver); 0 = fixed seam")
	pulldown := fs.Bool("pulldown", false, "run the CRT at exactly --crt-hz; frames get uneven passes like NTSC 3:2 pulldown")
	crtHz := fs.Float64("crt-hz", 0, "target CRT rate, snapped to the nearest exact cadence; 0 = default (96 for film)")
	offset := fs.Float64("audio-offset-seconds", 0, "signed device acoustic-latency offset (a saved audio_device_offset for the open device replaces it)")
	offsetExtra := fs.Float64("audio-offset-extra", 0, "signed correction added to the device's offset (audio_device_offset, else audio_offset_seconds), e.g. one file's sync; never saved")
	volume := fs.Float64("volume", 1, "audio gain 0-1 (1 = unity); higher values are clamped to 1")
	guest := fs.String("guest", "", "guest preset path")
	lut := fs.String("guest-lut", "", "mandatory guest LUT sidecar")
	check := fs.Bool("check", false, "print launch configuration without creating a window or GPU")
	noAudio := fs.Bool("no-audio", false, "play video without opening audio")
	timingLog := fs.String("timing-log", "", "per-present JSONL path, compressed if it ends in .gz; default a short summary on stderr")
	slackSweepFor := fs.Duration("slack-sweep-for", 0, "with --slack-sweep (implied): run the sweep this long in repeated search cycles, 30s to 1h (e.g. 5m; default 30s)")
	slackSweep := fs.Bool("slack-sweep", false, "measure timing slack in about 30 seconds, then quit; the beam behaves as usual (B or --auto-beam) and flashes near the limit")
	control := fs.String("control", "", "control socket path for a UI shell (see ui/PROTOCOL.md)")
	kms := fs.Bool("kms", false, "present straight to the output with no compositor; run from a text VT (docs/kms.md)")
	look := fs.String("look", "", "shader file applied over the config (its user keys are ignored; see ui/PROTOCOL.md section 4)")
	sourceFlag := fs.String("source", "", "source fixes over the look, key=value,...: deband, deband_iterations, deband_threshold, deband_radius, deband_grain, deflicker, deflicker_window (ui/PROTOCOL.md)")
	start := fs.Float64("start", 0, "start position in seconds")
	subFile := fs.String("sub", "", "external .ass/.ssa subtitle script (default: same-name sidecar, else embedded)")
	subTrack := fs.String("sub-track", "0", "subtitle track N (counting from 0), or sidecar")
	noSubs := fs.Bool("no-subs", false, "play without subtitles")
	dd := config.DefaultDiag()
	autoBeam := fs.Bool("auto-beam", false, "turn the beam on when startup timing allows; misses leave it off")
	quitAfter := fs.Duration("quit-after", 0, "test: quit this long after playback starts (e.g. 90s)")
	outputWatch := fs.Duration("output-watch", dd.OutputWatch, "test: kscreen-doctor output check interval; 0 = off")
	drmProbe := fs.Bool("drm-probe", dd.DRMProbe, "test: DRM vblank sequence probe and connector audit")
	countClamps := fs.Bool("count-clamps", dd.CountClamps, "test: per-pixel clamp counter in the beam shader")
	renderPriority := fs.Int("render-priority", dd.RenderPriority, "test: render thread priority 0 normal, 1 high, 2 realtime")
	gpuTime := fs.Bool("gpu-time", dd.GPUTime, "test: read the beam pass GPU timer each refresh")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if *slackSweepFor != 0 {
		if *slackSweepFor < 30*time.Second || *slackSweepFor > time.Hour {
			return o, fmt.Errorf("--slack-sweep-for must be between 30s and 1h")
		}
		*slackSweep = true
	}
	if *slackSweep && (*control != "" || *quitAfter != 0) {
		return o, fmt.Errorf("--slack-sweep requires standalone playback and controls when it quits; omit --control and --quit-after")
	}
	if *start < 0 || math.IsNaN(*start) || math.IsInf(*start, 0) {
		return o, fmt.Errorf("--start must be finite and >= 0")
	}
	if fs.NArg() != 1 {
		return o, fmt.Errorf("display play requires FILE")
	}
	o.Path = fs.Arg(0)
	if _, err := os.Stat(o.Path); err != nil {
		return o, fmt.Errorf("display input: %w", err)
	}
	// FFmpeg treats an unqualified colon as a protocol separator. This
	// argument has just been checked as a local file, so qualify it for
	// both the picture and audio decoders.
	path, err := filepath.Abs(o.Path)
	if err != nil {
		return o, fmt.Errorf("display input: %w", err)
	}
	o.Path = path
	if *cfgPath == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return o, err
		}
		*cfgPath = filepath.Join(base, "beamplay", "config.toml")
	}
	loadUser := func() (config.Config, error) {
		c, err := config.Load(*cfgPath)
		if err == nil {
			if _, statErr := os.Stat(*cfgPath); os.IsNotExist(statErr) {
				c.Width, c.Height = 1280, 720
			}
		}
		return c, err
	}
	c, err := loadUser()
	if err != nil {
		return o, err
	}
	set := func(c *config.Config, name string) {
		switch name {
		case "output":
			c.Output = *output
		case "width":
			c.Width = *width
		case "height":
			c.Height = *height
		case "white-nits":
			c.WhiteNits = *white
		case "reference-nits":
			c.ReferenceNits = *reference
		case "peak-nits":
			c.PeakNits = *peak
		case "refresh":
			c.NominalHz = *refresh
		case "present-queue":
			c.PresentQueue = *queue
		case "scanline-fit":
			c.ScanlineFit = *scanFit
		case "fullscreen":
			c.Fullscreen = *fullscreen
		case "audio-lang":
			c.AudioLang = *audioLang
		case "phosphor-decay":
			c.PhosphorDecay = *decay
		case "flash-balance":
			c.FlashBalance = *balance
		case "black-lift":
			c.BlackLift = *lift
		case "min-flash":
			c.MinFlash = *minFlash
		case "seam-soften":
			c.SeamSoften = *soften
		case "fph-slew":
			c.FPHSlew = *slew
		case "crt-hz":
			c.CRTHz = *crtHz
		case "pulldown":
			c.Pulldown = *pulldown
		case "tube-lines":
			c.TubeLines = *tube
		case "audio-offset-seconds":
			c.AudioOffsetSeconds = *offset
		case "volume":
			c.Volume = config.ClampVolume(*volume)
		}
	}
	// Flags override the config and the shader alike (applied to both: the
	// config under the shader is the base a live look layers over).
	user := c
	if *look != "" {
		abs, err := filepath.Abs(*look)
		if err != nil {
			return o, err
		}
		if c, err = config.LayerFile(c, abs); err != nil {
			return o, fmt.Errorf("look %s: %w", abs, err)
		}
		o.LookPath = abs
	}
	fs.Visit(func(f *flag.Flag) {
		set(&user, f.Name)
		set(&c, f.Name)
	})
	if *audioTrack >= 0 {
		user.AudioLang = fmt.Sprintf("#%d", *audioTrack)
		c.AudioLang = user.AudioLang
	}
	o.UserConfig = user
	// The source layer goes over the shader and the flags (source fixes
	// belong to the file, not the look).
	if o.Source, err = config.ParseSource(*sourceFlag); err != nil {
		return o, err
	}
	o.SourceFree = c
	if c, err = o.Source.Apply(c); err != nil {
		return o, err
	}
	c.Diag = config.Diag{AutoBeam: *autoBeam, QuitAfter: *quitAfter, OutputWatch: *outputWatch, DRMProbe: *drmProbe, CountClamps: *countClamps, RenderPriority: *renderPriority, GPUTime: *gpuTime}
	o.UserConfig.Diag = c.Diag
	// Only a look command invokes this reader, on the input thread. Keep
	// launch flags and diagnostics; never redo display probing here.
	launchUser := o.UserConfig
	missingNoticed := false
	o.ReloadUser = func() (config.Config, string, error) {
		// Load treats absence as first-launch defaults. During playback the
		// launch config is the fallback instead; retain flags and look keys.
		next, err := config.LoadExisting(*cfgPath)
		if os.IsNotExist(err) {
			notice := ""
			if !missingNoticed {
				notice = "config.toml is missing; using the launch configuration"
				missingNoticed = true
			}
			return launchUser, notice, nil
		}
		if err != nil {
			return config.Config{}, "", fmt.Errorf("config %s: %w (current look kept)", *cfgPath, err)
		}
		fs.Visit(func(f *flag.Flag) { set(&next, f.Name) })
		if *audioTrack >= 0 {
			next.AudioLang = fmt.Sprintf("#%d", *audioTrack)
		}
		next.Diag = launchUser.Diag
		if err := next.Validate(); err != nil {
			return config.Config{}, "", err
		}
		// Refuse file-driven cadence changes, while shaders can still choose
		// rates as before. planVariant uses nominal_hz and crt_hz in every
		// planner, pulldown selects a planner, and fph_slew adjusts its rate.
		// Window/display/subtitle keys are restart-only as before; audio's
		// ignored keys retain their running values in lookPreset.
		_, fixed := config.LiveMismatch(launchUser, next)
		var restart []string
		for _, k := range config.Differing(launchUser, next) {
			cadence := k == "crt_hz" || k == "pulldown" || k == "nominal_hz" || k == "fph_slew"
			if cadence || (config.IsUserKey(k) && slices.Contains(fixed, k)) {
				restart = append(restart, k)
			}
		}
		if len(restart) > 0 {
			return config.Config{}, "", fmt.Errorf("needs restart: %s", strings.Join(restart, ", "))
		}
		return next, "", nil
	}
	if c.Diag.RenderPriority < 0 || c.Diag.RenderPriority > 2 {
		return o, fmt.Errorf("--render-priority must be 0, 1 or 2")
	}
	c = config.ForLaunch(c)
	if err := c.Validate(); err != nil {
		return o, err
	}
	if c.Output == "" && *kms {
		m, err := onlyHDRMonitor()
		if err != nil {
			return o, err
		}
		fmt.Fprintf(os.Stderr, "event=kms_output_chosen output=%q model=%q reason=\"the only connected monitor that reports HDR\"\n", m.Name, m.Model)
		c.Output = m.Name
	}
	if c.Output == "" {
		return o, fmt.Errorf("display requires an explicit --output or config output; `beamplay monitors` lists the names")
	}
	if *guest != "" && *lut == "" {
		return o, fmt.Errorf("guest preset requires --guest-lut sidecar")
	}
	o.Config, o.ConfigPath, o.Guest, o.GuestLUT, o.Check, o.NoAudio = c, *cfgPath, *guest, *lut, *check, *noAudio
	o.TimingLog = *timingLog
	o.SlackSweep, o.SlackSweepFor = *slackSweep, *slackSweepFor
	o.Control = *control
	o.KMS = *kms
	o.Start = *start
	if *offsetExtra != *offsetExtra || math.Abs(*offsetExtra) > 10 {
		return o, fmt.Errorf("--audio-offset-extra must be within ±10 s")
	}
	o.AudioOffsetExtra = *offsetExtra
	o.Save = *save
	track, err := strconv.Atoi(*subTrack)
	if *subTrack == "sidecar" {
		track, err = subs.SidecarTrack, nil
	}
	if err != nil || (track < 0 && *subTrack != "sidecar") {
		return o, fmt.Errorf("--sub-track needs an index or sidecar")
	}
	o.Subtitles = subs.Options{Disabled: *noSubs, File: *subFile, Track: track}
	fs.Visit(func(f *flag.Flag) { o.Subtitles.HasTrack = o.Subtitles.HasTrack || f.Name == "sub-track" })
	if *subFile != "" {
		if _, err := os.Stat(*subFile); err != nil {
			return o, fmt.Errorf("subtitle file: %w", err)
		}
	}
	return o, nil
}

func play(args []string) error {
	o, err := parsePlay(args)
	if err != nil {
		return err
	}
	return playFile(o)
}

func playFile(o playOptions) error {
	if o.SlackSweep && o.Playlist != nil {
		return fmt.Errorf("--slack-sweep cannot be used with list play; measure one file with play instead")
	}
	return launchDisplay(o, func(display *present.NativeDisplay, c config.Config) (displayRenderer, player.Capabilities) {
		r := &player.NativeRenderer{ShaderCachePath: nativeShaderCachePath(), Display: display, Config: c, Path: o.Path, Guest: o.Guest, GuestLUT: o.GuestLUT, Subtitles: o.Subtitles, StartSeconds: o.Start, Looks: true, LookPath: o.LookPath, LookUser: o.UserConfig, AudioFactory: audioFactory(c, o.NoAudio, o.AudioOffsetExtra)}
		if o.SlackSweep {
			r.SlackSweep = player.NewSlackSweep(display.KMS(), c.PresentQueue, o.SlackSweepFor)
		}
		if len(o.Source) > 0 {
			// The launch look without the layer: the probed display values
			// are c's, the source keys the shader's (or config's).
			if base, err := config.WithSourceOf(c, o.SourceFree); err == nil {
				r.Source, r.SourceBase = o.Source, base
			} else {
				fmt.Fprintf(os.Stderr, "event=source_base_failed err=%q\n", err)
			}
		}
		if o.InitialAudio != nil {
			opts := playAudioOptions(c, o.AudioOffsetExtra)
			opts.InitialTrack = o.InitialAudio
			r.AudioFactory = func(path string) (player.Audio, error) { return player.NewAudioWithOptions(path, opts) }
		}
		return r, playCapabilities(r, o)
	})
}

// audioFactory opens free-running audio (drift-corrected unless
// audio_drift_correction = false) with c's offsets and language plus
// extra on top of the device's offset (nil, so no audio, with --no-audio).
func audioFactory(c config.Config, noAudio bool, extra float64) func(string) (player.Audio, error) {
	if noAudio {
		return nil
	}
	options := playAudioOptions(c, extra)
	return func(path string) (player.Audio, error) {
		return player.NewAudioWithOptions(path, options)
	}
}

// Device offsets were set with the default three frames in flight. Move
// the audible media time forward by the display lead a shorter queue removes.
func shortQueueAudioAdvance(c config.Config) time.Duration {
	if c.PresentQueue < 1 || c.PresentQueue >= 3 || c.NominalHz <= 0 {
		return 0
	}
	return time.Duration(float64(3-c.PresentQueue) / c.NominalHz * float64(time.Second))
}

func playAudioOptions(c config.Config, extra float64) audio.PlaybackOptions {
	return audio.PlaybackOptions{
		DeviceOffset: c.AudioOffsetSeconds, DeviceOffsets: c.AudioDeviceOffsets, OffsetExtra: extra,
		Languages: c.AudioLang, FreeRun: true, DriftCorrection: c.AudioDriftCorrection,
		VideoAdvance: shortQueueAudioAdvance(c),
	}
}

// presetOverride applies the --output/--fullscreen flags that ab and compare
// share to one preset. A later preset takes the first's window size when both
// are fullscreen: the size is ignored there and must not count as a difference.
func presetOverride(c config.Config, output string, fullscreen bool, first *config.Config) config.Config {
	if output != "" {
		c.Output = output
	}
	if fullscreen {
		c.Fullscreen = true
	}
	if first != nil && c.Fullscreen && first.Fullscreen {
		c.Width, c.Height = first.Width, first.Height
	}
	return c
}

// presetPlay is the run of a multi-preset command (ab, compare): the first
// preset's launch keys, default diagnostics with the beam on automatically
// once: a person is watching, so a miss burst leaves it off (no re-arm).
func presetPlay(first config.Config, path string, check, noAudio bool, timingLog string, noSubs bool) playOptions {
	first.Diag = config.DefaultDiag()
	first.Diag.AutoBeam, first.Diag.AutoBeamOnce = true, true
	return playOptions{Config: first, Path: path, Check: check, NoAudio: noAudio, TimingLog: timingLog, Subtitles: subs.Options{Disabled: noSubs}}
}

// presetVariants gives every preset the probed display values and the run's
// diagnostics from c (the launch config after probing).
func presetVariants(presets []config.Config, c config.Config) []config.Config {
	variants := append([]config.Config(nil), presets...)
	for i := range variants {
		variants[i].ReferenceNits, variants[i].PeakNits, variants[i].NominalHz = c.ReferenceNits, c.PeakNits, c.NominalHz
		variants[i].Diag = c.Diag
	}
	return variants
}

type displayRenderer interface {
	player.Renderer
	SafeToClose() bool
}

// kmsPeakNits reads the output's peak from its EDID (a variable for tests).
var kmsPeakNits = probe.ConnectorPeakNits

// onlyHDRMonitor picks direct mode's monitor when none is named (a variable
// for tests).
var onlyHDRMonitor = func() (probe.Connector, error) { return probe.OnlyHDR(probe.Connectors()) }

// boundKMSNits keeps peak at or under the monitor's own peak and reference
// at or under peak, logging any change.
func boundKMSNits(log io.Writer, peak, reference, monitorPeak float64) (float64, float64) {
	if peak > monitorPeak {
		fmt.Fprintf(log, "event=kms_peak_bound requested=%.1f monitor=%.1f\n", peak, monitorPeak)
		peak = monitorPeak
	}
	if reference > peak {
		fmt.Fprintf(log, "event=kms_reference_bound requested=%.1f peak=%.1f\n", reference, peak)
		reference = peak
	}
	return peak, reference
}

func launchDisplay(o playOptions, factory func(*present.NativeDisplay, config.Config) (displayRenderer, player.Capabilities)) error {
	return launchDisplayWith(o, factory, probe.ReadOnly, present.OpenNative)
}
func launchDisplayWith(o playOptions, factory func(*present.NativeDisplay, config.Config) (displayRenderer, player.Capabilities), readProbe func() probe.Report, openDisplay func(present.NativeOptions) (*present.NativeDisplay, error)) error {
	c := o.Config
	// These are read-only probes. Exact target selection never follows whichever
	// monitor currently contains the mouse or happens to be primary.
	var probes probe.Report
	if o.KMS {
		// No desktop to ask: the mode comes from the driver, the brightness
		// from the config or flags, and there is no window to place.
		c.Fullscreen = true
		c.Diag.OutputWatch = 0
		c.Diag.DRMProbe = false
		if c.ReferenceNits <= 0 || c.PeakNits <= 0 {
			return fmt.Errorf("--kms has no desktop to probe: set reference_nits and peak_nits in the config, or pass --reference-nits and --peak-nits")
		}
		// Nothing checks the given peak against the desktop here, so it is
		// bounded by the monitor's own (its EDID); without one, no start.
		edidPeak, err := kmsPeakNits(c.Output)
		if err != nil {
			return fmt.Errorf("--kms cannot bound the peak brightness: %w", err)
		}
		c.PeakNits, c.ReferenceNits = boundKMSNits(os.Stderr, c.PeakNits, c.ReferenceNits, edidPeak)
		// No desktop, so the library's overlay cannot be seen: keep the
		// player's own OSD while a control client is connected.
		c.Diag.OSDWithClient = true
		// Under kms-host, stderr is a pipe to the host. If the host dies,
		// the next log line would kill the player with SIGPIPE before it
		// gives back the terminal and VT switching; ignored, it only fails.
		signal.Ignore(syscall.SIGPIPE)
	} else {
		probes = readProbe()
	}
	var outputBaseline probe.Output
	for _, out := range probes.Outputs {
		if out.Name == c.Output {
			outputBaseline = out
			if c.ReferenceNits == 0 {
				c.ReferenceNits = out.ReferenceNits
			}
			if c.PeakNits == 0 {
				c.PeakNits = out.PeakNits
			}
			if c.NominalHz == 0 {
				c.NominalHz = out.NominalHz
			}
		}
	}
	if c.ReferenceNits <= 0 || c.PeakNits <= 0 || (c.NominalHz <= 0 && !o.KMS) {
		return fmt.Errorf("display requires measured/configured reference_nits, peak_nits and nominal_hz; use probe or explicit overrides")
	}
	if o.Check {
		return json.NewEncoder(os.Stdout).Encode(struct {
			Config         config.Config
			Probes         probe.Report
			DisplayCreated bool
		}{c, probes, false})
	}
	if o.SlackSweep {
		if o.TimingLog == "" {
			if err := os.MkdirAll("logs", 0o755); err != nil {
				return err
			}
			mode := "window"
			if o.KMS {
				mode = "direct"
			}
			o.TimingLog = "logs/slack-" + mode + ".jsonl"
		}
	}
	// The control socket is created before the window so a live one at the
	// path refuses the launch without opening anything.
	var control *player.ControlServer
	if o.Control != "" {
		var err error
		if control, err = player.ListenControl(o.Control); err != nil {
			return err
		}
		defer control.Close()
		fmt.Fprintf(os.Stderr, "event=control_listen path=%q\n", o.Control)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// The input thread owns SDL events and folds presentation feedback (read
	// by the render thread from the Wayland socket) into the clock and safety.
	if desc, ok := present.ThreadPriority(1); true {
		fmt.Fprintf(os.Stderr, "event=thread_priority thread=input ok=%t %s\n", ok, desc)
	}
	defer present.ThreadPriority(0)
	if !c.Diag.DRMProbe {
		os.Setenv("BEAMPLAY_DRM_SEQUENCE_DIAGNOSTICS", "0")
	}
	fmt.Fprintf(os.Stderr, "event=diag auto_beam=%t quit_after=%s output_watch=%s drm_probe=%t count_clamps=%t render_priority=%d gpu_time=%t\n", c.Diag.AutoBeam, c.Diag.QuitAfter, c.Diag.OutputWatch, c.Diag.DRMProbe, c.Diag.CountClamps, c.Diag.RenderPriority, c.Diag.GPUTime)
	ctx := o.parent
	if ctx == nil {
		ctx = context.Background()
	}
	if o.KMS {
		var cancel context.CancelFunc
		ctx, cancel = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer cancel()
		fmt.Fprintf(os.Stderr, "event=kms_brightness configured_peak_nits=%.3f ceiling_nits=%.3f monitor_verified=false\n", c.PeakNits, 0.95*c.PeakNits)
	}
	display, err := openDisplay(present.NativeOptions{GPUPriority: c.GPUPriority, Output: c.Output, Width: c.Width, Height: c.Height, Fullscreen: c.Fullscreen, Queue: c.PresentQueue, ReferenceNits: c.ReferenceNits, PeakNits: c.PeakNits, KMS: o.KMS, Pointer: o.KMS && o.PlaybackBar, RefreshHz: c.NominalHz})
	if err != nil {
		return err
	}
	if o.KMS {
		defer display.RestoreInput() // also on retained-owner and timeout exits
	}
	c.NominalHz = display.NominalHz()
	renderer, caps := factory(display, c)
	var logWriter io.Writer = os.Stderr
	var logFile *timingWriter
	if o.TimingLog != "" {
		var logPath string
		var file *os.File
		file, logPath, err = createTimingLog(o.TimingLog, time.Now())
		if err == nil && logPath != o.TimingLog {
			fmt.Fprintf(os.Stderr, "event=timing_log_renamed requested=%q path=%q\n", o.TimingLog, logPath)
		}
		if err != nil {
			display.Close()
			return err
		}
		if o.SlackSweep {
			fmt.Fprintf(os.Stderr, "event=timing_log path=%q slack_sweep=true auto_beam=%t\n", logPath, c.Diag.AutoBeam)
		}
		logFile = newTimingWriter(file, strings.HasSuffix(logPath, ".gz"))
		logWriter = logFile
	}
	// Write startup-only evidence before handing the file to the log worker.
	// The per-present row and channel stay unchanged for default playback.
	if c.GPUPriority != "default" && logFile != nil {
		row := struct {
			Event    string `json:"event"`
			Priority gpu.PriorityStatus
		}{Event: "gpu_priority", Priority: display.PriorityStatus()}
		if err := json.NewEncoder(logFile).Encode(row); err != nil {
			fmt.Fprintf(os.Stderr, "event=timing_log_error error=%q\n", err)
		}
	}
	window := newPresentLog(display, logWriter, o.TimingLog != "")
	watch, stopOutputWatch := startOutputWatch(outputBaseline, c.Diag.OutputWatch)
	defer stopOutputWatch()
	window.outputWatch = watch
	caps = windowCapabilities(caps, window)
	window.diagnostics = caps.Diagnostics
	if c.Diag.GPUTime {
		window.refreshTiming = caps.RefreshTiming
	}
	window.plan, window.file = caps.Plan, caps.MediaFile
	fmt.Fprintf(os.Stderr, "event=display_start output=%q beam=false white_nits=%.3f nominal_hz=%.9f pq_mapping=%q audio_offset_seconds=%.6f\n", c.Output, c.WhiteNits, c.NominalHz, c.PQMapping, c.AudioOffsetSeconds)
	// Terminal cancellation follows the same hide/join/checked-retirement path
	// as Esc. Abrupt default signal exit would skip native ownership cleanup.
	if !o.KMS {
		var cancel context.CancelFunc
		ctx, cancel = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer cancel()
	}
	// Saving is explicit (--save) and uses the file + flags, never the probed
	// reference/peak/refresh, so a later KWin change is always picked up.
	if o.Save && o.ConfigPath != "" {
		saved := o.Config
		if o.LookPath != "" { // the config under the shader, never the shader
			saved = o.UserConfig
		} else if free, err := config.WithSourceOf(saved, o.SourceFree); err == nil && len(o.Source) > 0 {
			saved = free // nor the source layer
		}
		saved.Beam = false
		if err := config.Save(o.ConfigPath, saved); err != nil {
			fmt.Fprintf(os.Stderr, "event=config_save_failed path=%q err=%q\n", o.ConfigPath, err)
		} else {
			fmt.Fprintf(os.Stderr, "event=config_saved path=%q\n", o.ConfigPath)
		}
	}
	done, runErr := player.RunControlled(ctx, window, renderer, caps, c, nil, control)
	fmt.Fprintln(os.Stderr, "event=display_shutdown phase=input_returned")
	stopOutputWatch()
	window.writeSummary(os.Stderr)
	close(window.rows)
	logDrained := false
	select {
	case <-window.done:
		logDrained = true
	case <-time.After(100 * time.Millisecond):
	}
	if sweep := caps.SlackSweep; sweep != nil {
		result := sweep.Result()
		fmt.Fprintln(os.Stdout, result.Message)
		switch {
		case !logDrained:
			runErr = errors.Join(runErr, fmt.Errorf("timing log did not drain before the slack sweep result"))
		default:
			if err := json.NewEncoder(logWriter).Encode(result); err != nil {
				runErr = errors.Join(runErr, fmt.Errorf("write slack sweep result: %w", err))
			}
		}
	}
	if logDrained && logFile != nil {
		logFile.Close()
	}
	select {
	case <-done:
		fmt.Fprintf(os.Stderr, "event=display_shutdown phase=workers_done safe_to_close=%t\n", renderer.SafeToClose())
		if renderer.SafeToClose() {
			fmt.Fprintln(os.Stderr, "event=display_shutdown phase=parent_close_begin")
			display.Close()
			fmt.Fprintln(os.Stderr, "event=display_shutdown phase=parent_close_end")
		} else {
			fmt.Fprintln(os.Stderr, "event=display_shutdown native_owners_retained=true reason=completion_unproven")
			runErr = stopUnsafeListRestart(runErr)
		}
	case <-time.After(4 * time.Second):
		fmt.Fprintln(os.Stderr, "event=display_shutdown native_owners_retained=true reason=worker_pending")
		runErr = stopUnsafeListRestart(runErr)
	}
	return runErr
}

// createTimingLog never overwrites evidence: an existing path gets a
// timestamp before its extension (and a counter if that exists too).
func createTimingLog(path string, now time.Time) (*os.File, string, error) {
	ext := filepath.Ext(path)
	if ext == ".gz" { // keep .jsonl.gz together
		ext = filepath.Ext(strings.TrimSuffix(path, ext)) + ext
	}
	stem := path[:len(path)-len(ext)]
	candidate := path
	for i := 0; ; i++ {
		f, err := os.OpenFile(candidate, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			return f, candidate, nil
		}
		if !os.IsExist(err) || i >= 100 {
			return nil, candidate, err
		}
		candidate = fmt.Sprintf("%s-%s%s", stem, now.Format("20060102-150405"), ext)
		if i > 0 {
			candidate = fmt.Sprintf("%s-%s-%d%s", stem, now.Format("20060102-150405"), i, ext)
		}
	}
}

// Disk cache is optional; failure to locate/write it leaves normal compilation.
func nativeShaderCachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "beamplay", "shaders-v1.cache")
}
