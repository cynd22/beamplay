package mediatest

import (
	"beamplay/internal/testenv"
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// DisplayBase is an asymmetric, lossless RGB chart with non-square pixels.
func DisplayBase(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	path := filepath.Join(t.TempDir(), "base.mov")
	run(t, "-f", "lavfi", "-i", "testsrc=size=96x64:rate=24", "-frames:v", "3", "-vf", "setsar=4/3",
		"-c:v", "qtrle", "-pix_fmt", "rgb24", "-color_primaries", "bt709", "-color_trc", "iec61966-2-1", "-colorspace", "rgb", "-color_range", "pc", path)
	return path
}

// DisplayPhonePair exercises the common phone storage format (H.264 4:2:0),
// comparing a tagged quarter-turn with a lossless, pre-rotated YUV reference.
// When centred is true, chroma is invariant under quarter turns: FFmpeg's
// transpose keeps the chroma-location tag unchanged. For ordinary left-cosited
// input, callers should instead rotate the original RGB readback as reference.
func DisplayPhonePair(t testing.TB, base string, centred bool) (phone, tagged, upright string) {
	t.Helper()
	testenv.RequireEncoder(t, "libx264")
	phone = filepath.Join(t.TempDir(), "phone.mp4")
	chroma := "left"
	if centred {
		chroma = "center"
	}
	run(t, "-i", base, "-c:v", "libx264", "-qp", "0", "-pix_fmt", "yuv420p",
		"-color_primaries", "bt709", "-color_trc", "bt709", "-colorspace", "bt709", "-color_range", "tv", "-chroma_sample_location", chroma, phone)
	tagged = DisplayTagged(t, phone, 90, false, false)
	upright = filepath.Join(t.TempDir(), "upright.mkv")
	run(t, "-i", tagged, "-c:v", "ffv1", "-pix_fmt", "yuv420p", upright)
	return phone, tagged, upright
}

// DisplayTagged copies the chart with FFmpeg's counterclockwise rotation and
// optional display flips, without changing any encoded picture bytes.
func DisplayTagged(t testing.TB, base string, angle int, horizontal, vertical bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tagged.mov")
	args := []string{"-display_rotation", fmt.Sprint(angle)}
	if horizontal {
		args = append(args, "-display_hflip")
	}
	if vertical {
		args = append(args, "-display_vflip")
	}
	run(t, append(args, "-i", base, "-c", "copy", path)...)
	return path
}

// DisplayReference bakes the matrix into lossless pixels using FFmpeg's own
// autorotation. The output has no display matrix and the rotated pixel aspect.
func DisplayReference(t testing.TB, tagged string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "upright.mov")
	run(t, "-i", tagged, "-c:v", "qtrle", "-pix_fmt", "rgb24", path)
	return path
}

// DisplayFiltered applies the same field-rate deinterlacer as the player,
// before any rotation. Deinterlacing the upright reference would interpolate
// along the wrong axis and would not be an equivalent picture.
func DisplayFiltered(t testing.TB, base string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "filtered.mov")
	run(t, "-i", base, "-vf", "bwdif=mode=send_field:parity=auto:deint=all", "-c:v", "qtrle", "-pix_fmt", "rgb24", path)
	return path
}

// DisplayMatrix replaces the MOV track matrix, including forms FFmpeg's flags
// cannot generate. The fixture has one version-0 track header (tkhd).
func DisplayMatrix(t testing.TB, base string, matrix [9]int32) string {
	t.Helper()
	data, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(data, []byte("tkhd"))
	if i < 0 || i+80 > len(data) || data[i+4] != 0 {
		t.Fatal("expected version-0 MOV track header")
	}
	for j, value := range matrix {
		binary.BigEndian.PutUint32(data[i+44+j*4:], uint32(value))
	}
	path := filepath.Join(t.TempDir(), "matrix.mov")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
