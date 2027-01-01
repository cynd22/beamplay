package fontfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindLooksInEveryLayout(t *testing.T) {
	root := t.TempDir()
	put := func(path string) string {
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	arch, debian := put("a/OTF/Argon.otf"), put("b/truetype/dejavu/Sans-Bold.ttf")
	list := []string{filepath.Join(root, "missing"), filepath.Join(root, "a"), filepath.Join(root, "b")}
	for name, want := range map[string]string{"Argon.otf": arch, "argon.OTF": arch, "Sans-Bold.ttf": debian, "Sans.ttf": ""} {
		if got := find(list, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "b"), link); err != nil {
		t.Fatal(err)
	}
	if got := find([]string{link}, "Sans-Bold.ttf"); got != debian {
		t.Errorf("linked folder: %q", got)
	}
}
