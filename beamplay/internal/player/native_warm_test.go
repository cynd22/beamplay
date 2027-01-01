package player

import (
	"beamplay/internal/gpu"
	"beamplay/internal/testenv"
	"runtime"
	"testing"
)

func TestWarmShadersOnlyRequestedCounters(t *testing.T) {
	testenv.RequireGPU(t)
	for _, tc := range []struct {
		name           string
		count, visible bool
		want           uint64
	}{
		{"hidden", false, false, 0},
		{"hidden-counted", true, false, 15},
		{"visible", false, true, 0},
		{"visible-counted", true, true, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			d, err := gpu.New()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { d.Close() })
			makeTexture := func() *gpu.Texture {
				texture, err := d.NewTexture(16, 8, 16)
				if err != nil {
					t.Fatal(err)
				}
				// Cleanup is LIFO: textures close before their owning device.
				t.Cleanup(func() { texture.Close() })
				return texture
			}
			p := &pictureState{}
			for i := range p.slots {
				p.slots[i].texture = makeTexture()
				p.slots[i].texture.Clear(.2, .4, .6, 1)
			}
			l := renderLoop{r: &NativeRenderer{Looks: tc.visible}, d: d, p: p, target: makeTexture(),
				params: gpu.RefreshParameters{FPH: 2.5, Gain: 1, PeakNits: 1000, ReferenceNits: 203, Encode: true, CountClamps: tc.count}}
			original := l.params
			if err := l.warmShaders(); err != nil {
				t.Fatal(err)
			}
			feedback := d.PollClamps()
			if feedback.Failed || feedback.Submitted != tc.want || feedback.Completed != tc.want {
				t.Fatalf("feedback=%+v want submitted/completed=%d", feedback, tc.want)
			}
			if l.params != original {
				t.Fatal("warmup changed live refresh parameters")
			}
		})
	}
}
