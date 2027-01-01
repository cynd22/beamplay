package gpu

import (
	"errors"
	"testing"
)

// As in failure_test.go, a closed device exercises the native failure gate
// without creating Vulkan objects. Both upload paths must report that failure.
func TestEmptyOverlayUpdateReportsDeviceFailure(t *testing.T) {
	o := &Overlay{device: &Device{}}
	parts := make([]float32, OverlayPartFloats)
	if err := o.Update([]byte{255}, 1, 1, 1, parts); !errors.Is(err, ErrDeviceLost) {
		t.Fatalf("nonempty failure control: got %v, want ErrDeviceLost", err)
	}
	if err := o.Update(nil, 0, 0, 0, nil); !errors.Is(err, ErrDeviceLost) {
		t.Fatalf("empty update swallowed native failure: got %v, want ErrDeviceLost", err)
	}
	for _, p := range [][]float32{nil, parts} {
		if err := o.UpdateParts(p); !errors.Is(err, ErrDeviceLost) {
			t.Fatalf("parts update swallowed native failure: got %v, want ErrDeviceLost", err)
		}
	}
}
