package player

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// TuneValues are the knobs the letter keys adjust live on the preset on
// screen. Picture-pass knobs (beam) take effect from the next source frame.
type TuneValues struct {
	BeamSigma, BeamBloom, BeamHSigma float64
	MaskSize, MaskStrength           float64
	PhosphorDecay, BlackLift         float64
	WhiteNits                        float64
	FlashBalance                     float64
}

func tuneFrom(c config.Config) TuneValues {
	return TuneValues{c.BeamSigma, c.BeamBloom, c.BeamHSigma, c.MaskSize, c.MaskStrength, c.PhosphorDecay, c.BlackLift, c.WhiteNits, c.FlashBalance}
}

// Apply writes the tuned knobs into a config.
func (v TuneValues) Apply(c *config.Config) {
	c.BeamSigma, c.BeamBloom, c.BeamHSigma = v.BeamSigma, v.BeamBloom, v.BeamHSigma
	c.MaskSize, c.MaskStrength = v.MaskSize, v.MaskStrength
	c.PhosphorDecay, c.BlackLift, c.WhiteNits = v.PhosphorDecay, v.BlackLift, v.WhiteNits
	c.FlashBalance = v.FlashBalance
}

// TuneSource is implemented by renderers whose presets can be tuned live.
type TuneSource interface{ TuneBase() []config.Config }

type tuneState struct {
	base    []config.Config
	vals    []TuneValues
	changed []bool
	text    string
	textAt  time.Time
}

func newTuneState(base []config.Config) *tuneState {
	t := &tuneState{base: base, vals: make([]TuneValues, len(base)), changed: make([]bool, len(base))}
	for i, c := range base {
		t.vals[i] = tuneFrom(c)
	}
	return t
}

// Player tune codes 1-20: pairs up/down, then save
// and reset.
const (
	tuneSave  = 19
	tuneReset = 20
)

type tuneKnob struct {
	key, name string
	step      float64
	lo, hi    float64
	get       func(*TuneValues) *float64
	decimals  int
}

var tuneKnobs = []tuneKnob{
	{"beam_sigma", "BEAM WIDTH", .02, .1, .5, func(v *TuneValues) *float64 { return &v.BeamSigma }, 2},
	{"beam_bloom", "BEAM BLOOM", .02, 0, .45, func(v *TuneValues) *float64 { return &v.BeamBloom }, 2},
	{"beam_h_sigma", "H SOFTNESS", .05, 0, 2, func(v *TuneValues) *float64 { return &v.BeamHSigma }, 2},
	{"mask_size", "GRILLE SIZE", 1, 1, 8, func(v *TuneValues) *float64 { return &v.MaskSize }, 0},
	{"mask_strength", "GRILLE STRENGTH", .05, 0, 1, func(v *TuneValues) *float64 { return &v.MaskStrength }, 2},
	{"phosphor_decay", "PHOSPHOR DECAY", .05, 0, .5, func(v *TuneValues) *float64 { return &v.PhosphorDecay }, 2},
	{"black_lift", "BLACK LIFT", .1, 0, 5, func(v *TuneValues) *float64 { return &v.BlackLift }, 1},
	{"white_nits", "WHITE NITS", 10, 20, 400, func(v *TuneValues) *float64 { return &v.WhiteNits }, 0},
	{"flash_balance", "FLASH BALANCE", .5, 0, 1, func(v *TuneValues) *float64 { return &v.FlashBalance }, 1},
}

func (t *tuneState) say(now time.Time, format string, args ...any) {
	t.text, t.textAt = fmt.Sprintf(format, args...), now
}

// step handles one key code for variant v; it reports whether a value
// changed.
func (t *tuneState) step(code, v int, now time.Time) bool {
	if v < 0 || v >= len(t.vals) || code == 0 {
		return false
	}
	switch code {
	case tuneReset:
		t.vals[v], t.changed[v] = tuneFrom(t.base[v]), false
		t.say(now, "TUNING RESET")
		return true
	case tuneSave:
		c := t.base[v]
		t.vals[v].Apply(&c)
		if path, err := saveTune(c, now); err != nil {
			t.say(now, "SAVE FAILED")
			fmt.Fprintf(os.Stderr, "event=tune_save_failed err=%q\n", err)
		} else {
			t.say(now, "SAVED %s", path)
			fmt.Fprintf(os.Stderr, "event=tune_saved path=%q values=%+v\n", path, t.vals[v])
		}
		return false
	}
	i := (code - 1) / 2
	if i >= len(tuneKnobs) {
		return false
	}
	k := tuneKnobs[i]
	dir := 1.0
	if code%2 == 0 {
		dir = -1
	}
	val := t.vals[v]
	p := k.get(&val)
	auto := p == &val.BeamHSigma
	switch {
	case auto && *p < 0 && dir > 0: // AUTO (round spot) -> 0 (sharp) -> 0.05 ...
		*p = 0
	case auto && *p < 0:
	case auto && *p <= 0 && dir < 0:
		*p = config.BeamHSigmaAuto
	default:
		*p = math.Max(k.lo, math.Min(k.hi, math.Round((*p+dir*k.step)/k.step)*k.step))
	}
	val.limitBloom()
	t.vals[v], t.changed[v] = val, true
	if auto && val.BeamHSigma < 0 {
		t.say(now, "%s AUTO", k.name)
	} else {
		t.say(now, "%s %.*f", k.name, k.decimals, *k.get(&val))
	}
	return true
}

