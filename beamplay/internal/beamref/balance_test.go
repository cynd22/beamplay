package beamref

import (
	"beamplay/internal/clock"
	"math"
	"math/rand"
	"testing"
)

// balanceShapes are the flash shapes the balance has to work with: upstream's
// pulse, soften, min flash, both, and two decays.
var balanceShapes = []struct{ w, minFlash, tau float64 }{{0, 0, 0}, {.4, 0, 0}, {0, 1.5, 0}, {1, .5, 0}, {0, 0, .1}, {0, 0, .25}, {0, 0, .5}}

func sameBits(a, b RGB) bool {
	for ch := range a {
		if math.Float64bits(a[ch]) != math.Float64bits(b[ch]) {
			return false
		}
	}
	return true
}

func randomField(r *rand.Rand) RGB {
	var c RGB
	for ch := range c {
		switch v := r.Float64(); {
		case v < .1:
			c[ch] = 0
		case v > .9:
			c[ch] = 1 + v // saturates the budget
		default:
			c[ch] = r.Float64()
		}
	}
	return c
}

// flash_balance = 0 is today's beam, bit for bit, in every shape.
func TestBalanceOffIsBitIdentical(t *testing.T) {
	r := rand.New(rand.NewSource(154))
	for i := 0; i < 20000; i++ {
		h := History{randomField(r), randomField(r), randomField(r)}
		fph, gain, phase, tube := 2+3*r.Float64(), .5+.5*r.Float64(), r.Float64(), r.Float64()
		s := balanceShapes[i%len(balanceShapes)]
		want := EmitShaped(h, phase, tube, fph, gain, s.w, s.minFlash)
		if s.tau > 0 {
			want = EmitPhosphor(h, phase, tube, fph, gain, s.tau)
		}
		if got := EmitBalanced(h, phase, tube, fph, gain, s.w, s.minFlash, s.tau, 0); !sameBits(got, want) {
			t.Fatalf("%+v fph %g: off %v, today %v", s, fph, got, want)
		}
	}
}

// A grey pixel has nothing to balance: any setting leaves it bit-identical,
// with three different greys in the history.
func TestBalanceLeavesGreyBitIdentical(t *testing.T) {
	r := rand.New(rand.NewSource(155))
	for i := 0; i < 20000; i++ {
		var h History
		for age := range h {
			v := 1.3 * r.Float64()
			h[age] = RGB{v, v, v}
		}
		fph, gain, phase, tube := 2+3*r.Float64(), .5+.5*r.Float64(), r.Float64(), r.Float64()
		s := balanceShapes[i%len(balanceShapes)]
		off := EmitBalanced(h, phase, tube, fph, gain, s.w, s.minFlash, s.tau, 0)
		for _, k := range []float64{.3, 1} {
			if on := EmitBalanced(h, phase, tube, fph, gain, s.w, s.minFlash, s.tau, k); !sameBits(on, off) {
				t.Fatalf("%+v balance %g grey %v: %v, off %v", s, k, h, on, off)
			}
		}
	}
}

// sequence plays fields one per CRT cycle (black before and after) and
// returns each channel's total light and the largest single-refresh level.
func sequence(fields []RGB, ratio clock.Rational, tube, gain, w, minFlash, tau, balance float64) (sum RGB, peak float64) {
	// With whole fph the field of cycle n lights the refreshes of cycle n+1.
	for msc := uint64(0); msc < ratio.Num*uint64(len(fields)+6); msc++ {
		cycle, _ := clock.Cycle(msc, ratio)
		var h History
		for age := uint64(0); age < 3; age++ {
			if j := int(cycle) - int(age) - 1; j >= 0 && j < len(fields) {
				h[age] = fields[j]
			}
		}
		e := EmitBalanced(h, clock.Phase(msc, ratio), tube, ratio.Float64(), gain, w, minFlash, tau, balance)
		for ch := range sum {
			sum[ch] += e[ch]
			peak = math.Max(peak, e[ch])
			if e[ch] < 0 {
				peak = math.Inf(1)
			}
		}
	}
	return sum, peak
}

