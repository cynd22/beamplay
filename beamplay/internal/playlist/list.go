// Package playlist reads the console's extended M3U and its adjacent resume record.
package playlist

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Display struct {
	Output    string  `json:"output"`
	Reference float64 `json:"reference_nits"`
	Peak      float64 `json:"peak_nits"`
	Current   int     `json:"current"` // zero based library selection
}

type Progress struct {
	Duration float64 `json:"duration"`
	Position float64 `json:"position"`
	Watched  bool    `json:"watched"`
	Updated  float64 `json:"updated"` // Unix seconds; compare library and console edits
}

type Entry struct {
	Path     string `json:"-"`
	Look     string `json:"look,omitempty"`
	Audio    *int   `json:"audio_track,omitempty"`
	Subtitle string `json:"subtitle,omitempty"` // auto (or empty), off, sidecar, or a zero-based index
	Progress
}

type List struct {
	Path, Digest, OrderDigest string
	Display                   Display
	Entries                   []Entry
}

type Record struct {
	Updated     float64             `json:"updated"` // time the playlist cursor was saved
	OrderDigest string              `json:"order_digest,omitempty"`
	Version     int                 `json:"version"`
	Digest      string              `json:"digest"`
	Index       int                 `json:"index"`
	Path        string              `json:"path"`
	Position    float64             `json:"position"`
	Finished    bool                `json:"finished"`
	Files       map[string]Progress `json:"files"`
}

func DefaultPath() string {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "beamplay", "list.m3u")
}

func resolve(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

func seconds(v float64) bool { return v >= 0 && v < float64(math.MaxInt64)/float64(time.Second) }

func Read(path string) (*List, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	l := &List{Path: path, Digest: fmt.Sprintf("%x", sha256.Sum256(b))}
	var e Entry
	for n, line := range strings.Split(strings.TrimPrefix(string(b), "\ufeff"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, "#BEAMPLAY-DISPLAY "):
			err = json.Unmarshal([]byte(strings.TrimPrefix(line, "#BEAMPLAY-DISPLAY ")), &l.Display)
		case strings.HasPrefix(line, "#BEAMPLAY-ENTRY "):
			e = Entry{}
			err = json.Unmarshal([]byte(strings.TrimPrefix(line, "#BEAMPLAY-ENTRY ")), &e)
		case strings.HasPrefix(line, "#"), strings.TrimSpace(line) == "":
		default:
			e.Path = resolve(filepath.Dir(path), line)
			if e.Look != "" {
				e.Look = resolve(filepath.Dir(path), e.Look)
			}
			if !seconds(e.Duration) || !seconds(e.Position) || e.Updated < 0 || (e.Audio != nil && *e.Audio < 0) {
				return nil, fmt.Errorf("%s:%d: invalid entry", path, n+1)
			}
			switch e.Subtitle {
			case "", "auto", "sidecar", "off":
			default:
				track, err := strconv.Atoi(e.Subtitle)
				if err != nil || track < 0 || strconv.Itoa(track) != e.Subtitle {
					return nil, fmt.Errorf("%s:%d: invalid subtitle track", path, n+1)
				}
			}
			l.Entries = append(l.Entries, e)
			e = Entry{}
		}
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n+1, err)
		}
	}
	order := sha256.New()
	for _, entry := range l.Entries {
		fmt.Fprintf(order, "%s%c", entry.Path, 0)
	}
	l.OrderDigest = fmt.Sprintf("%x", order.Sum(nil))
	return l, nil
}

func (l *List) ReadRecord() (Record, error) {
	var r Record
	b, err := os.ReadFile(l.Path + ".resume.json")
	if errors.Is(err, os.ErrNotExist) {
		return Record{Version: 1, Files: make(map[string]Progress)}, nil
	}
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("read resume: %w", err)
	}
	if r.Version != 1 || r.Files == nil || !seconds(r.Position) {
		return r, errors.New("invalid console resume record")
	}
	for path, p := range r.Files {
		if !filepath.IsAbs(path) || !seconds(p.Duration) || !seconds(p.Position) || p.Updated <= 0 {
			return r, errors.New("invalid file in console resume record")
		}
	}
	return r, nil
}

// Cursor locates the recorded path after edits. A removed entry falls back to
// the first unfinished file. index == len(Entries) means the list finished.
func (l *List) Cursor(r Record) (int, float64) {
	if len(l.Entries) == 0 {
		return 0, 0
	}
	if r.Finished && (r.Digest == l.Digest || (r.OrderDigest != "" && r.OrderDigest == l.OrderDigest)) {
		return len(l.Entries), 0
	}
	if r.Path != "" {
		i := r.Index
		if i < 0 || i >= len(l.Entries) || l.Entries[i].Path != r.Path {
			i = -1
			for j, e := range l.Entries {
				if e.Path == r.Path {
					i = j
					break
				}
			}
		}
		if i >= 0 && !r.Finished {
			if p := l.Progress(i, r); p.Updated > r.Updated {
				return i, p.Position
			}
			return i, r.Position
		}
		for j := range l.Entries {
			if !l.Progress(j, r).Watched {
				return j, l.Progress(j, r).Position
			}
		}
		return len(l.Entries), 0
	}
	i := l.Display.Current
	if i < 0 || i >= len(l.Entries) {
		i = 0
	}
	return i, l.Progress(i, r).Position
}

func (l *List) Progress(i int, r Record) Progress {
	e := l.Entries[i]
	if p, ok := r.Files[e.Path]; ok && p.Updated > e.Updated {
		if p.Duration <= 0 {
			p.Duration = e.Duration
		}
		return p
	}
	return e.Progress
}

// Available locates the next regular file in the requested direction.
func (l *List) Available(i, step int, log io.Writer) int {
	for ; i >= 0 && i < len(l.Entries); i += step {
		path := l.Entries[i].Path
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return i
		}
		fmt.Fprintf(log, "Skipping unavailable file %q\n", path)
	}
	return -1
}

func (r Record) Save(path string) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".resume-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(b, '\n'))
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
	if err = os.Rename(f.Name(), path+".resume.json"); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Register keeps alternate lists discoverable by the desktop, including
// lists saved beside the media on another drive. Their records stay adjacent.
func (l *List) Register() error {
	state := filepath.Dir(DefaultPath())
	if filepath.Dir(l.Path) == state {
		return nil
	}
	dir := filepath.Join(state, "console-lists")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	target := l.Path + ".resume.json"
	link := filepath.Join(dir, fmt.Sprintf("%x.resume.json", sha256.Sum256([]byte(l.Path))))
	if err := os.Symlink(target, link); err != nil {
		if existing, e := os.Readlink(link); e == nil && existing == target {
			return nil
		}
		return err
	}
	return nil
}
