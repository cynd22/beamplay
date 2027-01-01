package gpu

/*
#include <stdlib.h>
*/
import "C"

import (
	"beamplay/internal/crt"
	"beamplay/shaders"
)

var (
	glassHaloHeader = C.CString(shaders.GlassHaloHeader())
	bodyGlassHalo   = C.CString("color=look_glass_halo(ivec2(gl_FragCoord.xy));")
)

func (d *Device) glassHalation(halo, source, scratch, near *Texture, g Glass, scale float64) error {
	k := g.HalationGlass
	if err := d.blur2D(near, scratch, source, k.Sigma[0], 1); err != nil {
		return err
	}
	target, wide := halo, scratch
	if g.HalationSpill {
		target, wide = scratch, halo
	}
	if err := d.blur2D(wide, target, source, k.Sigma[1], 1); err != nil {
		return err
	}
	var q [32]float32
	for i, slot := range [3]int{crt.GlassHaloRadius0, crt.GlassHaloRadius1, crt.GlassHaloRadius2} {
		copy(q[slot:slot+4], k.Radius[4*i:4*i+4])
	}
	for i, slot := range [3]int{crt.GlassHaloWeight0, crt.GlassHaloWeight1, crt.GlassHaloWeight2} {
		copy(q[slot:slot+4], k.Weight[4*i:4*i+4])
	}
	q[crt.GlassHaloScale] = float32(scale)
	if err := d.lookPass(target, 0, 0, target.Width, target.Height, near, wide, lookLinearBoth, q, glassHaloHeader, bodyGlassHalo); err != nil {
		return err
	}
	if g.HalationSpill {
		return d.LookSpill(halo, target, source, scale)
	}
	return nil
}