// Every channel keeps its energy through a run of different fields
// (saturated colours included), and no refresh exceeds one slot. Without
// decay or soften the sum is exact. With them it is held to what the
// unbalanced beam is held to: never more than the budget, and equal to it
// (decay: within the truncated tail, phosphor_test.go) while no field's
// brightest flash can run past its cycle (a decay tail meeting the next
// flash; a soften ramp past the third cycle of the history).
func TestBalanceConservesEnergyAcrossDistinctFields(t *testing.T) {
	r := rand.New(rand.NewSource(156))
	decayChecks := 0
	for _, ratio := range []clock.Rational{clock.New(2, 1), clock.New(2001, 1000), clock.New(5, 2), clock.New(12, 5), clock.New(10, 3), clock.New(4, 1)} {
		fph := ratio.Float64()
		for _, s := range balanceShapes {
			for _, k := range []float64{.5, 1} {
				for i := 0; i < 12; i++ {
					fields := []RGB{randomField(r), randomField(r), randomField(r), randomField(r), {1, .45, 0}, {0, 2, .2}}
					// Also exercise the exact-energy check with decay: the
					// saturated fields otherwise always make clear false.
					if i%2 == 0 {
						for j := range fields {
							for ch := range fields[j] {
								fields[j][ch] *= .1
							}
						}
					}
					gain, tube := .6+.4*r.Float64(), r.Float64()
					var want, tailBound RGB
					clear := true
					for _, f := range fields {
						maxE := 0.0
						for ch := range f {
							maxE = math.Max(maxE, PhotonBudget(f[ch], fph, gain))
						}
						for ch := range f {
							e := PhotonBudget(f[ch], fph, gain)
							want[ch] += e
							if s.tau > 0 {
								// At least one cycle of a flash survives in
								// history. Bound all energy past that point.
								shaped := e + k*(maxE-e)
								if shaped >= s.tau {
									tailBound[ch] += e / shaped * s.tau * math.Exp(-(fph-shaped+s.tau)/s.tau)
								} else {
									tailBound[ch] += e * math.Exp(-fph/s.tau)
								}
							}
							clear = clear && e <= fph-4*s.tau-s.w/2
						}
					}
					sum, peak := sequence(fields, ratio, tube, gain, s.w, s.minFlash, s.tau, k)
					if clear && s.tau > 0 {
						decayChecks++
					}
					if peak > 1+1e-9 {
						t.Fatalf("fph %s %+v balance %g: refresh level %g outside one slot", ratio, s, k, peak)
					}
					for ch := range sum {
						tol := 1e-9
						if s.tau > 0 {
							tol += tailBound[ch]
						}
						if sum[ch] > want[ch]+1e-9 || (clear && math.Abs(sum[ch]-want[ch]) > tol) {
							t.Fatalf("fph %s %+v balance %g ch %d: light %.12g want %.12g", ratio, s, k, ch, sum[ch], want[ch])
						}
					}
				}
			}
		}
	}
	if decayChecks == 0 {
		t.Fatal("no decay energy comparisons")
	}
	t.Logf("%d decay sequences checked against the exponential tail bound", decayChecks)
}

// Fully balanced, one field gives channel c at most e_c/e_max of a slot in
// any refresh (the brightest channel's profile, scaled), and exactly the
// brightest channel's light times that share.
func TestBalancePeakIsTheChannelsShare(t *testing.T) {
	colour := RGB{.8, .4, .1}
	for _, ratio := range []clock.Rational{clock.New(2, 1), clock.New(5, 2), clock.New(4, 1)} {
		for _, s := range balanceShapes {
			for _, tube := range []float64{.003, .31, .5, .77, .999} {
				for msc := uint64(0); msc < ratio.Num*4; msc++ {
					cycle, _ := clock.Cycle(msc, ratio)
					var h History
					if cycle >= 1 && cycle <= 3 {
						h[cycle-1] = colour
					}
					e := EmitBalanced(h, clock.Phase(msc, ratio), tube, ratio.Float64(), 1, s.w, s.minFlash, s.tau, 1)
					for ch := 1; ch < 3; ch++ {
						if share := colour[ch] / colour[0]; math.Abs(e[ch]-share*e[0]) > 1e-12 || e[ch] > share+1e-12 {
							t.Fatalf("fph %s %+v tube %g ch %d: %g, brightest %g, share %g", ratio, s, tube, ch, e[ch], e[0], share)
						}
					}
				}
			}
		}
	}
}

