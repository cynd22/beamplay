//go:build perfprobe

package gpu

import (
	"beamplay/shaders"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func init() {
	perfTargetFactory = (*Device).PerfTarget
}

// This is a wall-time attribution probe, not an uninstrumented benchmark.
// Tiny targets expose host recording; paced 4K avoids deliberately filling
// the GPU queue, which would make flush waits a throughput measurement.
func TestBeamPassHostProfile(t *testing.T) {
	if os.Getenv("BEAMPLAY_COST_TESTS") != "1" {
		t.Skip("optional host-call profile")
	}
	d := device(t)
	for _, size := range [][2]int{{16, 8}, {3840, 2160}} {
		s := specialFixture(t, d, size[0], size[1], false)
		if size[0] > 16 {
			s.fields = [3]*Texture{s.fields[0], s.fields[0], s.fields[0]}
			s.p.Halos = [3]*Texture{s.halos[0], s.halos[0], s.halos[0]}
		}
		baseline, err := NewBorrowedWithHeader(d.NativeHandle(), shaders.DefaultGrilleHeader())
		if err != nil {
			t.Fatal(err)
		}
		current, err := NewBorrowed(d.NativeHandle())
		if err != nil {
			t.Fatal(err)
		}
		for _, context := range []struct {
			name   string
			device *Device
		}{{"dispatch", baseline}, {"cached", current}} {
			for i := range 10 {
				if err := s.draw(context.device, i); err != nil {
					t.Fatal(err)
				}
			}
			context.device.Finish()
			PerfProbeReset()
			for i := range 240 {
				start := time.Now()
				if err := s.draw(context.device, i); err != nil {
					t.Fatal(err)
				}
				if size[0] > 16 {
					time.Sleep(time.Until(start.Add(time.Second / 240)))
				}
			}
			samples, lost := PerfProbeDrain()
			context.device.Finish()
			if lost != 0 {
				t.Fatalf("lost %d samples", lost)
			}
			sites := map[string][]uint64{}
			for _, sample := range samples {
				if strings.HasPrefix(sample.Site, "span/beam") || sample.Site == "bp_dispatch_halo" {
					sites[sample.Site] = append(sites[sample.Site], sample.HoldNS)
				}
			}
			keys := make([]string, 0, len(sites))
			for key := range sites {
				keys = append(keys, key)
			}
			slices.Sort(keys)
			for _, key := range keys {
				ns := sites[key]
				slices.Sort(ns)
				t.Logf("width=%d mode=%s site=%s n=%d p50=%.3f p95=%.3f p99=%.3f max=%.3f us", size[0], context.name, key, len(ns), float64(ns[len(ns)/2])/1e3, float64(ns[len(ns)*95/100])/1e3, float64(ns[len(ns)*99/100])/1e3, float64(ns[len(ns)-1])/1e3)
			}
		}
		baseline.Close()
		current.Close()
	}
}
