package player

import (
	"beamplay/internal/player/control"
	"beamplay/internal/playlist"
	"beamplay/internal/present"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strings"
	"sync"
	"time"
)

// Playlist is shared by the input owner and optional playlist drawer.
// Snapshot and Jump are safe from another goroutine. Indices are zero based.
type Playlist struct {
	list     *playlist.List
	mu       sync.Mutex
	record   playlist.Record
	jumps    chan playlistJump
	wake     chan struct{}
	done     chan struct{}
	writeErr error
	log      io.Writer
}

type PlaylistSnapshot struct {
	Entries  []playlist.Entry
	Current  int
	Position float64
	Finished bool
}

func NewPlaylist(list *playlist.List, r playlist.Record, index int, position float64, log io.Writer) *Playlist {
	r.Version = 1
	if r.Files == nil {
		r.Files = make(map[string]playlist.Progress)
	}
	p := &Playlist{list: list, record: r, jumps: make(chan playlistJump, 1), wake: make(chan struct{}, 1), done: make(chan struct{}), log: log}
	p.cursor(index, position, false)
	go p.writer()
	return p
}

func (p *Playlist) Snapshot() PlaylistSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := PlaylistSnapshot{Current: p.record.Index, Position: p.record.Position, Finished: p.record.Finished, Entries: append([]playlist.Entry(nil), p.list.Entries...)}
	for i := range s.Entries {
		s.Entries[i].Progress = p.list.Progress(i, p.record)
		if a := s.Entries[i].Audio; a != nil {
			v := *a
			s.Entries[i].Audio = &v
		}
	}
	return s
}

type playlistJump struct{ index, direction int }

func (p *Playlist) indexAndCount() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.record.Index, len(p.list.Entries)
}

func (p *Playlist) Jump(index int) bool {
	return p.queueJump(index, 1)
}

func (p *Playlist) queueJump(index, direction int) bool {
	if index < 0 || index >= len(p.list.Entries) {
		return false
	}
	select {
	case p.jumps <- playlistJump{index, direction}:
		return true
	default:
		return false
	}
}

func (p *Playlist) cursor(i int, pos float64, finished bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.record.Index, p.record.Path, p.record.Position = i, p.list.Entries[i].Path, pos
	p.record.Updated = float64(time.Now().UnixMicro()) / 1e6
	p.record.Digest, p.record.OrderDigest, p.record.Finished = p.list.Digest, p.list.OrderDigest, finished
}

func (p *Playlist) writer() {
	defer close(p.done)
	for range p.wake {
		p.mu.Lock()
		r := p.record
		r.Files = maps.Clone(r.Files)
		p.mu.Unlock()
		err := r.Save(p.list.Path)
		if err != nil {
			fmt.Fprintf(p.log, "Saving playlist position: %v\n", err)
		}
		p.writeErr = err
	}
}
func (p *Playlist) save() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Close flushes the last update after the input loop returns.
func (p *Playlist) Close() error {
	close(p.wake)
	<-p.done
	return p.writeErr
}

// RestartEntry asks the command to replace the process after ordinary display
// teardown. The target and its position have already been checkpointed.
type RestartEntry struct{ Reason string }

func (e *RestartEntry) Error() string { return "playlist restart: " + e.Reason }

type playlistRun struct {
	p                  *Playlist
	live               *controlLoop
	current, target    int
	loading, stopAfter bool
	awaitingPicture    bool // swapped; wait for the first ready status for the new generation
	nextSave           time.Time
	transitionStart    time.Time
	loadErr            error
	swapped            bool
}

func (p *Playlist) attach(caps Capabilities) *playlistRun {
	return &playlistRun{p: p, live: newControlLoop(nil, caps), current: p.record.Index, target: -1}
}

func (s *playlistRun) checkpoint(m *Model, now time.Time, eof bool) {
	if s.target >= 0 || !m.MediaReady {
		return
	}
	pos := m.seekPosition()
	p := s.p
	p.mu.Lock()
	progress := p.list.Progress(s.current, p.record)
	if s.live.src != nil {
		if d := s.live.src.MediaDuration(); d > 0 {
			progress.Duration = d
		}
	}
	progress.Position = pos
	if eof || (progress.Duration > 0 && pos >= .92*progress.Duration) {
		progress.Watched = true
	}
	if progress.Watched {
		progress.Position = 0
	}
	progress.Updated = float64(now.UnixMicro()) / 1e6
	p.record.Position = pos
	p.record.Updated = progress.Updated
	p.record.Files[p.list.Entries[s.current].Path] = progress
	p.mu.Unlock()
	p.save()
	s.nextSave = now.Add(3 * time.Second)
}

func (s *playlistRun) restart(reason string) error {
	s.p.cursor(s.target, 0, false)
	s.p.save()
	return &RestartEntry{reason}
}

