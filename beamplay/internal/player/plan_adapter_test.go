package player

import (
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/player/plan"
	"beamplay/internal/testenv"
	"reflect"
	"testing"
	"time"
)

// Keep the decoder-facing boundary here: planning consumes upright geometry,
// while diagnostics still name the coded file dimensions.
func TestPlanningBoundary(t *testing.T) {
	c := loadTestConfig()
	original := media.Metadata{Width: 96, Height: 64, SAR: media.Rate{Num: 4, Den: 3}, FrameRate: media.Rate{Num: 500, Den: 21}, DisplayTurns: 1, DecodePath: "software"}
	a, err := planVariant(c, original, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	unrelated := original
	unrelated.Duration, unrelated.Codec, unrelated.DecodeReason = time.Hour, "other codec", "other reason"
	b, err := planVariant(c, unrelated, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("unused decoder facts changed planning")
	}
	if a.info.Source != "500/21" {
		t.Fatalf("rate spelling changed: %+v", a.info)
	}
	next := original
	next.Width, next.Height = 128, 72
	plans, err := planVariants([]config.Config{c}, next, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	if got := renderPlanChange([]variantPlan{a}, plans, original, next); got != "picture 96x64 vs 128x72" {
		t.Fatalf("coded-size diagnostic: %q", got)
	}
}

// Variable-rate classification, picture bounds and live-tuned mask/spot helpers
// run on the refresh path. Converting pure structs must not add allocations.
func TestPlanningRefreshHelpersDoNotAllocate(t *testing.T) {
	testenv.SkipUnderSanitizer(t, "instrumentation changes allocation counts; covered by the ordinary plain pass")
	c := loadTestConfig()
	film := media.Rate{Num: 24000, Den: 1001}
	m := media.Metadata{Width: 720, Height: 480, SAR: media.Rate{Num: 8, Den: 9}, FrameRate: film, Cadence: media.Variable}
	v, err := planVariant(c, m, 3840, 2160)
	if err != nil {
		t.Fatal(err)
	}
	for _, rates := range [][]media.Rate{nil, {film}, {film, {Num: 30000, Den: 1001}}, make([]media.Rate, 8)} {
		m.RateSet = rates
		var variable bool
		var frame [4]float32
		var width int
		var sigma float64
		var mask maskPlan
		n := testing.AllocsPerRun(100, func() {
			variable = trueVFR(m)
			frame = v.setup.PictureFrame()
			width = v.setup.NativeWidth()
			sigma = v.setup.NativeHSigma(c.BeamHSigma, c.BeamSigma)
			mask = planMask(&v, c)
		})
		if n != 0 {
			t.Fatalf("rate count %d: %g allocations per refresh", len(rates), n)
		}
		if variable != (len(rates) != 1) || frame[2] <= frame[0] || width <= 0 || sigma <= 0 || mask.transmission <= 0 {
			t.Fatal("invalid refresh helper results")
		}
		if variable != plan.TrueVFR(planningMetadata(m)) {
			t.Fatal("decoder metadata adapter changed cadence classification")
		}
	}
}