// With decay, the one-slot cap can cut a tail that lands on the next flash
// (reviews/2026-11-12-phosphor-decay.md 2b). Balanced, a channel of a
// steady colour never loses a larger fraction than the brightest channel
// loses today.
func TestBalanceDecayLossBoundedByBrightestChannel(t *testing.T) {
	worst := 0.0
	for _, ratio := range []clock.Rational{clock.New(2, 1), clock.New(5, 2), clock.New(10, 3)} {
		fph := ratio.Float64()
		for _, tau := range []float64{.25, .5} {
			for _, c := range []RGB{{1, .9, .2}, {1, .5, 0}, {.95, .95, .6}, {2, 1, .97}, {.7, .2, .1}} {
				h := History{c, c, c}
				for y := 0.0005; y < 1; y += 0.0171 {
					var off, on RGB
					for m := uint64(0); m < ratio.Num; m++ {
						a := EmitPhosphor(h, clock.Phase(m, ratio), y, fph, 1, tau)
						b := EmitBalanced(h, clock.Phase(m, ratio), y, fph, 1, 0, 0, tau, 1)
						for ch := range off {
							off[ch] += a[ch]
							on[ch] += b[ch]
						}
					}
					lossMax := 1 - off[0]/(PhotonBudget(c[0], fph, 1)*float64(ratio.Den))
					for ch := range on {
						if c[ch] <= 0 {
							continue
						}
						loss := 1 - on[ch]/(PhotonBudget(c[ch], fph, 1)*float64(ratio.Den))
						worst = math.Max(worst, loss)
						if loss > lossMax+1e-12 {
							t.Fatalf("fph %s tau %g %v row %.3f ch %d: balanced loses %.4f, brightest channel today %.4f", ratio, tau, c, y, ch, loss, lossMax)
						}
					}
				}
			}
		}
	}
	t.Logf("largest balanced loss on any row: %.2f%%", 100*worst)
}

// Compare absolute losses with today's profile path through distinct fields,
// gains below one, partial balance, decay, soften and minimum flash.
func TestBalanceSequenceLossBoundedByUnbalancedProfiles(t *testing.T) {
	worst := 0.0
	for _, ratio := range []clock.Rational{clock.New(2, 1), clock.New(5, 2), clock.New(10, 3)} {
		fph := ratio.Float64()
		for _, shape := range []struct{ w, minFlash, tau float64 }{{0, 0, .25}, {0, 0, .5}, {.4, 0, 0}, {1, .5, 0}} {
			for _, gain := range []float64{.6, .85, 1} {
				for _, c := range []RGB{{1, .9, .2}, {1, .5, 0}, {.95, .95, .6}, {2, 1, .97}, {.7, .2, .1}} {
					for _, varying := range []bool{false, true} {
						fields := []RGB{c, c, c, c, c, c}
						if varying {
							for i, scale := range []float64{.2, .8, 1, .45, .95, .1} {
								for ch := range c {
									fields[i][ch] *= scale
								}
							}
						}
						for _, y := range []float64{.0005, .31, .77, .95, .9995} {
							off, _ := sequence(fields, ratio, y, gain, shape.w, shape.minFlash, shape.tau, 0)
							var want RGB
							for _, f := range fields {
								for ch := range f {
									e := PhotonBudget(f[ch], fph, gain)
									want[ch] += e
								}
							}
							for _, k := range []float64{.5, 1} {
								on, _ := sequence(fields, ratio, y, gain, shape.w, shape.minFlash, shape.tau, k)
								// Test the loss bound per channel using an unbalanced history
								// whose channel is raised to its balanced profile energy. Its
								// absolute loss bounds the scaled channel's loss from above.
								shaped := append([]RGB(nil), fields...)
								for i, f := range fields {
									maxE := 0.0
									for ch := range f {
										maxE = math.Max(maxE, PhotonBudget(f[ch], fph, gain))
									}
									for ch := range f {
										e := PhotonBudget(f[ch], fph, gain)
										shaped[i][ch] = (e + k*(maxE-e)) / (fph * gain)
									}
								}
								reference, _ := sequence(shaped, ratio, y, gain, shape.w, shape.minFlash, shape.tau, 0)
								var shapedBudget RGB
								for _, f := range shaped {
									for ch := range f {
										shapedBudget[ch] += PhotonBudget(f[ch], fph, gain)
									}
								}
								for ch := range on {
									if want[ch] == 0 {
										continue
									}
									// Each balanced flash scales its unbalanced shaped profile by
									// at most one. Neither truncation nor the cap can then lose more
									// absolute light than the unscaled profiles lose today.
									bound := shapedBudget[ch] - reference[ch]
									loss := want[ch] - on[ch]
									worst = math.Max(worst, loss/want[ch])
									if loss < -1e-10 || loss > bound+1e-10 {
										t.Fatalf("fph %s shape %+v gain %g colour %v varying %t row %g balance %g ch %d: loss %g, today's shaped-profile loss %g (off loss %g)", ratio, shape, gain, c, varying, y, k, ch, loss, bound, want[ch]-off[ch])
									}
								}
							}
						}
					}
				}
			}
		}
	}
	t.Logf("largest balanced loss on any row: %.2f%%", 100*worst)
}

