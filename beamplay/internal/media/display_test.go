package media

import (
	"beamplay/internal/media/mediatest"
	"bytes"
	"os"
	"os/exec"
	"testing"
)

func TestDisplayGeometry(t *testing.T) {
	base := mediatest.DisplayBase(t)
	for angle := 0; angle < 360; angle += 90 {
		for _, flip := range []bool{false, true} {
			path := mediatest.DisplayTagged(t, base, angle, flip, false)
			// Exercise direct decode and the filter path that carries bwdif output.
			for _, mode := range []Mode{Passthrough, Deinterlace} {
				d, err := OpenWithOptions(path, OpenOptions{Mode: mode})
				if err != nil {
					t.Fatal(err)
				}
				m := d.Metadata()
				if m.DisplayTurns != (4-angle/90)%4 || m.DisplayFlip != flip || m.Width != 96 || m.Height != 64 {
					t.Fatalf("angle %d flip %t mode %s: %+v", angle, flip, mode, m)
				}
				w, h, sar := m.DisplayGeometry()
				if angle%180 == 0 && (w != 96 || h != 64 || sar != (Rate{4, 3})) ||
					angle%180 != 0 && (w != 64 || h != 96 || sar != (Rate{3, 4})) {
					t.Fatalf("display %dx%d SAR %v", w, h, sar)
				}
				f, err := d.Next()
				if err != nil {
					t.Fatal(err)
				}
				if fm := f.Metadata(); fm.Width != 96 || fm.Height != 64 {
					t.Fatalf("decode dimensions changed: %+v", fm)
				}
				f.Close()
				d.Close()
			}
		}
	}
}

func TestDisplayMatrixIgnored(t *testing.T) {
	if path := os.Getenv("BEAMPLAY_TEST_DISPLAY_MATRIX"); path != "" {
		d, err := OpenWithOptions(path, OpenOptions{Mode: Passthrough})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if m := d.Metadata(); m.DisplayTurns != 0 || m.DisplayFlip {
			t.Fatalf("unsupported matrix applied: %+v", m)
		}
		for range 2 {
			f, err := d.Next()
			if err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
		if err := d.Seek(0); err != nil {
			t.Fatal(err)
		}
		f, err := d.Next()
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		return
	}
	base := mediatest.DisplayBase(t)
	identity := [9]int32{65536, 0, 0, 0, 65536, 0, 0, 0, 1 << 30}
	for _, kind := range []string{"angle", "scale", "shear", "perspective", "singular"} {
		t.Run(kind, func(t *testing.T) {
			m := identity
			switch kind {
			case "angle":
				m[0], m[1], m[3], m[4] = 46341, 46341, -46341, 46341
			case "scale":
				m[0] *= 2
			case "shear":
				m[1] = 16384
			case "perspective":
				m[2] = 1024
			case "singular":
				m[0], m[4] = 0, 0
			}
			path := mediatest.DisplayMatrix(t, base, m)
			cmd := exec.Command(os.Args[0], "-test.run=^TestDisplayMatrixIgnored$", "-test.v")
			cmd.Env = append(os.Environ(), "BEAMPLAY_TEST_DISPLAY_MATRIX="+path)
			out, err := cmd.CombinedOutput()
			if err != nil || bytes.Count(out, []byte("event=display-transform-ignored")) != 1 {
				t.Fatalf("want one diagnostic across decode/seek: %v\n%s", err, out)
			}
		})
	}
}
