package player

import (
	"context"
	"errors"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"beamplay/internal/config"
	"beamplay/internal/panel"
	"beamplay/internal/present"
	"beamplay/shaders"
)

type panelSink struct {
	images  []*image.RGBA
	regions [][]image.Rectangle
	at      image.Point
	scale   int
}

func (s *panelSink) SetPanelCursor(at image.Point, scale int) { s.at, s.scale = at, scale }

func (*panelSink) PanelSize() image.Point { return image.Pt(1280, 720) }
func (s *panelSink) SetPanel(img *image.RGBA, regions ...image.Rectangle) error {
	s.images = append(s.images, img)
	s.regions = append(s.regions, slices.Clone(regions))
	return nil
}

func panelFixture(t *testing.T) (*nativePanel, *Model, *panelSink, *fakeLooker) {
	t.Helper()
	c := lookLaunch()
	m := NewModel(c)
	m.tune = newTuneState([]config.Config{c})
	look := &fakeLooker{events: make(chan LookEvent, 1)}
	sink := &panelSink{}
	p := &nativePanel{output: sink, looks: &controlLoop{looker: look}}
	t.Cleanup(func() {
		if p.form != nil {
			p.form.Close()
		}
	})
	return p, &m, sink, look
}

func focusSetting(t *testing.T, p *nativePanel, name string) {
	t.Helper()
	for i, r := range p.form.Rows {
		if r.Key != nil && r.Key.Name == name {
			p.form.Move(i - p.form.Selected)
			return
		}
	}
	t.Fatal("missing setting", name)
}

func TestPanelFeatureMetadataAndReadOnly(t *testing.T) {
	rows := settingsRows()
	i := 0
	for _, f := range shaders.Features() {
		if rows[i].Title != f.Name || rows[i].Help != f.Summary.Idea {
			t.Fatal("missing feature", f.Name)
		}
		i++
		for _, name := range f.Keys {
			if rows[i].Key.Name != name || rows[i].Help == "" {
				t.Fatal("missing setting", name)
			}
			if !rows[i].Key.Live && rows[i].Reason == "" {
				t.Fatal("non-live setting enabled", name)
			}
			i++
		}
	}
	if len(rows) != i {
		t.Fatal("unexpected extra settings")
	}
	p, m, _, look := panelFixture(t)
	now := time.Now()
	if err := p.open(); err != nil {
		t.Fatal(err)
	}
	for _, name := range strings.Fields("crt_hz pulldown fph_slew min_flash seam_soften tube_lines tube_samples scanline_fit beam peak_nits reference_nits pq_mapping") {
		focusSetting(t, p, name)
		if p.form.SelectedRow().Reason == "" {
			t.Fatal("missing reason", name)
		}
		if err := p.change(m, panel.Edit{Step: 1}, now); err != nil {
			t.Fatal(err)
		}
	}
	if len(look.reqs) != 0 || m.Safety.Beam {
		t.Fatal("read-only edit reached player")
	}
}

func TestPanelUploadsOnlyAfterChangesAndEscClosesFirst(t *testing.T) {
	p, m, sink, _ := panelFixture(t)
	now := time.Now()
	poll := func(e present.Events) keyActions {
		p.poll(m, &e, false, now)
		now = now.Add(time.Second)
		return keyBindings(&e)
	}
	for range 240 {
		poll(present.Events{})
	}
	if len(sink.images) != 0 {
		t.Fatal("hidden panel uploaded")
	}
	poll(present.Events{Keys: keyEvents('v')})
	if p.form == nil || len(sink.images) != 1 || sink.images[0] == nil {
		t.Fatal("opening did not draw one image")
	}
	for range 240 {
		poll(present.Events{})
	}
	if len(sink.images) != 1 {
		t.Fatal("unchanged panel uploaded")
	}
	if keys := poll(present.Events{Keys: keyEvents(present.KeyDown)}); keys.keys != 0 || len(sink.images) != 2 {
		t.Fatal("focus change was not local")
	}
	if keys := poll(present.Events{Escape: true, Keys: keyEvents(present.KeyEscape)}); keys.keys != 0 || p.form != nil || sink.images[2] != nil {
		t.Fatal("first Esc left playback or kept panel")
	}
	if keys := poll(present.Events{Escape: true, Keys: keyEvents(present.KeyEscape)}); keys.keys != 1 {
		t.Fatal("second Esc did not leave playback")
	}
	poll(present.Events{Keys: keyEvents('v')})
	if keys := poll(present.Events{Escape: true, WindowClose: true}); keys.keys&1 == 0 {
		t.Fatal("window close intercepted")
	}
}

