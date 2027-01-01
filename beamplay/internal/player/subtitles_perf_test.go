package player

import (
	"beamplay/internal/gpu"
	"beamplay/internal/media"
	"beamplay/internal/subs"
	"beamplay/internal/subs/subtest"
	"beamplay/internal/testenv"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func performanceSubtitles(t testing.TB, width int, effect string) *subs.Renderer {
	t.Helper()
	subtest.RequireFont(t)
	font, err := os.ReadFile(subtest.Font)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(subtest.Script, `\pos(240,60)`, effect, 1)
	path := filepath.Join(t.TempDir(), "animation.ass")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := subs.Open(subs.Choice{Source: "file", File: path}, []media.Attachment{
		{Name: "font.ttf", Data: font},
	}, subs.Config{FrameWidth: width, FrameHeight: width * 3 / 4,
		StorageWidth: 320, StorageHeight: 240, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

var subtitleEffects = []struct{ name, tags string }{
	{"still", `\pos(240,60)`},
	{"move", `\move(100,60,240,60)`},
	{"fade", `\pos(240,60)\fad(500,500)`},
}

// Includes libass, CPU atlas packing and GPU upload. No window or presentation.
// Run separately built baseline/candidate test binaries in at least five pairs.
func BenchmarkSubtitlePrepare(b *testing.B) {
	testenv.RequireGPU(b)
	for _, width := range []int{720, 1920} {
		for _, effect := range subtitleEffects {
			b.Run(fmt.Sprintf("%d/%s", width, effect.name), func(b *testing.B) {
				d, err := gpu.New()
				if err != nil {
					b.Fatal(err)
				}
				defer d.Close()
				o, err := d.NewOverlay()
				if err != nil {
					b.Fatal(err)
				}
				defer o.Close()
				p := pictureSubs{renderer: performanceSubtitles(b, width, effect.tags), overlay: o}
				for i := range 24 {
					if _, err := p.prepare(io.Discard, time.Second+time.Duration(i)*time.Second/24); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := p.prepare(io.Discard, time.Second+time.Duration(i%24)*time.Second/24); err != nil || p.failed {
						b.Fatalf("prepare: %v (failed=%t)", err, p.failed)
					}
				}
			})
		}
	}
}

// The optional baseline is produced by this exact test on the original code.
// It covers atlas contents, packing, colours, geometry, hide/seek and resize.
func TestSubtitleAnimationBytes(t *testing.T) {
	var lines []string
	for _, effect := range subtitleEffects {
		r := performanceSubtitles(t, 720, effect.tags)
		for _, width := range []int{720, 1920, 720} {
			r.Resize(width, width*3/4)
			for _, ms := range []int{0, 1000, 1042, 1250, 1500, 1750, 1999, 2000, 1500} {
				r.Render(time.Duration(ms) * time.Millisecond)
				a, w, h, rows, parts := r.Overlay()
				data, err := json.Marshal([]any{a, w, h, rows, parts})
				if err != nil {
					t.Fatal(err)
				}
				lines = append(lines, fmt.Sprintf("%s/%d/%d %x", effect.name, width, ms, sha256.Sum256(data)))
			}
		}
	}
	actual := strings.Join(lines, "\n") + "\n"
	if path := os.Getenv("BEAMPLAY_SUBS_PERF_BASELINE"); path != "" {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if actual != string(want) {
			t.Fatal("subtitle animation bytes differ from baseline")
		}
	}
	t.Log("subtitle animation fingerprints:\n" + actual)
}
