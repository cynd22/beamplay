package main

import (
	"beamplay/internal/media"
	"beamplay/internal/player"
	"beamplay/internal/playlist"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func listTime(seconds float64) string {
	n := int64(seconds)
	if n >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
	}
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

type listRow struct {
	Path string `json:"path"`
	playlist.Progress
	Missing bool `json:"missing"`
}

type listSummary struct {
	Rows      []listRow `json:"rows"`
	Current   int       `json:"current"`
	Initial   int       `json:"initial"`
	Position  float64   `json:"position"`
	Remaining float64   `json:"remaining"`
	Unknown   int       `json:"unknown"`
	Finished  bool      `json:"finished"`
}

func summarizeList(l *playlist.List, r playlist.Record) listSummary {
	current, pos := l.Cursor(r)
	s := listSummary{
		Rows: []listRow{}, Current: current, Initial: l.Display.Current,
		Position: pos, Finished: current == len(l.Entries),
	}
	for i, e := range l.Entries {
		p := l.Progress(i, r)
		info, err := os.Stat(e.Path)
		missing := err != nil || !info.Mode().IsRegular()
		if !missing && p.Duration == 0 {
			d, err := media.OpenWithOptions(e.Path, media.OpenOptions{Mode: media.Passthrough, DisableProbes: true})
			if err == nil {
				p.Duration = d.Metadata().Duration.Seconds()
				d.Close()
			}
		}
		if missing && i == s.Current {
			s.Current++
			s.Position = 0
		}
		s.Rows = append(s.Rows, listRow{Path: e.Path, Progress: p, Missing: missing})
		if i >= current && !missing {
			if p.Duration == 0 {
				s.Unknown++
			} else if i == current {
				s.Remaining += max(0, p.Duration-pos)
			} else {
				s.Remaining += p.Duration
			}
		}
	}
	return s
}

func listPrint(w io.Writer, l *playlist.List, r playlist.Record, now time.Time) {
	s := summarizeList(l, r)
	for i, p := range s.Rows {
		extra, length := "", "?"
		if p.Missing {
			extra = " [unavailable: skipped]"
		}
		if p.Duration > 0 {
			length = listTime(p.Duration)
		}
		mark := " "
		if p.Watched {
			mark = "✓"
		}
		cursor := " "
		if i == s.Current {
			cursor = ">"
			extra += "  at " + listTime(s.Position)
		}
		fmt.Fprintf(w, "%s %2d  %s  %s  %s%s\n", cursor, i+1, mark, length, filepath.Base(p.Path), extra)
	}
	left, unknown := s.Remaining, s.Unknown
	if unknown > 0 {
		fmt.Fprintf(w, "Time left: at least %s (%d unknown). Earliest finish %s.\n", listTime(left), unknown, now.Add(time.Duration(left)*time.Second).Format("15:04"))
		return
	}
	fmt.Fprintf(w, "Time left: %s. Ends at %s.\n", listTime(left), now.Add(time.Duration(left)*time.Second).Format("15:04"))
}

func askResume(in io.Reader, w io.Writer, index int, pos float64) (resume, stop bool) {
	reader := bufio.NewScanner(in)
	for {
		fmt.Fprintf(w, "Resume entry %d at %s? [Y/n/s] ", index+1, listTime(pos))
		if !reader.Scan() {
			return false, true
		}
		switch strings.ToLower(strings.TrimSpace(reader.Text())) {
		case "", "y", "yes":
			return true, false
		case "n", "no":
			return false, false
		case "s", "stop":
			return false, true
		}
	}
}

func listCommand(args []string) error {
	return listWith(args, playFile, syscall.Exec)
}

func listWith(args []string, launch func(playOptions) error, replace func(string, []string, []string) error) error {
	play := len(args) > 0 && args[0] == "play"
	if play {
		args = args[1:]
	}
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	file := fs.String("file", playlist.DefaultPath(), "M3U playlist")
	var resume, restart, window, playbackBar, asJSON bool
	from := -1
	var timing string
	if play {
		fs.BoolVar(&playbackBar, "playback-bar", true, "show the player-drawn playback controls")
		fs.BoolVar(&window, "window", false, "play the list in a desktop window")
		fs.BoolVar(&resume, "resume", false, "continue at the saved position")
		fs.BoolVar(&restart, "restart", false, "start at the first file")
		fs.IntVar(&from, "from", -1, "start at entry N (numbered from 1)")
		fs.StringVar(&timing, "timing-log", "", "per-present JSONL log")
	} else {
		fs.BoolVar(&asJSON, "json", false, "print the list and its resume summary as JSON")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: beamplay list [play] [--file PATH]")
	}
	var lock *os.File
	if play {
		var err error
		lock, err = os.OpenFile(*file+".lock", os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		defer lock.Close()
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return fmt.Errorf("playlist already playing or cannot lock: %w", err)
		}
	}
	l, err := playlist.Read(*file)
	if err != nil {
		return err
	}
	r, err := l.ReadRecord()
	if err != nil {
		return err
	}
	if r.Digest != "" && r.Digest != l.Digest {
		fmt.Fprintln(os.Stderr, "Playlist changed; matching the resume spot by file path.")
	}
	if !play {
		if asJSON {
			return json.NewEncoder(os.Stdout).Encode(summarizeList(l, r))
		}
		listPrint(os.Stdout, l, r, time.Now())
		return nil
	}
	if len(l.Entries) == 0 {
		return errors.New("the playlist is empty")
	}
	modes := 0
	hasFrom := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "from":
			hasFrom = true
			modes++
		case "resume", "restart":
			if f.Value.String() == "true" {
				modes++
			}
		}
	})
	if modes > 1 {
		return errors.New("choose one of --from, --restart or --resume")
	}
	index, pos := l.Cursor(r)
	switch {
	case hasFrom:
		if from < 1 || from > len(l.Entries) {
			return fmt.Errorf("--from must be 1 through %d", len(l.Entries))
		}
		index, pos = from-1, 0
	case restart:
		index, pos = 0, 0
	case index == len(l.Entries):
		fmt.Fprintln(os.Stdout, "Playlist finished. Use --restart to play again.")
		return nil
	case !resume && (r.Path != "" || index != 0 || pos != 0):
		yes, stop := askResume(os.Stdin, os.Stdout, index, pos)
		if stop {
			return nil
		}
		if !yes {
			index, pos = 0, 0
		}
	}
	next := l.Available(index, 1, os.Stderr)
	if next < 0 {
		return errors.New("no available files from this entry")
	}
	if next != index {
		index, pos = next, 0
	}
	if !window && (os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != "") {
		return errors.New("play the list from a text VT (Ctrl+Alt+F3)")
	}
	o, err := listOptions(l, index, pos, timing, window)
	if err != nil {
		return err
	}
	if err := l.Register(); err != nil {
		return fmt.Errorf("register console resume: %w", err)
	}
	p := player.NewPlaylist(l, r, index, pos, os.Stderr)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	o.parent = ctx
	o.Playlist = p
	o.PlaybackBar = playbackBar
	err = launch(o)
	if saveErr := p.Close(); saveErr != nil {
		return fmt.Errorf("save console resume: %w", saveErr)
	}
	var change *player.RestartEntry
	if !errors.As(err, &change) || ctx.Err() != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, change)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	argv := []string{exe, "list", "play", "--resume", "--file", l.Path}
	if !playbackBar {
		argv = append(argv, "--playback-bar=false")
	}
	if window {
		argv = append(argv, "--window")
	}
	if timing != "" {
		argv = append(argv, "--timing-log", timing)
	}
	return replace(exe, argv, os.Environ())
}

