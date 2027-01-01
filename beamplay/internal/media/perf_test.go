package media

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

var performanceClips = []string{"t6_scanlines_480p.mkv", "m_scroll_23976p.mkv"}

func performanceClip(b *testing.B, name string) string {
	b.Helper()
	path := filepath.Join("..", "..", "..", "phase0", "clips", name)
	if _, err := os.Stat(path); err != nil {
		b.Fatal(err)
	}
	return path
}

// Open includes the normal cadence and rate probes and the first delivered
// picture; no GPU or window. Existing phase0 FFV1 fixtures, warm filesystem.
func BenchmarkMediaOpen(b *testing.B) {
	for _, name := range performanceClips {
		b.Run(name, func(b *testing.B) {
			path := performanceClip(b, name)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				d, err := Open(path)
				if err != nil {
					b.Fatal(err)
				}
				f, err := d.Next()
				if err != nil {
					d.Close()
					b.Fatal(err)
				}
				f.Close()
				d.Close()
			}
		})
	}
}

// Frames excludes opening/probes and includes frame metadata and release.
// EOF rewinds are included; repeated runs use the same original clips.
func BenchmarkMediaFrames(b *testing.B) {
	for _, name := range performanceClips {
		b.Run(name, func(b *testing.B) {
			d, err := OpenWithOptions(performanceClip(b, name), OpenOptions{Mode: Passthrough, DisableProbes: true})
			if err != nil {
				b.Fatal(err)
			}
			defer d.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f, err := d.Next()
				if err == io.EOF {
					if err = d.Seek(0); err == nil {
						f, err = d.Next()
					}
				}
				if err != nil {
					b.Fatal(err)
				}
				f.Close()
			}
		})
	}
}
