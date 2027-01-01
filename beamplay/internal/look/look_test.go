package look

import (
	"math"
	"testing"
)

func TestMaskTransmissionMatchesDesignFigures(t *testing.T) {
	const s = .7
	if got := MaskTransmission(MaskMG, 3, s, 0, 0, nil); got != 1-s/2 {
		t.Fatal("mg", got)
	}
	stripe, cell := MaskGeometry(MaskRGB, 3, 0, 0)
	if stripe != 2 || 3*stripe != 6 {
		t.Fatalf("rgb auto stripe %d: triad must match mg mask_size 3's 6 px", stripe)
	}
	if got := MaskTransmission(MaskRGB, 3, s, stripe, cell, nil); math.Abs(got-(1-2*s/3)) > 1e-12 {
		t.Fatal("rgb", got)
	}
	stripe, cell = MaskGeometry(MaskSlot, 3, 0, 0)
	slot := MaskTransmission(MaskSlot, 3, s, stripe, cell, nil)
	// Bars (1 of cell rows) block the lit stripe too: 1 - s + s(1/3)(1 - 1/cell).
	if want := 1 - s + s*(1.0/3)*(1-1/float64(cell)); math.Abs(slot-want) > 1e-12 {
		t.Fatal("slot", slot, want)
	}
	stripe, cell = MaskGeometry(MaskDot, 3, 0, 0)
	dot := MaskTransmission(MaskDot, 3, s, stripe, cell, nil)
	if want := 1 - s + s*(1.0/3)*(1-1/float64(cell)); math.Abs(dot-want) > 1e-12 {
		t.Fatal("dot", dot, want)
	}
	t.Logf("mask_T at strength %.1f: mg %.3f rgb %.3f slot %.3f (cell %d) dot %.3f", s, 1-s/2, 1-2*s/3, slot, autoCell(MaskSlot), dot)
	if _, err := MaskTypeIndex("aperture"); err == nil {
		t.Fatal("bad type accepted")
	}
}

func autoCell(typ int) int { _, c := MaskGeometry(typ, 3, 0, 0); return c }

func TestMaskPatternIsATiling(t *testing.T) {
	for _, typ := range []int{MaskRGB, MaskSlot, MaskDot} {
		stripe, cell := MaskGeometry(typ, 3, 0, 0)
		pw, ph := 6*stripe, 2*cell
		for y := range 3 * ph {
			for x := range 3 * pw {
				if MaskPattern(typ, 3, stripe, cell, x, y) != MaskPattern(typ, 3, stripe, cell, x%pw, y%ph) {
					t.Fatalf("type %d not periodic at %d,%d", typ, x, y)
				}
			}
		}
	}
}

func TestSignalMatrices(t *testing.T) {
	// No tube colour: decode is the exact inverse of encode.
	s, err := NewSignal("off", 6500, 2.4, true, "smpte-c")
	if err != nil || !s.On || s.WhiteY != 1 {
		t.Fatal(s, err)
	}
	id := s.Decode.Mul(s.Encode)
	for i := range 3 {
		for j := range 3 {
			want := 0.0
			if i == j {
				want = 1
			}
			if math.Abs(id[i][j]-want) > 1e-12 {
				t.Fatal(id)
			}
		}
	}
	// D65 tube: white stays (1,1,1) at luminance 1.
	s, _ = NewSignal("trinitron", 6500, 2.5, false, "smpte-c")
	for _, v := range s.White {
		if math.Abs(v-1) > 1e-9 {
			t.Fatal(s.White)
		}
	}
	if math.Abs(s.WhiteY-1) > 1e-9 || s.TubeGamma != 2.5 {
		t.Fatal(s.WhiteY)
	}
	// P22/Trinitron sit inside BT.2020: primaries decode to non-negative
	// BT.2020 values no channel above 1.
	for c := range 3 {
		var in [3]float64
		in[c] = 1
		out := s.Decode.Apply(in)
		for _, v := range out {
			if v < 0 || v > 1 {
				t.Fatal(c, out)
			}
		}
	}
	// 9300 K: blue at 1, luminance lower.
	s, _ = NewSignal("p22", 9300, 2.4, false, "smpte-c")
	if math.Abs(s.White[2]-1) > 1e-12 || s.White[0] >= 1 || !(s.WhiteY < .95) {
		t.Fatal(s.White, s.WhiteY)
	}
	t.Logf("9300 K white %.3f Y %.3f", s.White, s.WhiteY)
	if _, err := NewSignal("sony", 6500, 2.4, false, "smpte-c"); err == nil {
		t.Fatal("unknown primaries accepted")
	}
	if xy := WhiteXY(6504); math.Abs(xy[0]-.3127) > 5e-4 || math.Abs(xy[1]-.3290) > 5e-4 {
		t.Fatal(xy)
	}
}

// The disc kernel is energy-normalised (weights sum to 1 and the continuous
// profile integrates to 1), non-negative, flat inside and edged at its
// radius: the shape US4310784 describes for plain glass.
func TestDiscKernelShapeAndEnergy(t *testing.T) {
	const radius = 13.5 // 0.05 of 2160 lines at Downsample 8
	k := NewDiscKernel(radius)
	if s := k.Weight[0] + k.Weight[1] + k.Weight[2]; math.Abs(s-1) > 1e-12 {
		t.Fatalf("weights sum %g", s)
	}
	const dr = .01
	var energy, inside float64
	for r := dr / 2; r < 6*radius; r += dr {
		v := k.Profile(r)
		if v < -1e-15 {
			t.Fatalf("negative %g at r = %g", v, r)
		}
		energy += v * 2 * math.Pi * r * dr
		if r < radius {
			inside += v * 2 * math.Pi * r * dr
		}
	}
	if math.Abs(energy-1) > 1e-6 {
		t.Fatalf("energy %g", energy)
	}
	centre := k.Profile(0)
	for r := 0.0; r <= .6*radius; r += .05 * radius {
		if v := k.Profile(r) / centre; v < .8 || v > 1.05 {
			t.Fatalf("not flat: %g of the centre at %.2f x radius", v, r/radius)
		}
	}
	if v := k.Profile(1.25*radius) / centre; v > .15 {
		t.Fatalf("no edge: %g of the centre at 1.25 x radius", v)
	}
	if inside < .75 {
		t.Fatalf("only %g of the energy inside the radius", inside)
	}
	// The ring's terms are the kernel the GPU always built (zero centre).
	ring := NewRingKernel(radius).Terms()
	if s := ring.Weight[0] + ring.Weight[1] + ring.Weight[2]; math.Abs(s-1) > 1e-12 {
		t.Fatalf("ring terms %+v", ring)
	}
	t.Logf("disc: %.3f of the energy inside the radius, edge %.2f at 1.0, %.2f at 1.25 x radius", inside, k.Profile(radius)/centre, k.Profile(1.25*radius)/centre)
}
