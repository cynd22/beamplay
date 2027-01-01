package main

import (
	"beamplay/internal/budget"
	"beamplay/internal/calibration"
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/player"
	"beamplay/internal/present"
	"fmt"
	"math"
	"os"
)

type decayOptions struct {
	Config                            config.Config
	ConfigPath, TimingLog, Clip, Look string
	Scene                             calibration.DecayScene
	CRTHz, Start, White               float64
	Check, Fullscreen                 bool
}

func prepareDecay(o decayOptions) (config.Config, error) {
	c := o.Config
	if o.Look != "" {
		if o.Clip == "" {
			return c, fmt.Errorf("--look is for --clip; generated fields bypass the look")
		}
		var err error
		c, err = config.LayerFile(c, o.Look)
		if err != nil {
			return c, err
		}
	}
	if o.CRTHz != 96 && o.CRTHz != 120 {
		return c, fmt.Errorf("decay --crt-hz must be 96 or 120")
	}
	if err := calibration.DecayRate(c.NominalHz, o.CRTHz); err != nil {
		return c, err
	}
	if err := o.Scene.Validate(); err != nil {
		return c, err
	}
	if o.Start < 0 || math.IsNaN(o.Start) || math.IsInf(o.Start, 0) {
		return c, fmt.Errorf("decay --start must be finite and >=0")
	}
	if o.Clip != "" {
		if _, err := os.Stat(o.Clip); err != nil {
			return c, err
		}
	} else {
		if !(o.White > 0 && o.White <= 80) {
			return c, fmt.Errorf("decay generated fields need --white-nits >0 and <=80")
		}
		c.Mask, c.Scanlines = false, false
		c.WhiteNits = o.White
	}
	// A fixed exact tube rate avoids an inherited low-rate preset, VFR plan
	// or slew changing the question. The normal hardware beam gate remains.
	c.CRTHz, c.Pulldown, c.FPHSlew = o.CRTHz, true, 0
	c.MinFlash, c.SeamSoften, c.PhosphorDecay = 0, 0, .25
	c.Fullscreen, c.Beam, c.Diag.AutoBeam = o.Fullscreen, false, false
	if c.Output == "" {
		return c, fmt.Errorf("decay requires configured/explicit output and refresh")
	}
	if err := c.Validate(); err != nil {
		return c, err
	}
	return c, nil
}

func decayPattern(o decayOptions) error {
	c, err := prepareDecay(o)
	if err != nil {
		return err
	}
	mode := string(o.Scene)
	if o.Clip != "" {
		mode = "clip"
	}
	fmt.Fprintf(os.Stderr, "event=decay_start scene=%q crt_hz=%g steps=%v initial=.25 beam=false label_nits=2\n", mode, c.CRTHz, calibration.DecaySteps)
	return launchDisplay(playOptions{Config: c, ConfigPath: o.ConfigPath, Path: o.Clip, Check: o.Check, NoAudio: true, TimingLog: o.TimingLog}, func(d *present.NativeDisplay, opened config.Config) (displayRenderer, player.Capabilities) {
		if o.Clip != "" {
			r := &player.NativeRenderer{ShaderCachePath: nativeShaderCachePath(), Display: d, Config: opened, Path: o.Clip, StartSeconds: o.Start, DecaySweep: true, LookPath: o.Look, LookUser: o.Config}
			return r, nativeCapabilities(r)
		}
		mapping := budget.PQRelative
		if opened.PQMapping == "absolute" {
			mapping = budget.PQAbsolute
		}
		r := &player.PatternRenderer{Display: d, Config: opened, DecayScene: o.Scene,
			Pattern: calibration.Spec{Name: "decay", PeakNits: opened.PeakNits, ReferenceNits: opened.ReferenceNits, Mapping: mapping, FPH: clock.New(2, 1), Gain: 1}}
		return r, patternCapabilities(r)
	})
}
