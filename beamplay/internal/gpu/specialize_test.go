package gpu

import (
	"beamplay/shaders"
	"fmt"
	"math"
	"testing"
)

func TestCommonBeamEligibility(t *testing.T) {
	p := defaultRefreshParams()
	if !commonBeamParameters(p) {
		t.Fatal("default beam not selected")
	}
	for name, change := range map[string]func(*RefreshParameters){
		"beam":      func(p *RefreshParameters) { p.Beam = false },
		"mask":      func(p *RefreshParameters) { p.Mask = false },
		"type":      func(p *RefreshParameters) { p.MaskType = 1 },
		"encode":    func(p *RefreshParameters) { p.Encode = false },
		"dither":    func(p *RefreshParameters) { p.Dither = false },
		"PQ":        func(p *RefreshParameters) { p.AbsolutePQ = false },
		"damper":    func(p *RefreshParameters) { p.DamperStrength = .1 },
		"balance":   func(p *RefreshParameters) { p.FlashBalance = .1 },
		"minimum":   func(p *RefreshParameters) { p.MinFlash = .1 },
		"seam":      func(p *RefreshParameters) { p.SeamSoften = .1 },
		"decay":     func(p *RefreshParameters) { p.PhosphorDecay = 0 },
		"halo":      func(p *RefreshParameters) { p.HaloNits = 0 },
		"halo peak": func(p *RefreshParameters) { p.HaloPeakNits = 0 },
		"halo mask": func(p *RefreshParameters) { p.HaloMask = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			q := p
			change(&q)
			if commonBeamParameters(q) {
				t.Fatal("must use generic beam")
			}
		})
	}
}

func TestDefaultGrilleEligibility(t *testing.T) {
	d := &Device{specialized: true}
	p := defaultRefreshParams()
	if d.beamProgram(p) != 2 {
		t.Fatal("default grille not selected")
	}
	for _, change := range []func(*RefreshParameters){
		func(p *RefreshParameters) { p.MaskSize = 2 },
		func(p *RefreshParameters) { p.MaskStrength, p.MaskCut = .7, .7 },
	} {
		q := p
		change(&q)
		if d.beamProgram(q) != 1 {
			t.Fatal("custom grille must keep uniform arithmetic")
		}
	}
	p.Mask = false
	if d.beamProgram(p) != 0 {
		t.Fatal("mask off must be generic")
	}
	d.specialized = false
	if d.beamProgram(defaultRefreshParams()) != 0 {
		t.Fatal("custom header must stay generic")
	}
}

func TestGrilleCorrectionsUseGenericBeam(t *testing.T) {
	d := &Device{specialized: true}
	for _, tc := range []struct {
		name                 string
		width, strength, cut float32
	}{
		{"fractional MG width", 2.999, .5, .5},
		{"unequal strengths", 3, .5001, .5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := defaultRefreshParams()
			p.MaskSize, p.MaskStrength, p.MaskCut = tc.width, tc.strength, tc.cut
			if got := d.beamProgram(p); got != 0 {
				t.Fatalf("beam program %d bypasses generic grille corrections", got)
			}
		})
	}
}

// Compare float bits, before the golden suite's ten-bit quantization. Exercise
// all descriptor alias patterns, clamp-count programs, and numeric uniforms
// which must remain live even in the specialized program.
func TestCommonBeamMatchesGeneric(t *testing.T) {
	d := device(t)
	generic, err := NewBorrowedWithHeader(d.NativeHandle(), shaders.Header())
	if err != nil {
		t.Fatal(err)
	}
	defer generic.Close()
	if !d.specialized || generic.specialized {
		t.Fatal("constructor selection")
	}
	s := specialFixture(t, d, 48, 32, true)
	patterns := [][3]int{{0, 0, 0}, {0, 0, 1}, {0, 1, 0}, {0, 1, 1}, {0, 1, 2}}
	for configIndex := range 24 {
		cfg := configIndex % 12
		p := s.p
		p.CountClamps = cfg%2 == 1
		p.FPH = []float32{2, 2.5, 10.0 / 3, 4, 4.8, 8}[cfg%6]
		p.Gain = []float32{.01, .7, 1}[cfg%3]
		p.PhosphorDecay = []float32{.0001, .25, .5}[cfg%3]
		p.MaskSize = []float32{1, 2.3, 3, 7.5}[cfg%4]
		p.MaskStrength, p.MaskCut = float32(cfg)/11, 1-float32(cfg)/11
		if configIndex < 12 {
			p.MaskSize, p.MaskStrength, p.MaskCut = 3, .5, .5
		}
		p.HaloShape, p.HaloMask = float32(cfg)/11, float32(cfg+1)/12
		p.HaloNits, p.HaloPeakNits = float32(cfg+1), float32(cfg+2)
		p.BlackLift = float32(cfg) / 3
		if cfg == 11 {
			p.Picture = [4]float32{}
		}
		for pattern, idx := range patterns {
			t.Run(fmt.Sprintf("config%d/pattern%d", configIndex, pattern), func(t *testing.T) {
				q := s
				q.p = p
				for i, j := range idx {
					q.fields[i], q.p.Halos[i] = s.fields[j], s.halos[j]
				}
				if cfg == 10 {
					q.p.Halos = [3]*Texture{}
				}
				if err := d.WarmRefresh(q.out, q.fields[0], q.fields[1], q.fields[2], q.p); err != nil {
					t.Fatal(err)
				}
				for phase := range 5 {
					if err := q.draw(generic, phase); err != nil {
						t.Fatal(err)
					}
					a, err := q.out.Readback()
					if err != nil {
						t.Fatal(err)
					}
					if err := q.draw(d, phase); err != nil {
						t.Fatal(err)
					}
					b, err := q.out.Readback()
					if err != nil {
						t.Fatal(err)
					}
					for i := range a {
						if math.Float32bits(a[i]) != math.Float32bits(b[i]) {
							t.Fatalf("phase %d value %d: generic %g (%08x), specialized %g (%08x)", phase, i, a[i], math.Float32bits(a[i]), b[i], math.Float32bits(b[i]))
						}
					}
				}
			})
		}
	}
}
