package budget

import (
	"math"
	"math/rand"
	"testing"
)

func TestBudgetExample(t *testing.T) {
	r := Request{WhiteNits: 120, PeakNits: 400, Gain: .7, MaskTransmission: .65, ScanlineTransmission: .8}
	got, err := Compute(r)
	if err != nil || got.Lowered || math.Abs(got.SlotNits-120/(.7*.65*.8)) > 1e-10 {
		t.Fatal(got, err)
	}
	r.WhiteNits = 270
	got, err = Compute(r)
	if err != nil || !got.Lowered || got.SlotNits != 380 || math.Abs(got.WhiteNits-138.32) > 1e-10 {
		t.Fatal(got, err)
	}
}

// Halation and black lift are steady light on top of a full slot: slot +
// lift + reserve must fit under the ceiling, and white drops by no more
// than that. White luminance below 1 (a 9300 K white) lowers white.
func TestBudgetSteadyReserveAndWhiteLuminance(t *testing.T) {
	base := Request{WhiteNits: 1000, PeakNits: 400, Gain: 1, MaskTransmission: .65, ScanlineTransmission: .79}
	plain, _ := Compute(base)
	r := base
	r.SteadyNits, r.SteadyFraction = .5, .1
	got, err := Compute(r)
	if err != nil || !got.Lowered {
		t.Fatal(got, err)
	}
	if total := got.SlotNits + r.SteadyNits + got.ReserveNits; math.Abs(total-got.CeilingNits) > 1e-9 {
		t.Fatalf("slot %g + lift + reserve %g = %g, ceiling %g", got.SlotNits, got.ReserveNits, total, got.CeilingNits)
	}
	if math.Abs(got.ReserveNits-.1*got.WhiteNits) > 1e-12 || got.WhiteNits >= plain.WhiteNits {
		t.Fatal(got, plain)
	}
	t.Logf("white %.1f -> %.1f nits with halation 0.1 + lift 0.5 (reserve %.1f)", plain.WhiteNits, got.WhiteNits, got.ReserveNits)
	// Not lowered: the request is met and still fits.
	r.WhiteNits = 100
	if got, err = Compute(r); err != nil || got.Lowered || got.WhiteNits != 100 || got.SlotNits+r.SteadyNits+got.ReserveNits > got.CeilingNits {
		t.Fatal(got, err)
	}
	y := base
	y.WhiteLuminance = .9
	if got, err = Compute(y); err != nil || math.Abs(got.WhiteNits-.9*plain.WhiteNits) > 1e-9 || got.SlotNits != plain.SlotNits {
		t.Fatal(got, err)
	}
	for _, bad := range []Request{{WhiteNits: 1, PeakNits: 400, Gain: 1, MaskTransmission: 1, ScanlineTransmission: 1, SteadyNits: 400}, {WhiteNits: 1, PeakNits: 400, Gain: 1, MaskTransmission: 1, ScanlineTransmission: 1, SteadyFraction: -1}, {WhiteNits: 1, PeakNits: 400, Gain: 1, MaskTransmission: 1, ScanlineTransmission: 1, WhiteLuminance: 1.5}} {
		if _, err := Compute(bad); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestBudgetNeverExceedsHeadroom(t *testing.T) {
	rng := rand.New(rand.NewSource(91))
	for i := 0; i < 100000; i++ {
		r := Request{WhiteNits: rng.Float64() * 10000, PeakNits: 1 + rng.Float64()*10000, Gain: .0001 + rng.Float64()*.9999, MaskTransmission: .0001 + rng.Float64()*.9999, ScanlineTransmission: .0001 + rng.Float64()*.9999}
		b, err := Compute(r)
		if err != nil {
			t.Fatal(err)
		}
		if b.SlotNits > Headroom*r.PeakNits || b.WhiteNits > r.WhiteNits || math.Abs(b.WhiteNits-b.SlotNits*r.Gain*r.MaskTransmission*r.ScanlineTransmission) > 1e-9 {
			t.Fatal("budget violated", r, b)
		}
	}
}

// Property: over random budgets and halation settings (strobe, spill,
// mask), a CPU mirror of halo.glsl / look_spill never puts slot + lift +
// halo over the 0.95 x peak ceiling on any channel, and the reserve stays
// SteadyFraction x white. The field is a random 1D row of source texels at
// most scanT (white through scanlines); the blur is a random non-negative
// normalised kernel, and the halo is read between two texels (bilinear).
func TestBudgetCeilingWithHalationProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(48))
	worst := 0.0
	for i := 0; i < 20000; i++ {
		scanT := .3 + .7*rng.Float64()
		gain := .2 + .8*rng.Float64()
		maskS := rng.Float64()
		pattern := []float64{.5, 1.0 / 3, 1.0 / 3 * (1 - 1/float64(2+rng.Intn(6)))}[rng.Intn(3)]
		maskT := 1 - maskS*(1-pattern)
		hm := []float64{0, rng.Float64(), 1}[rng.Intn(3)]
		strobe, spill := rng.Intn(2) == 0, rng.Intn(2) == 0
		shape := rng.Float64()
		r := Request{WhiteNits: rng.Float64() * 2000, PeakNits: 50 + rng.Float64()*2000, Gain: gain, MaskTransmission: maskT, ScanlineTransmission: scanT,
			SteadyNits: rng.Float64() * 2, SteadyFraction: .3 * rng.Float64(), HaloStrobe: strobe, HaloMask: hm}
		b, err := Compute(r)
		if err != nil {
			t.Fatal(r, err)
		}
		if math.Abs(b.ReserveNits-r.SteadyFraction*b.WhiteNits) > 1e-9*b.WhiteNits+1e-12 {
			t.Fatal("reserve", r, b)
		}
		// Field texels (rgb) and a random normalised kernel over them.
		const n = 7
		var f [n][3]float64
		for k := range f {
			for c := range 3 {
				if rng.Intn(3) > 0 {
					f[k][c] = scanT * rng.Float64()
				}
			}
		}
		var w [n]float64
		sum := 0.0
		for k := range w {
			w[k] = rng.Float64()
			sum += w[k]
		}
		// Halo of texels j = 0, 1: B (rgb), A (alpha), own level.
		var B [2][3]float64
		var A, mb [2]float64
		for j := range 2 {
			for k := range f {
				kw := w[(k+j)%n] / sum
				m := math.Max(f[k][0], math.Max(f[k][1], f[k][2]))
				for c := range 3 {
					B[j][c] += kw * f[k][c] / scanT
				}
				A[j] += kw * m * m / scanT
			}
			if spill {
				// look_spill: own = the texel itself, alpha x max(spill)/max(halo).
				ms, mh := 0.0, 0.0
				for c := range 3 {
					mh = math.Max(mh, B[j][c])
					B[j][c] = math.Max(B[j][c]-f[j][c]/scanT, 0)
					ms = math.Max(ms, B[j][c])
				}
				if mh > 0 {
					A[j] *= ms / mh
				} else {
					A[j] = 0
				}
			}
			mb[j] = math.Max(B[j][0], math.Max(B[j][1], B[j][2]))
		}
		x := rng.Float64() // bilinear position between the two texels
		fph := 2 + 4*rng.Float64()
		for c := range 3 {
			h := (1-x)*B[0][c] + x*B[1][c]
			a := (1-x)*A[0] + x*A[1]
			m := 0.0
			for cc := range 3 {
				m = math.Max(m, (1-x)*B[0][cc]+x*B[1][cc])
			}
			u := math.Min(math.Max(h, 0), 1)
			v := u * (u + shape*(1-u))
			halo := b.ReserveNits * v
			if strobe && m > 0 && b.ReserveNits*v >= 1e-3 {
				l := math.Min(math.Max(a/m*fph*gain, 1e-3), fph)
				halo = b.ReserveNits * v * fph / l // the flash height
			}
			// The open stripe (mask 1) carries the most halo.
			halo *= 1 / (1 - hm*maskS*(1-pattern))
			total := b.SlotNits + r.SteadyNits + halo
			worst = math.Max(worst, total/b.CeilingNits)
			if total > b.CeilingNits*(1+1e-9) {
				t.Fatalf("%+v: slot %g + lift %g + halo %g = %g > ceiling %g", r, b.SlotNits, r.SteadyNits, halo, total, b.CeilingNits)
			}
		}
	}
	t.Logf("worst (slot + lift + halo) / ceiling %.6f", worst)
	if _, err := Compute(Request{WhiteNits: 1, PeakNits: 400, Gain: 1, MaskTransmission: 1, ScanlineTransmission: 1, HaloMask: 1.5}); err == nil {
		t.Fatal("halo mask 1.5 accepted")
	}
	if f := MaskFactor(.5, 0); f != 1 {
		t.Fatal(f)
	}
}

