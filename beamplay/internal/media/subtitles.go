package media

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"errors"
	"math"
	"sort"
	"strings"
	"unsafe"
)

// SubtitleStream describes one subtitle stream of the open container.
// Index counts subtitle streams only (the --sub-track number); Stream is the
// container stream index.
type SubtitleStream struct {
	Index, Stream          int
	Codec, Language, Title string
	ASS, Bitmap            bool
	// Text: text-based (ASS/SSA, or SRT/WebVTT/mov_text that FFmpeg
	// decodes into ASS dialogue for libass).
	Text            bool
	Default, Forced bool
	Header          []byte // ASS/SSA script header (codec extradata)
}

// Attachment is a container attachment (Matroska fonts and the like).
type Attachment struct {
	Name, MIMEType string
	Data           []byte
}

// IsFont reports whether the attachment looks like a font file. Matroska
// muxers use several MIME spellings, so the file extension also counts.
func (a Attachment) IsFont() bool {
	mime := strings.ToLower(a.MIMEType)
	if strings.Contains(mime, "font") || strings.Contains(mime, "truetype") || strings.Contains(mime, "opentype") {
		return true
	}
	name := strings.ToLower(a.Name)
	for _, ext := range []string{".ttf", ".otf", ".ttc", ".otc", ".woff", ".woff2"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

func (d *Decoder) describe(i int) (C.bp_media_stream_desc, error) {
	var desc C.bp_media_stream_desc
	if code := C.bp_media_stream_describe(d.handle, C.int(i), &desc); code < 0 {
		return desc, ffError("describe stream", code)
	}
	return desc, nil
}

func (d *Decoder) extradata(i int, size C.int) []byte {
	if size <= 0 {
		return nil
	}
	p := C.bp_media_stream_extradata(d.handle, C.int(i))
	if p == nil {
		return nil
	}
	return C.GoBytes(unsafe.Pointer(p), size)
}

// SubtitleStreams lists every subtitle stream, text and bitmap alike. It
// copies headers, so it belongs at setup, not on a render path.
func (d *Decoder) SubtitleStreams() ([]SubtitleStream, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.handle == nil || d.quarantined {
		return nil, errors.New("media: decoder closed")
	}
	var out []SubtitleStream
	for i := 0; i < int(C.bp_media_stream_count(d.handle)); i++ {
		desc, err := d.describe(i)
		if err != nil {
			return nil, err
		}
		if desc._type != C.AVMEDIA_TYPE_SUBTITLE {
			continue
		}
		s := SubtitleStream{
			Index: len(out), Stream: i, Codec: C.GoString(&desc.codec[0]),
			Language: C.GoString(&desc.language[0]), Title: C.GoString(&desc.title[0]),
			ASS: desc.is_ass != 0, Bitmap: desc.is_bitmap != 0, Text: desc.is_text != 0, Default: desc.is_default != 0, Forced: desc.is_forced != 0,
		}
		if s.ASS {
			s.Header = d.extradata(i, desc.extradata_size)
		}
		out = append(out, s)
	}
	return out, nil
}

// AudioStream describes one audio stream of the open container. Index counts
// audio streams only (the --audio-track number); Stream is the container
// stream index.
type AudioStream struct {
	Layout                 string `json:"-"`
	Index, Stream          int
	Codec, Language, Title string
	Channels               int
	Default                bool
}

// AudioStreams lists every audio stream in container order. Setup-time only.
func (d *Decoder) AudioStreams() ([]AudioStream, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.handle == nil || d.quarantined {
		return nil, errors.New("media: decoder closed")
	}
	var out []AudioStream
	for i := 0; i < int(C.bp_media_stream_count(d.handle)); i++ {
		desc, err := d.describe(i)
		if err != nil {
			return nil, err
		}
		if desc._type != C.AVMEDIA_TYPE_AUDIO {
			continue
		}
		out = append(out, AudioStream{
			Index: len(out), Stream: i, Codec: C.GoString(&desc.codec[0]),
			Language: C.GoString(&desc.language[0]), Title: C.GoString(&desc.title[0]),
			Layout: C.GoString(&desc.layout[0]), Channels: int(desc.channels), Default: desc.is_default != 0,
		})
	}
	return out, nil
}

// Attachments copies every container attachment (typically 1-50 MB of fonts
// for fansubs). Setup-time only.
func (d *Decoder) Attachments() ([]Attachment, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.handle == nil || d.quarantined {
		return nil, errors.New("media: decoder closed")
	}
	var out []Attachment
	for i := 0; i < int(C.bp_media_stream_count(d.handle)); i++ {
		desc, err := d.describe(i)
		if err != nil {
			return nil, err
		}
		if desc._type != C.AVMEDIA_TYPE_ATTACHMENT {
			continue
		}
		out = append(out, Attachment{Name: C.GoString(&desc.filename[0]), MIMEType: C.GoString(&desc.mimetype[0]), Data: d.extradata(i, desc.extradata_size)})
	}
	return out, nil
}

// SetSubtitleSink routes the packets of container stream `stream` to a C
// callback of type bp_media_sub_sink while Next demuxes video. The callback
// runs on the goroutine calling Next, under the decoder lock. Pass stream < 0
// to detach; the caller must detach (or close the decoder) before freeing ctx.
// Non-ASS text streams are decoded to ASS dialogue lines first; the error is
// that decoder failing to open (the sink stays detached).
func (d *Decoder) SetSubtitleSink(stream int, sink, ctx unsafe.Pointer) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.handle == nil || d.quarantined {
		return nil
	}
	if code := C.bp_media_set_sub_sink(d.handle, C.int(stream), C.bp_media_sub_sink(sink), ctx); code < 0 {
		return ffError("subtitle decoder", code)
	}
	return nil
}

// Chapter is one container chapter, in seconds on the decoded-frame
// timeline. End is the next chapter's start (or the duration) when the
// container gives none.
type Chapter struct {
	Start, End float64
	Title      string
}

// Chapters lists the container's chapters in start order. Setup-time only.
func (d *Decoder) Chapters() ([]Chapter, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.handle == nil || d.quarantined {
		return nil, errors.New("media: decoder closed")
	}
	out := []Chapter{}
	var title [512]C.char
	for i := 0; i < int(C.bp_media_chapter_count(d.handle)); i++ {
		var start, end C.double
		if code := C.bp_media_chapter(d.handle, C.int(i), &start, &end, &title[0], C.int(len(title))); code < 0 {
			return nil, ffError("chapter", code)
		}
		out = append(out, Chapter{Start: float64(start), End: float64(end), Title: C.GoString(&title[0])})
	}
	return NormalizeChapters(out, d.metadata.Duration.Seconds()), nil
}

// NormalizeChapters sorts by start, clamps starts at 0 and fills missing or
// inverted ends from the next chapter's start (the last from duration).
func NormalizeChapters(in []Chapter, duration float64) []Chapter {
	out := append([]Chapter{}, in...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	for i := range out {
		out[i].Start = math.Max(0, out[i].Start)
		if out[i].End >= out[i].Start {
			continue
		}
		switch {
		case i+1 < len(out):
			out[i].End = math.Max(out[i].Start, out[i+1].Start)
		case duration > out[i].Start:
			out[i].End = duration
		default:
			out[i].End = out[i].Start
		}
	}
	return out
}

// SubtitleReader is a demuxer of its own that reads one subtitle stream of
// a file (every other stream discarded), handing its events to the same
// kind of sink as SetSubtitleSink, with the same times. It loads a newly
// selected track without touching the playing decoder. One goroutine at a
// time.
type SubtitleReader struct {
	handle *C.bp_sub_reader
}

// OpenSubtitleReader opens path for container stream `stream`.
func OpenSubtitleReader(path string, stream int) (*SubtitleReader, error) {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	r := &SubtitleReader{}
	if code := C.bp_sub_reader_open(p, C.int(stream), &r.handle); code < 0 {
		return nil, ffError("subtitle reader", code)
	}
	return r, nil
}

// Header is the track's ASS script header (generated by FFmpeg for SRT and
// other non-ASS text tracks).
func (r *SubtitleReader) Header() []byte {
	var size C.int
	p := C.bp_sub_reader_header(r.handle, &size)
	if p == nil || size <= 0 {
		return nil
	}
	return C.GoBytes(unsafe.Pointer(p), size)
}

// Attachments copies the container's attachments (fonts) through the
// reader's own demuxer.
func (r *SubtitleReader) Attachments() ([]Attachment, error) {
	var out []Attachment
	for i := 0; i < int(C.bp_sub_reader_stream_count(r.handle)); i++ {
		var desc C.bp_media_stream_desc
		if code := C.bp_sub_reader_describe(r.handle, C.int(i), &desc); code < 0 {
			return nil, ffError("describe stream", code)
		}
		if desc._type != C.AVMEDIA_TYPE_ATTACHMENT {
			continue
		}
		var data []byte
		if desc.extradata_size > 0 {
			if p := C.bp_sub_reader_extradata(r.handle, C.int(i)); p != nil {
				data = C.GoBytes(unsafe.Pointer(p), desc.extradata_size)
			}
		}
		out = append(out, Attachment{Name: C.GoString(&desc.filename[0]), MIMEType: C.GoString(&desc.mimetype[0]), Data: data})
	}
	return out, nil
}

// Read feeds up to maxPackets demuxed packets' events to sink; done at the
// end of the file.
func (r *SubtitleReader) Read(maxPackets int, sink, ctx unsafe.Pointer) (done bool, err error) {
	code := C.bp_sub_reader_read(r.handle, C.int(maxPackets), C.bp_media_sub_sink(sink), ctx)
	if code < 0 {
		return true, ffError("subtitle read", code)
	}
	return code == 0, nil
}

func (r *SubtitleReader) Close() {
	if r != nil && r.handle != nil {
		C.bp_sub_reader_close(&r.handle)
	}
}

// SubtitleCache reads every text subtitle stream of a file in one demux
// pass (a SubtitleReader reads the whole file for one stream) and keeps
// their events in C memory, so a switch to any of them replays events
// without touching the file. One goroutine reads it (Read until done);
// once done, Has, Header and Replay are read-only and may run on several
// goroutines at once. Close after all of them.
type SubtitleCache struct {
	handle *C.bp_sub_cache
}

// OpenSubtitleCache opens path for reading its text subtitle streams.
func OpenSubtitleCache(path string) (*SubtitleCache, error) {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	c := &SubtitleCache{}
	if code := C.bp_sub_cache_open(p, &c.handle); code < 0 {
		return nil, ffError("subtitle cache", code)
	}
	return c, nil
}

// Attachments copies the container's attachments (fonts). Before Read is
// done only: the demuxer is closed once the file is read.
func (c *SubtitleCache) Attachments() ([]Attachment, error) {
	var out []Attachment
	for i := 0; i < int(C.bp_sub_cache_stream_count(c.handle)); i++ {
		var desc C.bp_media_stream_desc
		if code := C.bp_sub_cache_describe(c.handle, C.int(i), &desc); code < 0 {
			return nil, ffError("describe stream", code)
		}
		if desc._type != C.AVMEDIA_TYPE_ATTACHMENT {
			continue
		}
		var data []byte
		if desc.extradata_size > 0 {
			if p := C.bp_sub_cache_extradata(c.handle, C.int(i)); p != nil {
				data = C.GoBytes(unsafe.Pointer(p), desc.extradata_size)
			}
		}
		out = append(out, Attachment{Name: C.GoString(&desc.filename[0]), MIMEType: C.GoString(&desc.mimetype[0]), Data: data})
	}
	return out, nil
}

// Read demuxes up to maxPackets packets into the cache; done once the
// whole file is read.
func (c *SubtitleCache) Read(maxPackets int) (done bool, err error) {
	code := C.bp_sub_cache_read(c.handle, C.int(maxPackets))
	if code < 0 {
		return true, ffError("subtitle cache read", code)
	}
	return code == 0, nil
}

// Has reports whether container stream `stream` is in the (fully read)
// cache.
func (c *SubtitleCache) Has(stream int) bool { return C.bp_sub_cache_has(c.handle, C.int(stream)) != 0 }

// Bytes is the memory the cached events take.
func (c *SubtitleCache) Bytes() int { return int(C.bp_sub_cache_bytes(c.handle)) }

// Header is the stream's ASS script header (generated by FFmpeg for SRT
// and other non-ASS text tracks), as SubtitleReader.Header.
func (c *SubtitleCache) Header(stream int) []byte {
	var size C.int
	p := C.bp_sub_cache_header(c.handle, C.int(stream), &size)
	if p == nil || size <= 0 {
		return nil
	}
	return C.GoBytes(unsafe.Pointer(p), size)
}

// Replay hands every cached event of stream to sink (the SetSubtitleSink
// kind), with the times a SubtitleReader gives; the event count, or -1 for
// a stream not in the cache.
func (c *SubtitleCache) Replay(stream int, sink, ctx unsafe.Pointer) int {
	return int(C.bp_sub_cache_replay(c.handle, C.int(stream), C.bp_media_sub_sink(sink), ctx))
}

func (c *SubtitleCache) Close() {
	if c != nil && c.handle != nil {
		C.bp_sub_cache_close(&c.handle)
	}
}
