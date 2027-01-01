package player

import (
	"beamplay/internal/picture"
	"beamplay/internal/testenv"
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"beamplay/internal/gpu"
	"beamplay/internal/media"
)

// the picture worker renders through a FrameLease waited on with
// fences. Same pixels as the C compatibility path, no lease left pending, and
// a cancelled ctx (Esc) returns at once with the in-flight render drained.
func TestRenderAVMatchesCompatAndHonoursCancel(t *testing.T) {
	testenv.RequireGPU(t)
	path := phase0Clip(t, "m_scroll_23976p.mkv")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d, err := gpu.New()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	dec, err := media.Open(path)
	if err != nil {
		t.Fatalf("headless fixture: %v", err)
	}
	defer dec.Close()
	f, err := dec.Next()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const w, h = 1920, 1080
	var tex [2]*gpu.Texture
	for i := range tex {
		if tex[i], err = d.NewTexture(w, h, 16); err != nil {
			t.Fatal(err)
		}
		defer tex[i].Close()
	}
	if err := d.RenderAVFrame(tex[0], f.AVFrame(), 0, 0, w, h); err != nil {
		t.Fatal(err)
	}
	if err := picture.RenderAV(context.Background(), d, tex[1], f.AVFrame(), 0, 0, w, h, nil, gpu.Deband{}); err != nil {
		t.Fatal(err)
	}
	if d.Diagnostics().PendingFrame {
		t.Fatal("lease still pending after picture.RenderAV")
	}
	want, err := tex[0].Readback()
	if err != nil {
		t.Fatal(err)
	}
	got, err := tex[1].Readback()
	if err != nil {
		t.Fatal(err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("texel %d: %g via lease, %g via compat", i/4, got[i], want[i])
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	err = picture.RenderAV(ctx, d, tex[1], f.AVFrame(), 0, 0, w, h, nil, gpu.Deband{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled render: %v", err)
	}
	if took := time.Since(start); took > picture.LeaseDrain+100*time.Millisecond {
		t.Fatalf("cancelled render took %v", took)
	}
	if d.Diagnostics().PendingFrame {
		t.Fatal("cancelled render left its lease pending")
	}
}
