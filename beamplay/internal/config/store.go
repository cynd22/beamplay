package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Load leaves first-launch safety enabled when no configuration exists.
func Load(path string) (Config, error) {
	c, err := LoadExisting(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	return c, err
}

// LoadExisting reads a config without substituting defaults for a missing file.
// Reloaders use the error to retain the launch config when the file is deleted.
func LoadExisting(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	return read(f, os.Stderr, path)
}

// Save replaces the configuration atomically, outside playback's hot path.
func Save(path string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	text, err := spell(c, func(string) bool { return true })
	if err != nil {
		return err
	}
	return writeAtomic(path, text)
}

// WriteText writes configuration text (from Edit) atomically, after checking
// that it parses and never saves the beam on. Retired key lines are dropped.
func WriteText(path, text string) error {
	c, err := read(strings.NewReader(text), os.Stderr, path)
	if err != nil {
		return err
	}
	if c.Beam {
		return fmt.Errorf("config: the beam is never saved on")
	}
	return writeAtomic(path, withoutRetired(text))
}

// spell writes the keys of c that keep accepts, one "k = v" line each in
// key order. Written from Values, the same key table Read and the logs use,
// so a new key cannot be forgotten here.
func spell(c Config, keep func(string) bool) (string, error) {
	values := Values(c)
	keys := make([]string, 0, len(values))
	for k := range values {
		if keep(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		text, err := FormatValue(k, values[k])
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%s = %s\n", k, text)
	}
	return b.String(), nil
}

// writeAtomic replaces path with text (temporary file, sync, rename).
func writeAtomic(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".beamplay-config-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	_, err = f.WriteString(text)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, path)
}

// ForLaunch applies the launch invariant: the beam always starts off and is
// only enabled with B once hardware timing qualifies.
func ForLaunch(c Config) Config {
	c.Beam = false
	return c
}

// Values lists the resolved config-file keys of c (the names Read accepts),
// for logs that must record exactly what a preset meant. Per-device audio
// offsets appear as audio_device_offset."NAME".
func Values(c Config) map[string]any {
	v := make(map[string]any, len(keyTable))
	for _, e := range keyTable {
		if e.get != nil {
			v[e.Name] = e.get(c)
		}
		if e.namedValues != nil {
			e.namedValues(c, v)
		}
	}
	return v
}

// Differing returns the sorted keys whose resolved values differ.
func Differing(a, b Config) []string {
	va, vb := Values(a), Values(b)
	var keys []string
	for k, x := range va {
		if y, ok := vb[k]; !ok || x != y {
			keys = append(keys, k)
		}
	}
	for k := range vb {
		if _, ok := va[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}
