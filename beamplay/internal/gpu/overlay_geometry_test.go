package gpu

import "testing"

// Bad geometry must be rejected before taking an atlas pointer. No native
// object is needed: these arguments should never reach the C upload at all.
func TestOverlayAtlasSizeOverflow(t *testing.T) {
	o := &Overlay{device: &Device{}}
	maxInt := int(^uint(0) >> 1)
	width := maxInt/2 + 1
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("invalid atlas geometry panicked instead of returning an error: %v (width=%d rows=4 width*rows=%d)", p, width, width*4)
		}
	}()
	if err := o.Update(nil, width, 4, 4, make([]float32, OverlayPartFloats)); err == nil {
		t.Fatal("empty atlas accepted for nonempty geometry")
	}
}

// Native dimensions must not silently narrow even when only one row is uploaded.
func TestOverlayAtlasHeightOutOfNativeRange(t *testing.T) {
	if ^uint(0)>>32 == 0 {
		t.Skip("requires 64-bit int")
	}
	o := &Overlay{device: &Device{}}
	height := int64(1)<<32 + 1
	if err := o.Update([]byte{255}, 1, int(height), 1, make([]float32, OverlayPartFloats)); err == nil || err.Error() != "invalid overlay atlas geometry" {
		t.Fatalf("out-of-range height: %v", err)
	}
}