func TestPanelKnobsReuseTuningAndDefault(t *testing.T) {
	p, m, _, look := panelFixture(t)
	if err := p.open(); err != nil {
		t.Fatal(err)
	}
	for i, k := range tuneKnobs {
		focusSetting(t, p, k.key)
		ref := newTuneState(slices.Clone(m.tune.base))
		ref.vals[0] = m.tune.vals[0]
		ref.step(i*2+1, 0, time.Now())
		if err := p.change(m, panel.Edit{Step: 1}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if ref.vals[0] != m.tune.vals[0] {
			t.Fatal("different from tuning key", k.key)
		}
	}
	focusSetting(t, p, "phosphor_decay")
	target := 1.
	if err := p.change(m, panel.Edit{Slider: &target}, time.Now()); err != nil || m.panelConfig().PhosphorDecay != .5 {
		t.Fatal("slider", err, m.panelConfig().PhosphorDecay)
	}
	if err := p.change(m, panel.Edit{Default: true}, time.Now()); err != nil || m.panelConfig().PhosphorDecay != 0 {
		t.Fatal("default", err, m.panelConfig().PhosphorDecay)
	}
	focusSetting(t, p, "beam_sigma")
	m.tune.vals[0].BeamSigma, m.tune.vals[0].BeamBloom = .5, .42
	m.tune.changed[0] = true
	if err := p.change(m, panel.Edit{Default: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	restored := m.panelConfig()
	if restored.BeamSigma != config.Default().BeamSigma || restored.BeamBloom >= restored.BeamSigma-.05 {
		t.Fatal("default width left excessive bloom")
	}
	if len(look.reqs) != 0 {
		t.Fatal("a tuning key caused a re-seek")
	}
}

func TestPanelPreparedChangesPreserveTuningAndReportFailures(t *testing.T) {
	p, m, _, look := panelFixture(t)
	if err := p.open(); err != nil {
		t.Fatal(err)
	}
	m.applyTune(9, time.Now())
	strength := m.panelConfig().MaskStrength
	for _, name := range []string{"mask", "mask_type", "deband"} {
		focusSetting(t, p, name)
		old := config.Values(m.panelConfig())[name]
		dir := 1
		if old == true {
			dir = -1
		}
		if err := p.change(m, panel.Edit{Step: dir}, time.Now()); err != nil {
			t.Fatal(name, err)
		}
		if p.looks.look == nil || config.Values(m.panelConfig())[name] != old {
			t.Fatal("premature look", name)
		}
		req := look.reqs[len(look.reqs)-1]
		look.events <- LookEvent{Seq: req.seq, Set: &lookSet{path: req.path, cfgs: []config.Config{req.cfg}}}
		p.looks.lookStep(m)
		if config.Values(m.panelConfig())[name] == old || m.panelConfig().MaskStrength != strength {
			t.Fatal("lost edit or active tune", name)
		}
	}
	if _, ok := m.source["deband"]; !ok {
		t.Fatal("source edit lost its layer")
	}
	focusSetting(t, p, "halation")
	old := m.panelConfig().Halation
	if err := p.change(m, panel.Edit{Step: 1}, time.Now()); err != nil {
		t.Fatal(err)
	}
	look.events <- LookEvent{Seq: p.looks.look.seq, Err: errors.New("unavailable")}
	p.looks.lookStep(m)
	if p.form.Notice != "unavailable" || m.panelConfig().Halation != old {
		t.Fatal("failed preparation must leave old setting and show reason")
	}
}

func TestPanelNumericEndpointsAndSentinels(t *testing.T) {
	for _, k := range config.Keys() {
		if k.Name == "mask_cell" {
			for _, tc := range []struct{ n, dir, want int }{{0, 1, 2}, {2, -1, 0}, {0, -1, 0}, {32, 1, 32}} {
				if v := steppedValue(k, tc.n, panel.Edit{Step: tc.dir}); v != tc.want {
					t.Errorf("%+v got %v", tc, v)
				}
			}
		}
	}
}

type panelWindow struct{ fakeControlWindow }

func (*panelWindow) LogicalSize() image.Point   { return image.Pt(640, 360) }
func (*panelWindow) DefaultCursorVisible() bool { return true }

func TestPanelWindowPointerAndDesktopOwnership(t *testing.T) {
	p, m, sink, _ := panelFixture(t)
	win := &panelWindow{}
	p.pointer = win
	now := time.Now()
	p.poll(m, &present.Events{Keys: keyEvents('v')}, false, now)
	if !win.forward {
		t.Fatal("mouse input not enabled")
	}
	// Window coordinates are half the virtual picture dimensions here.
	offset := p.size.Sub(p.form.Size())
	x, y := float32(offset.X+20)/2, float32(offset.Y+20)/2
	win.push(present.InputEvent{Kind: present.InputMove, X: x, Y: y})
	p.poll(m, &present.Events{}, false, now.Add(time.Second))
	if !p.cursorHidden || len(sink.images) != 2 {
		t.Fatal("missing drawn pointer")
	}
	win.push(present.InputEvent{Kind: present.InputWheel, X: x, Y: y, DY: -1})
	p.poll(m, &present.Events{}, false, now.Add(2*time.Second))
	if p.form.Selected != 1 {
		t.Fatal("window wheel didn't select next row")
	}
	win.push(present.InputEvent{Kind: present.InputLeave})
	p.poll(m, &present.Events{}, false, now.Add(3*time.Second))
	if p.cursorHidden || !win.cursor[len(win.cursor)-1] {
		t.Fatal("system pointer did not return")
	}
	p.poll(m, &present.Events{}, true, now.Add(4*time.Second))
	if p.form != nil || !win.forward {
		t.Fatal("desktop library did not regain input")
	}
}

func TestPanelDirectClientOnlyReceivesUnhandledKeys(t *testing.T) {
	p, m, sink, _ := panelFixture(t)
	l := p.looks
	l.srv = &ControlServer{in: make(chan controlMsg)}
	l.cur = &controlConn{out: make(chan []byte, 10)}
	w := &fakeControlWindow{}
	l.win = w
	l.settings = p
	w.SetInputForward(true)
	now := time.Now()
	for _, k := range []int32{'v', present.KeyDown, present.KeyRight, 'b', present.KeyEscape, present.KeyEscape} {
		w.push(present.InputEvent{Kind: present.InputKey, Key: k, Name: map[int32]string{'b': "B", present.KeyEscape: "Escape"}[k]})
		e := present.Events{Keys: keyEvents(k), Escape: k == present.KeyEscape}
		l.step(m, &e, true, now)
		p.poll(m, &e, true, now)
		if keyBindings(&e) != (keyActions{}) {
			t.Fatal("direct key leaked into plain bindings")
		}
		now = now.Add(time.Second)
	}
	if p.form != nil || len(sink.images) < 2 || len(l.cur.out) != 2 {
		t.Fatal("wrong routing", len(sink.images), len(l.cur.out))
	}
	for _, want := range []string{`"key":"B"`, `"key":"Escape"`} {
		if msg := string(<-l.cur.out); !strings.Contains(msg, want) {
			t.Fatal(msg)
		}
	}
}

func TestPanelUploadCoalescesWhileGPUIsBlocked(t *testing.T) {
	r := &NativeRenderer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := make(chan *image.RGBA, 4)
	release := make(chan struct{}, 4)
	done := r.panel.start(ctx, image.Pt(1280, 720), func(img *image.RGBA, _ ...image.Rectangle) error {
		calls <- img
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}, func(image.Point, int) {}, func(err error) { t.Errorf("upload failed: %v", err) })
	receive := func() *image.RGBA {
		t.Helper()
		select {
		case img := <-calls:
			return img
		case <-time.After(time.Second):
			t.Fatal("upload never started")
			return nil
		}
	}
	send := func(img *image.RGBA) {
		t.Helper()
		if err := r.SetPanel(img); err != nil {
			t.Fatal(err)
		}
	}
	canvas := image.NewRGBA(image.Rect(0, 0, 3, 2))
	canvas.Pix[0] = 1
	send(canvas)
	first := receive()
	canvas.Pix[0] = 2
	send(canvas)
	canvas.Pix[0] = 3
	send(canvas)
	if first.Pix[0] != 1 {
		t.Fatal("input overwrote an in-flight image")
	}
	release <- struct{}{}
	if next := receive(); next == nil || next.Pix[0] != 3 {
		t.Fatal("did not upload latest edit")
	}
	canvas.Pix[0] = 4
	send(canvas)
	send(nil) // Esc can hide immediately while the previous upload is blocked.
	release <- struct{}{}
	if receive() != nil {
		t.Fatal("close left an edit waiting")
	}
	release <- struct{}{}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker shutdown timed out")
	}
	if r.PanelSize() != (image.Point{}) || r.SetPanel(canvas) == nil {
		t.Fatal("closed output accepted input")
	}
}
