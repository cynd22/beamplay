package player

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type barShader struct{ path, title string }

func namedShader(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return shaderTitle(path)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "# name:") {
			if name := strings.TrimSpace(strings.TrimPrefix(line, "# name:")); name != "" {
				return name
			}
		}
		if line != "" && !strings.HasPrefix(line, "#") {
			break
		}
	}
	return shaderTitle(path)
}

// Discover installed and personal shader files only when the picker opens.
func shaderChoices(current string) []barShader {
	exe, _ := os.Executable()
	cfg, _ := os.UserConfigDir()
	dirs := []string{filepath.Join(filepath.Dir(exe), "presets"), filepath.Join(cfg, "beamplay", "shaders")}

	var items []barShader
	seen := map[string]bool{}
	for _, dir := range dirs {
		filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || filepath.Ext(path) != ".toml" || e.Name() == "suggested.toml" {
				return nil
			}
			path, err = filepath.Abs(path)
			if err != nil || seen[path] {
				return nil
			}
			stat, err := os.Stat(path)
			if err != nil || !stat.Mode().IsRegular() {
				return nil
			}
			seen[path] = true
			items = append(items, barShader{path, namedShader(path)})
			return nil
		})
	}
	if current != "" {
		path, err := filepath.Abs(current)
		if err == nil && !seen[path] {
			items = append(items, barShader{path, namedShader(path)})
		}
	}
	return items
}
