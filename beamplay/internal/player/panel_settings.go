package player

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"beamplay/internal/config"
	"beamplay/internal/panel"
	"beamplay/shaders"
)

func panelReason(k config.Key) string {
	switch k.Name {
	case "crt_hz", "pulldown", "fph_slew", "min_flash", "seam_soften":
		return "Read only · timing settings are fixed while tuning."
	case "tube_lines", "tube_samples", "scanline_fit":
		return "Read only · tube geometry is fixed while tuning."
	case "gamut":
		return "Read only · accurate is the only supported mapping."
	case "beam":
		return "Read only · B controls the beam after timing qualifies."
	}
	if !k.Live {
		return "Read only · changing this setting requires a player restart."
	}
	return ""
}

func settingsRows() []panel.Row {
	keys := map[string]*config.Key{}
	for _, k := range config.Keys() {
		keys[k.Name] = &k
	}
	var rows []panel.Row
	for _, f := range shaders.Features() {
		rows = append(rows, panel.Row{Title: f.Name, Help: f.Summary.Idea})
		for _, name := range f.Keys {
			if k := keys[name]; k != nil {
				rows = append(rows, panel.Row{Title: name, Help: k.Description, Key: k, Reason: panelReason(*k)})
			}
		}
	}
	return rows
}

// Numeric values outside the ordinary interval (auto, for example) can be
// selected immediately below its lower endpoint in both directions.
func steppedValue(k config.Key, old any, edit panel.Edit) any {
	dir := edit.Step
	switch v := old.(type) {
	case bool:
		return dir > 0
	case string:
		i := slices.Index(k.Allowed, v)
		if i < 0 || len(k.Allowed) == 0 {
			return old
		}
		return k.Allowed[min(len(k.Allowed)-1, max(0, i+dir))]
	}
	var n, step float64
	switch v := old.(type) {
	case int:
		n, step = float64(v), 1
	case float64:
		n, step = v, .01
		if k.Min != nil && k.Max != nil {
			span := *k.Max - *k.Min
			if span > 0 {
				step = math.Pow(10, math.Floor(math.Log10(span/50)))
			}
		}
	default:
		return old
	}
	next := n + float64(dir)*step
	if edit.Slider != nil {
		next = *k.Min + *edit.Slider*(*k.Max-*k.Min)
	}
	next = math.Round(next/step) * step
	if k.Min != nil {
		lo := *k.Min
		if !k.MinInclusive {
			lo += step
		}
		switch {
		case n < lo && dir > 0:
			next = lo
			for _, s := range k.Sentinels {
				if s > n && s < next {
					next = s
				}
			}
		case next < lo && dir < 0:
			next = lo
			found := false
			for _, s := range k.Sentinels {
				if s < n && (!found || s > next) {
					next = s
					found = true
				}
			}
			if !found {
				next = min(n, lo)
			}
		default:
			next = max(lo, next)
		}
	}
	if k.Max != nil {
		hi := *k.Max
		if !k.MaxInclusive {
			hi -= step
		}
		next = min(hi, next)
	}
	if k.Kind == "int" {
		return int(next)
	}
	return next
}

func (m *Model) panelConfig() config.Config {
	c := m.lookConfig()
	if t := m.tune; t != nil && t.changed[0] {
		t.vals[0].Apply(&c)
	}
	return c
}

func panelValues(rows []panel.Row, m *Model) {
	values := config.Values(m.panelConfig())
	values["beam"] = m.Safety.Beam
	for i := range rows {
		r := &rows[i]
		k := r.Key
		if k == nil {
			continue
		}
		value := values[k.Name]
		r.Value = fmt.Sprint(value)
		r.Fraction = -1
		var n float64
		switch v := value.(type) {
		case float64:
			n = v
			r.Value = strconv.FormatFloat(v, 'g', 6, 64)
		case int:
			n = float64(v)
		default:
			continue
		}
		if k.Min != nil && k.Max != nil {
			r.Low, r.High = *k.Min, *k.Max
		}
		for _, knob := range tuneKnobs {
			if knob.key == k.Name {
				r.Low, r.High = knob.lo, knob.hi
				break
			}
		}
		if r.High > r.Low {
			r.Fraction = max(0, min(1, (n-r.Low)/(r.High-r.Low)))
		}
	}
}

func (p *nativePanel) change(m *Model, edit panel.Edit, now time.Time) error {
	r := p.form.SelectedRow()
	if r == nil || r.Key == nil || r.Reason != "" {
		return nil
	}
	l := p.looks
	if l.look != nil || l.pending != nil || len(l.committed) > 0 {
		return fmt.Errorf("Waiting for the current change to finish.")
	}
	k := *r.Key
	cfg := m.panelConfig()
	old := config.Values(cfg)[k.Name]
	v := k.Default
	for i, knob := range tuneKnobs {
		if knob.key != k.Name {
			continue
		}
		if edit.Default {
			t := m.tune
			next := t.vals[0]
			defaults := tuneFrom(config.Default())
			*knob.get(&next) = *knob.get(&defaults)
			next.limitBloom()
			next.Apply(&cfg)
			if err := cfg.Validate(); err != nil {
				return err
			}
			t.vals[0] = next
			t.changed[0] = t.vals[0] != tuneFrom(t.base[0])
		} else if edit.Slider != nil {
			target := knob.lo + *edit.Slider*(knob.hi-knob.lo)
			current := knob.get(&m.tune.vals[0])
			for math.Abs(target-*current) > knob.step/2 {
				before := *current
				code := i*2 + 1
				if target < before {
					code++
				}
				m.applyTune(code, now)
				if *current == before || (before-target)*(*current-target) <= 0 {
					break
				}
			}
		} else {
			code := i*2 + 1
			if edit.Step < 0 {
				code++
			}
			m.applyTune(code, now)
		}
		return nil
	}
	if !edit.Default {
		v = steppedValue(k, old, edit)
	}
	if old == v {
		return nil
	}
	if k.Source {
		text, err := config.FormatValue(k.Name, v)
		if err != nil {
			return err
		}
		if err = l.startSource(m, map[string]*string{k.Name: &text}, nil); err != nil {
			return err
		}
	} else {
		raw, err := m.lookBase().WithLiveValue(k.Name, v)
		if err != nil {
			return err
		}
		eff, err := m.source.Apply(raw)
		if err != nil {
			return err
		}
		seq, err := l.looker.SwitchLook(m.lookPath, eff)
		if err != nil {
			return err
		}
		l.look = &pendingLook{seq: seq, path: m.lookPath, raw: raw, panelEdit: true}
	}
	if l.look != nil {
		l.look.onDone = func(err error) {
			if p.form != nil {
				p.notice(err)
				p.dirty = true
			}
		}
	}
	return nil
}
