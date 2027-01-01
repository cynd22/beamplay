package probe

import (
	"math"
	"testing"
)

// edidWith builds a base block plus one CTA-861 extension holding the given
// data blocks.
func edidWith(blocks ...[]byte) []byte {
	e := make([]byte, 256)
	cta := e[128:]
	cta[0], cta[1] = 0x02, 0x03
	i := 4
	for _, b := range blocks {
		i += copy(cta[i:], b)
	}
	cta[2] = byte(i)
	return e
}

func TestEDIDPeakNits(t *testing.T) {
	// The reference Gigabyte MO27U2 monitor (DP-1): a colorimetry block, then HDR
	// static metadata with max CV 0x67 → 465.5 nits.
	e := edidWith([]byte{0xe3, 0x05, 0xc3, 0x01}, []byte{0xe6, 0x06, 0x0d, 0x01, 0x67, 0x4f, 0x02})
	nits, ok := EDIDPeakNits(e)
	if !ok || math.Abs(nits-465.49) > 0.01 {
		t.Fatal(nits, ok)
	}
	for name, e := range map[string][]byte{
		"no extension": make([]byte, 128),
		"no HDR block": edidWith([]byte{0xe3, 0x05, 0xc3, 0x01}),
		"max left out": edidWith([]byte{0xe3, 0x06, 0x0d, 0x01}),
		"max zero":     edidWith([]byte{0xe6, 0x06, 0x0d, 0x01, 0x00, 0x4f, 0x02}),
		"truncated":    edidWith([]byte{0xe6, 0x06, 0x0d}),
		"empty":        nil,
	} {
		if n, ok := EDIDPeakNits(e); ok {
			t.Errorf("%s: %v", name, n)
		}
	}
}
