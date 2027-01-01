package look

import "math"

// Damper wires (damper_wires): a Trinitron aperture grille is a sheet of
// vertical wires under tension, steadied by thin horizontal damper wires,
// two at about 1/3 and 2/3 of the picture height on tubes of ~25" and up,
// one in the middle on smaller ones. Each shadows a thin band of the grille:
// a faint dark line on bright flat areas, nothing on black (it is part of
// the mask, so it only scales emitted light). beam.glsl damper() is the
// shader; DamperFactor is its CPU mirror.

// DamperSigma is the wire's shadow profile on the panel: a Gaussian of
// sigma 0.5 panel px (FWHM 1.18 px, ~0.18 mm on the 27" 4K panel). A real
// wire is ~0.03-0.05 mm, and its shadow (beam penumbra, phosphor grain)
// ~0.05-0.08 mm on a picture ~370-410 mm tall (a 27-32" WEGA): ~0.3-0.45
// panel px of full block at 2160 rows. Nothing thinner than ~1 px can be
// drawn without aliasing, so the line is drawn ~1.2 px wide and its
// strength set so the light it removes matches (see DamperStrength).
const DamperSigma = 0.5

// DamperStrength is damper_strength's default: 0.3 of the light blocked at
// the wire's centre removes 0.3 x sigma x sqrt(2 pi) = 0.38 panel px of
// full light per column, the middle of the physical 0.3-0.45 px estimate
// (DamperSigma). A row the wire crosses at its centre loses ~26 %.
const DamperStrength = 0.3

// DamperNone is the shader's "no wire" row (far off any panel).
const DamperNone = -1e4

// DamperRows returns the wires' centre rows (panel px, continuous: row y
// spans [y, y+1)) for a tube face spanning rows [top, top+height): the
// middle for one wire, 1/3 and 2/3 for two, DamperNone for unused ones.
// The tube face is the tube's visible picture area (the 4:3 or 16:9 DVD
// tube), not the panel and not the letterboxed picture inside it.
func DamperRows(wires int, top, height float64) [2]float64 {
	rows := [2]float64{DamperNone, DamperNone}
	if height <= 0 {
		return rows
	}
	switch wires {
	case 1:
		rows[0] = top + height/2
	case 2:
		rows[0], rows[1] = top+height/3, top+2*height/3
	}
	return rows
}

// damperRow is the share of a wire's Gaussian (centre c, sigma s) that
// falls on panel row y, [y, y+1).
func damperRow(y int, c, s float64) float64 {
	d := float64(y) - c
	if math.Abs(d+.5) > 4*s+1 {
		return 0
	}
	z := math.Sqrt2 * s
	return .5 * (math.Erf((d+1)/z) - math.Erf(d/z))
}

// DamperFactor is the light row y keeps under the wires at rows (centre
// strength k, width DamperSigma): 1 - k x sigma x sqrt(2 pi) x the share
// of each wire's profile on the row. It is in [1-k, 1] and 1 away from the
// wires.
func DamperFactor(y int, rows [2]float64, k float64) float64 {
	m := damperRow(y, rows[0], DamperSigma) + damperRow(y, rows[1], DamperSigma)
	return 1 - k*DamperSigma*math.Sqrt(2*math.Pi)*m
}
