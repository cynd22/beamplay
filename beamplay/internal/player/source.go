package player

// Source layer (control socket `source`, ui/PROTOCOL.md): the source fixes
// (config.SourceKeys: deband, deflicker and their settings) as a layer on
// top of the look, the way a normal player has them: config.toml < shader
// < source layer. The UI sets it per folder; play --source starts with it.
//
// A source change is a look switch with the same shader: the input thread
// lays the new layer over the look on screen without its old one
// (Model.lookBase) and hands that config to the renderer through the live
// look path (look.go: planned by the picture owner between source frames,
// adopted by the render thread at a seek generation). Nothing runs per
// refresh. Tuning is kept (the shader is the same); a later look switch
// lays the layer over the new shader, and an in-place load keeps the look,
// so the layer stays until the next source command changes it.
//
// A source command while a look (or another source change) is being
// prepared waits for it, then goes; several waiting ones merge into one
// switch, answered together.

import (
	"beamplay/internal/config"
	"beamplay/internal/player/control"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// SourceOrigin is implemented by renderers that start with a source layer
// (play --source): the layer and the launch look without it.
type SourceOrigin interface {
	SourceOrigin() (config.Source, config.Config)
}

// SourceOrigin implements SourceOrigin.
func (r *NativeRenderer) SourceOrigin() (config.Source, config.Config) {
	return r.Source, r.SourceBase
}

// attachSource takes the renderer's launch source layer (plain play only).
// Without a launch shader the launch config is what live looks layer over
// (lookUserConfig), but m.Config holds the layer: the config under later
// looks is then the launch look without it, so a shader switch does not
// bake the launch layer into the look a source change falls back to, nor
// into a tuned shader's save. With a launch shader run() sets lookUser to
// the config under the shader afterwards.
func (m *Model) attachSource(src SourceOrigin) {
	if src != nil && m.ab == nil && m.compare == nil {
		if layer, raw := src.SourceOrigin(); len(layer) > 0 {
			m.source, m.lookRaw = layer, &raw
			if m.lookUser == nil {
				user := raw
				m.lookUser = &user
			}
		}
	}
}

// DebandFailure is the picture owner's last deband failure for the look on
// screen ("shader", "skipped"; "" = none or deband off). It clears when a
// look is applied or another file loaded, where the deband tries again.
func (r *NativeRenderer) DebandFailure() string {
	if p := r.debandFailure.Load(); p != nil {
		return *p
	}
	return ""
}

// publishDeband stores the picture owner's deband failure for status when
// it changes (once per failure or reset, never per frame).
func (r *NativeRenderer) publishDeband(old, now string) {
	if old != now {
		r.debandFailure.Store(&now)
	}
}

// sourceFields are the source command's fields, in config.SourceKeys order.
func sourceFields(req *control.Request) [7]json.RawMessage {
	return [7]json.RawMessage{req.Deband, req.DebandIterations, req.DebandThreshold, req.DebandRadius, req.DebandGrain, req.Deflicker, req.DeflickerWindow}
}

// parseSource reads a source command: per key, a JSON bool or number sets
// it (checked with the config parser), null drops it (back to the look's
// value), absent leaves it.
func parseSource(req *control.Request) (map[string]*string, error) {
	set := map[string]*string{}
	for i, raw := range sourceFields(req) {
		if len(raw) == 0 {
			continue
		}
		k := config.SourceKeys[i]
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("source: %s: %w", k, err)
		}
		var text string
		switch v := v.(type) {
		case nil:
			set[k] = nil
			continue
		case bool:
			text = strconv.FormatBool(v)
		case float64:
			text = strconv.FormatFloat(v, 'f', -1, 64)
		default:
			return nil, fmt.Errorf("source: %s must be a bool or a number", k)
		}
		spelled, err := config.SourceValue(k, text)
		if err != nil {
			return nil, fmt.Errorf("source: %w", err)
		}
		set[k] = &spelled
	}
	if len(set) == 0 {
		return nil, fmt.Errorf("source needs one of %s", strings.Join(config.SourceKeys, ", "))
	}
	return set, nil
}

