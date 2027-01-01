package subs

import (
	"beamplay/internal/media"
	"context"
	"errors"
)

// ErrBitmap refuses a bitmap track (PGS, VobSub) for live switching.
var ErrBitmap = errors.New("bitmap subtitles not supported")

// Switchable reports whether stream s can be loaded with LoadTrack: any
// text track (ASS/SSA directly, SRT/WebVTT/mov_text through FFmpeg's ASS
// conversion).
func Switchable(s media.SubtitleStream) error {
	if s.Bitmap {
		return ErrBitmap
	}
	if !s.ASS && !s.Text {
		return errors.New("subtitle codec " + s.Codec + " not supported")
	}
	return nil
}

// loadBatch is how many subtitle packets LoadTrack reads between
// cancellation checks.
const loadBatch = 64

// LoadTrack builds a renderer for embedded stream s by reading every event
// of that stream through a demuxer of its own (media.SubtitleReader), so
// events the playing decoder has already passed are present too. It runs
// wherever the caller likes (a worker goroutine); the renderer it returns
// belongs to whoever takes it next. Fonts come from attachments, as in Open,
// or with nil from the reader's own copy of the container's attachments.
func LoadTrack(ctx context.Context, path string, s media.SubtitleStream, attachments []media.Attachment, cfg Config) (*Renderer, error) {
	if err := Switchable(s); err != nil {
		return nil, err
	}
	rd, err := media.OpenSubtitleReader(path, s.Stream)
	if err != nil {
		return nil, err
	}
	defer rd.Close()
	s.Header = rd.Header()
	if attachments == nil {
		if attachments, err = rd.Attachments(); err != nil {
			return nil, err
		}
	}
	r, err := Open(Choice{Source: "embedded", Stream: s}, attachments, cfg)
	if err != nil {
		return nil, err
	}
	fn, sinkCtx := r.Sink()
	for {
		if err := ctx.Err(); err != nil {
			r.Close()
			return nil, err
		}
		done, err := rd.Read(loadBatch, fn, sinkCtx)
		if err != nil {
			r.Close()
			return nil, err
		}
		if done {
			return r, nil
		}
	}
}

// Tracks is every text subtitle track of one file, read once (ReadTracks)
// with its fonts, so switching to any track builds a renderer from memory
// (LoadCached) instead of reading the whole file again. Read-only once
// built: LoadCached may run on several goroutines at once. Close after all.
type Tracks struct {
	cache *media.SubtitleCache
	fonts []media.Attachment
}

// ReadTracks reads every text subtitle track of path and the container's
// attachments in one demux pass. It reads the whole file (the events are
// interleaved with the video), so it belongs on a low-priority worker.
func ReadTracks(ctx context.Context, path string) (*Tracks, error) {
	c, err := media.OpenSubtitleCache(path)
	if err != nil {
		return nil, err
	}
	fonts, err := c.Attachments()
	if err != nil {
		c.Close()
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			c.Close()
			return nil, err
		}
		done, err := c.Read(loadBatch)
		if err != nil {
			c.Close()
			return nil, err
		}
		if done {
			return &Tracks{cache: c, fonts: fonts}, nil
		}
	}
}

// Bytes is the memory the tracks' events take (fonts not counted).
func (t *Tracks) Bytes() int { return t.cache.Bytes() }

// Close frees the events. No LoadCached may be running.
func (t *Tracks) Close() {
	if t != nil {
		t.cache.Close()
	}
}

// LoadCached builds a renderer for embedded stream s from t, as LoadTrack
// does from the file: the same header, fonts and events, no file I/O.
func LoadCached(t *Tracks, s media.SubtitleStream, cfg Config) (*Renderer, error) {
	if err := Switchable(s); err != nil {
		return nil, err
	}
	if !t.cache.Has(s.Stream) {
		return nil, errors.New("subtitle track not readable")
	}
	s.Header = t.cache.Header(s.Stream)
	r, err := Open(Choice{Source: "embedded", Stream: s}, t.fonts, cfg)
	if err != nil {
		return nil, err
	}
	fn, sinkCtx := r.Sink()
	t.cache.Replay(s.Stream, fn, sinkCtx)
	return r, nil
}
