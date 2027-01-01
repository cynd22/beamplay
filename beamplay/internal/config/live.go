package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// LiveKeys may differ between presets switched in one run (A/B, compare,
// the control socket's look): the renderer switches them at a seek
// generation (per-refresh beam/brightness uniforms, the cadence plan, and
// the per-source-frame picture pass). Every other key opens the window, the
// decoder, audio or the display mapping once, so it must match.
var LiveKeys = keyList("live")

// LiveIgnoredKeys never decide a live switch: the beam always starts off,
// and audio (offsets, volume, drift correction) stays the running player's.
var LiveIgnoredKeys = keyList("ignored")

// LiveMismatch splits the keys that differ between a and b into those that
// switch live and those that need a restart (fixed); ignored keys are in
// neither.
func LiveMismatch(a, b Config) (live, fixed []string) {
	for _, k := range Differing(a, b) {
		switch {
		case slices.Contains(LiveKeys, k):
			live = append(live, k)
		case slices.Contains(LiveIgnoredKeys, k), strings.HasPrefix(k, "audio_device_offset."):
		default:
			fixed = append(fixed, k)
		}
	}
	return live, fixed
}

// UserKeys are the user's own keys (ui/PROTOCOL.md section 4): they always
// come from config.toml, never from a shader layered over it (play --look,
// the control socket's look), and a saved shader never contains them.
// "audio_device_offset.*" stands for every per-device offset. Every other
// key is a look key.
var UserKeys = keyList("user")

// IsUserKey reports whether config-file key k is one of UserKeys.
func IsUserKey(k string) bool {
	if strings.HasPrefix(k, "audio_device_offset.") {
		k = "audio_device_offset.*"
	}
	return slices.Contains(UserKeys, k)
}

func isLookKey(k string) bool { return !IsUserKey(k) }

// Layer applies the keys a shader file sets (its text) over c, except user
// keys, which stay c's; keys the shader does not set stay c's too. The
// result is read with the parser Load uses, and validated; an error in the
// shader names the shader's line. c.Diag is kept.
func Layer(c Config, shader string) (Config, error) {
	return layer(c, shader, "")
}

// LayerFile loads a shader over c with Layer's rules. Retired keys produce
// one warning naming the file; parsing text with Layer stays quiet.
func LayerFile(c Config, path string) (Config, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	return layer(c, string(text), path)
}

func layer(c Config, shader, path string) (Config, error) {
	base, err := spell(c, func(string) bool { return true })
	if err != nil {
		return Config{}, err
	}
	n := strings.Count(base, "\n")
	lines := strings.Split(shader, "\n")
	for i, l := range lines {
		// A user key's line is blanked, not dropped, so line numbers hold.
		if k, _, ok := strings.Cut(withoutComment(l), "="); ok && IsUserKey(strings.TrimSpace(k)) {
			lines[i] = ""
		}
	}
	out, err := read(strings.NewReader(base+strings.Join(lines, "\n")), os.Stderr, path)
	if err != nil {
		if m := lineError.FindStringSubmatch(err.Error()); m != nil {
			if at, _ := strconv.Atoi(m[1]); at > n {
				return Config{}, fmt.Errorf("shader line %d: %s", at-n, err.Error()[len(m[0]):])
			}
		}
		return Config{}, err
	}
	out.Diag = c.Diag
	return out, nil
}

var lineError = regexp.MustCompile(`^config line (\d+): `)

// WithUserKeys returns look with every user key (and Diag) taken from user.
func WithUserKeys(look, user Config) (Config, error) {
	lookText, err := spell(look, isLookKey)
	if err != nil {
		return Config{}, err
	}
	userText, err := spell(user, IsUserKey)
	if err != nil {
		return Config{}, err
	}
	out, err := Read(strings.NewReader(lookText + userText))
	if err != nil {
		return Config{}, err
	}
	out.Diag = user.Diag
	return out, nil
}

// SaveLook writes c's look keys (every key but the user keys) to path as a
// shader file, atomically, with a first line "# name: NAME" when name is
// given. The beam is never saved on. under is the config the shader is laid
// over when it loads (config.toml and the flags: lookUserConfig). Source
// keys (SourceKeys) are written only where c differs from under: a shader
// leaves the source fixes to the layers around it (config.toml under it,
// the source layer over it), but a value of its own, one an old shader
// turned on or an explicit off over a config.toml that turns it on, is
// kept, so the shader loads as saved.
func SaveLook(path, name string, c, under Config) error {
	if strings.ContainsAny(name, "\r\n\x00") {
		return fmt.Errorf("invalid shader name")
	}
	c.Beam = false
	if err := c.Validate(); err != nil {
		return err
	}
	values, below := Values(c), Values(under)
	text, err := spell(c, func(k string) bool {
		return isLookKey(k) && (!IsSourceKey(k) || values[k] != below[k])
	})
	if err != nil {
		return err
	}
	if name != "" {
		text = "# name: " + name + "\n" + text
	}
	return writeAtomic(path, text)
}

// ShadersDir is where custom shaders live:
// $XDG_CONFIG_HOME/beamplay/shaders.
func ShadersDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "beamplay", "shaders"), nil
}
