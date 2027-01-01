package media

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"testing"
	"time"
)

// Compare baseline/candidate decoding with an anonymous read-only local alias.
// Hash every frame's metadata through EOF and sampled complete luma planes,
// then repeat after forward/backward/end seeks. No content or path is logged.
func TestRealDecodeFingerprint(t *testing.T) {
	path := os.Getenv("BEAMPLAY_REAL_FILE")
	if path == "" {
		t.Skip("set BEAMPLAY_REAL_FILE to an anonymous local clip alias")
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	if err := enc.Encode(d.Metadata()); err != nil {
		t.Fatal(err)
	}
	count := 0
	read := func(limit int) {
		for i := 0; limit == 0 || i < limit; i++ {
			f, err := d.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := enc.Encode(f.Metadata()); err != nil {
				t.Fatal(err)
			}
			if i%120 == 0 || limit != 0 {
				pixels, _, _, err := f.Luma()
				if err != nil {
					t.Fatal(err)
				}
				if err := binary.Write(hash, binary.LittleEndian, pixels); err != nil {
					t.Fatal(err)
				}
			}
			f.Close()
			count++
		}
	}
	read(0)
	for _, target := range []time.Duration{10*time.Second + 125*time.Millisecond, 2750 * time.Millisecond, max(0, d.Metadata().Duration-time.Second), 0} {
		if err := d.Seek(target); err != nil {
			t.Fatal(err)
		}
		read(5)
	}
	got := fmt.Sprintf("%x", hash.Sum(nil))
	if want := os.Getenv("BEAMPLAY_REAL_DECODE_HASH"); want != "" && got != want {
		t.Fatalf("decoded metadata/pixels changed: %s", got)
	}
	t.Logf("decode_fingerprint=%s frames=%d", got, count)
}