func listOptions(l *playlist.List, index int, pos float64, timing string, window bool) (playOptions, error) {
	e := l.Entries[index]
	displayFlag := "--kms"
	if window {
		displayFlag = "--fullscreen"
	}
	args := []string{displayFlag, "--start", strconv.FormatFloat(pos, 'f', -1, 64), "--timing-log", timing}
	d := l.Display
	if d.Output != "" {
		args = append(args, "--output", d.Output)
	}
	if d.Reference > 0 {
		args = append(args, "--reference-nits", strconv.FormatFloat(d.Reference, 'f', -1, 64))
	}
	if d.Peak > 0 {
		args = append(args, "--peak-nits", strconv.FormatFloat(d.Peak, 'f', -1, 64))
	}
	if e.Look != "" {
		args = append(args, "--look", e.Look)
	}
	switch e.Subtitle {
	case "", "auto":
	case "off":
		args = append(args, "--no-subs")
	default:
		args = append(args, "--sub-track", e.Subtitle)
	}
	o, err := parsePlay(append(args, e.Path))
	o.InitialAudio = e.Audio
	return o, err
}

func stopUnsafeListRestart(err error) error {
	var change *player.RestartEntry
	if errors.As(err, &change) {
		return fmt.Errorf("playlist position saved; display shutdown incomplete. Use list play --resume from the console")
	}
	return err
}
