package player

import (
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/testenv"
	"reflect"
	"testing"
)

func TestLoadAdoptsPreparedPlans(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	c := config.Default()
	c.NominalHz, c.PeakNits, c.ReferenceNits = 240, 400, 270
	c.TubeLines, c.Scanlines, c.Mask = 480, true, true
	c.TubePrimaries = "trinitron"
	other := c
	other.TubeLines = 576
	tinted := c
	tinted.TubeWhiteK = 9300
	oldMeta := media.Metadata{Width: 1920, Height: 1080, SAR: media.Rate{Num: 1, Den: 1}, FrameRate: media.Rate{Num: 24, Den: 1}, Color: media.Color{Primaries: "bt709"}}
	for _, tc := range []struct {
		name        string
		meta        media.Metadata
		cfgs        []config.Config
		variant     int
		pendingLook bool
	}{
		{"24 to 25 fps", func() media.Metadata { m := oldMeta; m.FrameRate = media.Rate{Num: 25, Den: 1}; return m }(), []config.Config{c}, 0, false},
		{"tube rectangle", func() media.Metadata { m := oldMeta; m.Width = 1440; return m }(), []config.Config{c}, 0, false},
		{"light budget", oldMeta, []config.Config{tinted}, 0, true},
		{"variable rate", func() media.Metadata { m := oldMeta; m.Cadence = media.Variable; return m }(), []config.Config{c}, 0, false},
		{"variants", oldMeta, []config.Config{c, other}, 1, false},
		{"pending look", oldMeta, []config.Config{other}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldPlans, err := planVariants([]config.Config{c}, oldMeta, 3840, 2160)
			if err != nil {
				t.Fatal(err)
			}
			plans, err := planVariants(tc.cfgs, tc.meta, 3840, 2160)
			if err != nil {
				t.Fatal(err)
			}
			if renderPlanChange(oldPlans, plans, oldMeta, tc.meta) == "" {
				t.Fatal("test did not change the render plan")
			}
			setups := make([]pictureSetup, len(plans))
			for i := range plans {
				setups[i] = plans[i].setup
			}
			ack := make(chan []pictureSetup, 1)
			r := &NativeRenderer{Config: c}
			l := renderLoop{r: r, p: &pictureState{}, cfgs: tc.cfgs, variants: oldPlans, meta: oldMeta, setup: ack, variant: tc.variant, generation: 7, anchorSeconds: 12, w: -1, h: -1}
			var set *lookSet
			if tc.pendingLook {
				set = &lookSet{cfgs: tc.cfgs, plans: plans}
				l.cfgs = []config.Config{c}
				l.adopt.seek(set)
			}
			// Invalid render dimensions make recomputing a plan fail. Adoption must
			// keep the loader's values and backing storage, without allocating.
			fullLog := make(chan string, 1)
			fullLog <- "already queued"
			l.slowLog = fullLog
			update := renderPlanUpdate{meta: tc.meta, variants: plans, setups: setups, logLines: []string{"event=plan prepared\n"}}
			allocs := testing.AllocsPerRun(100, func() {
				if tc.pendingLook {
					l.adopt.current = nil
					l.adopt.seek(set)
				}
				l.replan(update)
				<-ack
			})
			if allocs != 0 {
				t.Fatalf("adoption allocations=%g", allocs)
			}
			if got := <-fullLog; got != "already queued" {
				t.Fatal("full log queue was changed")
			}
			l.replan(update)
			if got := <-fullLog; got != update.logLines[0] {
				t.Fatal("prepared plan line was not queued")
			}
			got := <-ack
			if &got[0] != &setups[0] || &l.variants[0] != &plans[0] {
				t.Fatal("loader plans/setups were copied or rebuilt")
			}
			if !l.loaded || !reflect.DeepEqual(l.meta, tc.meta) || l.anchorSeconds != 12 {
				t.Fatal("metadata/load anchor changed")
			}
			v := &plans[tc.variant]
			if l.plan != v.plan || l.fph != v.fph || l.scanTransmission != v.scanTransmission || l.playingMessage != v.message || l.pictureFrame != v.setup.PictureFrame() || l.damperRows != v.damperRows || l.lookPlan != v || r.plan.Load() != &v.info {
				t.Fatal("adopted render state differs from the loader")
			}
			if tc.pendingLook && (l.adopt.current != set || l.adopt.pending != nil || !reflect.DeepEqual(l.cfgs, tc.cfgs)) {
				t.Fatal("pending look not adopted")
			}
			// Independently exercise the old startup planning path and compare it.
			startupAck := make(chan []pictureSetup, 1)
			startup := renderLoop{r: &NativeRenderer{Config: c}, p: &pictureState{}, cfgs: tc.cfgs, setup: startupAck, variant: tc.variant, w: 3840, h: 2160, slowLog: make(chan string, 8)}
			startup.replan(renderPlanUpdate{meta: tc.meta})
			if !reflect.DeepEqual(<-startupAck, setups) || !reflect.DeepEqual(startup.variants, plans) || startup.plan != l.plan || startup.pictureFrame != l.pictureFrame {
				t.Fatal("startup and adopted plans differ")
			}
		})
	}
}
