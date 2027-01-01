package gpu

import (
	"beamplay/internal/media"
	"beamplay/internal/testenv"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRealSkinDarkAndGradientColorAgainstFFmpeg(t *testing.T) {
	testenv.SkipNumericRace(t)
	files, e := filepath.Glob("../../../testclips/real/*.mkv")
	if e != nil {
		t.Fatal(e)
	}
	if len(files) == 0 {
		t.Skip("needs local clips with skin tones, dark scenes or gradients; see testclips/MANIFEST.md; synthetic colour proof still runs")
	}
	d := device(t)
	const w, h = 320, 180
	out := texture(t, d, w, h, 16)
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			reference := filepath.Join(t.TempDir(), "reference.gbrpf32le")
			dec, e := media.OpenWithOptions(file, media.OpenOptions{Mode: media.Passthrough})
			if e != nil {
				t.Fatal(e)
			}
			defer closeTestDecoder(d, dec)
			frame, e := dec.Next()
			if e != nil {
				t.Fatal(e)
			}
			defer closeTestFrame(d, frame)
			// Untagged Japanese SD uses the explicit SMPTE-C policy in media.
			// Apply those same input tags before the independent FFmpeg colour
			// conversion rather than comparing two different guessing policies.
			tags := frame.Metadata().Color
			filter := fmt.Sprintf("setparams=range=%s:color_primaries=%s:color_trc=%s:colorspace=%s,libplacebo=w=320:h=180:format=gbrpf32le:colorspace=gbr:color_primaries=bt2020:color_trc=linear:range=full:dithering=-1", tags.Range, tags.Primaries, tags.Transfer, tags.Matrix)
			c := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-i", file, "-vf", filter, "-frames:v", "1", "-f", "rawvideo", reference)
			if log, e := c.CombinedOutput(); e != nil {
				t.Fatalf("FFmpeg reference: %v %s", e, log)
			}
			if e = d.RenderAVFrame(out, frame.AVFrame(), 0, 0, w, h); e != nil {
				t.Fatal(e)
			}
			runtime.KeepAlive(frame)
			actual, e := out.Readback()
			if e != nil {
				t.Fatal(e)
			}
			raw, e := os.ReadFile(reference)
			if e != nil {
				t.Fatal(e)
			}
			n := w * h
			if len(raw) != n*12 {
				t.Fatal("wrong float reference length")
			}
			max, sum, count := 0.0, 0.0, 0
			for y := 4; y < h-4; y += 4 {
				for x := 4; x < w-4; x += 4 {
					i := y*w + x
					want := [3]float64{float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[(2*n+i)*4:]))), float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))), float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[(n+i)*4:])))}
					got := [3]float64{float64(actual[i*4]), float64(actual[i*4+1]), float64(actual[i*4+2])}
					a, b := lab2020(got), lab2020(want)
					de := math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
					max = math.Max(max, de)
					sum += de
					count++
				}
			}
			t.Logf("tags=%+v DeltaE76 max=%g mean=%g samples=%d", frame.Metadata().Color, max, sum/float64(count), count)
			if max > .2 {
				t.Fatalf("real scene colour mismatch exceeds DeltaE76 .2: %g", max)
			}
		})
	}
}
