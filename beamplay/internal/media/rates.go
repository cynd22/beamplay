package media

import (
	"math"
	"sort"
	"time"
)

// IdentifyRates measures PTS intervals rather than trusting a rounded/bogus
// container header (§4.10). Decode-order packet PTS are sorted for B frames.
// The header helps distinguish NTSC from integer rates in a mixed-rate set,
// where each individual millisecond interval lacks enough precision to do so.
func IdentifyRates(timestamps []int64, tb, header Rate) (observed Rate, set []Rate, variable bool) {
	if len(timestamps) < 5 || tb.Num <= 0 || tb.Den <= 0 {
		return Rate{}, nil, false
	}
	pts := append([]int64(nil), timestamps...)
	sort.Slice(pts, func(i, j int) bool { return pts[i] < pts[j] })
	unique := pts[:0]
	for _, p := range pts {
		if len(unique) == 0 || p != unique[len(unique)-1] {
			unique = append(unique, p)
		}
	}
	if len(unique) < 5 {
		return Rate{}, nil, false
	}
	delta := unique[len(unique)-1] - unique[0]
	if delta <= 0 {
		return Rate{}, nil, false
	}
	observed = rate(int64(len(unique)-1)*tb.Den, delta*tb.Num)
	standards := [...]int64{24, 25, 30, 48, 50, 60, 72, 90, 96, 100, 120, 144, 165, 240, 360}
	counts := make(map[int64]int)
	totalTicks := make(map[int64]int64)
	unknown := 0
	tick := tb.Float64() * float64(time.Second)
	for i := 1; i < len(unique); i++ {
		ns := float64(unique[i]-unique[i-1]) * tick
		best, distance := int64(0), math.Inf(1)
		for _, fps := range standards {
			expected := float64(time.Second) / float64(fps)
			d := math.Abs(ns - expected)
			if d <= math.Max(tick*1.1, expected*.03) && d < distance {
				best, distance = fps, d
			}
		}
		if best == 0 {
			unknown++
		} else {
			counts[best]++
			totalTicks[best] += unique[i] - unique[i-1]
		}
	}
	intervals := len(unique) - 1
	for _, fps := range standards {
		// A single timestamp anomaly does not invent a second content rate.
		if counts[fps] >= 3 && float64(counts[fps])/float64(intervals) > .005 {
			family := Rate{fps, 1}
			if header.Den == 1001 && (fps == 24 || fps == 30 || fps == 48 || fps == 60 || fps == 120 || fps == 240) {
				family = Rate{fps * 1000, 1001}
			}
			set = append(set, family)
		}
	}
	variable = len(set) > 1 || float64(unknown)/float64(intervals) > .1
	if !variable {
		// Isolated timestamp gaps or damaged packets must not lower a CFR rate.
		// Measure the dominant interval family, preserving the raw PTS for actual
		// frame selection and leaving serious irregularity classified as VFR.
		if len(set) == 1 {
			family := int64(math.Round(set[0].Float64()))
			if ticks := totalTicks[family]; ticks > 0 {
				observed = rate(int64(counts[family])*tb.Den, ticks*tb.Num)
			}
		}
		set = []Rate{SnapRate(observed)}
	}
	return observed, set, variable
}
