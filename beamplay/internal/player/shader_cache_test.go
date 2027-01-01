package player

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

type fakeShaderCache struct {
	identity     string
	data, loaded []byte
	signature    uint64
	failed       bool
}

func (f *fakeShaderCache) ShaderCacheIdentity() string   { return f.identity }
func (f *fakeShaderCache) LoadShaderCache(b []byte) bool { f.loaded = bytes.Clone(b); return true }
func (f *fakeShaderCache) ShaderCacheSignature() uint64  { return f.signature }
func (f *fakeShaderCache) SaveShaderCache() []byte       { return f.data }
func (f *fakeShaderCache) Failed() bool                  { return f.failed }

func TestShaderCacheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache", "shaders")
	d := &fakeShaderCache{identity: "test-driver-version\n", data: []byte("compiled")}
	c := loadShaderCache(d, path)
	if len(d.loaded) != 0 {
		t.Fatal("missing file loaded data")
	}
	d.signature = 1
	c.save(d)
	data, err := os.ReadFile(path)
	if err != nil || string(c.payload(data)) != "compiled" {
		t.Fatalf("save: %q %v", data, err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("cache permissions: %v", err)
	}
	parent, err := os.Stat(filepath.Dir(path))
	if err != nil || parent.Mode().Perm() != 0700 {
		t.Fatalf("new cache directory permissions: %v", err)
	}
	c = loadShaderCache(d, path)
	if string(d.loaded) != "compiled" {
		t.Fatalf("load: %q", d.loaded)
	}
	// Unchanged cache must not rewrite the file on every player exit.
	old := time.Unix(1234, 0)
	if err = os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	c.save(d)
	st, _ = os.Stat(path)
	if !st.ModTime().Equal(old) {
		t.Fatal("unchanged cache rewritten")
	}
	d.identity = "different-driver\n"
	c = loadShaderCache(d, path)
	if len(d.loaded) != 0 {
		t.Fatal("obsolete identity accepted")
	}
	d.signature = 2
	d.failed = true
	c.save(d)
	got, _ := os.ReadFile(path)
	if !bytes.Equal(got, data) {
		t.Fatal("failed GPU cache replaced good file")
	}
	d.failed = false
	c.save(d)
	got, _ = os.ReadFile(path)
	if !bytes.HasPrefix(got, []byte(d.identity)) {
		t.Fatal("new identity not saved")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("temporary files leaked: %d", len(entries))
	}
}

func TestShaderCacheInvalidFile(t *testing.T) {
	const identity = "cache-v2 vendor device driver-v1 gpu-uuid-1\n"
	path := filepath.Join(t.TempDir(), "shaders")
	d := &fakeShaderCache{identity: identity, data: []byte("compiled")}
	c := loadShaderCache(d, path)
	d.signature = 1
	c.save(d)
	valid, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := bytes.Clone(valid)
	edited[len(identity)] ^= 1
	relabelled := bytes.Replace(valid, []byte("gpu-uuid-1"), []byte("gpu-uuid-2"), 1)
	headerOnly := []byte(identity)
	emptyDigest := sha256.Sum256(headerOnly)

	for _, tc := range []struct {
		name, activeIdentity string
		file                 []byte
		mode                 os.FileMode
	}{
		{"valid", identity, valid, 0600},
		{"zero-length", identity, nil, 0600},
		{"empty-payload", identity, append(headerOnly, emptyDigest[:]...), 0600},
		{"truncated-header", identity, valid[:len(identity)-1], 0600},
		{"truncated-payload", identity, valid[:len(identity)+2], 0600},
		{"truncated-digest", identity, valid[:len(valid)-1], 0600},
		{"other-driver", "cache-v2 vendor device driver-v2 gpu-uuid-1\n", valid, 0600},
		{"other-gpu", "cache-v2 vendor device driver-v1 gpu-uuid-2\n", valid, 0600},
		{"hand-edited-payload", identity, edited, 0600},
		{"hand-edited-identity", "cache-v2 vendor device driver-v1 gpu-uuid-2\n", relabelled, 0600},
		{"shared-file", identity, valid, 0666},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, tc.file, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}
			d.identity = tc.activeIdentity
			loadShaderCache(d, path)
			want := ""
			if tc.name == "valid" {
				want = "compiled"
			}
			if string(d.loaded) != want {
				t.Fatalf("sent to libplacebo %q, want %q", d.loaded, want)
			}
		})
	}
}

