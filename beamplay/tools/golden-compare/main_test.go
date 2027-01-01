package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func dump(t *testing.T, root, name string, codes []byte) {
	t.Helper()
	f, err := os.Create(filepath.Join(root, name+".rgba10.gz"))
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(f)
	_, writeErr := z.Write(codes)
	zipErr, closeErr := z.Close(), f.Close()
	for _, err := range []error{writeErr, zipErr, closeErr} {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestCompare(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	x := make([]byte, 768*576*4*2)
	y := bytes.Clone(x)
	binary.LittleEndian.PutUint16(y[2:], 1)
	binary.LittleEndian.PutUint16(y[len(y)-2:], 1023)
	dump(t, a, "changed", x)
	dump(t, b, "changed", y)
	dump(t, a, "same", x)
	dump(t, b, "same", x)
	one := bytes.Clone(x)
	binary.LittleEndian.PutUint16(one[100:], 1)
	dump(t, a, "one-code", x)
	dump(t, b, "one-code", one)
	for i := 0; i < len(one); i += 2 {
		binary.LittleEndian.PutUint16(one[i:], 1)
	}
	dump(t, a, "wholesale", x)
	dump(t, b, "wholesale", one)
	dump(t, a, "removed", x)
	dump(t, b, "added", x)
	var out bytes.Buffer
	changed, err := compare(&out, a, b)
	if err != nil || !changed {
		t.Fatalf("changed=%t err=%v", changed, err)
	}
	for _, want := range []string{
		"changed: 2 values differ; largest difference 1023 codes",
		"same: 0 values differ; largest difference 0 codes",
		"one-code: 1 values differ; largest difference 1 codes",
		"wholesale: 1769472 values differ; largest difference 1 codes",
		"removed: missing from branch dump", "added: missing from master dump",
		"6 cases compared; 5 changed or missing",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, out.String())
		}
	}
	out.Reset()
	changed, err = compare(&out, a, a)
	if err != nil || changed {
		t.Fatalf("identical: changed=%t err=%v", changed, err)
	}
}

func TestInvalidDumps(t *testing.T) {
	if _, err := inventory(t.TempDir()); err == nil {
		t.Fatal("empty dump accepted")
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{{"short", []byte{0}}, {"out-of-range", append([]byte{0, 4}, make([]byte, 768*576*4*2-2)...)}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dump(t, root, "invalid", tc.data)
			if _, err := readCodes(filepath.Join(root, "invalid.rgba10.gz")); err == nil {
				t.Fatal("invalid codes accepted")
			}
		})
	}
}