func TestBadBudgetAndClamp(t *testing.T) {
	good := Request{WhiteNits: 120, PeakNits: 400, Gain: .7, MaskTransmission: .65, ScanlineTransmission: .8}
	for field := 0; field < 5; field++ {
		r := good
		switch field {
		case 0:
			r.WhiteNits = math.NaN()
		case 1:
			r.PeakNits = 0
		case 2:
			r.Gain = 1.1
		case 3:
			r.MaskTransmission = -1
		case 4:
			r.ScanlineTransmission = math.Inf(1)
		}
		if _, err := Compute(r); err == nil {
			t.Fatal("invalid request accepted", r)
		}
	}
	for _, nits := range []float64{381, math.MaxFloat64} {
		value, clamped := Clamp(nits, 400)
		if value != 380 || !clamped {
			t.Fatal(value, clamped)
		}
	}
	for _, nits := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if value, clamped := Clamp(nits, 400); value != 0 || !clamped {
			t.Fatalf("invalid light %g became %g, violation %t", nits, value, clamped)
		}
	}
	if value, clamped := Clamp(379, 400); value != 379 || clamped {
		t.Fatal(value, clamped)
	}
}

func TestKWinHypotheses(t *testing.T) {
	for _, nits := range []float64{.01, 1, 80, 120, 203, 270, 380} {
		relative, err := Encode(nits, 270, PQRelative)
		if err != nil {
			t.Fatal(err)
		}
		absolute, err := Encode(nits, 270, PQAbsolute)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(PQDecode(relative)*270/203-nits) > 1e-8 || math.Abs(PQDecode(absolute)-nits) > 1e-8 {
			t.Fatal("KWin compensation wrong", nits, relative, absolute)
		}
		scrgb, err := Encode(nits, 270, SCRGBRelative)
		if err != nil || math.Abs(scrgb*270-nits) > 1e-12 {
			t.Fatal(scrgb, err)
		}
	}
	if _, err := Encode(80, 0, PQRelative); err == nil {
		t.Fatal("unprobed reference accepted")
	}
}

func TestPQKnownValuesAndMonotonicRoundTrip(t *testing.T) {
	for _, c := range []struct{ nits, code float64 }{{100, .508078421517399}, {1000, .751827096247041}, {10000, 1}} {
		if math.Abs(PQEncode(c.nits)-c.code) > 1e-12 {
			t.Fatal(c, PQEncode(c.nits))
		}
	}
	last := -1.0
	for i := 0; i < 10000; i++ {
		nits := float64(i)
		code := PQEncode(nits)
		if code <= last || math.Abs(PQDecode(code)-nits) > 1e-6 {
			t.Fatal(nits, code, last)
		}
		last = code
	}
}
