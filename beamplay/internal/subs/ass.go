package subs

/*
#cgo pkg-config: libass fontconfig
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"beamplay/internal/media"
	"errors"
	"fmt"
	"os"
	"time"
	"unsafe"
)

// Config sizes the libass frame. The frame is the picture rectangle as it is
// rendered (for scanline sources that is width x tube lines, stretched later
// by the scanline stage); storage is the coded video size, so script
// coordinates, \pos and blur land where the typesetter put them.
type Config struct {
	FrameWidth, FrameHeight     int
	StorageWidth, StorageHeight int
	// VideoMatrix/VideoRange are FFmpeg names ("bt709", "tv") of how the
	// video is decoded, for YCbCr Matrix colour compatibility.
	VideoMatrix, VideoRange string
	// NoSystemFonts disables fontconfig, leaving only attached fonts (tests).
	NoSystemFonts bool
	// Style is "file" (also the zero value) or "fansub90s". Font is an
	// ordered comma-separated system family preference for fansub90s.
	Style, Font string
}

// Renderer owns one libass library/renderer/track. Not safe for concurrent
// use: feed (via the media sink) and Render on the same owner thread.
type Renderer struct {
	h             *C.bp_subs
	embedded      bool
	matrix        [12]C.float
	colorNote     string
	fonts         int
	width, height int
	// storage size, kept for Resize
	frameH, storageW, storageH int
	atlas                      []byte
	rows                       int
	parts                      []float32
	rendered                   bool
	atlasChanged               bool
}

// Open builds a renderer for an embedded track (choice.Stream.Header) or an
// external script (choice.File), registering every font attachment.
func Open(choice Choice, attachments []media.Attachment, cfg Config) (*Renderer, error) {
	return openWithFansub(choice, attachments, cfg, applyFansub)
}

func applyFansub(r *Renderer, family string) bool {
	font := C.CString(family)
	defer C.free(unsafe.Pointer(font))
	return C.bp_subs_fansub90s(r.h, font) != 0
}

// The per-open callback lets tests force font lookup failure without changing
// process-wide fontconfig state or racing other renderers.
func openWithFansub(choice Choice, attachments []media.Attachment, cfg Config, fansub func(*Renderer, string) bool) (*Renderer, error) {
	if cfg.FrameWidth <= 0 || cfg.FrameHeight <= 0 || cfg.StorageWidth <= 0 || cfg.StorageHeight <= 0 {
		return nil, errors.New("subtitles: invalid frame or storage size")
	}
	h := C.bp_subs_create()
	if h == nil {
		return nil, errors.New("subtitles: libass initialisation failed")
	}
	r := &Renderer{h: h, width: cfg.FrameWidth + 2, frameH: cfg.FrameHeight, storageW: cfg.StorageWidth, storageH: cfg.StorageHeight}
	switch choice.Source {
	case "embedded":
		var header *C.char
		if len(choice.Stream.Header) > 0 {
			header = (*C.char)(unsafe.Pointer(&choice.Stream.Header[0]))
		}
		if C.bp_subs_embedded(h, header, C.int(len(choice.Stream.Header))) == 0 {
			r.Close()
			return nil, errors.New("subtitles: track creation failed")
		}
		r.embedded = true
	case "file":
		path := C.CString(choice.File)
		ok := C.bp_subs_file(h, path)
		C.free(unsafe.Pointer(path))
		if ok == 0 {
			r.Close()
			return nil, errors.New("subtitles: cannot parse " + choice.File)
		}
	default:
		r.Close()
		return nil, errors.New("subtitles: nothing to open")
	}
	if cfg.Style == "fansub90s" && !fansub(r, cfg.Font) {
		fmt.Fprintln(os.Stderr, "subtitles: fansub font lookup failed; falling back to file styling")
		cfg.Style = "file"
	}
	for _, a := range attachments {
		// Avoid an attachment impersonating the chosen system family. Signs
		// keep their script styling, but resolve fonts from the system too.
		if cfg.Style == "fansub90s" {
			break
		}
		if !a.IsFont() || len(a.Data) == 0 {
			continue
		}
		name := C.CString(a.Name)
		C.bp_subs_add_font(h, name, (*C.char)(unsafe.Pointer(&a.Data[0])), C.int(len(a.Data)))
		C.free(unsafe.Pointer(name))
		r.fonts++
	}
	system := C.int(1)
	if cfg.NoSystemFonts {
		system = 0
	}
	C.bp_subs_fonts(h, system)
	C.bp_subs_configure(h, C.int(cfg.FrameWidth), C.int(cfg.FrameHeight), C.int(cfg.StorageWidth), C.int(cfg.StorageHeight))
	m, note := ColorMatrix(int(C.bp_subs_ycbcr(h)), cfg.VideoMatrix, cfg.VideoRange)
	for i, v := range m {
		r.matrix[i] = C.float(v)
	}
	r.colorNote = note
	return r, nil
}

// Sink is the media.Decoder.SetSubtitleSink callback and context for an
// embedded track, or nils for an external script (already fully loaded).
func (r *Renderer) Sink() (fn, ctx unsafe.Pointer) {
	if !r.embedded {
		return nil, nil
	}
	return C.bp_subs_sink_fn(), unsafe.Pointer(r.h)
}

func (r *Renderer) Fonts() int        { return r.fonts }
func (r *Renderer) Events() int       { return int(C.bp_subs_events(r.h)) }
func (r *Renderer) ColorNote() string { return r.colorNote }

// Render draws the subtitles at media time t (the picture's PTS) into the
// atlas. It reports whether the atlas or parts changed since the last call;
// when false the previous upload is still valid. Buffers only grow, so
// steady-state playback does not allocate in Go.
func (r *Renderer) Render(t time.Duration) bool {
	var change C.int
	img := C.bp_subs_render(r.h, C.int64_t(t/time.Millisecond), &change)
	r.atlasChanged = false
	if change == 0 && r.rendered {
		return false
	}
	if r.rendered && len(r.parts) > 0 && C.bp_subs_atlas_matches(img, (*C.uint8_t)(unsafe.Pointer(&r.atlas[0])), C.int(r.width), C.int(r.height), (*C.float)(unsafe.Pointer(&r.parts[0])), C.int(len(r.parts)/12)) != 0 {
		// libass can report content changes for colour/alpha changes too.
		// Compare coverage and packing exactly before reusing the atlas.
		var rows C.int
		written := C.bp_subs_pack(img, nil, C.int(r.width), C.int(r.height), (*C.float)(unsafe.Pointer(&r.parts[0])), C.int(len(r.parts)/12), &r.matrix[0], &rows)
		r.parts, r.rows = r.parts[:int(written)*12], int(rows)
		return true
	}
	r.rendered = true
	r.atlasChanged = true
	var rows C.int
	n := int(C.bp_subs_pack(img, nil, C.int(r.width), 0, nil, 0, nil, &rows))
	if n == 0 {
		r.rows, r.parts = 0, r.parts[:0]
		return true
	}
	const maxRows = 16384
	need := min(int(rows), maxRows)
	if need > r.height {
		r.height = max(need, 2*r.height, 256)
		r.height = min(r.height, maxRows)
		r.atlas = make([]byte, r.width*r.height)
	}
	if cap(r.parts) < n*12 {
		r.parts = make([]float32, 0, max(n*12, 2*cap(r.parts)))
	}
	clear(r.atlas[:r.width*need])
	parts := r.parts[:n*12]
	written := C.bp_subs_pack(img, (*C.uint8_t)(unsafe.Pointer(&r.atlas[0])), C.int(r.width), C.int(r.height), (*C.float)(unsafe.Pointer(&parts[0])), C.int(n), &r.matrix[0], &rows)
	r.parts, r.rows = parts[:int(written)*12], int(rows)
	return true
}

// AtlasChanged reports whether the last Render changed coverage pixels. A
// position/colour-only change still returns true from Render but needs only
// the new parts, keeping the previously uploaded atlas. Owner thread only.
func (r *Renderer) AtlasChanged() bool { return r.atlasChanged }

// Overlay returns the atlas (width x height, rows used) and the parts in the
// gpu.Overlay.Update layout. Valid until the next Render.
func (r *Renderer) Overlay() (atlas []byte, width, height, rows int, parts []float32) {
	return r.atlas, r.width, r.height, r.rows, r.parts
}

// FrameSize is the frame the renderer draws into.
func (r *Renderer) FrameSize() (int, int) {
	return r.width - 2, r.frameH
}

// Resize changes the frame size, keeping the track and its events; the
// next Render redraws. Owner thread only.
func (r *Renderer) Resize(frameW, frameH int) {
	if frameW <= 0 || frameH <= 0 {
		return
	}
	C.bp_subs_configure(r.h, C.int(frameW), C.int(frameH), C.int(r.storageW), C.int(r.storageH))
	r.width, r.frameH, r.height, r.atlas, r.rendered = frameW+2, frameH, 0, nil, false
}

// Close frees libass state. Detach the media sink first.
func (r *Renderer) Close() {
	if r != nil && r.h != nil {
		C.bp_subs_destroy(r.h)
		r.h = nil
	}
}
