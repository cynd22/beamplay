package player

import (
	"beamplay/internal/clock"
	"beamplay/internal/config"
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/media"
	"beamplay/internal/picture"
	"beamplay/internal/testenv"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const goldenWidth, goldenHeight = 768, 576

// TestGoldenRenders pins the complete offscreen picture, including the real
// preset loader, picture passes, light budget, beam, mask, halo, PQ and dither.
// The tables are specific to this AMD GPU and RADV driver (recorded in their
// headers). When the driver changes, regenerate on master BEFORE the shader
// change under test, never regenerate on that change to make failures disappear.
//
// Two generated 4:3 RGB charts (96x72 SD and 800x600 HD) each supply
// three distinct history frames: black/near-black/mid/white flat patches,
// saturated colours, ramps, a bright box and single-pixel detail, shifted and
// colour-rotated between frames. Output is 768x576, with the preset unchanged.
// Cadence is planned normally, then only the refresh's FPH is replaced by the
// specified test ratio. All phases of 2/1, 5/2 and 12/5 are tested, plus the
// documented 2001/1000 sample below; one beam-off refresh per input set.
//
// Readback is RGBA32F, before any display. Each component is converted to the
// nearest 10-bit code with floor(float64(value)*1023+0.5), just as nearest
// UNORM10 conversion, then hashed as little-endian uint16 RGBA, row-major.
// This pins displayed code values, not sub-code float rounding. Alpha is also
// included (opaque 1023). TemporalSeed comes from beam's fixed input MSC.
//
// Default: six contrasting presets, with the ENTIRE picture/refresh sequence
// rendered twice and the two code buffers compared per case. BEAMPLAY_GOLDEN_FULL=1 covers
// the recorded presets once. The emitter preset has separate readback tests.
// BEAMPLAY_UPDATE_GOLDEN=1 rewrites the selected tier's hash table.
// BEAMPLAY_GOLDEN_DUMP=dir saves losslessly compressed code buffers for the
// golden-compare tool; buffers are deliberately not checked into the repo.
// BEAMPLAY_GOLDEN_GPU_PRIORITY=high|realtime selects the experimental startup
// priority (including permission fallback); the same hash tables still apply.
func TestGoldenRenders(t *testing.T) {
	testenv.RequireGPU(t)
	testenv.SkipNumericRace(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.NewWithOptions(gpu.Options{Priority: os.Getenv("BEAMPLAY_GOLDEN_GPU_PRIORITY")})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	info := d.ProbeInfo()
	header := fmt.Sprintf("# device: %s\n# driver: %s | %s | %d\n", info.Name, info.DriverName, info.DriverInfo, info.DriverVersion)
	t.Logf("%s", strings.TrimSpace(header))
	full, update := os.Getenv("BEAMPLAY_GOLDEN_FULL") == "1", os.Getenv("BEAMPLAY_UPDATE_GOLDEN") == "1"
	tier := "fast"
	if full {
		tier = "full"
	}
	table := filepath.Join("testdata", "golden-renders-"+tier+".sha256")
	want := map[string]string{}
	if !update {
		data, err := os.ReadFile(table)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(data, []byte(header)) {
			t.Fatalf("%s GPU/driver differs; regenerate on master before the change under test", table)
		}
		s := bufio.NewScanner(bytes.NewReader(data))
		for s.Scan() {
			if strings.HasPrefix(s.Text(), "#") || s.Text() == "" {
				continue
			}
			f := strings.Fields(s.Text())
			if len(f) != 2 || len(f[0]) != 64 || want[f[1]] != "" {
				t.Fatalf("invalid/duplicate golden row: %q", s.Text())
			}
			want[f[1]] = f[0]
		}
		if err := s.Err(); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := goldenPresets(full)
	if err != nil {
		t.Fatal(err)
	}
	sources := goldenSources(t)
	cases := goldenCases()
	got := map[string]string{}
	for _, path := range paths {
		t.Run(strings.TrimSuffix(path, ".toml"), func(t *testing.T) {
			base := config.Default()
			base.Width, base.Height = goldenWidth, goldenHeight
			base.NominalHz, base.PeakNits, base.ReferenceNits = 240, 400, 270
			cfg, err := lookPreset(filepath.Join("..", "..", "presets", filepath.FromSlash(path)), base, base)
			if err != nil {
				t.Fatal(err)
			}
			for _, src := range sources {
				t.Run(src.name, func(t *testing.T) {
					// Retain only this preset/input's first rendering (~127 MiB),
					// so repeatability includes picture rendering, not just Refresh.
					var first [][]byte
					repeats := 1
					if !full {
						repeats = 2
					}
					for pass := range repeats {
						goldenPictures(t, d, cfg, src.path, func(l *renderLoop) {
							for ci, c := range cases {
								key := path + "/" + src.name + "/" + c.name
								l.fph = c.fph
								s := Snapshot{Beam: c.beam, TimingReady: true, WhiteNits: cfg.WhiteNits}
								_, _, _, ok := l.beam(&s, c.msc, &cfg, &cfg, l.scanTransmission)
								if !ok || l.params.Beam != c.beam || l.params.TemporalSeed != uint32(c.msc) {
									t.Fatalf("%s: invalid beam/seed setup", key)
								}
								if err := d.Refresh(l.target, l.p.slots[0].texture, l.p.slots[1].texture, l.p.slots[2].texture, l.params); err != nil {
									t.Fatalf("%s: %v", key, err)
								}
								px, err := l.target.Readback()
								if err != nil {
									t.Fatal(err)
								}
								codes := goldenCodes(t, px)
								if pass != 0 {
									if n, maxDiff := goldenDiff(first[ci], codes); n != 0 {
										t.Errorf("%s not repeatable: %d values differ; largest difference %d codes", key, n, maxDiff)
									}
									continue
								}
								if !full {
									first = append(first, codes)
								}
								got[key] = fmt.Sprintf("%x", sha256.Sum256(codes))
								if !update && got[key] != want[key] {
									t.Errorf("%s: SHA256 got %s want %s; dump master and branch with BEAMPLAY_GOLDEN_DUMP and run golden-compare for differing-value counts and maximum code difference", key, got[key], want[key])
								}
								if dir := os.Getenv("BEAMPLAY_GOLDEN_DUMP"); dir != "" {
									goldenDump(t, filepath.Join(dir, filepath.FromSlash(key)+".rgba10.gz"), codes)
								}
							}
						})
					}
				})
			}
		})
	}
	if t.Failed() {
		return // Never bless a failed or non-repeatable render.
	}
	if !update {
		for key := range want {
			if _, ok := got[key]; !ok {
				t.Errorf("stale golden case: %s", key)
			}
		}
		t.Logf("checked %s tier: %d presets, %d cases; double rendering=%t", tier, len(paths), len(got), !full)
		return
	}
	if len(got) != len(paths)*len(sources)*len(cases) {
		t.Fatal("refusing a partial golden update; run the whole TestGoldenRenders without a subtest filter")
	}
	var keys []string
	for key := range got {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var data strings.Builder
	data.WriteString(header)
	data.WriteString("# SHA256 of nearest-10-bit RGBA uint16 little-endian, 768x576\n")
	for _, key := range keys {
		fmt.Fprintf(&data, "%s  %s\n", got[key], key)
	}
	if err := os.MkdirAll(filepath.Dir(table), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := os.CreateTemp(filepath.Dir(table), ".golden-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(data.String())
	closeErr := file.Close()
	for _, err := range []error{writeErr, closeErr} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(file.Name(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file.Name(), table); err != nil {
		t.Fatal(err)
	}
	t.Logf("updated %s: %d presets, %d cases", table, len(paths), len(got))
}

func goldenPresets(full bool) ([]string, error) {
	if !full {
		// Comfort uses minimum flash/seam softening instead of decay.
		// HD everything adds RGB mask/colour/glass and skips HD scanlines.
		return []string{"sd480.toml", "pal576.toml", "wega480.toml", "wega576.toml", "comfort-sd.toml", "look/hd-everything.toml"}, nil
	}
	root := filepath.Join("..", "..", "presets")
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && filepath.Ext(path) == ".toml" && path != filepath.Join(root, "suggested.toml") {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			// The emitter and beam-only presets have independent readback checks.
			// Keep the recorded full tier on the same default-off looks.
			if rel != "look/sd480-qd-oled.toml" && rel != "beam-only.toml" {
				paths = append(paths, rel)
			}
		}
		return nil
	})
	return paths, err
}

type goldenCase struct {
	name string
	fph  clock.Rational
	msc  uint64
	beam bool
}

func goldenCases() []goldenCase {
	var cases []goldenCase
	for _, r := range []clock.Rational{clock.New(2, 1), clock.New(5, 2), clock.New(12, 5), clock.New(2001, 1000)} {
		var refreshes []uint64
		if r.Num == 2001 {
			// Phase numerators 0, 1, 2, 250, 500, 666, 750, 999,
			// 1000, 1001, 1250, 1334, 1500, 1750, 1999, 2000.
			// These span the repeat, include both ends, and bracket the
			// history hand-off row (row phase in beam.glsl) at top,
			// middle and bottom. MSC is the modular inverse mapping:
			// 1000 * 1999 == 1 (mod 2001). Seed stays the real MSC.
			for _, phase := range []uint64{0, 1, 2, 250, 500, 666, 750, 999, 1000, 1001, 1250, 1334, 1500, 1750, 1999, 2000} {
				refreshes = append(refreshes, phase*1999%2001)
			}
		} else {
			for m := uint64(0); m < r.Num; m++ {
				refreshes = append(refreshes, m)
			}
		}
		for _, m := range refreshes {
			cases = append(cases, goldenCase{fmt.Sprintf("fph-%d-%d/msc-%04d", r.Num, r.Den, m), r, m, true})
		}
	}
	return append(cases, goldenCase{"beam-off/msc-0042", clock.New(5, 2), 42, false})
}

// goldenPictures constructs the same picture/refresh state as playback, without
// creating a presenter, starting Run, opening a window or creating audio.
func goldenPictures(t *testing.T, d *gpu.Device, cfg config.Config, path string, run func(*renderLoop)) {
	t.Helper()
	dec, err := media.OpenWithOptions(path, media.OpenOptions{ColorProfile: cfg.ColorProfile})
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	v, err := planVariant(cfg, dec.Metadata(), cfg.Width, cfg.Height)
	if err != nil {
		t.Fatal(err)
	}
	tex, err := picture.NewTextures(d, []pictureSetup{v.setup}, cfg.Width, cfg.Height)
	defer tex.Close()
	if err != nil {
		t.Fatal(err)
	}
	var textures []*gpu.Texture
	defer func() {
		d.Finish()
		for _, x := range textures {
			x.Close()
		}
	}()
	alloc := func(w, h, bits int) *gpu.Texture {
		x, err := d.NewTexture(w, h, bits)
		if err != nil {
			t.Fatal(err)
		}
		textures = append(textures, x)
		return x
	}
	r := &NativeRenderer{Config: cfg}
	l := &renderLoop{r: r, d: d, p: &pictureState{}, w: cfg.Width, h: cfg.Height, cfgs: []config.Config{cfg}, variants: []variantPlan{v}}
	l.init()
	l.useVariant(0)
	l.frame.Width, l.frame.Height = cfg.Width, cfg.Height
	l.target = alloc(cfg.Width, cfg.Height, 32)
	l.ring = [3]int{0, 1, 2}
	l.halation = cfg.Halation > 0
	for i := range 3 {
		slot := &l.p.slots[2-i] // Decode oldest first; tex0 is the newest field.
		slot.texture = alloc(cfg.Width, cfg.Height, 16)
		if l.halation {
			slot.halo = alloc(cfg.Width/look.Downsample, cfg.Height/look.Downsample, 16)
		}
		frame, err := dec.Next()
		if err != nil {
			t.Fatal(err)
		}
		tex.Looks.FrameAt(frame.Metadata().Timestamp)
		err = drawPicture(context.Background(), d, slot.texture, slot.halo, tex.Looks, v.setup, 0, tex.Natives[0], tex.BlurFor(v.setup, tex.Natives[0]), frame.AVFrame(), nil, nil)
		d.Finish()
		frame.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	run(l)
}

func goldenCodes(t *testing.T, pixels []float32) []byte {
	t.Helper()
	codes := make([]byte, 2*len(pixels))
	for i, p := range pixels {
		if math.IsNaN(float64(p)) || math.IsInf(float64(p), 0) || p < 0 || p > 1 {
			t.Fatalf("invalid output value %d: %g", i, p)
		}
		binary.LittleEndian.PutUint16(codes[2*i:], uint16(math.Floor(float64(p)*1023+.5)))
	}
	return codes
}

func goldenDiff(a, b []byte) (count, largest int) {
	for i := 0; i < len(a); i += 2 {
		d := int(binary.LittleEndian.Uint16(a[i:])) - int(binary.LittleEndian.Uint16(b[i:]))
		if d < 0 {
			d = -d
		}
		if d != 0 {
			count++
			largest = max(largest, d)
		}
	}
	return
}

func goldenDump(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(f)
	_, writeErr := z.Write(data)
	zipErr, closeErr := z.Close(), f.Close()
	for _, err := range []error{writeErr, zipErr, closeErr} {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func goldenSources(t *testing.T) []struct{ name, path string } {
	t.Helper()
	var sources []struct{ name, path string }
	for _, src := range []struct {
		name string
		w, h int
	}{{"chart-sd", 96, 72}, {"chart-hd", 800, 600}} {
		dir := t.TempDir()
		for history := range 3 {
			var ppm bytes.Buffer
			fmt.Fprintf(&ppm, "P6\n%d %d\n255\n", src.w, src.h)
			for y := range src.h {
				for x := range src.w {
					u, v := (x+history*src.w/8)%src.w, (y+history*src.h/6)%src.h
					var rgb [3]byte
					switch {
					case v < src.h/3:
						level := [...]byte{0, 4, 16, 48, 96, 128, 192, 255}[u*8/src.w]
						rgb = [3]byte{level, level, level}
					case v < 2*src.h/3:
						rgb = [...][3]byte{{255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {0, 255, 255}, {255, 0, 255}, {255, 255, 0}}[u*6/src.w]
					case u < src.w/3:
						level := byte(((x + y + history) & 1) * 255)
						rgb = [3]byte{level, level, level}
					case u < 2*src.w/3:
						rgb = [3]byte{byte(u * 255 / src.w), byte(v * 255 / src.h), 32}
					default:
						rgb = [3]byte{8, 8, 8}
						if u > 3*src.w/4 && u < 7*src.w/8 && v > 3*src.h/4 && v < 7*src.h/8 {
							rgb = [3]byte{255, 255, 255}
						}
					}
					for c := range 3 {
						ppm.WriteByte(rgb[(c+history)%3])
					}
				}
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.ppm", history)), ppm.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		path := filepath.Join(dir, "source.mkv")
		cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-threads", "1", "-framerate", "24", "-i", filepath.Join(dir, "%d.ppm"), "-frames:v", "3", "-vf", "setsar=1", "-c:v", "ffv1", "-pix_fmt", "gbrp", "-color_primaries", "bt709", "-color_trc", "iec61966-2-1", "-colorspace", "rgb", "-color_range", "pc", path)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("synthetic source: %v\n%s", err, out)
		}
		sources = append(sources, struct{ name, path string }{src.name, path})
	}
	return sources
}