// flashTiming plays one field and returns, per channel, when its light
// arrives: the mean time (centroid) and the end (the refresh by which 99%
// has been emitted), in refreshes after the first lit refresh of the pixel.
func flashTiming(colour RGB, ratio clock.Rational, tube, tau, balance float64) (centroid, end RGB) {
	var levels []RGB
	for msc := uint64(0); msc < ratio.Num*5; msc++ {
		cycle, _ := clock.Cycle(msc, ratio)
		var h History
		if cycle >= 1 && cycle <= 3 {
			h[cycle-1] = colour
		}
		e := EmitBalanced(h, clock.Phase(msc, ratio), tube, ratio.Float64(), 1, 0, 0, tau, balance)
		if len(levels) > 0 || e != (RGB{}) {
			levels = append(levels, e)
		}
	}
	for ch := range colour {
		total, moment := 0.0, 0.0
		for n, l := range levels {
			total += l[ch]
			moment += l[ch] * (float64(n) + .5)
		}
		centroid[ch] = moment / total
		run := 0.0
		for n, l := range levels {
			if run += l[ch]; run >= .99*total {
				end[ch] = float64(n + 1)
				break
			}
		}
	}
	return centroid, end
}

// The fringe in numbers: an orange's red flash arrives later and ends later
// than its green and blue ones; balanced, all three arrive together. One
// refresh is 4.17 ms at 240 Hz.
func TestBalanceRemovesChannelTimingSpread(t *testing.T) {
	colour := RGB{.8, .4, .1}
	for _, ratio := range []clock.Rational{clock.New(5, 2), clock.New(2, 1), clock.New(4, 1)} {
		for _, tau := range []float64{0, .25} {
			var spread, endSpread [3]float64 // balance 0, .5, 1
			rows := 0
			for y := 0.001; y < 1; y += 0.00917 {
				rows++
				for i, k := range []float64{0, .5, 1} {
					c, e := flashTiming(colour, ratio, y, tau, k)
					spread[i] += c[0] - math.Min(c[1], c[2])
					endSpread[i] += e[0] - math.Min(e[1], e[2])
					if k == 1 && (math.Abs(c[0]-c[1]) > 1e-9 || math.Abs(c[0]-c[2]) > 1e-9 || e[0] != e[1] || e[0] != e[2]) {
						t.Fatalf("fph %s tau %g row %.3f: balanced channels arrive apart: centroid %v end %v", ratio, tau, y, c, e)
					}
				}
			}
			for i := range spread {
				spread[i] /= float64(rows)
				endSpread[i] /= float64(rows)
			}
			t.Logf("fph %s decay %.2f, colour %v: red arrives after blue by (mean over rows, refreshes) off %.3f, half %.3f, on %.3f; red ends after blue by off %.2f, half %.2f, on %.2f",
				ratio, tau, colour, spread[0], spread[1], spread[2], endSpread[0], endSpread[1], endSpread[2])
			// Off: (e_r - e_b)/2 = 0.35 fph refreshes without decay, a little
			// less with it. Half way is in between.
			if spread[0] < .25*ratio.Float64() || !(spread[1] < .75*spread[0] && spread[1] > .25*spread[0]) || spread[2] > 1e-9 {
				t.Fatalf("fph %s tau %g: timing spread off %.3f half %.3f on %.3g", ratio, tau, spread[0], spread[1], spread[2])
			}
		}
	}
}
