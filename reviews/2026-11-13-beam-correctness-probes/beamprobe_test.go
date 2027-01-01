// Probe for reviews/2026-11-13-beam-correctness.md. Not part of the
// production tree: it is compiled into package beamref through a go
// -overlay file (see run.sh), so it uses the real CPU reference
// (beamref.Emit, beamref.EmitPhosphor, beamref.EmitBalanced) and the real
// cadence arithmetic (clock.Phase, clock.Cycle) without editing the tree.
//
// Probe 1: light over time for one column of rows, 10 panel refreshes at
// fph 5/2 (two cadence cycles), dark/mid/bright, decay 0.25 and 0.
// Probe 2: an eye tracking a horizontally moving edge and a thin bar
// (a pan), retinal image for: our beam (decay .25 / 0), an idealised 96 Hz
// CRT (continuous time and quantised to the panel), 24 fps sample-and-hold,
// and, for context, 60 Hz 3:2 and 50 Hz 2:2 CRT televisions.
// Probe 3: persistence per brightness, colour channel timing, ceiling.
//
// Output: tables on stdout; CSVs into $PROBE_OUT when set.
package beamref

import (
	"beamplay/internal/clock"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

const (
	panelHz = 239.998
	tau     = 0.25 // default phosphor_decay (refreshes)
	gainDef = 1.0  // default gain (presets/sd480.toml)
)

var (
	fphR  = clock.New(5, 2)
	fph   = fphR.Float64()
	P     = 1 / panelHz // panel refresh period, s
	Ttube = fph * P     // 96 Hz tube period, s
)

func probeOut(name string) *os.File {
	dir := os.Getenv("PROBE_OUT")
	if dir == "" {
		return nil
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		panic(err)
	}
	return f
}

// emit is the shader's per-refresh light for one channel (slot units: 1 =
// full slot for a whole refresh). history: current, previous, two ago.
func emit(h History, msc uint64, y, t float64) float64 {
	ph := clock.Phase(msc, fphR)
	if t > 0 {
		return EmitPhosphor(h, ph, y, fph, gainDef, t)[0]
	}
	return Emit(h, ph, y, fph, gainDef)[0]
}

func grey(v float64) RGB { return RGB{v, v, v} }

func cycleOf(msc uint64) int {
	c, _ := clock.Cycle(msc, fphR)
	return int(c)
}

// ---------------------------------------------------------------- probe 1

// For a row y, the light each refresh n receives from the field shown in
// tube cycle j alone (others black). Linear in the field while no cap is
// hit, so it attributes light to fields exactly for dark and mid values.
func fieldLight(j, n int, v, y, t float64) float64 {
	k := cycleOf(uint64(n))
	var h History
	for age := 0; age < 3; age++ {
		if k-age == j {
			h[age] = grey(v)
		}
	}
	return emit(h, uint64(n), y, t)
}

func TestProbe1Timing(t *testing.T) {
	const rows = 2160
	const N = 40 // 16 tube cycles; fields 2..13 are fully inside
	out := probeOut("probe1_rows.csv")
	if out != nil {
		defer out.Close()
		fmt.Fprintln(out, "decay,value,row,refresh,light_slot_refresh")
	}
	fmt.Printf("\nPROBE 1: timing and energy per row, fph 5/2, panel %.3f Hz, tube %.4f Hz, gain 1\n", panelHz, panelHz/fph)
	fmt.Printf("%-6s %-6s | %-34s | %-30s | %-30s\n", "decay", "value", "per-field total / ideal (min..max)", "centroid - raster time (ms)", "band speed fit residual (ms)")
	for _, tc := range []float64{tau, 0} {
		for _, v := range []float64{0.02, 0.18, 0.5} { // below the cap; 1.0 handled below
			e := PhotonBudget(v, fph, gainDef)
			minR, maxR := math.Inf(1), math.Inf(-1)
			minC, maxC := math.Inf(1), math.Inf(-1)
			var resid float64
			for row := 0; row < rows; row++ {
				y := (float64(row) + .5) / rows
				for j := 2; j < 14; j++ {
					tot, mom := 0.0, 0.0
					for n := 0; n < N; n++ {
						l := fieldLight(j, n, v, y, tc)
						tot += l
						// light in refresh n is held over [n, n+1]: centre n+.5
						mom += l * (float64(n) + .5)
						if out != nil && j == 4 && row%54 == 27 {
							fmt.Fprintf(out, "%g,%g,%d,%d,%.9g\n", tc, v, row, n, l)
						}
					}
					minR, maxR = math.Min(minR, tot/e), math.Max(maxR, tot/e)
					// ideal raster flash for field j at row y starts at
					// (j+1+y)*fph refreshes (one tube cycle of history latency);
					// its ideal light centroid is start + centre of the flash shape.
					start := (float64(j) + 1 + y) * fph
					var shapeC float64
					if tc > 0 {
						if e >= tc {
							// hold e-tau, then exp tail of energy tau
							hold := e - tc
							shapeC = (hold*hold/2 + tc*(hold+tc)) / e
						} else {
							shapeC = tc
						}
					} else {
						shapeC = e / 2
					}
					d := (mom/tot - (start + shapeC)) * P * 1e3
					minC, maxC = math.Min(minC, d), math.Max(maxC, d)
					resid = math.Max(resid, math.Abs(d))
				}
			}
			fmt.Printf("%-6g %-6g | %.6f .. %.6f                 | %+.3f .. %+.3f                 | max |dev| %.3f\n", tc, v, minR, maxR, minC, maxC, resid)
		}
	}
	// Bright and full-white with every field equal (cap may act): total
	// over 5 refreshes (2 tube cycles) per row, against 2e.
	fmt.Printf("\nPROBE 1b: flat field, all fields equal, light over 5 refreshes (2 tube cycles) / ideal, all 2160 rows\n")
	for _, tc := range []float64{tau, 0} {
		for _, v := range []float64{0.02, 0.18, 0.5, 0.8, 1.0} {
			e := PhotonBudget(v, fph, gainDef)
			h := History{grey(v), grey(v), grey(v)}
			lo, hi, mean := math.Inf(1), math.Inf(-1), 0.0
			var refLo, refHi = math.Inf(1), math.Inf(-1) // per-refresh light range, any row
			for row := 0; row < rows; row++ {
				y := (float64(row) + .5) / rows
				s := 0.0
				for n := uint64(0); n < 5; n++ {
					l := emit(h, n, y, tc)
					s += l
					refLo, refHi = math.Min(refLo, l), math.Max(refHi, l)
				}
				r := s / (2 * e)
				lo, hi, mean = math.Min(lo, r), math.Max(hi, r), mean+r/rows
			}
			fmt.Printf("decay %-5g v %-4g: mean %.5f  worst row %.5f .. %.5f   per-refresh light %.3f .. %.3f slot\n", tc, v, mean, lo, hi, refLo, refHi)
		}
	}
}

// ---------------------------------------------------------------- probe 3

// Persistence of one stationary pixel per flash: how the light of one
// field's flash is spread over panel refreshes, averaged over rows.
func TestProbe3Persistence(t *testing.T) {
	fmt.Printf("\nPROBE 3: persistence of one flash (one field), gain 1, fph 5/2. 'nominal' = the shader's ideal flash\n")
	fmt.Printf("shape in continuous time (10-90%% energy width); 'on panel' = what the panel shows: refreshes lit\n")
	fmt.Printf("(>1%% of the flash) and effective duration (sum L)^2/sum L^2 x 4.167 ms, min/mean/max over rows.\n")
	fmt.Printf("%-6s %-6s | %-12s | %-16s | %-26s\n", "decay", "value", "nominal ms", "refreshes lit", "effective ms min/mean/max")
	for _, tc := range []float64{tau, 0} {
		for _, v := range []float64{0.005, 0.02, 0.05, 0.18, 0.4, 0.7, 1.0} {
			e := PhotonBudget(v, fph, gainDef)
			nom := nominalWidth(e, tc) * P * 1e3
			minE, maxE, meanE := math.Inf(1), 0.0, 0.0
			minL, maxL := 99, 0
			const rows = 540
			for row := 0; row < rows; row++ {
				y := (float64(row) + .5) / rows
				var ls []float64
				for n := 0; n < 40; n++ {
					ls = append(ls, fieldLight(6, n, v, y, tc))
				}
				s, s2, lit := 0.0, 0.0, 0
				for _, l := range ls {
					s += l
					s2 += l * l
				}
				for _, l := range ls {
					if l > .01*s {
						lit++
					}
				}
				ef := s * s / s2 * P * 1e3
				minE, maxE, meanE = math.Min(minE, ef), math.Max(maxE, ef), meanE+ef/rows
				minL, maxL = min(minL, lit), max(maxL, lit)
			}
			fmt.Printf("%-6g %-6g | %-12.2f | %d..%-14d | %.2f / %.2f / %.2f\n", tc, v, nom, minL, maxL, minE, meanE, maxE)
		}
	}
	fmt.Printf("(v is the linear tube-picture value before the grille; 1 = a white scanline centre.\n")
	fmt.Printf(" At fph 2.5 and v=1 the flash is the whole 10.42 ms tube cycle: four flashes of one\n")
	fmt.Printf(" film frame then touch, so a full-white pixel is lit for the whole 41.67 ms film frame.)\n")
}

// 10-90% cumulative-energy width (refreshes) of the shader's ideal shape.
func nominalWidth(e, tc float64) float64 {
	cum := func(t float64) float64 { // energy emitted by time t
		if tc <= 0 {
			return math.Min(math.Max(t, 0), e)
		}
		if e >= tc {
			hold := e - tc
			if t <= hold {
				return math.Max(t, 0)
			}
			return hold + tc*(1-math.Exp(-(t-hold)/tc))
		}
		return e * (1 - math.Exp(-math.Max(t, 0)/tc))
	}
	inv := func(f float64) float64 {
		lo, hi := 0.0, 100.0
		for i := 0; i < 200; i++ {
			m := (lo + hi) / 2
			if cum(m) < f*e {
				lo = m
			} else {
				hi = m
			}
		}
		return lo
	}
	return inv(.9) - inv(.1)
}

// Colour: per-channel flash length for saturated colours, with and without
// flash_balance, as the time between channels' light centroids.
func TestProbe3Colour(t *testing.T) {
	fmt.Printf("\nPROBE 3c: colour timing, decay .25, gain 1, row at mid-height. Light-weighted time centre of each\n")
	fmt.Printf("channel's flash relative to red, ms; and effective duration per channel, ms.\n")
	for _, c := range []RGB{{1, .5, .1}, {1, .2, 0}, {.2, .8, .05}, {.3, .3, .9}} {
		for _, bal := range []float64{0, 1} {
			var cen, dur [3]float64
			y := .5 + .25/2160
			for ch := 0; ch < 3; ch++ {
				s, s2, m := 0.0, 0.0, 0.0
				for n := 0; n < 40; n++ {
					k := cycleOf(uint64(n))
					var h History
					for age := 0; age < 3; age++ {
						if k-age == 6 {
							h[age] = c
						}
					}
					l := EmitBalanced(h, clock.Phase(uint64(n), fphR), y, fph, gainDef, 0, 0, tau, bal)[ch]
					s += l
					s2 += l * l
					m += l * (float64(n) + .5)
				}
				if s > 0 {
					cen[ch] = m / s
					dur[ch] = s * s / s2 * P * 1e3
				}
			}
			fmt.Printf("colour %v balance %g: centre G-R %+.2f ms, B-R %+.2f ms; duration R %.2f G %.2f B %.2f ms\n",
				c, bal, (cen[1]-cen[0])*P*1e3, (cen[2]-cen[0])*P*1e3, dur[0], dur[1], dur[2])
		}
	}
}

// ---------------------------------------------------------------- probe 2

// A model gives the light emitted at panel position x (px) during
// [t0, t1] (s), integrated, for a scene whose film frame f has content
// src(x - X_f). For panel models it is piecewise constant per refresh;
// for continuous CRTs it is a sum of exponential flashes.

type scene struct {
	v     float64 // pan speed, panel px/s
	level float64 // linear value of the bright side / bar
	bar   float64 // 0: step edge (bright left of edge); >0: bar width px
	fps   float64
}

func (s scene) src(x float64, frame int) float64 {
	X := s.v * float64(frame) / s.fps
	d := x - X
	if s.bar > 0 {
		if d >= 0 && d < s.bar {
			return s.level
		}
		return 0
	}
	if d < 0 {
		return s.level
	}
	return 0
}

// retina computes R(u) = ∫ E(u + v t, t) dt over one full film frame
// period in steady state (the pattern repeats each film frame in eye
// coordinates), normalised so that a static scene gives R = level.
// light(x, t) is the instantaneous emission (slot units / mean = level).
type model struct {
	name  string
	light func(s scene, x, t float64) float64
}

func retina(m model, s scene, us []float64, tStart float64) []float64 {
	// Two film frames: the 3:2 cadence repeats every two frames.
	period := 2 / s.fps
	const steps = 2000
	dt := period / steps
	R := make([]float64, len(us))
	var wg sync.WaitGroup
	chunk := (len(us) + 31) / 32
	for c0 := 0; c0 < len(us); c0 += chunk {
		wg.Add(1)
		go func(lo, hi int) {
			defer wg.Done()
			for k := lo; k < hi; k++ {
				acc := 0.0
				for i := 0; i < steps; i++ {
					tt := tStart + (float64(i)+.5)*dt
					acc += m.light(s, us[k]+s.v*tt, tt)
				}
				R[k] = acc * dt / period
			}
		}(c0, min(c0+chunk, len(us)))
	}
	wg.Wait()
	return R
}

// Our beam at panel row y. Film frame f covers tube fields 4f..4f+3 and
// panel refreshes 10f..10f+9 (24 fps on a 240 Hz panel at fph 5/2).
func ourModel(name string, y, tc, gain float64) model {
	return model{name, func(s scene, x, t float64) float64 {
		n := int(math.Floor(t / P))
		k := cycleOf(uint64(n))
		var h History
		for age := 0; age < 3; age++ {
			j := k - age
			h[age] = grey(s.src(x, int(math.Floor(float64(j)/4))))
		}
		ph := clock.Phase(uint64(n), fphR)
		var l float64
		if tc > 0 {
			l = EmitPhosphor(h, ph, y, fph, gain, tc)[0]
		} else {
			l = Emit(h, ph, y, fph, gain)[0]
		}
		return l / gain // slot units; mean over a cycle = level
	}}
}

// Sample-and-hold at the film rate: each film frame held for its 41.67 ms.
var holdModel = model{"24 fps sample-and-hold", func(s scene, x, t float64) float64 {
	return s.src(x, int(math.Floor(t*s.fps)))
}}

// Idealised CRT: field rate hz, row y lit at (j + y)/hz (no blanking),
// exponential phosphor with time constant tc seconds; intensity ∝ value,
// energy per field = value/hz so the mean is the value. fieldFrame maps a
// field to its film frame. quant > 0 averages the emission over panel
// refreshes of that length (what the best rolling sim on the panel could do).
func crtModel(name string, hz, y, tc float64, fieldFrame func(j int) int, quant float64) model {
	inst := func(s scene, x, t float64) float64 {
		j0 := int(math.Floor(t*hz - y))
		sum := 0.0
		for j := j0; j > j0-6; j-- {
			t0 := (float64(j) + y) / hz
			if t < t0 {
				continue
			}
			sum += s.src(x, fieldFrame(j)) / hz / tc * math.Exp(-(t-t0)/tc)
		}
		return sum
	}
	if quant <= 0 {
		return model{name, inst}
	}
	return model{name, func(s scene, x, t float64) float64 {
		n := math.Floor(t / quant)
		// exact average of the exponential flashes over [n q, (n+1) q]
		a, b := n*quant, (n+1)*quant
		j0 := int(math.Floor(b*hz - y))
		sum := 0.0
		for j := j0; j > j0-8; j-- {
			t0 := (float64(j) + y) / hz
			lo := math.Max(a, t0)
			if b <= lo {
				continue
			}
			sum += s.src(x, fieldFrame(j)) / hz * (math.Exp(-(lo-t0)/tc) - math.Exp(-(b-t0)/tc))
		}
		return sum / quant
	}}
}

type lobe struct{ centre, energy, width float64 }

func measureEdge(us, R []float64, level float64) float64 {
	// R falls from level (left) to 0 (right) in eye coordinates; for a
	// rightward pan the eye leads, so search the 90% and 10% crossings.
	var x90, x10 float64 = math.NaN(), math.NaN()
	for i := len(us) - 1; i >= 0; i-- {
		if math.IsNaN(x10) && R[i] >= .1*level {
			x10 = us[i]
		}
		if math.IsNaN(x90) && R[i] >= .9*level {
			x90 = us[i]
		}
	}
	return math.Abs(x10 - x90)
}

func measureBar(us, R []float64, du float64) ([]lobe, float64) {
	mx := 0.0
	tot := 0.0
	for _, r := range R {
		mx = math.Max(mx, r)
		tot += r * du
	}
	var ls []lobe
	in := false
	var cur lobe
	var m float64
	for i, r := range R {
		if r > .05*mx {
			if !in {
				in, cur, m = true, lobe{}, 0
				cur.width = 0
			}
			cur.energy += r * du
			m += r * du * us[i]
			cur.width += du
		} else if in {
			in = false
			cur.centre = m / cur.energy
			ls = append(ls, cur)
		}
	}
	if in {
		cur.centre = m / cur.energy
		ls = append(ls, cur)
	}
	best := 0.0
	for i := range ls {
		ls[i].energy /= tot
		best = math.Max(best, ls[i].energy)
	}
	return ls, 1 - best
}

func TestProbe2Pursuit(t *testing.T) {
	quad := func(j int) int { return int(math.Floor(float64(j) / 4)) } // 96 Hz, 4 flashes / frame
	pull32 := func(j int) int { // 60 Hz: frames take 2,3,2,3 fields (frame f starts at field floor(5f/2))
		return int(math.Floor((2*float64(j) + 1) / 5))
	}
	pal := func(j int) int { return int(math.Floor(float64(j) / 2)) } // 50 Hz, 25 fps sped up, 2 fields/frame
	csv := probeOut(fmt.Sprintf("probe2_retina_%s_%s.csv", os.Getenv("PROBE_SPEED"), os.Getenv("PROBE_LEVEL")))
	if csv != nil {
		defer csv.Close()
		fmt.Fprintln(csv, "speed_px_s,level,kind,model,row,u_px,R")
	}
	fmt.Printf("\nPROBE 2: eye tracking a pan. Retinal image integrated over one film frame (steady state).\n")
	fmt.Printf("edge: 10-90%% width of a tracked step edge in ms of eye travel (px / speed): the whole spread,\n")
	fmt.Printf("  repeated images included. bar: a 0.25 px bright line; its retinal image split into lobes (contiguous\n")
	fmt.Printf("  runs above 5%% of the peak). Each lobe: energy share, time position (ms, first lobe = 0) and\n")
	fmt.Printf("  its own blur (lobe extent minus the bar, in ms). rms = rms duration of the whole line image, ms.\n")
	rowsY := []float64{.1, .3, .5, .7, .9}
	speeds, levels := []float64{480, 1920}, []float64{.05, .18, .7, 1}
	// PROBE_SPEED / PROBE_LEVEL pick one case, to keep each run short.
	if e := os.Getenv("PROBE_SPEED"); e != "" {
		var x float64
		fmt.Sscan(e, &x)
		speeds = []float64{x}
	}
	if e := os.Getenv("PROBE_LEVEL"); e != "" {
		var x float64
		fmt.Sscan(e, &x)
		levels = []float64{x}
	}
	for _, v := range speeds {
		for _, level := range levels {
			fmt.Printf("\n== speed %.0f px/s (%.1f px per panel refresh, %.0f px per film frame), level %.2f\n", v, v*P, v/24, level)
			type mk struct {
				m   model
				fps float64
			}
			for _, y := range rowsY {
				ms := []mk{
					{ourModel("(a) ours, decay .25", y, tau, gainDef), 24},
					{ourModel("(b) ours, decay 0", y, 0, gainDef), 24},
					{ourModel("(a') ours, decay .25, gain .7", y, tau, .7), 24},
					{crtModel("(c) CRT 96 Hz, tau .5 ms", 96, y, .5e-3, quad, 0), 24},
					{crtModel("(c') CRT 96 Hz, tau .5 ms, on 240 Hz panel", 96, y, .5e-3, quad, P), 24},
					{crtModel("(c'') CRT 96 Hz, tau 2 ms", 96, y, 2e-3, quad, 0), 24},
					{holdModel, 24},
					{crtModel("(e) NTSC CRT 60 Hz 3:2, tau .5 ms", 60, y, .5e-3, pull32, 0), 24},
					{crtModel("(f) PAL CRT 50 Hz 2:2, tau .5 ms", 50, y, .5e-3, pal, 0), 25},
				}
				if y != .5 {
					// all rows for ours; the other models' shapes do not depend on the row
					ms = ms[:3]
				}
				for _, mm := range ms {
					s := scene{v: v, level: level, fps: mm.fps}
					du := .05
					var us []float64
					span := v/mm.fps*1.6 + 20
					for u := -span; u <= span; u += du {
						us = append(us, u)
					}
					t0 := 10.0 / mm.fps // steady state, film frame 10
					// eye position at t: v t; content of frame f at v f/fps.
					R := retina(mm.m, s, us, t0)
					w := measureEdge(us, R, level)
					sb := s
					sb.bar = .25
					Rb := retina(mm.m, sb, us, t0)
					ls, ghost := measureBar(us, Rb, du)
					sort.Slice(ls, func(i, j int) bool { return ls[i].centre < ls[j].centre })
					var parts []string
					// Fragments under 2% (faint decay tails cut by the 5% threshold)
					// are not listed; their energy is reported as "faint".
					var big []lobe
					faint := 0.0
					for _, l := range ls {
						if l.energy >= .02 {
							big = append(big, l)
						} else {
							faint += l.energy
						}
					}
					ls = big
					// eye coordinate u = -v t: later light lands further left.
					for i := len(ls) - 1; i >= 0; i-- {
						l := ls[i]
						parts = append(parts, fmt.Sprintf("%.0f%% %.1fms w%.1f", 100*l.energy, (ls[len(ls)-1].centre-l.centre)/v*1e3, math.Max(0, l.width-sb.bar)/v*1e3))
					}
					sum, m1, m2 := 0.0, 0.0, 0.0
					for k, r := range Rb {
						sum += r
						m1 += r * us[k]
						m2 += r * us[k] * us[k]
					}
					rms := math.Sqrt(math.Max(0, m2/sum-(m1/sum)*(m1/sum))) / v * 1e3
					_ = ghost
					fmt.Printf("y=%.1f %-42s edge %5.1f ms | rms %4.1f ms | %d lobes: %s | faint %.0f%%\n",
						y, mm.m.name, w/v*1e3, rms, len(ls), strings.Join(parts, " | "), 100*faint)
					if csv != nil && (y == .5) {
						for i := 0; i < len(us); i += 4 {
							fmt.Fprintf(csv, "%g,%g,edge,%q,%g,%.2f,%.6g\n", v, level, mm.m.name, y, us[i], R[i])
							fmt.Fprintf(csv, "%g,%g,bar,%q,%g,%.2f,%.6g\n", v, level, mm.m.name, y, us[i], Rb[i])
						}
					}
				}
			}
		}
	}
}

// Skew: for a vertical edge in a horizontal pan, where the tracked edge
// lands on the retina, per row (light-weighted centre of the bar image).
func TestProbe2Skew(t *testing.T) {
	fmt.Printf("\nPROBE 2s: scan skew of a tracked vertical bar (1920 px/s, level .18): retinal centre per row, px\n")
	quad := func(j int) int { return int(math.Floor(float64(j) / 4)) }
	for _, mk := range []func(y float64) model{
		func(y float64) model { return ourModel("ours, decay .25", y, tau, gainDef) },
		func(y float64) model { return crtModel("CRT 96 Hz, tau .5 ms", 96, y, .5e-3, quad, 0) },
	} {
		var line []string
		var first float64
		for i, y := range []float64{.05, .25, .5, .75, .95} {
			m := mk(y)
			s := scene{v: 1920, level: .18, bar: 2, fps: 24}
			var us []float64
			for u := -150.0; u <= 150; u += .1 {
				us = append(us, u)
			}
			R := retina(m, s, us, 10.0/24)
			sum, mom := 0.0, 0.0
			for k, r := range R {
				sum += r
				mom += r * us[k]
			}
			c := mom / sum
			if i == 0 {
				first = c
			}
			line = append(line, fmt.Sprintf("y=%.2f %+.1f", y, c-first))
			if y == .95 {
				fmt.Printf("%-22s %s  (ideal raster skew over .9 of height: %.1f px)\n", m.name, strings.Join(line, "  "), -1920*.9/96)
			}
		}
	}
}
