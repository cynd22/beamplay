package subs

import (
	"beamplay/internal/media"
	"beamplay/internal/subs/subtest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFansubLookupFailureFallsBackToFileStyling(t *testing.T) {
	font, err := os.ReadFile(subtest.Font)
	if err != nil {
		t.Skip(err)
	}
	path := filepath.Join(t.TempDir(), "sign.ass")
	if err := os.WriteFile(path, []byte(subtest.Script), 0600); err != nil {
		t.Fatal(err)
	}
	attachments := []media.Attachment{{Name: "attached.ttf", Data: font}}
	cfg := Config{FrameWidth: 320, FrameHeight: 240, StorageWidth: 320, StorageHeight: 240, NoSystemFonts: true}
	choice := Choice{Source: "file", File: path}
	want, err := Open(choice, attachments, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer want.Close()
	log, err := os.CreateTemp(t.TempDir(), "fallback.log")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	stderr := os.Stderr
	os.Stderr = log
	t.Cleanup(func() { os.Stderr = stderr })
	cfg.Style, cfg.Font = "fansub90s", "DejaVu Sans"
	calls := 0
	got, err := openWithFansub(choice, attachments, cfg, func(*Renderer, string) bool {
		calls++
		return false
	})
	os.Stderr = stderr
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	text, err := os.ReadFile(log.Name())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || strings.TrimSpace(string(text)) != "subtitles: fansub font lookup failed; falling back to file styling" {
		t.Fatalf("lookup calls=%d, log=%q", calls, text)
	}
	if got.Fonts() != 1 || got.Events() != want.Events() {
		t.Fatalf("fallback lost attachment or events: fonts=%d, events=%d", got.Fonts(), got.Events())
	}
	for _, at := range []time.Duration{1500 * time.Millisecond, 1600 * time.Millisecond} {
		want.Render(at)
		got.Render(at)
		a, aw, ah, ar, ap := want.Overlay()
		b, bw, bh, br, bp := got.Overlay()
		if len(ap) == 0 || !reflect.DeepEqual(a, b) || !reflect.DeepEqual(ap, bp) || aw != bw || ah != bh || ar != br {
			t.Fatal("fallback differs from rendered file styling")
		}
	}
}
