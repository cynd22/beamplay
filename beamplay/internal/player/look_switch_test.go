package player

import (
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"beamplay/internal/player/control"
	"beamplay/internal/testenv"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeLooker is a LookSwitcher the test drives (input thread only).
type fakeLooker struct {
	reqs   []lookRequest
	events chan LookEvent
}

func (f *fakeLooker) SwitchLook(path string, c config.Config) (uint64, error) {
	f.reqs = append(f.reqs, lookRequest{seq: uint64(len(f.reqs) + 1), path: path, cfg: c})
	return uint64(len(f.reqs)), nil
}
func (f *fakeLooker) LookEvents() <-chan LookEvent { return f.events }

type recordedLook struct {
	path string
	cfg  config.Config
}

type recordingLookWindow struct {
	controlRunWindow
	looks []recordedLook
}

func (w *recordingLookWindow) LookChanged(path string, c config.Config) {
	w.looks = append(w.looks, recordedLook{path, c})
}

type lookOriginRenderer struct {
	fakeControlSource
	path string
}

func (r lookOriginRenderer) LookOrigin() (string, config.Config) { return r.path, config.Default() }

func TestRunReportsLaunchLook(t *testing.T) {
	for _, path := range []string{"", "/shaders/test.toml"} {
		t.Run(path, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			w := &recordingLookWindow{}
			c := lookLaunch()
			c.PhosphorDecay, c.BlackLift = .25, .2
			r := lookOriginRenderer{path: path}
			done, err := Run(ctx, w, r, Capabilities{LookOrigin: r, LookObserver: w}, c, nil)
			if err != nil {
				t.Fatal(err)
			}
			<-done
			if len(w.looks) != 1 || w.looks[0].path != path || !reflect.DeepEqual(w.looks[0].cfg, c) {
				t.Fatalf("launch look: %+v", w.looks)
			}
		})
	}
}

// lookLaunch is a launch config as play builds it: fullscreen on DP-1 with
// probed display values (preset files carry none of these).
func lookLaunch() config.Config {
	c := loadTestConfig()
	c.Output, c.Fullscreen, c.Width, c.Height = "DP-1", true, 1280, 720
	c.AudioOffsetSeconds, c.AudioLang = .05, "#1"
	return config.ForLaunch(c)
}

