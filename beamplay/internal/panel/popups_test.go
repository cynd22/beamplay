package panel

import (
	"image"
	"strings"
	"testing"
)

func TestPlaybackMenuAndToastLayout(t *testing.T) {
	kit, err := NewPlaybackBar()
	if err != nil {
		t.Fatal(err)
	}
	defer kit.Close()
	rows := []MenuRow{
		{Label: "audio track", Submenu: true},
		{Label: "subtitles", Active: true},
		{Label: "next", Disabled: true},
		{Label: "close"},
	}
	notice := Toast{Text: "beam off · " + strings.Repeat("missed presents\n", 60), Alarm: true}
	for _, size := range []image.Point{image.Pt(3840, 2160), image.Pt(1280, 720), image.Pt(320, 180)} {
		canvas := image.Rectangle{Max: size}
		for _, point := range []image.Point{{}, size.Div(2), size} {
			rect, menu := kit.MenuImage(size, point, rows, 0, 0)
			toastRect, toast := kit.ToastImage(size, notice)
			if menu == nil || toast == nil || !rect.In(canvas) || !toastRect.In(canvas) ||
				rect.Overlaps(BarRect(size)) || toastRect.Overlaps(BarRect(size)) || toastRect.Overlaps(rect) ||
				menu.Bounds().Size() != rect.Size() || toast.Bounds().Size() != toastRect.Size() {
				t.Fatalf("%v anchor %v menu %v toast %v", size, point, rect, toastRect)
			}
		}
	}
	size := image.Pt(3840, 2160)
	_, alarm := kit.ToastImage(size, notice)
	_, normal := kit.ToastImage(size, Toast{Text: notice.Text})
	_, menu := kit.MenuImage(size, size.Div(2), rows, 0, 0)
	hasAlarm := func(img *image.RGBA) bool {
		for y := range img.Bounds().Dy() {
			for x := range img.Bounds().Dx() {
				if img.RGBAAt(x, y) == sqAlarm {
					return true
				}
			}
		}
		return false
	}
	if !hasAlarm(alarm) || hasAlarm(normal) || hasAlarm(menu) {
		t.Fatal("alarm colour should appear only on the alarm notice")
	}
	if line := fitLine(kit.value, "very\n"+strings.Repeat("long ", 12), 180); strings.ContainsAny(line, "\r\n") || !strings.HasSuffix(line, "…") {
		t.Fatalf("notice line %q", line)
	}
}
