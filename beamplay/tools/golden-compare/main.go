// golden-compare compares TestGoldenRenders dump directories. Exit status is
// zero for identical dumps, one for changed/missing cases, two for invalid input.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: golden-compare MASTER-DUMP BRANCH-DUMP")
		os.Exit(2)
	}
	changed, err := compare(os.Stdout, os.Args[1], os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if changed {
		os.Exit(1)
	}
}

func inventory(root string) (map[string]bool, error) {
	files := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(path, ".rgba10.gz") {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			files[rel] = true
		}
		return nil
	})
	if err == nil && len(files) == 0 {
		err = fmt.Errorf("%s: no .rgba10.gz cases", root)
	}
	return files, err
}

func readCodes(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	const size = 768 * 576 * 4 * 2
	b, err := io.ReadAll(io.LimitReader(z, size+1))
	if err != nil {
		return nil, err
	}
	if len(b) != size {
		return nil, fmt.Errorf("%s: %d bytes, want %d", path, len(b), size)
	}
	for i := 0; i < len(b); i += 2 {
		if binary.LittleEndian.Uint16(b[i:]) > 1023 {
			return nil, fmt.Errorf("%s: value %d exceeds 10 bits", path, i/2)
		}
	}
	return b, nil
}

func compare(out io.Writer, before, after string) (bool, error) {
	a, err := inventory(before)
	if err != nil {
		return false, err
	}
	b, err := inventory(after)
	if err != nil {
		return false, err
	}
	var keys []string
	for key := range a {
		keys = append(keys, key)
	}
	for key := range b {
		if !a[key] {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	changed := 0
	for _, key := range keys {
		label := strings.TrimSuffix(filepath.ToSlash(key), ".rgba10.gz")
		if !a[key] || !b[key] {
			side := "master"
			if !b[key] {
				side = "branch"
			}
			fmt.Fprintf(out, "%s: missing from %s dump\n", label, side)
			changed++
			continue
		}
		x, err := readCodes(filepath.Join(before, key))
		if err != nil {
			return false, err
		}
		y, err := readCodes(filepath.Join(after, key))
		if err != nil {
			return false, err
		}
		n, largest := 0, 0
		if !bytes.Equal(x, y) {
			for i := 0; i < len(x); i += 2 {
				d := int(binary.LittleEndian.Uint16(x[i:])) - int(binary.LittleEndian.Uint16(y[i:]))
				if d < 0 {
					d = -d
				}
				if d != 0 {
					n++
					largest = max(largest, d)
				}
			}
			changed++
		}
		fmt.Fprintf(out, "%s: %d values differ; largest difference %d codes\n", label, n, largest)
	}
	fmt.Fprintf(out, "%d cases compared; %d changed or missing\n", len(keys), changed)
	return changed != 0, nil
}
