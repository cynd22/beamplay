package gpu

import (
	"beamplay/internal/look"
	"beamplay/internal/signal"
	"beamplay/shaders"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// This is a synthetic random chart in golden-compare's dump format, not a
// recorded golden fixture. It quantifies why numeric inlining is excluded.
func TestNumericSpecializationDifferenceDump(t *testing.T) {
	dir := os.Getenv("BEAMPLAY_SPECIALIZATION_DUMP")
	if dir == "" {
		t.Skip("optional numeric-specialization difference dump")
	}
	d := device(t)
	d.specialized = false
	v, err := NewBorrowedWithHeader(d.NativeHandle(), specialDefaultHeader(t, "static"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s := specialFixture(t, d, 768, 576, true)
	for _, mode := range []struct {
		name string
		dev  *Device
	}{{"generic", d}, {"numeric", v}} {
		root := filepath.Join(dir, mode.name)
		if err := os.MkdirAll(root, 0755); err != nil {
			t.Fatal(err)
		}
		for phase := range 5 {
			if err := s.draw(mode.dev, phase); err != nil {
				t.Fatal(err)
			}
			px, err := s.out.Readback()
			if err != nil {
				t.Fatal(err)
			}
			codes := make([]uint16, len(px))
			for i, value := range px {
				codes[i] = uint16(math.Floor(float64(value)*1023 + .5))
			}
			f, err := os.Create(filepath.Join(root, fmt.Sprintf("random-phase%d.rgba10.gz", phase)))
			if err != nil {
				t.Fatal(err)
			}
			z := gzip.NewWriter(f)
			if err := binary.Write(z, binary.LittleEndian, codes); err != nil {
				t.Fatal(err)
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Hand-specialized experimental headers; the production mode independently
// exercises the bounded specialization installed by the normal constructor.
func TestCommonBeamShaderProfile(t *testing.T) {
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional compiler profile")
	}
	d := device(t)
	s := specialFixture(t, d, 48, 32, false)
	for i, header := range []string{shaders.Header(), shaders.CommonBeamHeader(), shaders.DefaultGrilleHeader()} {
		name := []string{"generic", "common", "grille"}[i]
		t.Run(name, func(t *testing.T) {
			context, err := NewBorrowedWithHeader(d.NativeHandle(), header)
			if err != nil {
				t.Fatal(err)
			}
			defer context.Close()
			for _, pattern := range []struct {
				name string
				idx  [3]int
			}{{"distinct", [3]int{0, 1, 2}}, {"shared", [3]int{0, 0, 0}}, {"new-new-old", [3]int{0, 0, 1}}, {"new-old-old", [3]int{0, 1, 1}}} {
				t.Run(pattern.name, func(t *testing.T) {
					q := s
					for i, j := range pattern.idx {
						q.fields[i] = s.fields[j]
						q.p.Halos[i] = s.halos[j]
					}
					if err := q.draw(context, 0); err != nil {
						t.Fatal(err)
					}
					context.Finish()
				})
			}
		})
	}
}

func specialWithoutHaloSkip(t *testing.T, header string) string {
	t.Helper()
	const before = `        vec3 l = halo_flash(halo_bilinear(halo2, pos), tube-U_BEAM_FPH, start)
               + halo_flash(halo_bilinear(halo1, pos), tube, start)
               + halo_flash(halo_bilinear(halo0, pos), tube+U_BEAM_FPH, start);`
	const after = `        vec3 l = halo_flash(halo_bilinear(halo2, pos), tube-U_BEAM_FPH, start)
               + (tube < start+1.0+(1e-4+U_BEAM_FPH*1e-6) ? halo_flash(halo_bilinear(halo1, pos), tube, start) : vec3(0.0))
               + (tube+U_BEAM_FPH < start+1.0+(1e-4+U_BEAM_FPH*1e-6) ? halo_flash(halo_bilinear(halo0, pos), tube+U_BEAM_FPH, start) : vec3(0.0));`
	if strings.Count(header, after) != 1 {
		t.Fatal("halo skip expression changed")
	}
	return strings.Replace(header, after, before, 1)
}

func specialWithoutEarlyBars(t *testing.T, header string) string {
	t.Helper()
	const guard = "\n#ifndef BP_COUNT_CLAMPS\n    if (!inside_picture(pos)) return vec4(0.0, 0.0, 0.0, 1.0);\n#endif\n"
	if strings.Count(header, guard) != 1 {
		t.Fatal("early bar guard changed")
	}
	return strings.Replace(header, guard, "", 1)
}

func specialDefaultHeader(t *testing.T, mode string) string {
	t.Helper()
	if strings.HasPrefix(mode, "grille-") {
		header := shaders.DefaultGrilleHeader()
		var before, after string
		switch mode {
		case "grille-early-bars":
			return header
		case "grille-skip-halo":
			return header
		case "grille-dark-fields":
			before = "    vec3 result = vec3(0.0);\n"
			after = before + "    if (all(lessThanEqual(previous2,vec3(0))) && all(lessThanEqual(previous,vec3(0))) && all(lessThanEqual(current,vec3(0)))) return result;\n"
		default:
			t.Fatalf("unknown grille experiment %q", mode)
		}
		if strings.Count(header, before) != 1 {
			t.Fatalf("grille experiment match changed: %s", mode)
		}
		return strings.Replace(header, before, after, 1)
	}
	if mode == "common-literal-grille" {
		header := shaders.CommonBeamHeader()
		for _, p := range [][2]string{{"U_MASK_SIZE p2.x", "U_MASK_SIZE 3.0"}, {"U_MASK_STRENGTH p2.y", "U_MASK_STRENGTH 0.5"}, {"U_MASK_CUT p2.z", "U_MASK_CUT 0.5"}} {
			if strings.Count(header, "#define "+p[0]+"\n") != 1 {
				t.Fatal("grille alias changed")
			}
			header = strings.Replace(header, "#define "+p[0]+"\n", "#define "+p[1]+"\n", 1)
		}
		return header
	}
	if mode == "common-vector" {
		header := shaders.CommonBeamHeader()
		beam := strings.Index(header, "vec3 beam_emission(ivec2 pos) {")
		if beam < 0 {
			t.Fatal("beam entry changed")
		}
		loop := strings.Index(header[beam:], "    for (int ch=0; ch<3; ch++) {")
		if loop < 0 {
			t.Fatal("beam loop changed")
		}
		start := beam + loop
		end := start + strings.Index(header[start:], "    return result;\n}")
		header = header[:start] + `
    vec3 e2 = clamp(previous2*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH);
    vec3 e1 = clamp(previous*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH);
    vec3 e0 = clamp(current*U_BEAM_FPH*U_BEAM_GAIN, 0.0, U_BEAM_FPH);
    result = min(common_flash(tube-U_BEAM_FPH,e2,start) + common_flash(tube,e1,start) + common_flash(tube+U_BEAM_FPH,e0,start),vec3(1.0));
` + header[end:]
		return "vec3 common_flash(float t, vec3 e, float s);\n" + header + `
vec3 common_flash(float t, vec3 e, float s) {
    if (all(lessThanEqual(e,vec3(0.0)))) return vec3(0.0);
    float tau = U_DECAY_TAU;
    bvec3 bright = greaterThanEqual(e,vec3(tau));
    vec3 t1 = mix(vec3(t),vec3(t)+e-tau,bright);
    vec3 lo = max(vec3(s),t1);
    float hi = s+1.0;
    vec3 A = mix(e/tau,vec3(1.0),bright);
    vec3 tail = A*tau*(exp(-(lo-t1)/tau)-exp(-(vec3(hi)-t1)/tau));
    tail = mix(vec3(0.0),tail,greaterThan(vec3(hi),lo));
    vec3 plateau = mix(vec3(0.0),max(vec3(0.0),min(t1,vec3(hi))-max(vec3(t),vec3(s))),bright);
    return mix(vec3(0.0),plateau+tail,greaterThan(e,vec3(0.0)));
}
`
	}
	if mode == "common-ceiling" {
		const expression = "floor(pq_encode(vec3(ceiling_nits))*1023.0-0.0001)/1023.0"
		header := shaders.CommonBeamHeader()
		if strings.Count(header, expression) != 1 {
			t.Fatal("ceiling expression changed")
		}
		return strings.Replace(header, expression, "vec3(U_MASK_STRIPE)", 1)
	}
	if mode == "common-equal" || mode == "common-integer" || mode == "common-grille" {
		header := shaders.CommonBeamHeader()
		if mode != "common-integer" {
			header = strings.Replace(header, "#define U_MASK_CUT p2.z", "#define U_MASK_CUT U_MASK_STRENGTH", 1)
		}
		if mode != "common-equal" {
			header = strings.Replace(header, "float column = floor((float(pos.x)+0.5)/U_MASK_SIZE);\n        return mod(column,2.0)<1.0", "int column = pos.x/int(U_MASK_SIZE);\n        return (column&1)==0", 1)
		}
		return header
	}
	if mode == "reuse-mask-field" || mode == "reuse-mask-first" {
		header := shaders.CommonBeamHeader()
		pairs := [][2]string{
			{"vec3 beam_emission(ivec2 pos) {", "vec3 beam_emission(ivec2 pos, vec3 mask_field) {"},
			{"vec3 previous = need1 ? texelFetch(tex1, pos, 0).rgb", "vec3 previous = need1 ? mask_field"},
			{"vec3 light = beam_emission(pos);", "vec3 mask_field = texelFetch(tex1,pos,0).rgb;\n    vec3 light = beam_emission(pos, mask_field);"},
			{"U_BEAM_ENABLED > 0.5 ? texelFetch(tex1,pos,0).rgb : texelFetch(tex0,pos,0).rgb", "mask_field"},
		}
		if mode == "reuse-mask-first" {
			pairs = append(pairs, [2]string{"vec3 light = beam_emission(pos, mask_field);", "vec3 grille_weight = grille_of(mask_pattern(pos), mask_field);\n    vec3 light = beam_emission(pos, mask_field);"}, [2]string{"light *= grille_of(mask, mask_field);", "light *= grille_weight;"})
		}
		for _, p := range pairs {
			if strings.Count(header, p[0]) != 1 {
				t.Fatalf("reuse experiment source changed: %s", p[0])
			}
			header = strings.Replace(header, p[0], p[1], 1)
		}
		return header
	}
	header := shaders.Header()
	constants := map[string]string{}
	if mode == "branches" || mode == "branch-grille" || mode == "static" {
		for k, v := range map[string]string{"U_BEAM_ENABLED": "1.0", "U_MASK_ENABLED": "1.0", "U_MASK_TYPE": "0.0", "U_DAMPER_STRENGTH": "0.0", "U_FLASH_BALANCE": "0.0", "U_ENCODE_ENABLED": "1.0", "U_DITHER_ENABLED": "1.0", "U_ABSOLUTE_PQ": "1.0", "U_MIN_FLASH": "0.0", "U_SEAM_SOFTEN": "0.0"} {
			constants[k] = v
		}
		for _, r := range [][2]string{{"U_DECAY_TAU > 0.0", "true"}, {"tau > 0.0", "true"}, {"U_HALO_PEAK_NITS > 0.0", "true"}, {"U_HALO_NITS <= 0.0", "false"}, {"U_HALO_MASK > 0.0", "true"}} {
			header = strings.ReplaceAll(header, r[0], r[1])
		}
	}
	if mode == "grille" || mode == "branch-grille" || mode == "static" {
		for k, v := range map[string]string{"U_MASK_TYPE": "0.0", "U_MASK_SIZE": "3.0", "U_MASK_STRENGTH": "0.5", "U_MASK_CUT": "0.5"} {
			constants[k] = v
		}
	}
	if mode == "static" {
		for k, v := range map[string]string{"U_BEAM_FPH": "2.5", "U_BEAM_GAIN": "1.0", "U_DECAY_TAU": "0.25", "U_BLACK_LIFT": "0.2", "U_HALO_SHAPE": "0.2", "U_HALO_DOWNSAMPLE": "8.0", "U_HALO_MASK": "0.4", "U_HALO_NITS": "10.0", "U_HALO_PEAK_NITS": "14.0", "U_SLOT_NITS": "300.0", "U_PEAK_NITS": "1000.0", "U_REFERENCE_NITS": "203.0"} {
			constants[k] = v
		}
	}
	for name, value := range constants {
		marker := "#define " + name + " "
		start := strings.Index(header, marker)
		if start < 0 {
			t.Fatalf("missing uniform %s", name)
		}
		end := start + strings.IndexByte(header[start:], '\n')
		header = header[:start] + marker + value + header[end:]
	}
	return header
}

// Compute the exact GPU expression once, then pass its float result through
// an otherwise unused uniform. This is an experiment, not a new parameter ABI.
func precomputedCeiling(t *testing.T, d *Device, p RefreshParameters) float32 {
	t.Helper()
	header := strings.Replace(shaders.CommonBeamHeader(), "vec4 beamplay(ivec2 pos)", "vec4 unused_beamplay(ivec2 pos)", 1)
	header += `
vec4 beamplay(ivec2 pos) {
    float ceiling_nits=BP_HEADROOM*U_PEAK_NITS;
    vec3 ceiling_code=floor(pq_encode(vec3(ceiling_nits))*1023.0-0.0001)/1023.0;
    return vec4(ceiling_code,1.0);
}`
	v, err := NewBorrowedWithHeader(d.NativeHandle(), header)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	in, out := texture(t, d, 1, 1, 32), texture(t, d, 1, 1, 32)
	p.Halos = [3]*Texture{}
	if err := v.Refresh(out, in, in, in, p); err != nil {
		t.Fatal(err)
	}
	px, err := out.Readback()
	if err != nil {
		t.Fatal(err)
	}
	return px[0]
}

func defaultRefreshParams() RefreshParameters {
	return RefreshParameters{Gain: 1, Beam: true, FPH: 2.5, Mask: true, MaskSize: 3, MaskStrength: .5, MaskCut: .5,
		SlotNits: 300, PeakNits: 1000, ReferenceNits: 203, AbsolutePQ: true, Encode: true, Dither: true,
		PhosphorDecay: .25, BlackLift: .2, HaloNits: 10, HaloShape: .2, HaloPeakNits: 14, HaloMask: .4}
}

type refreshFixture struct {
	out           *Texture
	fields, halos [3]*Texture
	p             RefreshParameters
}

var perfTargetFactory func(*Device, int, int) (*Texture, error)

func specialFixture(t *testing.T, d *Device, w, h int, random bool) refreshFixture {
	bits := 32
	if !random {
		bits = 16
	}
	s := refreshFixture{p: defaultRefreshParams()}
	if !random && w >= 3840 && os.Getenv("BEAMPLAY_COST_TARGET") == "rgb10a2" {
		if perfTargetFactory == nil {
			t.Fatal("RGB10A2 measurement requires -tags perfprobe")
		}
		var err error
		s.out, err = perfTargetFactory(d, w, h)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { closeTestTexture(d, s.out) })
	} else {
		s.out = texture(t, d, w, h, bits)
	}
	rng := rand.New(rand.NewSource(123))
	for i := range s.fields {
		s.fields[i] = texture(t, d, w, h, bits)
		s.halos[i] = texture(t, d, w/8, h/8, bits)
		if random {
			for _, tex := range []*Texture{s.fields[i], s.halos[i]} {
				pixels := make([]float32, tex.Width*tex.Height*4)
				for j := range pixels {
					pixels[j] = rng.Float32()
					if j%4 == 3 {
						pixels[j] *= .7
					}
				}
				if err := tex.UploadRGBA(pixels); err != nil {
					t.Fatal(err)
				}
			}
		} else {
			s.fields[i].Clear(.8-.2*float32(i), .4, .1+.1*float32(i), 1)
			s.halos[i].Clear(.3, .2, .1, .2)
		}
	}
	s.p.Halos = s.halos
	s.p.Picture = [4]float32{float32(w) / 8, 0, float32(w) * 7 / 8, float32(h)}
	if os.Getenv("BEAMPLAY_COST_NO_BARS") == "1" {
		s.p.Picture = [4]float32{}
	}
	if !random && w == 3840 && os.Getenv("BEAMPLAY_COST_SCANLINES") == "1" {
		source := texture(t, d, 720, 480, 32)
		scratch := texture(t, d, w, h, 16)
		low0, low1, low2 := texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16), texture(t, d, w/8, h/8, 16)
		pixels := make([]float32, 720*480*4)
		for history := range s.fields {
			for y := range 480 {
				for x := range 720 {
					j := (y*720 + x) * 4
					v := float32(.4 + .3*math.Sin(float64(x+history*31)/50)*math.Cos(float64(y)/40))
					pixels[j], pixels[j+1], pixels[j+2], pixels[j+3] = v, v*.7, v*.3, 1
				}
			}
			if err := source.UploadRGBA(pixels); err != nil {
				t.Fatal(err)
			}
			left, width := 480, 2880
			if os.Getenv("BEAMPLAY_COST_NO_BARS") == "1" {
				left, width = 0, w
			}
			if err := d.ScanlineRect(scratch, source, float32(left), 0, float32(width), 4.5, .32); err != nil {
				t.Fatal(err)
			}
			glass := Glass{Diffusion: .05, DiffusionSigma: look.BlurSigma(look.DiffusionRadius, h), Halation: true, HalationSigma: look.BlurSigma(.05, h), HalationRing: true, HalationStrobe: true, HalationSpill: true, ScanTransmission: signal.Transmission(4.5, .32)}
			if err := d.ApplyGlass(s.fields[history], scratch, s.halos[history], low0, low1, low2, glass); err != nil {
				t.Fatal(err)
			}
		}
		d.Finish()
	}
	return s
}
func (s refreshFixture) draw(d *Device, phase int) error {
	p := s.p
	p.Phase = float32(phase%5) / 5
	p.TemporalSeed = uint32(phase)
	return d.Refresh(s.out, s.fields[0], s.fields[1], s.fields[2], p)
}

// GPU timestamps and elapsed time are both reported; batches of five retain
// all timer results and exercise each phase of a nominal 96 Hz tube.
func specialCost(t *testing.T, d *Device, s refreshFixture) (wall, gpu float64) {
	t.Helper()
	for i := range 10 {
		if err := s.draw(d, i); err != nil {
			t.Fatal(err)
		}
	}
	d.Finish()
	for d.GPUTimeNS() != 0 {
	}
	times := make([]uint64, 0, 300)
	poll := func() {
		for {
			ns := d.GPUTimeNS()
			if ns == 0 {
				break
			}
			times = append(times, ns)
		}
	}
	start := time.Now()
	for i := range 300 {
		if err := s.draw(d, i); err != nil {
			t.Fatal(err)
		}
		if i%5 == 4 {
			d.Finish()
		}
		poll()
	}
	d.Finish()
	wall = float64(time.Since(start).Nanoseconds()) / 300 / 1e6
	poll()
	if len(times) < 150 {
		t.Fatalf("only %d GPU timer samples", len(times))
	}
	slices.Sort(times)
	gpu = float64(times[len(times)/2]) / 1e6
	return
}

func TestDefaultSpecializationExperiment(t *testing.T) {
	if testing.Short() || os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional shader experiment")
	}
	base := device(t)
	original, err := NewBorrowedWithHeader(base.NativeHandle(), shaders.Header())
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	commonBase, err := NewBorrowedWithHeader(base.NativeHandle(), shaders.CommonBeamHeader())
	if err != nil {
		t.Fatal(err)
	}
	defer commonBase.Close()
	grilleBase, err := NewBorrowedWithHeader(base.NativeHandle(), shaders.DefaultGrilleHeader())
	if err != nil {
		t.Fatal(err)
	}
	defer grilleBase.Close()
	noBars, err := NewBorrowedWithHeader(base.NativeHandle(), specialWithoutEarlyBars(t, shaders.DefaultGrilleHeader()))
	if err != nil {
		t.Fatal(err)
	}
	defer noBars.Close()
	noHaloSkip, err := NewBorrowedWithHeader(base.NativeHandle(), specialWithoutHaloSkip(t, shaders.DefaultGrilleHeader()))
	if err != nil {
		t.Fatal(err)
	}
	defer noHaloSkip.Close()
	small := specialFixture(t, base, 96, 64, true)
	large := specialFixture(t, base, 3840, 2160, false)
	for _, mode := range []string{"production", "production-grille", "production-bars", "production-halo", "grille-early-bars", "grille-skip-halo", "grille-dark-fields", "branches", "grille", "branch-grille", "static", "reuse-mask-field", "reuse-mask-first", "common-equal", "common-integer", "common-grille", "common-ceiling", "common-vector", "common-literal-grille"} {
		t.Run(mode, func(t *testing.T) {
			before := original
			if strings.HasPrefix(mode, "reuse-") || strings.HasPrefix(mode, "common-") || mode == "production-grille" {
				before = commonBase
			}
			if strings.HasPrefix(mode, "grille-") {
				before = grilleBase
			}
			if mode == "grille-early-bars" || mode == "production-bars" {
				before = noBars
			}
			if mode == "grille-skip-halo" || mode == "production-halo" {
				before = noHaloSkip
			}
			if mode == "common-ceiling" {
				small.p.MaskStripe = precomputedCeiling(t, base, small.p)
				large.p.MaskStripe = small.p.MaskStripe
			}
			var variant *Device
			var err error
			if mode == "production" || mode == "production-grille" || mode == "production-bars" || mode == "production-halo" {
				variant, err = NewBorrowed(base.NativeHandle())
			} else {
				variant, err = NewBorrowedWithHeader(base.NativeHandle(), specialDefaultHeader(t, mode))
			}
			if err != nil {
				t.Fatal(err)
			}
			defer variant.Close()
			var differences, codes int
			var maximum float64
			for phase := range 10 {
				if err := small.draw(before, phase); err != nil {
					t.Fatal(err)
				}
				a, err := small.out.Readback()
				if err != nil {
					t.Fatal(err)
				}
				if err := small.draw(variant, phase); err != nil {
					t.Fatal(err)
				}
				b, err := small.out.Readback()
				if err != nil {
					t.Fatal(err)
				}
				for i := range a {
					if math.Float32bits(a[i]) != math.Float32bits(b[i]) {
						differences++
						maximum = max(maximum, math.Abs(float64(a[i])-float64(b[i])))
					}
					if math.Floor(float64(a[i])*1023+.5) != math.Floor(float64(b[i])*1023+.5) {
						codes++
					}
				}
			}
			t.Logf("pixel differences: float=%d code10=%d max=%g", differences, codes, maximum)
			for _, history := range []struct {
				name string
				idx  [3]int
			}{{"distinct", [3]int{0, 1, 2}}, {"shared", [3]int{0, 0, 0}}, {"new-new-old", [3]int{0, 0, 1}}, {"new-old-old", [3]int{0, 1, 1}}} {
				if historyName := os.Getenv("BEAMPLAY_COST_HISTORY"); historyName != "" && history.name != historyName {
					continue
				}
				if os.Getenv("BEAMPLAY_COST_PARTIAL") == "1" && !strings.HasPrefix(history.name, "new-") {
					continue
				}
				f := large
				for i, j := range history.idx {
					f.fields[i], f.p.Halos[i] = large.fields[j], large.halos[j]
				}
				for range 3 {
					specialCost(t, before, f)
					specialCost(t, variant, f)
				}
				for pair := range 5 {
					a, ag := specialCost(t, before, f)
					b, bg := specialCost(t, variant, f)
					t.Logf("%s history=%s pair=%d wall=%.6f/%.6f gpu=%.6f/%.6f ms", mode, history.name, pair+1, a, b, ag, bg)
				}
			}
		})
	}
}

// Separate from the throughput fixture: tiny targets isolate render-thread
// setup; getrusage excludes the GPU and time spent descheduled or sleeping.
func TestCommonBeamCPUCost(t *testing.T) {
	if testing.Short() || os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional CPU cost")
	}
	d := device(t)
	generic, err := NewBorrowedWithHeader(d.NativeHandle(), shaders.Header())
	if err != nil {
		t.Fatal(err)
	}
	defer generic.Close()
	s := specialFixture(t, d, 16, 8, false)
	measure := func(dev *Device) float64 {
		for i := range 10 {
			if err := s.draw(dev, i); err != nil {
				t.Fatal(err)
			}
		}
		dev.Finish()
		var a, b syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_THREAD, &a); err != nil {
			t.Fatal(err)
		}
		for i := range 3000 {
			if err := s.draw(dev, i); err != nil {
				t.Fatal(err)
			}
		}
		if err := syscall.Getrusage(syscall.RUSAGE_THREAD, &b); err != nil {
			t.Fatal(err)
		}
		dev.Finish()
		return float64(b.Utime.Nano()+b.Stime.Nano()-a.Utime.Nano()-a.Stime.Nano()) / 3000 / 1e3
	}
	measure(generic)
	measure(d)
	for pair := range 5 {
		a, b := measure(generic), measure(d)
		t.Logf("pair=%d generic/common=%.3f/%.3f thread-us", pair+1, a, b)
	}
	for _, dev := range []*Device{generic, d} {
		allocs := testing.AllocsPerRun(100, func() {
			if err := s.draw(dev, 0); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("specialized=%t Go allocations=%.0f", dev.specialized, allocs)
	}
}

func TestCommonBeamWarmupCost(t *testing.T) {
	if testing.Short() || os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional startup cost")
	}
	d := device(t)
	s := specialFixture(t, d, 48, 32, false)
	warm := func(dev *Device, programs int) time.Duration {
		start := time.Now()
		for _, count := range []bool{true, false} {
			for _, idx := range [][3]int{{0, 0, 0}, {0, 0, 1}, {0, 1, 0}, {0, 1, 1}, {0, 1, 2}} {
				p := s.p
				p.CountClamps = count
				for i, j := range idx {
					p.Halos[i] = s.halos[j]
				}
				for program := range programs {
					if err := dev.refresh(s.out, s.fields[idx[0]], s.fields[idx[1]], s.fields[idx[2]], p, program); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		dev.Finish()
		return time.Since(start)
	}
	for pair := range 5 {
		generic, err := NewBorrowed(d.NativeHandle())
		if err != nil {
			t.Fatal(err)
		}
		common, err := NewBorrowed(d.NativeHandle())
		if err != nil {
			t.Fatal(err)
		}
		a, b := warm(generic, 2), warm(common, 3)
		c, e := warm(generic, 2), warm(common, 3)
		generic.Close()
		common.Close()
		t.Logf("pair=%d first branch20/grille30=%v/%v repeated=%v/%v", pair+1, a, b, c, e)
	}
}
