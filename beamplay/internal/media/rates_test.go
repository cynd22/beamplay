package media

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBogusHeaderMeasuredIntervalsAndBFrames(t *testing.T) {
	pts := make([]int64, 300)
	for i := range pts {
		pts[i] = int64(math.Round(float64(i) * 1001 / 24))
	}
	for i := 0; i+2 < len(pts); i += 3 {
		pts[i], pts[i+2] = pts[i+2], pts[i]
	}
	observed, set, vfr := IdentifyRates(pts, Rate{1, 1000}, Rate{500, 21})
	if vfr || SnapRate(observed) != (Rate{24000, 1001}) || len(set) != 1 || set[0] != (Rate{24000, 1001}) {
		t.Fatalf("observed %s set %v vfr%t", observed, set, vfr)
	}
}
func TestMixed24And30RateSet(t *testing.T) {
	pts := make([]int64, 240)
	var elapsed float64
	for i := range pts {
		pts[i] = int64(math.Round(elapsed))
		if i < 120 {
			elapsed += 1001.0 / 24
		} else {
			elapsed += 1001.0 / 30
		}
	}
	_, set, vfr := IdentifyRates(pts, Rate{1, 1000}, Rate{30000, 1001})
	if !vfr || len(set) != 2 || set[0] != (Rate{24000, 1001}) || set[1] != (Rate{30000, 1001}) {
		t.Fatalf("mixed set%v vfr%t", set, vfr)
	}
}

func TestBogusContainerRateIntegration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rate.mkv")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=s=128x96:r=24000/1001", "-t", "4", "-c:v", "ffv1", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("encode %v %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Change Matroska DefaultDuration to 42 ms (500/21 fps), leaving actual
	// packets' 41/42 ms PTS unchanged, reproducing the spec's bogus header.
	index := bytes.Index(data, []byte{0x23, 0xe3, 0x83, 0x84})
	if index < 0 {
		t.Fatal("DefaultDuration missing")
	}
	binary.BigEndian.PutUint32(data[index+4:index+8], 42_000_000)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	m := d.Metadata()
	if m.SourceRate != (Rate{500, 21}) {
		t.Fatalf("fixture header %s", m.SourceRate)
	}
	if m.FrameRate != (Rate{24000, 1001}) || m.Cadence != Progressive {
		t.Fatalf("measured %+v", m)
	}
}

func TestRealSourceClipsTagsRateSetsAndDecode(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "testclips", "real", "*.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Skip("needs local progressive film, DVD-upscale or variable-rate animation clips; see testclips/MANIFEST.md")
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			d, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			m := d.Metadata()
			name := filepath.Base(path)
			if len(m.RateSet) == 0 || m.FrameRate.Num == 0 || m.ColorReason == "" || m.RateReason == "" {
				t.Fatalf("missing evidence %+v", m)
			}
			if strings.HasPrefix(name, "film-hd-") && (m.Color.Matrix != "bt709" || m.Color.Primaries != "bt709") {
				t.Fatalf("untagged HD %+v", m.Color)
			}
			if strings.HasPrefix(name, "dvd-upscale-") && (m.Color.Matrix != "smpte170m" || m.Color.Primaries != "smpte170m") {
				t.Fatalf("untagged SD upscale %+v", m.Color)
			}
			if name == "animation-hd-vfr-opening.mkv" && (m.Cadence != Variable || len(m.RateSet) != 2) {
				t.Fatalf("Mixed 24/30 not detected %+v", m)
			}
			for i := 0; i < 10; i++ {
				f, err := d.Next()
				if err != nil {
					t.Fatal(err)
				}
				if f.Metadata().Color != m.Color {
					t.Errorf("resolved tags lost: frame%+v metadata%+v", f.Metadata().Color, m.Color)
				}
				f.Close()
			}
			t.Logf("header=%s measured=%s rate_set=%v cadence=%s color=%+v reason=%s", m.SourceRate, m.FrameRate, m.RateSet, m.Cadence, m.Color, m.ColorReason)
		})
	}
}

func TestUntaggedSDSeriesOverride(t *testing.T) {
	path := filepath.Join("..", "..", "..", "testclips", "real", "dvd-upscale-nearblack-sea.mkv")
	if _, err := os.Stat(path); err != nil {
		t.Skip("needs a local untagged NTSC DVD-upscale clip fading from black to dark sea; see testclips/MANIFEST.md")
	}
	d, err := OpenWithOptions(path, OpenOptions{ColorProfile: "pal"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if m := d.Metadata(); m.Color.Primaries != "bt470bg" || m.Color.Matrix != "bt470bg" {
		t.Fatalf("PALoverride %+v", m)
	}
	f, err := d.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Metadata().Color.Primaries != "bt470bg" {
		t.Fatal("override only changed metadata, not AVFrame")
	}
}

func TestArbitraryPathBytes(t *testing.T) {
	contents, err := os.ReadFile(clip(t, "t1_pq_steps.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "SMB_\uf029_"+string([]byte{0xff})+".mkv")
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	f, err := d.Next()
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}
