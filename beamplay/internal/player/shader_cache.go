package player

import (
	"bytes"
	"crypto/sha256"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Optional acceleration only: absent, obsolete, corrupt or unwritable caches
// fall back to normal shader compilation. No file work runs during playback.
// One atomically replaced file bounds disk use; concurrent players can safely
// replace one another's snapshots (at worst losing useful cache entries).
type shaderCacheDevice interface {
	ShaderCacheIdentity() string
	LoadShaderCache([]byte) bool
	ShaderCacheSignature() uint64
	SaveShaderCache() []byte
	Failed() bool
}

type shaderCacheFile struct {
	path, identity string
	signature      uint64
}

const maxShaderCacheBytes = 65 * 1024 * 1024

func loadShaderCache(d shaderCacheDevice, path string) *shaderCacheFile {
	if path == "" {
		return nil
	}
	identity := d.ShaderCacheIdentity()
	if identity == "" {
		return nil
	}
	c := &shaderCacheFile{path: path, identity: identity}
	removeStaleShaderCacheTemps(path)
	var data []byte
	// Opening a FIFO must not stall before the regular-file check below.
	// O_NONBLOCK has no effect on regular cache files.
	if f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0); err == nil {
		if st, err := f.Stat(); err == nil && st.Mode().IsRegular() &&
			st.Mode().Perm()&0077 == 0 && int(st.Sys().(*syscall.Stat_t).Uid) == os.Geteuid() &&
			st.Size() <= maxShaderCacheBytes {
			if contents, err := io.ReadAll(io.LimitReader(f, maxShaderCacheBytes+1)); err == nil {
				data = c.payload(contents)
			}
		}
		f.Close()
	}
	d.LoadShaderCache(data)
	c.signature = d.ShaderCacheSignature()
	return c
}

func removeStaleShaderCacheTemps(path string) {
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	if opened, err := root.Stat("."); err != nil || !os.SameFile(opened, info) {
		return
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-time.Hour)
	cacheName := filepath.Base(path)
	for _, entry := range entries {
		name := entry.Name()
		if name == cacheName || !strings.HasPrefix(name, ".shaders-") {
			continue
		}
		st, err := root.Lstat(name)
		if err == nil && st.Mode().IsRegular() && st.ModTime().Before(cutoff) &&
			int(st.Sys().(*syscall.Stat_t).Uid) == os.Geteuid() {
			_ = root.Remove(name)
		}
	}
}

// Check the entire file before passing opaque cache objects to libplacebo.
// A truncated snapshot can otherwise import some entries before failing.
func (c *shaderCacheFile) payload(data []byte) []byte {
	if len(data) > maxShaderCacheBytes || len(data) <= len(c.identity)+sha256.Size ||
		!bytes.HasPrefix(data, []byte(c.identity)) {
		return nil
	}
	body, digest := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	want := sha256.Sum256(body)
	if !bytes.Equal(digest, want[:]) {
		return nil
	}
	return body[len(c.identity):]
}

func (c *shaderCacheFile) save(d shaderCacheDevice) {
	if c == nil || d.Failed() || d.ShaderCacheSignature() == c.signature {
		return
	}
	data := d.SaveShaderCache()
	if len(data) == 0 || len(c.identity)+len(data)+sha256.Size > maxShaderCacheBytes {
		return
	}
	dir := filepath.Dir(c.path)
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".shaders-*")
	if err != nil {
		return
	}
	name := f.Name()
	defer os.Remove(name)
	digest := sha256.New()
	out := io.MultiWriter(f, digest)
	if _, err = io.WriteString(out, c.identity); err == nil {
		_, err = out.Write(data)
	}
	if err == nil {
		_, err = f.Write(digest.Sum(nil))
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		_ = os.Rename(name, c.path)
	}
}