// queuedSource is a source change waiting for the look being prepared.
type queuedSource struct {
	set     map[string]*string
	waiters []lookWaiter
}

// sourceCommand handles a source command (input thread). Refusals reply at
// once; otherwise the reply waits for the picture owner, or for the look in
// flight and then the picture owner.
func (l *controlLoop) sourceCommand(m *Model, req *control.Request, started bool) error {
	switch {
	case l.looker == nil:
		return errors.New("source unavailable")
	case m.ab != nil:
		return errors.New("the A/B test owns the look")
	case m.compare != nil:
		return errors.New("comparing presets: source unavailable")
	case !started:
		return errors.New("not started yet")
	case m.Safety.Quit:
		return errors.New("quitting")
	case l.pending != nil || len(l.committed) > 0:
		return errors.New("source: a load is in progress")
	}
	set, err := parseSource(req)
	if err != nil {
		return err
	}
	w := lookWaiter{req.ID, l.cur}
	if l.look != nil || l.queued != nil {
		q := l.queued
		if q == nil {
			q = &queuedSource{set: map[string]*string{}}
			l.queued = q
		}
		// Checked now, so a bad value is refused at once.
		if _, err := m.source.With(q.set).With(set).Apply(m.lookBase()); err != nil {
			if len(q.set) == 0 {
				l.queued = nil
			}
			return err
		}
		for k, v := range set {
			q.set[k] = v
		}
		q.waiters = append(q.waiters, w)
		return nil
	}
	return l.startSource(m, set, []lookWaiter{w})
}

// sourceNext starts the source change that waited for the look just
// answered (lookStep).
func (l *controlLoop) sourceNext(m *Model) {
	q := l.queued
	if q == nil || l.look != nil {
		return
	}
	l.queued = nil
	if err := l.startSource(m, q.set, q.waiters); err != nil {
		for _, w := range q.waiters {
			l.reply(w.conn, w.id, err)
		}
	}
}

// startSource lays the changed source layer over the look on screen and
// switches to it like a look; the same config answers at once.
func (l *controlLoop) startSource(m *Model, set map[string]*string, waiters []lookWaiter) error {
	src := m.source.With(set)
	raw := m.lookBase()
	c, err := src.Apply(raw)
	if err != nil {
		return err
	}
	live, fixed := config.LiveMismatch(m.lookConfig(), c)
	if len(fixed) > 0 {
		return fmt.Errorf("needs restart: %s", strings.Join(fixed, ", "))
	}
	if len(live) == 0 {
		m.source = src
		if m.lookRaw == nil {
			m.lookRaw = &raw
		}
		for _, w := range waiters {
			l.reply(w.conn, w.id, nil)
		}
		l.statusNow = true
		return nil
	}
	seq, err := l.looker.SwitchLook(m.lookPath, c)
	if err != nil {
		return err
	}
	l.look = &pendingLook{seq: seq, waiters: waiters, path: m.lookPath, raw: raw, isSource: true, source: src}
	fmt.Fprintf(os.Stderr, "event=source_request seq=%d source=%q differing=%q\n", seq, src.String(), strings.Join(live, ", "))
	return nil
}

func (m *Model) sourceStatus(debandError string) control.SourceStatus {
	c := m.lookConfig()
	var set control.SourceSet
	for i, k := range config.SourceKeys {
		if _, ok := m.source[k]; ok {
			set |= 1 << i
		}
	}
	st := control.SourceStatus{Deband: c.Deband, DebandIterations: c.DebandIterations, DebandThreshold: c.DebandThreshold, DebandRadius: c.DebandRadius, DebandGrain: c.DebandGrain, Deflicker: c.Deflicker, DeflickerWindow: c.DeflickerWindow, Set: set}
	if c.Deband {
		st.DebandError = debandError
	}
	return st
}