func TestShaderCacheUnavailableAndOversized(t *testing.T) {
	d := &fakeShaderCache{identity: "id\n", data: []byte("compiled")}
	if loadShaderCache(d, "") != nil {
		t.Fatal("empty path should disable persistence")
	}
	var disabled *shaderCacheFile
	disabled.save(d)
	if loadShaderCache(&fakeShaderCache{}, filepath.Join(t.TempDir(), "shaders")) != nil {
		t.Fatal("empty device identity should disable persistence")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "large")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(maxShaderCacheBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	c := loadShaderCache(d, path)
	if len(d.loaded) != 0 {
		t.Fatal("oversized cache loaded")
	}
	// A file where the parent directory should be is an ordinary unavailable
	// cache, not an error that prevents startup/shutdown.
	c.path = filepath.Join(path, "child")
	d.signature = 1
	c.save(d)
	// A directory at the destination also exercises the rename-failure path.
	c.path = filepath.Join(dir, "blocked")
	if err := os.Mkdir(c.path, 0700); err != nil {
		t.Fatal(err)
	}
	c.save(d)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("unwritable destination left temporary files: %v (%v)", entries, err)
	}
}

func TestShaderCacheLoadRemovesOnlyStaleOwnedTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".shaders-cache")
	now := time.Now()
	old := now.Add(-2 * time.Hour)
	candidates := []struct {
		name     string
		modified time.Time
	}{
		{".shaders-stale", old},
		{".shaders-recent", now.Add(-30 * time.Minute)},
		{".shaders-cache", old},
		{"unrelated", old},
	}
	for _, tc := range candidates {
		file := filepath.Join(dir, tc.name)
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, tc.modified, tc.modified); err != nil {
			t.Fatal(err)
		}
	}
	fifo := filepath.Join(dir, ".shaders-fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	subdir := filepath.Join(dir, ".shaders-dir")
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{fifo, subdir} {
		if err := os.Chtimes(name, old, old); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, ".shaders-link")
	if err := os.Symlink("unrelated", link); err != nil {
		t.Fatal(err)
	}

	d := &fakeShaderCache{identity: "id\n"}
	dirLink := filepath.Join(t.TempDir(), "linked-cache-dir")
	if err := os.Symlink(dir, dirLink); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, ".shaders-stale")
	loadShaderCache(d, filepath.Join(dirLink, filepath.Base(path)))
	if _, err := os.Lstat(stale); err != nil {
		t.Fatalf("cleanup through symlinked directory touched its target: %v", err)
	}

	loadShaderCache(d, path)
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale temporary file was not removed: %v", err)
	}
	for _, name := range []string{path, filepath.Join(dir, ".shaders-recent"), filepath.Join(dir, "unrelated"), fifo, subdir, link} {
		if _, err := os.Lstat(name); err != nil {
			t.Errorf("cleanup touched %s: %v", name, err)
		}
	}

	t.Run("other-owner", func(t *testing.T) {
		foreign := filepath.Join(dir, ".shaders-foreign")
		if err := os.WriteFile(foreign, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(foreign, old, old); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(foreign, os.Geteuid()+1, -1); err != nil {
			if os.IsPermission(err) || errors.Is(err, syscall.EINVAL) {
				t.Skip("changing file ownership requires a mapped UID and privilege")
			}
			t.Fatal(err)
		}
		loadShaderCache(d, path)
		if _, err := os.Lstat(foreign); err != nil {
			t.Fatalf("cleanup touched another user's temporary file: %v", err)
		}
	})
}

func TestShaderCacheNonregularFileDoesNotWaitForWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	d := &fakeShaderCache{identity: "id\n"}
	done := make(chan struct{})
	go func() {
		defer close(done)
		loadShaderCache(d, path)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		// Release a regressed blocking open so the test leaves no stuck
		// reader. O_RDWR does not wait for another pipe endpoint on Linux.
		f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("cache reader did not retire")
		}
		t.Fatal("optional shader cache waited for a pipe writer")
	}
	if len(d.loaded) != 0 {
		t.Fatal("nonregular cache loaded data")
	}
	target := filepath.Join(t.TempDir(), "regular")
	if err := os.WriteFile(target, []byte("compiled"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(path), "symlink")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	// Give the target a valid envelope so a mistaken follow would use it.
	c := loadShaderCache(d, target)
	d.data, d.signature = []byte("compiled"), 1
	c.save(d)
	loadShaderCache(d, link)
	if len(d.loaded) != 0 {
		t.Fatal("symlink cache loaded data")
	}
}
