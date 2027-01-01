package gpu

import (
	"beamplay/shaders"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRefreshBarsCost4K retains the early-bar experiment (not enabled in
// production). It compares shader variants with identical textures,
// on the same device. Opt in: BEAMPLAY_COST_TESTS=1. No timing assertions on
// a shared desktop. Each sample cycles all five phases of a 96 Hz tube.
func TestRefreshBarsCost4K(t *testing.T) {
	if testing.Short() || os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional GPU cost measurement")
	}
	base := device(t)
	base.specialized = false // isolate the early-bar experiment
	const entry = "vec4 beamplay(ivec2 pos) {"
	const earlyBars = entry + `
#ifndef BP_COUNT_CLAMPS
if (U_ENCODE_ENABLED > 0.5 && !inside_picture(pos)) return vec4(0.0, 0.0, 0.0, 1.0);
#endif`
	header := shaders.Header()
	if strings.Count(header, entry) != 1 {
		t.Fatal("beam entry changed; update the experimental header")
	}
	variant, err := NewBorrowedWithHeader(base.NativeHandle(), strings.Replace(header, entry, earlyBars, 1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeTestDevice(variant) })
	const w, h = 3840, 2160
	out := texture(t, base, w, h, 16)
	var fields, halos [3]*Texture
	source := texture(t, base, 720, 480, 32)
	pixels := make([]float32, 720*480*4)
	for i := range fields {
		fields[i] = texture(t, base, w, h, 16)
		halos[i] = texture(t, base, w/8, h/8, 16)
		for y := range 480 {
			for x := range 720 {
				j := (y*720 + x) * 4
				v := float32(.4 + .3*math.Sin(float64(x+i*31)/50)*math.Cos(float64(y)/40))
				pixels[j], pixels[j+1], pixels[j+2], pixels[j+3] = v, v*.7, v*.3, 1
			}
		}
		if err := source.UploadRGBA(pixels); err != nil {
			t.Fatal(err)
		}
		if err := base.ScanlineRect(fields[i], source, 480, 0, 2880, 4.5, .32); err != nil {
			t.Fatal(err)
		}
		halos[i].Clear(.3, .2, .1, .2)
	}
	for _, shared := range []bool{false, true} {
		f, halo := fields, halos
		if shared {
			f = [3]*Texture{fields[0], fields[0], fields[0]}
			halo = [3]*Texture{halos[0], halos[0], halos[0]}
		}
		p := RefreshParameters{Gain: 1, Beam: true, FPH: 2.5, Mask: true, MaskSize: 3, MaskStrength: .5, MaskCut: .5,
			SlotNits: 300, PeakNits: 1000, ReferenceNits: 203, AbsolutePQ: true, Encode: true, Dither: true,
			PhosphorDecay: .25, BlackLift: .2, HaloNits: 10, HaloShape: .2, HaloPeakNits: 14, HaloMask: .4, Halos: halo, Picture: [4]float32{480, 0, 3360, 2160}}
		measure := func(d *Device) (float64, float64) {
			for i := range 10 {
				p.Phase = float32(i%5) / 5
				if err := d.Refresh(out, f[0], f[1], f[2], p); err != nil {
					t.Fatal(err)
				}
			}
			d.Finish()
			for d.GPUTimeNS() != 0 {
			}
			times := make([]uint64, 0, 600)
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
			for i := range 600 {
				p.Phase = float32(i%5) / 5
				p.TemporalSeed = uint32(i)
				if err := d.Refresh(out, f[0], f[1], f[2], p); err != nil {
					t.Fatal(err)
				}
				if i%5 == 4 {
					// Keep the timer ring from overwriting uncollected samples.
					d.Finish()
				}
				poll()
			}
			d.Finish()
			wall := float64(time.Since(start).Nanoseconds()) / 600 / 1e6
			poll()
			if len(times) < 300 {
				t.Fatalf("only %d timer results", len(times))
			}
			slices.Sort(times)
			return wall, float64(times[len(times)/2]) / 1e6
		}
		for _, rect := range [][4]float32{{480, 0, 3360, 2160}, {0, 0, 3840, 2160}} {
			p.Picture = rect
			measure(variant) // warm both pipelines and the GPU before collecting pairs
			measure(base)
			for pair := range 5 {
				a, ag := measure(base)
				b, bg := measure(variant)
				t.Logf("shared=%v bars=%v pair=%d baseline=%.6f variant=%.6f gpu_baseline=%.6f gpu_variant=%.6f ms/refresh", shared, rect[0] != 0, pair+1, a, b, ag, bg)
			}
		}
	}
}
