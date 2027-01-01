package main

import (
	"beamplay/internal/config"
	"beamplay/shaders"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// defaultConfigPath is play's default: $XDG_CONFIG_HOME/beamplay/config.toml.
func defaultConfigPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "beamplay", "config.toml"), nil
}

// configView is the `config get --json` object (ui/PROTOCOL.md section 3).
type configView struct {
	Path     string            `json:"path"`
	Exists   bool              `json:"exists"`
	Values   map[string]string `json:"values"`
	Defaults map[string]string `json:"defaults"`
	LiveKeys []string          `json:"live_keys"`
	// UserKeys always come from config.toml, never from a shader
	// (config.UserKeys; ui/PROTOCOL.md section 4).
	UserKeys []string `json:"user_keys"`
}

// keyRow is one `config keys --json` row: the config.Key fields unchanged,
// plus the picture feature that owns the key (ui/PROTOCOL.md section 3).
// The shader editor builds its groups from this, so a new feature file's
// keys appear there without a UI change.
type keyRow struct {
	config.Key
	Feature *keyFeature `json:"feature,omitempty"`
}

// keyFeature is the owning feature file's name, order and first two summary
// lines (docs/shader-features.md). Fallback marks the one group for look keys
// no feature file claims; its name and order are FallbackFeature's.
type keyFeature struct {
	Name     string `json:"name"`
	Order    int    `json:"order"`
	Idea     string `json:"idea"`
	Settings string `json:"settings"`
	Fallback bool   `json:"fallback"`
}

// fallbackFeature groups look keys that no feature file owns. It sorts after
// every feature. TestFeatureKeyCoverage keeps it empty today apart from
// legacy keys; it exists so a key added without a feature file still shows.
func fallbackFeature() *keyFeature {
	return &keyFeature{Name: "Settings without a feature file", Order: len(shaders.Features()) + 1,
		Idea:     "These picture settings have no feature file in beamplay/shaders yet.",
		Settings: "Each field's own help says what it does.", Fallback: true}
}

// keyRows joins the key table with the feature that owns each key. Keys
// owned by no feature get the fallback group when they are look keys, and no
// feature otherwise.
func keyRows() []keyRow {
	owner := map[string]*keyFeature{}
	for i, f := range shaders.Features() {
		info := &keyFeature{Name: f.Name, Order: i + 1, Idea: f.Summary.Idea, Settings: f.Summary.Settings}
		for _, k := range f.Keys {
			owner[k] = info
		}
	}
	fallback := fallbackFeature()
	keys := config.Keys()
	out := make([]keyRow, 0, len(keys))
	for _, k := range keys {
		row := keyRow{Key: k, Feature: owner[k.Name]}
		if row.Feature == nil && k.Look {
			row.Feature = fallback
		}
		out = append(out, row)
	}
	return out
}

func configCmd(args []string, stdout, stderr io.Writer) error {
	usage := errors.New("usage: beamplay config get [--config PATH] [--json] | config set [--config PATH] key=value [key=value...] | config unset [--config PATH] key [key...] | config keys --json")
	if len(args) == 0 {
		return usage
	}
	fs := flag.NewFlagSet("config "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", "", "configuration file; default $XDG_CONFIG_HOME/beamplay/config.toml")
	asJSON := fs.Bool("json", false, "print JSON (get or keys)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	// Metadata is independent of a user's config path, home directory and
	// whether an existing config happens to be valid.
	if args[0] == "keys" {
		if !*asJSON || fs.NArg() != 0 {
			return errors.New("usage: beamplay config keys --json")
		}
		return writeJSON(stdout, keyRows())
	}
	path := *cfgPath
	if path == "" {
		p, err := defaultConfigPath()
		if err != nil {
			return err
		}
		path = p
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	switch args[0] {
	case "get":
		if fs.NArg() != 0 {
			return usage
		}
		view, err := readConfigView(path)
		if err != nil {
			return err
		}
		if !*asJSON {
			for _, k := range config.SortedKeys(view.Values) {
				if _, err := fmt.Fprintf(stdout, "%s = %s\n", k, view.Values[k]); err != nil {
					return err
				}
			}
			return nil
		}
		return writeJSON(stdout, view)
	case "set":
		if fs.NArg() == 0 {
			return usage
		}
		var pairs []config.Assignment
		var bad []string
		for _, a := range fs.Args() {
			k, v, ok := strings.Cut(a, "=")
			if !ok {
				bad = append(bad, fmt.Sprintf("%s: expected key=value", a))
				continue
			}
			pairs = append(pairs, config.Assignment{Key: k, Value: v})
		}
		text, _, err := config.ReadText(path)
		if err != nil {
			return err
		}
		// In place: only the touched keys' lines change; comments, order and
		// keys left at their defaults stay as they are. Edit never
		// leaves the beam on.
		edited, _, errs := config.Edit(text, pairs)
		for _, e := range errs {
			bad = append(bad, e.Error())
		}
		if len(bad) > 0 {
			for _, line := range bad {
				fmt.Fprintln(stderr, line)
			}
			return fmt.Errorf("config set: nothing written to %s", path)
		}
		if err := config.WriteText(path, edited); err != nil {
			return err
		}
		view, err := readConfigView(path)
		if err != nil {
			return err
		}
		return writeJSON(stdout, view)
	case "unset":
		// The key's lines go, so it falls back to the layer under the file
		// (the default, or config.toml under a shader). Nothing written on
		// any error, as for set.
		if fs.NArg() == 0 {
			return usage
		}
		text, exists, err := config.ReadText(path)
		if err != nil {
			return err
		}
		edited, _, errs := config.Unset(text, fs.Args())
		if len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintln(stderr, e.Error())
			}
			return fmt.Errorf("config unset: nothing written to %s", path)
		}
		if exists && edited != text {
			if err := config.WriteText(path, edited); err != nil {
				return err
			}
		}
		view, err := readConfigView(path)
		if err != nil {
			return err
		}
		return writeJSON(stdout, view)
	default:
		return usage
	}
}

func readConfigView(path string) (configView, error) {
	_, exists, err := config.ReadText(path)
	if err != nil {
		return configView{}, err
	}
	c, err := config.Load(path)
	if err != nil {
		return configView{}, err
	}
	values, err := config.Spelled(c)
	if err != nil {
		return configView{}, err
	}
	defaults, err := config.Spelled(config.Default())
	if err != nil {
		return configView{}, err
	}
	return configView{Path: path, Exists: exists, Values: values, Defaults: defaults, LiveKeys: append([]string(nil), abLiveKeys...), UserKeys: append([]string(nil), config.UserKeys...)}, nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