func (val *TuneValues) limitBloom() {
	// Keep bloom strictly below width - 0.05, on the displayed 0.02 grid.
	limit := val.BeamSigma - .05
	cap := math.Max(0, (math.Ceil(limit/.02)-1)*.02)
	for cap >= limit {
		cap -= .02
	}
	if val.BeamBloom >= limit {
		val.BeamBloom = math.Max(0, cap)
	}
}

// recent is the tuning message while it is fresh (shown on the OSD).
func (t *tuneState) recent(now time.Time) string {
	if t == nil || t.text == "" || now.Sub(t.textAt) > osdLinger {
		return ""
	}
	return t.text
}

func saveTune(c config.Config, now time.Time) (string, error) {
	base := "tune-" + now.Format("20060102-150405")
	for i := 0; i < 100; i++ {
		path := base + ".toml"
		if i > 0 {
			path = fmt.Sprintf("%s-%d.toml", base, i)
		}
		if _, err := os.Stat(path); err == nil {
			continue
		}
		c.Beam = false
		return path, config.Save(path, c)
	}
	return "", fmt.Errorf("no free tune file name")
}

// saveShader writes variant v's effective look (its preset with the tuned
// knobs; look keys only) to path, a shader file under config.ShadersDir
// (created), with "# name: NAME" first when name is given. It returns the
// path written. Input thread; a small file write like the tune-DATE save.
func (t *tuneState) saveShader(v int, path, name string, under config.Config, now time.Time) (string, error) {
	if v < 0 || v >= len(t.vals) {
		return "", errors.New("tuning unavailable")
	}
	path, err := shaderPath(path)
	if err != nil {
		return "", err
	}
	c := t.base[v]
	t.vals[v].Apply(&c)
	if err := config.SaveLook(path, name, c, under); err != nil {
		t.say(now, "SAVE FAILED")
		fmt.Fprintf(os.Stderr, "event=tune_save_failed path=%q err=%q\n", path, err)
		return "", fmt.Errorf("tune save: %w", err)
	}
	t.say(now, "SAVED %s", filepath.Base(path))
	fmt.Fprintf(os.Stderr, "event=tune_saved path=%q name=%q values=%+v\n", path, name, t.vals[v])
	return path, nil
}

// shaderPath checks a shader save path: absolute, a .toml file inside
// config.ShadersDir (which it creates), also after resolving symlinks in
// its directory.
func shaderPath(path string) (string, error) {
	dir, err := config.ShadersDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("tune save: path must be absolute")
	}
	path = filepath.Clean(path)
	if filepath.Ext(path) != ".toml" {
		return "", errors.New("tune save: path must end in .toml")
	}
	if !within(dir, filepath.Dir(path)) {
		return "", fmt.Errorf("tune save: path must be under %s", dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("tune save: %w", err)
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("tune save: %w", err)
	}
	realParent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", fmt.Errorf("tune save: %w", err)
	}
	if !within(realDir, realParent) {
		return "", fmt.Errorf("tune save: path must be under %s", dir)
	}
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return "", fmt.Errorf("tune save: %s is not a regular file", path)
	}
	return path, nil
}

// within: dir d is root or inside it.
func within(root, d string) bool {
	rel, err := filepath.Rel(root, d)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// control.TuneStatus returns the knobs on screen and whether any differs from the
// active shader (input thread, from the tuning state it owns).
func (m *Model) tuneStatus() (control.TuneStatus, bool) {
	var v, base TuneValues
	if t, i := m.tune, m.tuneVariant(); t != nil && i < len(t.vals) {
		v, base = t.vals[i], tuneFrom(t.base[i])
	} else {
		v = tuneFrom(m.lookConfig())
		base = v
	}
	return control.TuneStatus{
		BeamSigma: v.BeamSigma, BeamBloom: v.BeamBloom, BeamHSigma: v.BeamHSigma,
		MaskSize: v.MaskSize, MaskStrength: v.MaskStrength, PhosphorDecay: v.PhosphorDecay,
		BlackLift: v.BlackLift, WhiteNits: v.WhiteNits, FlashBalance: v.FlashBalance,
	}, v != base
}

func (m *Model) tuneVariant() int {
	if m.compare != nil {
		return m.compare.current
	}
	return 0
}

func (m *Model) applyTune(code int, now time.Time) {
	if m.tune == nil {
		return
	}
	m.tune.step(code, m.tuneVariant(), now)
}

func (m *Model) tuneApply(s *Snapshot) {
	t := m.tune
	v := m.tuneVariant()
	if t == nil || v >= len(t.vals) || !t.changed[v] {
		return
	}
	s.Tune, s.TuneActive = t.vals[v], true
	s.WhiteNits = t.vals[v].WhiteNits
}

// key changes on every tuning message (not when it expires), so the OSD
// re-shows for each change and then fades normally.
func (t *tuneState) key() string {
	if t == nil {
		return ""
	}
	return t.text + t.textAt.String()
}