func writePreset(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A preset that differs only in live keys (and in the window/probe/audio
// keys that stay the running player's) switches live: no reply until the
// picture owner reports it, then a seek generation at the current position,
// the new look and white in the snapshot, status look, ok, and tuning reset
// to the new preset's values.
func TestControlLookSwitchesLive(t *testing.T) {
	_, l, _, _, sock := newTestControl(t)
	observer := &recordingLookWindow{}
	l.lookObserver = observer
	fl := &fakeLooker{events: make(chan LookEvent, 4)}
	l.looker = fl
	launch := lookLaunch()
	m := NewModel(launch)
	m.tune = newTuneState([]config.Config{m.Config})
	m.MediaPTS, m.SeekGeneration, m.mediaGeneration = 42.5, 3, 3
	c := dialControl(t, sock)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")
	// The status event as the input loop publishes it (JSON).
	statusJSON := func() map[string]any {
		t.Helper()
		s := m.state()
		var v map[string]any
		if err := json.Unmarshal(control.Line(m.controlStatus(&s, &controlEnv{}, time.Now())), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if st := statusJSON(); st["look"] != "" {
		t.Fatalf("launch look %v", st["look"])
	}
	m.tune.step(15, 0, time.Now()) // WHITE NITS up
	if s := m.state(); !s.TuneActive || s.WhiteNits != 130 {
		t.Fatalf("tuning before the switch: %+v", s.Tune)
	}

	path := writePreset(t, "warm.toml", "output = \"DP-1\"\nwhite_nits = 150\nmask_strength = 0.5\ntube_lines = 240\nfullscreen = false\nwidth = 2400\nheight = 1350\naudio_offset_seconds = 0\nvolume = 0.5\n")
	c.send(`{"cmd":"look","path":"` + path + `","id":"L"}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 1 })
	c.send(`{"cmd":"status","id":"s"}`)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "s" {
		t.Fatalf("look answered before the picture owner: %v", r)
	}
	req := fl.reqs[0]
	if req.path != path || req.cfg.WhiteNits != 150 || req.cfg.MaskStrength != .5 || req.cfg.TubeLines != 240 {
		t.Fatalf("request %+v", req)
	}
	if !req.cfg.Fullscreen || req.cfg.Width != 1280 || req.cfg.PeakNits != 400 || req.cfg.NominalHz != 240 || req.cfg.AudioOffsetSeconds != .05 || req.cfg.Volume != launch.Volume || req.cfg.AudioLang != "#1" || req.cfg.Beam {
		t.Fatalf("running keys not kept: %+v", req.cfg)
	}
	if m.SeekGeneration != 3 || m.look != nil {
		t.Fatal("switched before the picture owner reported")
	}
	if len(observer.looks) != 0 {
		t.Fatal("logged look before it succeeded")
	}

	set := &lookSet{path: path, cfgs: []config.Config{req.cfg}}
	fl.events <- LookEvent{Seq: 1, Set: set}
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "L" || r["ok"] != true {
		t.Fatalf("reply %v", r)
	}
	if m.SeekGeneration != 4 || m.SeekSeconds != 42.5 {
		t.Fatalf("seek gen %d at %g", m.SeekGeneration, m.SeekSeconds)
	}
	s := m.state()
	if s.Look != set || s.WhiteNits != 150 || s.TuneActive {
		t.Fatalf("snapshot look %p white %g tuned %t", s.Look, s.WhiteNits, s.TuneActive)
	}
	if v := m.tune.vals[0]; v != tuneFrom(req.cfg) || m.tune.base[0].WhiteNits != 150 {
		t.Fatalf("tuning not reset to the new preset: %+v", v)
	}
	if len(observer.looks) != 1 || observer.looks[0].path != path || !reflect.DeepEqual(observer.looks[0].cfg, req.cfg) {
		t.Fatalf("switched look: %+v", observer.looks)
	}
	st := statusJSON()
	if st["look"] != path || st["tuned"] != false || st["white_nits"] != 150.0 {
		t.Fatalf("status %v", st)
	}
	// Tuning applies to the new look, and save writes it.
	m.tune.step(15, 0, time.Now())
	if s := m.state(); !s.TuneActive || s.WhiteNits != 160 {
		t.Fatalf("tuning the new look: %+v", s.Tune)
	}

	// The same look again under another name: ok at once, no re-seek, tuning reset.
	again := writePreset(t, "warm-copy.toml", "white_nits = 150\nmask_strength = 0.5\ntube_lines = 240\n")
	c.send(`{"cmd":"look","path":"` + again + `","id":"A"}`)
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "A" || r["ok"] != true {
		t.Fatalf("same look: %v", r)
	}
	if len(fl.reqs) != 1 || m.SeekGeneration != 4 || m.lookPath != again || m.state().TuneActive {
		t.Fatalf("same look switched: reqs %d gen %d path %q", len(fl.reqs), m.SeekGeneration, m.lookPath)
	}
	if len(observer.looks) != 2 || observer.looks[1].path != again || !reflect.DeepEqual(observer.looks[1].cfg, req.cfg) {
		t.Fatalf("renamed look: %+v", observer.looks)
	}

	// The picture owner cannot plan it: ok=false, the look on screen stays.
	// The fake owner reports the error the real planner gives 576 scanlines
	// on a window under 576 rows (TestPictureWorkerLook); a 480-line file
	// alone no longer refuses it.
	tall := writePreset(t, "tall.toml", "tube_lines = 576\n")
	c.send(`{"cmd":"look","path":"` + tall + `","id":"T"}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 2 })
	fl.events <- LookEvent{Seq: 2, Err: errors.New("look: surface cannot fit one panel row per source line")}
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != "T" || r["ok"] != false || r["error"] != "look: surface cannot fit one panel row per source line" {
		t.Fatalf("plan failure: %v", r)
	}
	if m.look != set || m.lookPath != again || m.SeekGeneration != 4 {
		t.Fatal("a failed look changed the look")
	}
	if len(observer.looks) != 2 {
		t.Fatal("logged a failed look")
	}
}

// A preset that differs in keys that cannot switch live is refused with
// the keys, and nothing changes. So are bad paths, A/B and compare runs,
// and a look while a load (or another look) is in flight, and the reverse.
func TestControlLookRefusals(t *testing.T) {
	_, l, _, _, sock := newTestControl(t)
	fl := &fakeLooker{events: make(chan LookEvent, 4)}
	l.looker = fl
	ld := &fakeLoader{events: make(chan LoadEvent, 4)}
	l.loader = ld
	m := NewModel(lookLaunch())
	c := dialControl(t, sock)
	stepUntil(t, l, &m, l.connected)
	c.next("hello")
	fixed := writePreset(t, "fixed.toml", "white_nits = 90\npq_mapping = \"relative\"\npresent_queue = 5\noutput = \"HDMI-A-1\"\n")
	look := func(id, path string) map[string]any {
		t.Helper()
		c.send(`{"cmd":"look","path":"` + path + `","id":"` + id + `"}`)
		return stepRead(t, l, &m, c, "reply")
	}
	// output and present_queue are user keys: the running ones, never a
	// reason to restart (ui/PROTOCOL.md section 4).
	if r := look("f", fixed); r["ok"] != false || r["error"] != "needs restart: pq_mapping" {
		t.Fatalf("fixed keys: %v", r)
	}
	if len(fl.reqs) != 0 || m.look != nil || m.lookPath != "" || m.SeekGeneration != 0 {
		t.Fatal("a refused look changed something")
	}
	for _, tc := range []struct{ path, err string }{
		{"rel/x.toml", "look: path must be absolute"},
		{"", "look needs path"},
		{"/nonexistent/x.toml", "look: stat /nonexistent/x.toml: no such file or directory"},
		{t.TempDir(), "is a directory"},
	} {
		if r := look("p", tc.path); r["ok"] != false || !strings.Contains(r["error"].(string), tc.err) {
			t.Errorf("%q: %v", tc.path, r)
		}
	}
	bad := writePreset(t, "bad.toml", "mask_size = 99\n")
	if r := look("b", bad); r["ok"] != false || !strings.HasPrefix(r["error"].(string), "look: ") {
		t.Fatalf("invalid preset: %v", r)
	}
	good := writePreset(t, "good.toml", "white_nits = 90\n")
	// A look in flight refuses a second look and a load.
	c.send(`{"cmd":"look","path":"` + good + `","id":1}`)
	stepUntil(t, l, &m, func() bool { return len(fl.reqs) == 1 })
	if r := look("2", good); r["ok"] != false || r["error"] != "look: another look is being prepared" {
		t.Fatalf("second look: %v", r)
	}
	c.send(`{"cmd":"load","path":"/media/x.mkv","id":"ld"}`)
	if r := stepRead(t, l, &m, c, "reply"); r["ok"] != false || r["error"] != "load: a look is being prepared" {
		t.Fatalf("load during look: %v", r)
	}
	fl.events <- LookEvent{Seq: 1, Set: &lookSet{path: good, cfgs: []config.Config{fl.reqs[0].cfg}}}
	if r := stepRead(t, l, &m, c, "reply"); r["id"] != 1.0 || r["ok"] != true {
		t.Fatalf("look: %v", r)
	}
	// A load in flight refuses a look.
	c.send(`{"cmd":"load","path":"/media/x.mkv","id":"ld2"}`)
	stepUntil(t, l, &m, func() bool { return len(ld.reqs) == 1 })
	if r := look("3", good); r["ok"] != false || r["error"] != "look: a load is in progress" {
		t.Fatalf("look during load: %v", r)
	}
	l.pending = nil
	m.compare = &compareState{names: []string{"a", "b"}, white: []float64{1, 2}}
	if r := look("4", good); r["ok"] != false || r["error"] != "comparing presets: use preset" {
		t.Fatalf("compare: %v", r)
	}
	m.compare, m.ab = nil, &ABSession{}
	if r := look("5", good); r["ok"] != false || r["error"] != "the A/B test owns the look" {
		t.Fatalf("A/B: %v", r)
	}
	m.ab = nil
	l.looker = nil
	if r := look("6", good); r["ok"] != false || r["error"] != "look unavailable" {
		t.Fatalf("no switcher: %v", r)
	}
}

// The render thread's side: a seek generation names the set, its first
// picture adopts it; the set on screen or none adopts nothing.
func TestLookAdoption(t *testing.T) {
	var a lookAdoption
	a.seek(nil)
	if a.take() != nil {
		t.Fatal("adopted without a look")
	}
	x, y := &lookSet{path: "x"}, &lookSet{path: "y"}
	a.seek(x)
	a.seek(x) // a second seek before the first picture
	if a.take() != x || a.current != x || a.take() != nil {
		t.Fatal("x not adopted once")
	}
	a.seek(x) // a plain seek on the same look
	if a.take() != nil {
		t.Fatal("re-adopted the look on screen")
	}
	a.seek(y)
	if a.take() != y {
		t.Fatal("y not adopted")
	}
}

// The picture owner against a real clip (offscreen GPU, no window): a look
// request is planned between source frames and reported without touching
// the pictures; at the seek generation carrying it the pictures are drawn
// with it (another tube-line count: new textures); a look the file cannot
// take is refused and the look on screen keeps drawing.
func TestPictureWorkerLook(t *testing.T) {
	testenv.RequireGPU(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	clip := mediatest.Clip(t, "look", 320, 240, "24", 3, "gray", 0)
	const w, h = 640, 480
	p := &pictureState{wake: make(chan struct{}, 1)}
	p.pending.Store(-1)
	for i := range p.slots {
		if p.slots[i].texture, err = d.NewTexture(w, h, 16); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		d.Finish()
		for i := range p.slots {
			p.slots[i].texture.Close()
		}
	}()
	cfg := loadTestConfig()
	r := &NativeRenderer{Config: cfg, Path: clip, Looks: true}
	ctx, cancel := context.WithCancel(context.Background())
	metadata, setup, status := make(chan renderPlanUpdate, 1), make(chan []pictureSetup, 1), make(chan Status, 64)
	done := make(chan struct{})
	go func() { defer close(done); r.picture(ctx, d, p, w, h, metadata, setup, status) }()
	defer func() { cancel(); <-done }()
	v, err := planVariant(cfg, (<-metadata).meta, w, h)
	if err != nil {
		t.Fatal(err)
	}
	setup <- []pictureSetup{v.setup}
	var taken []uint64 // generations of the pictures taken
	var rows []int     // scanline rows seen down the middle of each
	tick := func() {
		if i := p.pending.Swap(-1); i >= 0 {
			px, err := p.slots[i].texture.Readback()
			if err != nil {
				t.Fatal(err)
			}
			col := make([]float32, h)
			var mean float32
			for y := range h {
				col[y] = px[(y*w+w/2)*4]
				mean += col[y] / h
			}
			n := 0
			for y := 1; y < h; y++ {
				if col[y-1] < mean && col[y] >= mean {
					n++
				}
			}
			taken, rows = append(taken, p.slots[i].generation), append(rows, n)
			p.slots[i].state.Store(0)
		}
		select {
		case s := <-status:
			if s.Fatal || strings.HasPrefix(s.Message, "MEDIA ERROR") {
				t.Fatalf("worker failed: %q", s.Message)
			}
		default:
		}
		p.nudge()
		time.Sleep(time.Millisecond)
	}
	until := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				var st []uint32
				for i := range p.slots {
					st = append(st, p.slots[i].state.Load())
				}
				t.Fatalf("no %s (taken %v; parked %t due %d for %d wanted %d paused %t pending %d slots %v)", what, taken, p.parked.Load(), p.parkDue.Load(), p.parkFor.Load(), p.wanted.Load(), p.paused.Load(), p.pending.Load(), st)
			}
			tick()
		}
	}
	event := func() LookEvent {
		t.Helper()
		var ev LookEvent
		until("look event", func() bool {
			select {
			case ev = <-r.LookEvents():
				return true
			default:
				return false
			}
		})
		return ev
	}
	p.wanted.Store(int64(time.Second))
	until("pictures", func() bool { return len(taken) >= 1 && r.pictureLive.Load() != nil })

	next := cfg
	next.TubeLines, next.WhiteNits = 120, 90
	seq, err := r.SwitchLook("/presets/low.toml", next)
	if err != nil {
		t.Fatal(err)
	}
	ev := event()
	if ev.Seq != seq || ev.Err != nil || ev.Set == nil || ev.Set.path != "/presets/low.toml" || len(ev.Set.plans) != 1 || ev.Set.plans[0].setup.Lines != 120 || ev.Set.cfgs[0].WhiteNits != 90 {
		t.Fatalf("prepared %+v", ev)
	}
	// Input thread: the set goes into the snapshot with a new generation;
	// render thread: the seek.
	p.seekLook.Store(ev.Set)
	p.seekNS.Store(int64(500 * time.Millisecond))
	p.wanted.Store(int64(time.Second))
	p.seekGeneration.Store(1)
	until("the new look's pictures", func() bool { return len(taken) > 0 && taken[len(taken)-1] == 1 })
	if before, after := rows[0], rows[len(rows)-1]; before == after || after < 110 || after > 130 { // 240 lines at pitch 2 barely modulate
		t.Fatalf("scanline rows %d (240 lines) then %d (120 lines)", before, after)
	}

	// A look the panel cannot draw (576 scanlines on 480 rows): refused,
	// the pictures keep coming. More lines than the file's 240 alone is
	// fine: they are resampled up.
	bad := cfg
	bad.TubeLines = 576
	seq, _ = r.SwitchLook("/presets/tall.toml", bad)
	if ev := event(); ev.Seq != seq || ev.Err == nil || ev.Set != nil || !strings.Contains(ev.Err.Error(), "panel row") {
		t.Fatalf("refused look %+v", ev)
	}
	p.seekNS.Store(0)
	p.wanted.Store(int64(time.Second))
	p.seekGeneration.Store(2)
	until("pictures after the refusal", func() bool { return len(taken) > 0 && taken[len(taken)-1] == 2 })

	// Without --control the switch is unavailable.
	r.Looks = false
	if _, err := r.SwitchLook("/presets/low.toml", next); err == nil {
		t.Fatal("look accepted without Looks")
	}
}

func TestControlLookReloadsCurrentUserFile(t *testing.T) {
	userPath := writePreset(t, "config.toml", "white_nits = 120\nhalation = 0.05\n")
	shader := writePreset(t, "shader.toml", "mask_strength = 0.5\n")
	user, err := config.Load(userPath)
	if err != nil {
		t.Fatal(err)
	}
	m := NewModel(lookLaunch())
	m.lookUser = &user
	m.lookReload = func() (config.Config, string, error) { c, err := config.Load(userPath); return c, "", err }
	fl := &fakeLooker{events: make(chan LookEvent, 4)}
	l := &controlLoop{looker: fl}
	apply := func(path string) error {
		return l.lookCommand(&m, &control.Request{Path: path}, true)
	}
	finish := func() {
		t.Helper()
		req := fl.reqs[len(fl.reqs)-1]
		fl.events <- LookEvent{Seq: req.seq, Set: &lookSet{path: req.path, cfgs: []config.Config{req.cfg}}}
		l.lookStep(&m)
	}
	if err := os.WriteFile(userPath, []byte("white_nits = 180\ngain = 0.7\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := apply(shader); err != nil {
		t.Fatal(err)
	}
	req := fl.reqs[0]
	if req.cfg.WhiteNits != 180 || req.cfg.Gain != .7 || req.cfg.Halation != 0 || req.cfg.MaskStrength != .5 || req.cfg.AudioOffsetSeconds != m.Config.AudioOffsetSeconds {
		t.Fatalf("fresh base: %+v", req.cfg)
	}
	finish()
	before, generation := m.look, m.SeekGeneration
	if m.lookUser.WhiteNits != 180 {
		t.Fatal("save base not updated after apply")
	}
	if err := os.WriteFile(userPath, []byte("halation = bad\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := apply(shader); err == nil {
		t.Fatal("invalid user config accepted")
	}
	if m.look != before || m.SeekGeneration != generation || len(fl.reqs) != 1 || m.lookUser.WhiteNits != 180 {
		t.Fatal("invalid config disturbed the current look")
	}
	// Applying My config must also reset a removed key, even when there
	// was no launch --look.
	m = NewModel(lookLaunch())
	m.lookReload = func() (config.Config, string, error) { c, err := config.Load(userPath); return c, "", err }
	if err := os.WriteFile(userPath, []byte("white_nits = 140\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := apply(userPath); err != nil {
		t.Fatal(err)
	}
	if got := fl.reqs[len(fl.reqs)-1].cfg; got.WhiteNits != 140 || got.Halation != 0 {
		t.Fatalf("My config: %+v", got)
	}
}

// A failed reload must never reach the renderer or disturb an armed beam.
func TestControlLookReloadRefusalKeepsPlanAndBeam(t *testing.T) {
	for _, key := range []string{"crt_hz", "pulldown", "nominal_hz", "fph_slew"} {
		t.Run(key, func(t *testing.T) {
			m := NewModel(lookLaunch())
			m.Safety.Beam = true
			m.look = &lookSet{cfgs: []config.Config{m.Config}}
			before, safety, generation := m.look, m.Safety, m.SeekGeneration
			meta := media.Metadata{Width: 720, Height: 480, FrameRate: media.Rate{Num: 24, Den: 1}, SAR: media.Rate{Num: 1, Den: 1}}
			plan, err := planVariant(m.lookConfig(), meta, 1280, 720)
			if err != nil {
				t.Fatal(err)
			}
			m.lookReload = func() (config.Config, string, error) {
				return config.Config{}, "", errors.New("needs restart: " + key)
			}
			fl := &fakeLooker{}
			l := &controlLoop{looker: fl}
			err = l.lookCommand(&m, &control.Request{Path: writePreset(t, "shader.toml", "gain = 0.7\n")}, true)
			if err == nil || err.Error() != "needs restart: "+key {
				t.Fatal(err)
			}
			after, err := planVariant(m.lookConfig(), meta, 1280, 720)
			if err != nil || !reflect.DeepEqual(plan, after) || m.look != before || m.Safety != safety || m.SeekGeneration != generation || len(fl.reqs) != 0 {
				t.Fatal("reload refusal disturbed the current picture, plan or beam")
			}
		})
	}
}

func TestControlLookShaderRateAndReloadNotice(t *testing.T) {
	for _, change := range []bool{false, true} {
		t.Run(fmt.Sprint(change), func(t *testing.T) {
			m := NewModel(lookLaunch())
			user := m.Config
			const notice = "config.toml is missing; using the launch configuration"
			m.lookReload = func() (config.Config, string, error) { return user, notice, nil }
			text := ""
			if change {
				text = "crt_hz = 120\n"
			}
			shader := writePreset(t, "rate.toml", text)
			fl := &fakeLooker{events: make(chan LookEvent, 1)}
			l := &controlLoop{looker: fl}
			if err := l.lookCommand(&m, &control.Request{Path: shader}, true); err != nil {
				t.Fatal(err)
			}
			if change {
				if len(fl.reqs) != 1 || fl.reqs[0].cfg.CRTHz != 120 {
					t.Fatal("shader rate refused")
				}
				req := fl.reqs[0]
				fl.events <- LookEvent{Seq: req.seq, Set: &lookSet{path: shader, cfgs: []config.Config{req.cfg}}}
				l.lookStep(&m)
			} else if len(fl.reqs) != 0 {
				t.Fatal("unchanged look reached renderer")
			}
			if m.Message != notice || m.controlStatus(&Snapshot{}, &controlEnv{}, time.Now()).Message != notice {
				t.Fatal("missing config notice not visible")
			}
		})
	}
}
