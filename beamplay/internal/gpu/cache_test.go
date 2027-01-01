package gpu

import (
	"beamplay/internal/testenv"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestShaderCachePayloadRejectsOutOfBoundsObjects(t *testing.T) {
	// pl_cache_save from libplacebo 7.360.1, with a 3-byte and a 5-byte object.
	valid, err := hex.DecodeString("706c5f63616368650100000002000000" +
		"88776655443322110300000000000000011255b5a3656e36a1a2a300" +
		"11223344556677880500000000000000b1a7b5f9831c4027b1b2b3b4b5000000")
	if err != nil {
		t.Fatal(err)
	}
	if !validShaderCachePayload(valid) {
		t.Fatal("valid libplacebo snapshot rejected")
	}

	const lastSizeOffset, lastDataOffset = 52, 68
	for _, tc := range []struct {
		name  string
		size  uint64
		bytes int
	}{
		{"huge-size", 1 << 62, 8},
		{"one-byte-past-end", 9, 8},
		{"missing-padding", 5, 7},
		{"over-object-limit-within-file", 16*1024*1024 + 1, 16*1024*1024 + 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := make([]byte, lastDataOffset+tc.bytes)
			copy(payload, valid)
			binary.NativeEndian.PutUint64(payload[lastSizeOffset:], tc.size)
			if validShaderCachePayload(payload) {
				t.Fatal("invalid object accepted after valid first object")
			}
		})
	}
}

func TestShaderCacheRoundTripPixels(t *testing.T) {
	testenv.RequireGPU(t)
	var cache []byte
	var want [][]float32
	var identity string
	var savedSignature uint64
	for _, load := range []bool{false, true} {
		if !t.Run(fmt.Sprintf("load=%t", load), func(t *testing.T) {
			d := device(t)
			if !load {
				identity = d.ShaderCacheIdentity()
			} else if d.ShaderCacheIdentity() != identity {
				t.Fatal("device identity changed")
			}
			if !d.LoadShaderCache(cache) {
				t.Fatal("cache rejected")
			}
			if load && d.ShaderCacheSignature() != savedSignature {
				t.Fatal("cache entries did not survive serialization")
			}
			s := specialFixture(t, d, 16, 16, true)
			cases := [][3]int{{0, 0, 0}, {0, 0, 1}, {0, 1, 0}, {0, 1, 1}, {0, 1, 2}}
			target := texture(t, d, 16, 16, 16)
			img := image.NewRGBA(image.Rect(0, 0, 16, 16))
			img.SetRGBA(0, 0, color.RGBA{100, 50, 25, 160})
			for _, visible := range []bool{false, true} {
				if visible {
					if err := d.SetInterface(img); err != nil {
						t.Fatal(err)
					}
				}
				for _, counted := range []bool{false, true} {
					for i, idx := range cases {
						p := s.p
						p.CountClamps, p.Phase = counted, .3
						p.Halos = [3]*Texture{s.halos[idx[0]], s.halos[idx[1]], s.halos[idx[2]]}
						for program := range 3 {
							if err := d.refresh(target, s.fields[idx[0]], s.fields[idx[1]], s.fields[idx[2]], p, program); err != nil {
								t.Fatal(err)
							}
							px, err := target.Readback()
							if err != nil {
								t.Fatal(err)
							}
							if !load {
								want = append(want, px)
							} else {
								if j := firstDifferentCachePixel(px, want[0]); j >= 0 {
									t.Fatalf("visible=%t counted=%t pattern=%d program=%d component=%d differs", visible, counted, i, program, j)
								}
								want = want[1:]
							}
						}
					}
				}
			}
			d.Finish()
			if clamps := d.PollClamps(); clamps.Failed || clamps.Completed != 30 {
				t.Fatalf("counted programs did not retire: %+v", clamps)
			}
			cache = d.SaveShaderCache()
			if len(cache) == 0 {
				t.Fatal("empty serialized cache")
			}
			savedSignature = d.ShaderCacheSignature()
		}) {
			return
		}
	}
}

func firstDifferentCachePixel(got, want []float32) int {
	for i, v := range got {
		if math.Float32bits(v) != math.Float32bits(want[i]) {
			return i
		}
	}
	return -1
}

func TestShaderCacheSeparatesSourceAndTargetFormat(t *testing.T) {
	testenv.RequireGPU(t)
	draw := func(header string, bits int, cache []byte, red float32) []byte {
		t.Helper()
		d, err := newWithHeader(Options{}, header)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { closeTestDevice(d) })
		if !d.LoadShaderCache(cache) {
			t.Fatal("cache rejected")
		}
		const w, h = 16, 16
		s := specialFixture(t, d, w, h, false)
		out := texture(t, d, w, h, bits)
		px := refreshPixels(t, d, out, s.fields, s.p)
		for i := 0; i < len(px); i += 4 {
			if px[i] != red || px[i+1] != .25 || px[i+2] != .5 || px[i+3] != 1 {
				t.Fatalf("target=%d want RGBA=[%g .25 .5 1], got %v", bits, red, px[i:i+4])
			}
		}
		return d.SaveShaderCache()
	}
	header := func(red float32) string {
		return fmt.Sprintf("vec4 beamplay(ivec2 pixel) { return vec4(%.3f, 0.25, 0.5, 1.0); }\n", red)
	}
	cache := draw(header(.125), 16, nil, .125)
	if len(cache) == 0 {
		t.Fatal("empty serialized cache")
	}
	draw(header(.75), 16, cache, .75)
	draw(header(.125), 32, cache, .125)
}

func TestShaderCacheCorruptionFallsBack(t *testing.T) {
	d := device(t)
	d.LoadShaderCache(nil)
	emptySignature := d.ShaderCacheSignature()
	if d.LoadShaderCache([]byte("truncated shader cache")) {
		t.Fatal("corrupt cache accepted")
	}
	if d.Failed() || d.ShaderCacheSignature() != emptySignature {
		t.Fatal("cache corruption failed GPU or left imported entries")
	}
	target, fields := uploadFields(t, d, 16, 64, balanceFields(16, 64, false))
	_ = refreshPixels(t, d, target, fields, RefreshParameters{FPH: 4, Gain: .7, Beam: true})
	if d.ShaderCacheSignature() == emptySignature {
		t.Fatal("fallback did not compile/cache")
	}
}
