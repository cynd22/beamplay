package player

import (
	"strings"
	"testing"
	"time"

	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
)

func sweepLook(t *testing.T, hz float64) config.Config {
	c, err := config.LoadExisting("../../presets/sd480.toml")
	if err != nil {
		t.Fatal(err)
	}
	c.NominalHz = hz
	c.PeakNits, c.ReferenceNits = 400, 203
	return c
}

func TestFirstPictureIsTheOneAskedFor(t *testing.T) {
	for _, fps := range []string{"50", "60", "60000/1001", "24"} {
		path := mediatest.Clip(t, "first", 160, 120, fps, 3, "gray", 440)
		d, e := media.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		defer d.Close()
		c := sweepLook(t, 240)
		meta := d.Metadata()
		v, e := planVariant(c, meta, 3840, 2160)
		if e != nil {
			t.Fatal(e)
		}
		for _, start := range []time.Duration{0, time.Second} {
			p := &pictureState{}
			p.slotRing.init()
			p.hold(0)
			l := renderLoop{p: p, r: &NativeRenderer{Config: c}, loaded: true, plan: v.plan, meta: meta, fph: v.fph}
			s := &Snapshot{Paused: true, SeekGeneration: 1, SeekSeconds: start.Seconds()}
			l.newGeneration(s)
			cy, sec, _ := l.advance(s, 1000, 0)
			if e := d.Seek(start); e != nil {
				t.Fatal(e)
			}
			o := pictureWorker{p: p, first: true, decoder: d, r: l.r}
			if got, ok := o.decodeFirst(); !got || !ok {
				t.Fatal("decode")
			}
			first := o.frame.Metadata().Timestamp
			if changed, ok := o.advance(); !ok || !changed {
				t.Fatal("advance")
			}
			pts := o.frame.Metadata().Timestamp
			p.ready(1, int64(pts), 1)
			p.publish(1)
			l.rotate(s, cy, sec)
			o.frame.Close()
			if o.next != nil {
				o.next.Close()
			}
			if first != pts {
				t.Errorf("%s fps, start %s: first picture %s replaced by %s", fps, start, first, pts)
			}
		}
	}
}

func TestSlowFileNeverRendersOnOldApproval(t *testing.T) {
	c := sweepLook(t, 144)
	m := NewModel(c)
	m.TimingReady, m.MediaReady, m.BeamAllowed = true, true, true
	m.setBeamHz(72)
	m.beamKey()
	meta := media.Metadata{Width: 1920, Height: 1080, SAR: media.Rate{Num: 1, Den: 1}, FrameRate: media.Rate{Num: 25, Den: 1}}
	v, e := planVariant(c, meta, 3840, 2160)
	if e != nil {
		t.Fatal(e)
	}
	l := renderLoop{r: &NativeRenderer{Config: c}, p: &pictureState{}, cfgs: []config.Config{c}, variants: []variantPlan{v}, meta: meta, loaded: true, started: true}
	l.useVariant(0)
	s := m.state()
	_, _, _, ok := l.beam(&s, 10000, &c, &c, v.scanTransmission)
	if !ok || !s.Beam {
		t.Fatal("fixture")
	}
	if l.params.Beam {
		t.Fatalf("a beam approved at 72 Hz was drawn at %.2f Hz", v.plan.CRTHz)
	}
	// The status then withdraws it, and a fresh B approves this rate.
	m.setBeamHz(v.plan.CRTHz)
	if m.Safety.Beam {
		t.Fatal("still on after the status")
	}
	m.beamKey()
	s = m.state()
	if _, _, _, ok = l.beam(&s, 10001, &c, &c, v.scanTransmission); !ok || !l.params.Beam {
		t.Fatal("B at the slow rate was not drawn")
	}
	// Another film with the very same cadence. No new rate status yet.
	fl := &fakeLoader{events: make(chan LoadEvent, 1)}
	list := testPlaylist(t, "/first.mkv", "/next.mkv").attach(Capabilities{Loader: fl})
	list.target = 1
	list.transitionStart = time.Now()
	if err := list.startLoad(&m); err != nil {
		t.Fatal(err)
	}
	fl.events <- LoadEvent{Seq: 1, Phase: LoadOpened, File: "/next.mkv"}
	if err := list.transition(&m, list.transitionStart); err != nil {
		t.Fatal(err)
	}
	s = m.state()
	if _, _, _, ok = l.beam(&s, 10002, &c, &c, v.scanTransmission); !ok || l.params.Beam {
		t.Fatal("first refresh of the next film inherited B")
	}
}

