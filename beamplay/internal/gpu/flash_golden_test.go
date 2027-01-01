package gpu

import (
	"beamplay/internal/testenv"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// TestFlashShapeGolden records every RGBA10 component BEFORE extracting
// flash_light. 4 decay x 2 minimum x 2 soften x 3 balance x 3 cadence x 7
// phases x 2 gain values = 2016 cases, each with three distinct dark/mid/bright/saturated
// history fields, masked strobed halos, black lift, PQ and fixed dither.
// Unlike hashes, retained component codes report the exact first differing
// case, pixel/channel, number of differences and maximum code difference.
// Record only on the pre-extraction commit with BEAMPLAY_RECORD_FLASH_GOLDEN=1.
// Never regenerate this fixture to make a later extraction pass.
func TestFlashShapeGolden(t *testing.T) {
	testenv.SkipNumericRace(t)
	d := device(t)
	const w, h = 16, 64
	fields := balanceFields(w, h, false)
	levels := [][3]float32{{0, 0, 0}, {.001, .002, .003}, {.03, .02, .01}, {.3, .3, .3}, {.7, .5, .2}, {1, 1, 1}, {2, .3, .01}, {.01, .8, .05}}
	for age := range fields {
		for y := 0; y < h; y++ {
			for x, c := range levels {
				c = levels[(x+age)%len(levels)]
				copy(fields[age][(y*w+x)*4:], []float32{c[0], c[1], c[2], 1})
			}
		}
	}
	target, f := uploadFields(t, d, w, h, fields)
	var halos [3]*Texture
	for age := range halos {
		halos[age] = texture(t, d, 2, 8, 32)
		halos[age].Clear(.1+.05*float32(age), .07, .02, .08)
	}
	info := d.ProbeInfo()
	header := []byte(fmt.Sprintf("flash-grid-v1 %dx%d 2016 RGBA10 uint16 little-endian\n%s\n%s | %s | %d\n", w, h, info.Name, info.DriverName, info.DriverInfo, info.DriverVersion))
	path := filepath.Join("testdata", "flash-shapes-before-extraction.rgba10.gz")
	record := os.Getenv("BEAMPLAY_RECORD_FLASH_GOLDEN") == "1"
	var encoded bytes.Buffer
	var reader *gzip.Reader
	var writer *gzip.Writer
	if record {
		writer = gzip.NewWriter(&encoded)
		if _, err := writer.Write(header); err != nil {
			t.Fatal(err)
		}
	} else {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		reader, err = gzip.NewReader(file)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		gotHeader := make([]byte, len(header))
		if _, err := io.ReadFull(reader, gotHeader); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotHeader, header) {
			t.Fatal("flash golden format or GPU/driver differs; do not regenerate on the extraction")
		}
	}
	cases := 0
	for _, tau := range []float32{0, .1, .25, .5} {
		for _, minimum := range []float32{0, 1.5} {
			for _, soften := range []float32{0, .3} {
				for _, balance := range []float32{0, .5, 1} {
					for _, gain := range []float32{.85, 1} {
						for _, fph := range []float32{2, 2.5, 2.4} {
							for phase := 0; phase < 7; phase++ {
								p := RefreshParameters{FPH: fph, Gain: gain, Beam: true, Phase: float32(phase) / 7,
									PhosphorDecay: tau, MinFlash: minimum, SeamSoften: soften, FlashBalance: balance,
									Mask: true, MaskSize: 3, MaskStrength: .5, MaskCut: .5,
									Encode: true, Dither: true, TemporalSeed: uint32(phase * 31), SlotNits: 250, PeakNits: 1000, ReferenceNits: 270, AbsolutePQ: true,
									BlackLift: .2, HaloNits: 10, HaloShape: .2, HaloPeakNits: 14, HaloMask: .4, Halos: halos}
								px := refreshPixels(t, d, target, f, p)
								codes := make([]byte, len(px)*2)
								for i, v := range px {
									if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 || v > 1 {
										t.Fatalf("invalid RGBA component %g", v)
									}
									binary.LittleEndian.PutUint16(codes[i*2:], uint16(math.Floor(float64(v)*1023+.5)))
								}
								if record {
									if _, err := writer.Write(codes); err != nil {
										t.Fatal(err)
									}
								} else {
									want := make([]byte, len(codes))
									if _, err := io.ReadFull(reader, want); err != nil {
										t.Fatalf("case %d: %v", cases, err)
									}
									changed, first, maxDiff := 0, -1, 0
									for i := range px {
										a, b := int(binary.LittleEndian.Uint16(codes[i*2:])), int(binary.LittleEndian.Uint16(want[i*2:]))
										if a != b {
											changed++
											if first < 0 {
												first = i
											}
											maxDiff = max(maxDiff, absCode(a-b))
										}
									}
									if changed > 0 {
										t.Fatalf("decay=%g min=%g soften=%g balance=%g gain=%g fph=%g phase=%g: %d values differ, max %d codes; first row=%d col=%d ch=%d got=%d want=%d", tau, minimum, soften, balance, gain, fph, p.Phase, changed, maxDiff, first/4/w, first/4%w, first%4, binary.LittleEndian.Uint16(codes[first*2:]), binary.LittleEndian.Uint16(want[first*2:]))
									}
								}
								cases++
							}
						}
					}
				}
			}
		}
	}
	if cases != 2016 {
		t.Fatalf("incomplete recording: %d cases", cases)
	}
	if record {
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, encoded.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
		t.Logf("recorded %d cases, %d RGBA codes, %d compressed bytes with pre-extraction shader", cases, cases*w*h*4, encoded.Len())
	} else {
		if n, err := reader.Read(make([]byte, 1)); n != 0 || err != io.EOF {
			t.Fatalf("extra golden bytes or corrupt stream: %d %v", n, err)
		}
		t.Logf("%d cases, %d RGBA codes identical; maximum difference 0 codes", cases, cases*w*h*4)
	}
}

func absCode(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
