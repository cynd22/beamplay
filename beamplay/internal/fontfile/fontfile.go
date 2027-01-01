// Package fontfile finds an installed font by its file name. Distributions
// agree on the names and not on the folders (OTF/, truetype/dejavu/, ...).
package fontfile

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var cache sync.Map // file name -> path

// Find returns the path of the first font called name, "" if there is none.
// The first call for a name reads the font folders; call it at start-up.
func Find(name string) string {
	if path, ok := cache.Load(name); ok {
		return path.(string)
	}
	path := find(folders(), name)
	cache.Store(name, path)
	return path
}

func folders() []string {
	home, _ := os.UserHomeDir()
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" && home != "" {
		data = filepath.Join(home, ".local/share")
	}
	list := []string{}
	if data != "" {
		list = append(list, filepath.Join(data, "fonts"))
	}
	if home != "" {
		list = append(list, filepath.Join(home, ".fonts"))
	}
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	for _, dir := range filepath.SplitList(dirs + ":/usr/share:/run/current-system/sw/share") {
		if filepath.IsAbs(dir) {
			list = append(list, filepath.Join(dir, "fonts"), filepath.Join(dir, "X11/fonts"))
		}
	}
	return list
}

func find(folders []string, name string) (found string) {
	for _, folder := range folders {
		// A font folder may itself be a link; WalkDir does not follow the root.
		if real, err := filepath.EvalSymlinks(folder); err == nil {
			folder = real
		}
		filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && strings.EqualFold(entry.Name(), name) {
				found = path
				return fs.SkipAll
			}
			return nil // unreadable folders are only skipped
		})
		if found != "" {
			return found
		}
	}
	return ""
}
