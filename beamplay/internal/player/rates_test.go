package player

import (
	"beamplay/internal/config"
	"beamplay/internal/media"
	"beamplay/internal/media/mediatest"
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// The media package already checks rate measurement alone. Keep the real
// decoder-to-player boundary covered too: a rounded header must not reject
// film's 96 Hz plan or send it through the variable-rate timestamp policy.
func TestRoundedContainerRatePlaybackPlan(t *testing.T) {
	film := mediatest.Clip(t, "film", 128, 96, "24000/1001", 10, "black", 0)
	data, err := os.ReadFile(film)
	if err != nil {
		t.Fatal(err)
	}
	// Matroska's DefaultDuration is nanoseconds; leave the actual 41/42 ms
	// packet timestamps untouched. Both container rates then read 500/21.
	index := bytes.Index(data, []byte{0x23, 0xe3, 0x83, 0x84})
	if index < 0 || index+8 > len(data) {
		t.Fatal("four-byte DefaultDuration missing")
	}
	binary.BigEndian.PutUint32(data[index+4:index+8], 42_000_000)
	rounded := filepath.Join(t.TempDir(), "rounded.mkv")
	if err := os.WriteFile(rounded, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		path   string
		header media.Rate
	}{
		{film, media.Rate{Num: 24000, Den: 1001}},
		{rounded, media.Rate{Num: 500, Den: 21}},
	} {
		for _, mode := range []media.Mode{media.Auto, media.Passthrough} {
			t.Run(filepath.Base(fixture.path)+"/"+string(mode), func(t *testing.T) {
				d, err := media.OpenWithOptions(fixture.path, media.OpenOptions{Mode: mode})
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				meta := d.Metadata()
				if meta.SourceRate != fixture.header || meta.TimeBase != (media.Rate{Num: 1, Den: 1000}) {
					t.Fatalf("fixture header=%s timebase=%s", meta.SourceRate, meta.TimeBase)
				}
				if meta.FrameRate != (media.Rate{Num: 24000, Den: 1001}) || meta.Cadence != media.Progressive || trueVFR(meta) {
					t.Fatalf("measured metadata: %+v", meta)
				}
				for _, target := range []float64{0, 96, 120} {
					c := config.Default()
					c.NominalHz, c.PeakNits, c.ReferenceNits, c.CRTHz = 240, 400, 270, target
					c.FPHSlew = 0 // Assert the cadence grid before the optional seam slew.
					v, err := planVariant(c, meta, 3840, 2160)
					if err != nil {
						t.Fatal(err)
					}
					crt, flashes, fph := 96.0, 4, "5/2"
					if target == 120 {
						crt, flashes, fph = 120, 5, "2"
					}
					if v.info.Source != "24000/1001" || !v.info.Beam || v.info.CRTHz != crt || v.info.Flashes != flashes || v.info.FPH != fph || math.Abs(v.info.Speed-1.001) > 1e-12 {
						t.Fatalf("target=%g plan=%+v", target, v.info)
					}
					t.Logf("header=%s observed=%s source=%s target=%g tube=%g speed=%.6f beam=%t", meta.SourceRate, meta.ObservedRate, v.info.Source, target, v.info.CRTHz, v.info.Speed, v.info.Beam)
				}
			})
		}
	}
}