func TestLiveLookKeepsSweepNumbers(t *testing.T) {
	c := sweepLook(t, 120)
	m := NewModel(c)
	m.TimingReady, m.MediaReady, m.BeamAllowed = true, true, true
	meta := media.Metadata{Width: 1920, Height: 1080, SAR: media.Rate{Num: 1, Den: 1}, FrameRate: media.Rate{Num: 24, Den: 1}}
	old, err := planVariant(c, meta, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	next := c
	next.CRTHz = 24
	v, err := planVariant(next, meta, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	_, fixed := config.LiveMismatch(c, next)
	if len(fixed) > 0 {
		t.Fatal(fixed)
	}
	m.setBeamHz(old.plan.CRTHz)
	m.beamKey()
	m.applyLook(&lookSet{cfgs: []config.Config{next}, plans: []variantPlan{v}}, next, false)
	p := &pictureState{}
	p.slotRing.init()
	p.hold(0)
	l := renderLoop{r: &NativeRenderer{Config: c}, p: p, cfgs: []config.Config{c}, variants: []variantPlan{old}, meta: meta, loaded: true, started: true}
	l.useVariant(0)
	s := m.state()
	msc := uint64(10003)
	cy, _ := clock.Cycle(msc, l.fph)
	l.newGeneration(&s)
	cy, sec, _ := l.advance(&s, msc, cy)
	p.ready(1, 0, s.SeekGeneration)
	p.publish(1)
	l.rotate(&s, cy, sec)
	curr, _ := clock.Cycle(msc, l.fph)
	if l.fph == old.fph || l.pictureCycle != curr || l.lastCycle != curr {
		t.Fatalf("picture starts at sweep %d (last %d), the new plan is at %d", l.pictureCycle, l.lastCycle, curr)
	}
	for i := msc + 1; i <= msc+12; i++ {
		if i == msc+4 {
			p.ready(2, 42000000, s.SeekGeneration)
			p.publish(2)
		}
		x, _ := clock.Cycle(i, l.fph)
		x, at, _ := l.advance(&s, i, x)
		l.rotate(&s, x, at)
		if l.ring[0] == 2 {
			if x != curr+1 {
				t.Fatalf("next picture came %d sweeps later, planned 1", x-curr)
			}
			return
		}
	}
	t.Fatal("next picture never came")
}

func TestCadenceLineSaysMixed(t *testing.T) {
	var c pictureCadence
	for _, n := range []int{4, 1} {
		c.restart()
		for i := 0; i < 3; i++ {
			c.picture(int64(i*1000), int64(i*1000), n, 1000)
			for j := 0; j < n; j++ {
				c.cycle(false, false)
			}
		}
	}
	if got := c.String(); !strings.HasPrefix(got, "planned=mixed pictures=4 uneven=0 ") {
		t.Fatal(got)
	}
}

func TestPlayerMenuReportsBeamChoice(t *testing.T) {
	m := NewModel(sweepLook(t, 240))
	m.TimingReady, m.MediaReady, m.BeamAllowed = true, true, true
	m.setBeamHz(96)
	m.beamKey()
	out := make(chan []byte, 8)
	b := playbackUI{owner: &nativePanel{direct: true, looks: &controlLoop{cur: &controlConn{out: out}}}, menu: &playbackMenu{}}
	rows := b.menuRows(&m)
	for i, row := range rows {
		if row.id == "beam" {
			b.menuActivate(rows, i, &m, time.Now())
		}
	}
	if m.Safety.Beam {
		t.Fatal("menu did not switch the beam off")
	}
	select {
	case line := <-out:
		if got := strings.TrimSpace(string(line)); got != `{"ev":"beam_choice","on":false}` {
			t.Fatal(got)
		}
	default:
		t.Fatal("the library was not told")
	}
}
