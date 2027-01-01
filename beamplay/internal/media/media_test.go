package media

import (
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSnapRate(t *testing.T) {
	for _, tt := range []struct{ in, want Rate }{
		{Rate{19001, 317}, Rate{60000, 1001}},
		{Rate{60000, 1001}, Rate{60000, 1001}},
		{Rate{24000, 1001}, Rate{24000, 1001}},
		{Rate{2997, 100}, Rate{30000, 1001}},
		{Rate{24, 1}, Rate{24, 1}},
		{Rate{59, 1}, Rate{59, 1}},
		{Rate{0, 0}, Rate{}},
	} {
		if got := SnapRate(tt.in); got != tt.want {
			t.Errorf("snap %s = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func clip(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join("..", "..", "..", "phase0", "clips", name)
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("required headless fixture %s missing; run sh tools/phase0/make_patterns.sh phase0/clips: %v", name, err)
	}
	return p
}

func TestPhase0ClipsMetadataAndDecode(t *testing.T) {
	cases := []struct {
		name                        string
		width, height               int
		fps                         Rate
		matrix, transfer, primaries string
		cadence                     Cadence
		sar                         Rate
	}{
		{"t1_pq_steps.mkv", 960, 540, Rate{24, 1}, "bt2020nc", "smpte2084", "bt2020", Progressive, Rate{1, 1}},
		{"t4_temporal_linearity_240.mkv", 960, 540, Rate{240, 1}, "bt2020nc", "smpte2084", "bt2020", Progressive, Rate{1, 1}},
		{"m10_pq_nearblack.mkv", 960, 540, Rate{24, 1}, "bt2020nc", "smpte2084", "bt2020", Progressive, Rate{1, 1}},
		{"t2_checker_1px.png", 3840, 2160, Rate{25, 1}, "gbr", "iec61966-2-1", "bt709", Progressive, Rate{1, 1}},
		{"t6_scanlines_480p.mkv", 720, 480, Rate{60000, 1001}, "smpte170m", "bt709", "smpte170m", Progressive, Rate{8, 9}},
		{"m_scroll_5994p.mkv", 1920, 1080, Rate{60000, 1001}, "bt709", "bt709", "bt709", Progressive, Rate{1, 1}},
		{"m_scroll_23976p.mkv", 1920, 1080, Rate{24000, 1001}, "bt709", "bt709", "bt709", Progressive, Rate{1, 1}},
		{"m_480i.mkv", 720, 480, Rate{60000, 1001}, "smpte170m", "bt709", "smpte170m", Interlaced, Rate{8, 9}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			d, err := Open(clip(t, tt.name))
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			m := d.Metadata()
			if m.Width != tt.width || m.Height != tt.height || m.FrameRate != tt.fps || m.Cadence != tt.cadence || m.SAR != tt.sar {
				t.Errorf("stream metadata %+v", m)
			}
			if m.Color.Matrix != tt.matrix || m.Color.Transfer != tt.transfer || m.Color.Primaries != tt.primaries {
				t.Errorf("stream colors %+v", m.Color)
			}
			if m.DecodePath != "software" || m.DecodeReason == "" {
				t.Error("fallback not explicit")
			}
			var previous time.Duration
			count := 0
			for count < 30 {
				f, err := d.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				fm := f.Metadata()
				if f.AVFrame() == nil {
					t.Fatal("nil AVFrame")
				}
				if fm.Width != tt.width || fm.Height != tt.height {
					t.Errorf("frame size %+v", fm)
				}
				if count > 0 && (!fm.HasPTS || fm.Timestamp <= previous) {
					t.Fatalf("nonmonotonic PTS previous %s frame %+v", previous, fm)
				}
				if tt.cadence == Interlaced && fm.Interlaced {
					t.Fatal("bwdif output still interlaced")
				}
				if tt.name != "t2_checker_1px.png" && (fm.Color.Matrix != tt.matrix || fm.Color.Transfer != tt.transfer || fm.Color.Primaries != tt.primaries) {
					t.Errorf("frame color lost: %+v", fm.Color)
				}
				previous = fm.Timestamp
				count++
				f.Close()
				f.Close()
			}
			if count == 0 {
				t.Fatal("no frames")
			}
			if tt.cadence == Interlaced {
				want := time.Duration(float64(count-1) * float64(time.Second) / tt.fps.Float64())
				if math.Abs(float64(previous-want)) > float64(2*time.Millisecond) {
					t.Errorf("field rate PTS end %s, want %s", previous, want)
				}
			}
		})
	}
}

func TestDecodeDrainAndSeek(t *testing.T) {
	d, err := Open(clip(t, "t1_pq_steps.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	f, err := d.Next()
	if err != nil {
		t.Fatal(err)
	}
	// Outstanding frames survive seeks/flushes because they own AVBuffer refs.
	pointer := f.AVFrame()
	for i := 0; i < 100; i++ {
		target := time.Duration((i*137)%19000) * time.Millisecond
		if err := d.Seek(target); err != nil {
			t.Fatal(err)
		}
		next, err := d.Next()
		if err != nil {
			t.Fatal(err)
		}
		if next.Metadata().Timestamp < target {
			t.Errorf("seek preroll escaped: got %s target %s", next.Metadata().Timestamp, target)
		}
		next.Close()
	}
	if f.AVFrame() != pointer {
		t.Fatal("seek invalidated retained frame")
	}
	f.Close()
	if err := d.Seek(0); err != nil {
		t.Fatal(err)
	}
	frames := 0
	for {
		f, err := d.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		frames++
		f.Close()
	}
	if frames != 480 {
		t.Errorf("drained %d frames, want 480", frames)
	}
	if _, err := d.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("repeat EOF: %v", err)
	}
	d.Close()
	d.Close()
	if _, err := d.Next(); err == nil {
		t.Fatal("closed decoder accepted Next")
	}
}

func TestClassify(t *testing.T) {
	progressive := make([]FrameMetadata, 60)
	for i := range progressive {
		progressive[i] = FrameMetadata{HasPTS: true, Timestamp: time.Duration(i) * time.Second / 30}
	}
	if got := Classify(progressive, Rate{30, 1}, 1); got != Progressive {
		t.Fatal(got)
	}
	for i := range progressive {
		progressive[i].Interlaced = true
	}
	if got := Classify(progressive, Rate{30000, 1001}, 2); got != Interlaced {
		t.Fatal(got)
	}
	for i := range progressive {
		switch i % 5 {
		case 1:
			progressive[i].IDetRepeat = "top"
		case 3:
			progressive[i].IDetRepeat = "bottom"
		}
	}
	if got := Classify(progressive, Rate{30000, 1001}, 2); got != Telecine {
		t.Fatal(got)
	}
	vfr := make([]FrameMetadata, 60)
	for i := range vfr {
		vfr[i] = FrameMetadata{HasPTS: true, Timestamp: time.Duration(i) * time.Second / 20}
		if i%2 == 1 {
			vfr[i].Timestamp += 10 * time.Millisecond
		}
	}
	if got := Classify(vfr, Rate{20, 1}, 1); got != Variable {
		t.Fatal(got)
	}
}

func TestHardTelecineInverse(t *testing.T) {
	// Encoding fixtures via FFmpeg is independent of in-process media decoding.
	path := filepath.Join(t.TempDir(), "telecine.mkv")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=s=320x240:r=24000/1001", "-vf", "telecine=pattern=23,setfield=tff", "-t", "3", "-c:v", "ffv1", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture encode: %v %s", err, out)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if m := d.Metadata(); m.Cadence != Telecine || m.FrameRate != (Rate{24000, 1001}) {
		t.Fatalf("telecine metadata %+v", m)
	}
	count := 0
	for {
		f, err := d.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if f.Metadata().Interlaced {
			t.Error("IVTC output marked interlaced")
		}
		f.Close()
		count++
	}
	if count < 70 || count > 73 {
		t.Errorf("3 second IVTC output %d frames", count)
	}
}

func TestInvalidInput(t *testing.T) {
	if _, err := Open("does-not-exist"); err == nil {
		t.Fatal("missing input accepted")
	}
	path := filepath.Join(t.TempDir(), "corrupt.mkv")
	if err := os.WriteFile(path, []byte("not media"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("corrupt input accepted")
	}
}

func TestNormalizedLuma8And10Bit(t *testing.T) {
	for _, name := range []string{"t6_scanlines_480p.mkv", "t1_pq_steps.mkv"} {
		d, err := Open(clip(t, name))
		if err != nil {
			t.Fatal(err)
		}
		f, err := d.Next()
		if err != nil {
			d.Close()
			t.Fatal(err)
		}
		pixels, w, h, err := f.Luma()
		if err != nil {
			f.Close()
			d.Close()
			t.Fatal(err)
		}
		if len(pixels) != w*h {
			t.Fatal("incorrect luma dimensions")
		}
		// Pattern generation converts full-range gray 16/235 into limited-range
		// YUV: round(16+gray*219/255) gives code values 30/218.
		want := 30.0 / 255
		if name == "t1_pq_steps.mkv" {
			want = 64.0 / 1023
		}
		if math.Abs(float64(pixels[0])-want) > 1e-7 {
			t.Errorf("%s black code %g, want %g", name, pixels[0], want)
		}
		if name == "t6_scanlines_480p.mkv" && math.Abs(float64(pixels[w])-218.0/255) > 1e-7 {
			t.Errorf("8-bit stripe %g", pixels[w])
		}
		f.Close()
		d.Close()
	}
}

func TestNormalizedLuma16Bit(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "gray.raw")
	path := filepath.Join(dir, "gray.mkv")
	if err := os.WriteFile(input, []byte{0, 0, 0, 128, 255, 255, 0, 4}, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-f", "rawvideo", "-pixel_format", "gray16le", "-video_size", "2x2", "-framerate", "1", "-i", input, "-frames:v", "1", "-c:v", "ffv1", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("16-bit fixture %v %s", err, out)
	}
	d, err := OpenWithOptions(path, OpenOptions{Mode: Passthrough})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	f, err := d.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pixels, w, h, err := f.Luma()
	if err != nil {
		t.Fatal(err)
	}
	if w != 2 || h != 2 {
		t.Fatal(w, h)
	}
	for i, v := range []float64{0, 32768.0 / 65535, 1, 1024.0 / 65535} {
		if math.Abs(float64(pixels[i])-v) > 1e-7 {
			t.Errorf("pixel%d %g, want%g", i, pixels[i], v)
		}
	}
}