func (s *playlistRun) startLoad(m *Model) error {
	e := s.p.list.Entries[s.target]
	req := control.Request{Path: e.Path}
	if e.Audio != nil {
		v := float64(*e.Audio)
		req.AudioTrack = &v
	}
	switch e.Subtitle {
	case "", "auto":
		req.SubTrack = json.RawMessage(`"auto"`)
	case "off":
		req.SubTrack = json.RawMessage("null")
	case "sidecar":
		req.SubTrack = json.RawMessage(`"sidecar"`)
	default:
		req.SubTrack = json.RawMessage(e.Subtitle)
	}
	if err := s.live.loadCommand(m, &req, true); err != nil {
		return s.restart(err.Error())
	}
	s.loading = true
	s.live.pending.onResult = func(err error) {
		s.loadErr = err
		s.swapped = err == nil
	}
	return nil
}

func (s *playlistRun) transition(m *Model, now time.Time) error {
	if strings.HasPrefix(m.Message, "MEDIA ERROR:") {
		return s.restart(m.Message)
	}
	if now.Sub(s.transitionStart) > 15*time.Second {
		return s.restart("in-place change timed out")
	}
	if !s.loading {
		s.live.lookStep(m)
		if s.live.look != nil {
			return nil
		}
		if s.p.list.Entries[s.target].Look != m.lookPath {
			return s.restart("shader could not be applied in place")
		}
		return s.startLoad(m)
	}
	s.live.loadStep(m)
	if s.loadErr != nil {
		return s.restart(s.loadErr.Error())
	}
	if s.swapped {
		s.current, s.target = s.target, -1
		s.loading, s.swapped = false, false
		s.awaitingPicture = true
		s.p.cursor(s.current, 0, false)
		s.p.save()
		// Until a status for the new generation arrives, the last PTS and EOF
		// may still describe the previous file.
		m.MediaReady = false
		m.Message = "LOADING - ESC QUITS"
		s.nextSave = now
	}
	return nil
}

// step runs on the input thread only. Consume playlist bindings before P
// can reach the plain player's tune/save binding. Esc always wins.
func (s *playlistRun) step(m *Model, e *present.Events, started bool, now time.Time) error {
	if !started || e.Escape || e.WindowClose {
		return nil
	}
	for _, k := range e.Keys {
		if k.Key == present.KeyEscape {
			return nil
		}
	}
	target, dir := -1, 1
	keys := e.Keys[:0]
	for _, k := range e.Keys {
		if k.Mods & ^uint8(present.ModShift) != 0 {
			keys = append(keys, k)
			continue
		}
		switch k.Key {
		case 'n', 'p', ';':
			if k.Repeat || s.target >= 0 {
				continue
			}
			switch k.Key {
			case 'n':
				target, dir = s.current+1, 1
			case 'p':
				target, dir = s.current-1, -1
			case ';':
				s.stopAfter = !s.stopAfter
				fmt.Fprintf(s.p.log, "playlist stop after this file: %t\n", s.stopAfter)
			}
		default:
			keys = append(keys, k)
		}
	}
	e.Keys = keys
	if s.target >= 0 {
		return s.transition(m, now)
	}
	ready := m.MediaReady && m.mediaGeneration == m.SeekGeneration
	if s.awaitingPicture {
		switch {
		case strings.HasPrefix(m.Message, "MEDIA ERROR:"):
			s.target = s.current
			return s.restart(m.Message)
		case ready:
			s.awaitingPicture = false
		case now.Sub(s.transitionStart) > 15*time.Second:
			s.target = s.current
			return s.restart("no picture after in-place load")
		}
	}
	if strings.HasPrefix(m.Message, "MEDIA ERROR:") {
		return fmt.Errorf("playlist entry %d: %s", s.current+1, m.Message)
	}
	select {
	case jump := <-s.p.jumps:
		target, dir = jump.index, jump.direction
	default:
	}

	eof := ready && strings.HasPrefix(m.Message, "END OF FILE")
	if eof && target < 0 {
		target, dir = s.current+1, 1
	}
	if target < 0 {
		if ready && !now.Before(s.nextSave) {
			s.checkpoint(m, now, false)
		}
		return nil
	}
	s.checkpoint(m, now, eof)
	next := s.p.list.Available(target, dir, s.p.log)
	if next < 0 {
		if eof {
			s.p.cursor(s.current, 0, true)
			s.p.save()
			s.target = s.current
			m.Safety.Key(27)
		}
		return nil
	}
	if eof && s.stopAfter {
		s.p.cursor(next, 0, false)
		s.p.save()
		s.target = next
		m.Safety.Key(27)
		return nil
	}
	s.stopAfter = false
	s.target, s.transitionStart = next, now
	look := s.p.list.Entries[next].Look
	if look != m.lookPath {
		if err := s.live.lookCommand(m, &control.Request{Path: look}, true); err != nil {
			return s.restart(err.Error())
		}
		if s.live.look != nil {
			return nil
		}
	}
	return s.startLoad(m)
}
