// Package media owns in-process FFmpeg demux/decode and C-owned AVFrames.
// Decoder methods belong on a media worker, never on the per-refresh thread.
package media

/*
#cgo pkg-config: libavformat libavcodec libavutil libavfilter
#include <stdlib.h>
#include "shim.h"
// A signed 128-bit intermediate holds int64 PTS * int32 time base * 1e9.
static int64_t timestamp_ns(int64_t pts, int64_t num, int64_t den) {
    __int128 ns = (__int128)pts * num * 1000000000 / den;
    if (ns > INT64_MAX) return INT64_MAX;
    if (ns < INT64_MIN) return INT64_MIN;
    return (int64_t)ns;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

type Rate struct{ Num, Den int64 }

func (r Rate) Float64() float64 {
	if r.Den == 0 {
		return 0
	}
	return float64(r.Num) / float64(r.Den)
}
func (r Rate) String() string { return fmt.Sprintf("%d/%d", r.Num, r.Den) }
func rate(num, den int64) Rate {
	if den == 0 {
		return Rate{}
	}
	if den < 0 {
		num, den = -num, -den
	}
	a, b := num, den
	if a < 0 {
		a = -a
	}
	for b != 0 {
		a, b = b, a%b
	}
	if a == 0 {
		a = 1
	}
	return Rate{num / a, den / a}
}

// SnapRate tolerates Matroska's millisecond time-base rounding (§4.1).
// Unknown rates retain their original rational; this never assumes CFR.
func SnapRate(r Rate) Rate {
	standards := [...]Rate{{24000, 1001}, {24, 1}, {25, 1}, {30000, 1001}, {30, 1}, {48, 1}, {50, 1}, {60000, 1001}, {60, 1}, {72, 1}, {90, 1}, {96, 1}, {100, 1}, {120000, 1001}, {120, 1}, {144, 1}, {165, 1}, {240000, 1001}, {240, 1}, {360, 1}}
	best, distance := rate(r.Num, r.Den), math.Inf(1)
	for _, s := range standards {
		d := math.Abs(r.Float64()/s.Float64() - 1)
		if d <= .002 && d < distance {
			best, distance = s, d
		}
	}
	return best
}

type Color struct{ Matrix, Range, Primaries, Transfer, ChromaLocation string }
type Metadata struct {
	BitDepth                             int `json:"-"`
	Width, Height                        int
	SourceRate, FrameRate, TimeBase, SAR Rate
	Color                                Color
	RawColor                             Color
	ColorReason, RateReason              string
	ObservedRate                         Rate
	RateSet                              []Rate
	FieldOrder                           int
	Rotation                             float64
	DisplayTurns                         int // clockwise quarter turns, then DisplayFlip horizontally
	DisplayFlip                          bool
	Duration, Start                      time.Duration
	Codec, DecodePath, DecodeReason      string
	HardwareRequested                    bool
	NativeUnavailableReason              string
	Cadence                              Cadence
}

// DisplayGeometry is the upright storage size and pixel aspect ratio. Decode
// dimensions stay unchanged; rotation happens during the GPU picture render.
func (m Metadata) DisplayGeometry() (width, height int, sar Rate) {
	if m.DisplayTurns%2 != 0 {
		return m.Height, m.Width, Rate{Num: m.SAR.Den, Den: m.SAR.Num}
	}
	return m.Width, m.Height, m.SAR
}

type FrameMetadata struct {
	Width, Height, PixelFormat              int
	PTS                                     int64
	HasPTS                                  bool
	TimeBase, SAR                           Rate
	Timestamp, Duration                     time.Duration
	Color                                   Color
	Interlaced, TopFieldFirst               bool
	DecodedInterlaced, HasDecodedFieldFlags bool
	Hardware, DecodedHardware               bool
	RepeatPict                              int
	IDetSingle, IDetMultiple, IDetRepeat    string
}
type Cadence string

const (
	Progressive Cadence = "progressive"
	Interlaced  Cadence = "interlaced-bwdif-field-rate"
	Telecine    Cadence = "telecine-fieldmatch-decimate"
	Variable    Cadence = "vfr-pts-driven"
)

type Mode string

const (
	Auto            Mode = "auto"
	Passthrough     Mode = "passthrough"
	Deinterlace     Mode = "bwdif"
	InverseTelecine Mode = "ivtc"
)

type OpenOptions struct {
	Mode Mode
	// DisableProbes is a hardware-no-seeks diagnostic: no cadence/rate rewinds,
	// explicitly passthrough only. Normal playback always measures source PTS.
	DisableProbes bool
	// ColorProfile resolves untagged source primaries: auto (Japanese SD
	// SMPTE-C default), ntsc, pal, or bt709. Tagged sources remain authoritative.
	ColorProfile string
	// HardwareDevice is a borrowed FFmpeg AVBufferRef to an AVHWDeviceContext.
	// A shared Vulkan device must be supplied by the renderer; media never
	// constructs a second device and calls it zero-copy (§4.1).
	// HEVC and FFV1 fall back to software before referencing this device;
	// Metadata.NativeUnavailableReason explains the native DPB validation gate.
	HardwareDevice unsafe.Pointer
}

type Decoder struct {
	mu            sync.Mutex
	handle        *C.bp_media
	metadata      Metadata
	seekTarget    time.Duration
	seeking       bool
	colorDefaults [5]C.int
	quarantined   bool
}
type Frame struct {
	handle      *C.AVFrame
	metadata    FrameMetadata
	quarantined atomic.Bool
}

func Version() string                    { return C.GoString(C.bp_media_version()) }
func Open(path string) (*Decoder, error) { return OpenWithOptions(path, OpenOptions{}) }
func OpenWithOptions(path string, options OpenOptions) (*Decoder, error) {
	if options.DisableProbes && options.Mode != Passthrough {
		return nil, errors.New("media: no-probe diagnostic requires explicit passthrough")
	}
	if options.ColorProfile != "" && options.ColorProfile != "auto" && options.ColorProfile != "ntsc" && options.ColorProfile != "pal" && options.ColorProfile != "bt709" {
		return nil, fmt.Errorf("media: unknown untagged color profile %q", options.ColorProfile)
	}
	if options.Mode != "" && options.Mode != Auto && options.Mode != Passthrough && options.Mode != Deinterlace && options.Mode != InverseTelecine {
		return nil, fmt.Errorf("media: unknown processing mode %q", options.Mode)
	}
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	d := &Decoder{}
	var info C.bp_stream_info
	// Native HEVC DPB and FFV1 setup-descriptor support remain gated until a
	// corrected dependency passes validation; there is no guessed fixed version.
	if err := C.bp_media_open(p, options.HardwareDevice, C.int(1), C.int(1), &d.handle, &info); err < 0 {
		return nil, ffError("open", err)
	}
	d.metadata = Metadata{
		BitDepth: int(info.depth), Width: int(info.width), Height: int(info.height),
		SourceRate: rate(int64(info.rate_num), int64(info.rate_den)),
		TimeBase:   rate(int64(info.time_num), int64(info.time_den)), SAR: rate(int64(info.sar_num), int64(info.sar_den)),
		Color:      color(info.matrix, info._range, info.primaries, info.transfer, info.chroma),
		FieldOrder: int(info.field_order), Rotation: float64(info.rotation),
		DisplayTurns: int(info.display_turns), DisplayFlip: info.display_flip != 0,
		Duration: time.Duration(info.duration_us) * time.Microsecond, Start: time.Duration(info.start_us) * time.Microsecond,
		Codec: C.GoString(&info.codec[0]), DecodePath: "software", DecodeReason: "shared Vulkan AVHWDeviceContext not supplied",
		Cadence: Progressive,
	}
	d.metadata.HardwareRequested = options.HardwareDevice != nil
	d.metadata.DecodePath, d.metadata.DecodeReason, d.metadata.NativeUnavailableReason =
		decodeCapabilityPolicy(d.metadata.HardwareRequested, int(info.hardware_blocked), uint32(info.ffv1_missing_features), Version())
	d.metadata.FrameRate = SnapRate(d.metadata.SourceRate)
	d.metadata.RawColor = d.metadata.Color
	d.configureColor(info, options.ColorProfile)
	if d.metadata.SAR.Num == 0 {
		d.metadata.SAR = Rate{1, 1}
	}
	mode := options.Mode
	if mode == "" || mode == Auto {
		cadence, err := d.identify()
		if err != nil {
			d.Close()
			return nil, err
		}
		d.metadata.Cadence = cadence
		switch cadence {
		case Interlaced:
			mode = Deinterlace
		case Telecine:
			mode = InverseTelecine
		default:
			mode = Passthrough
		}
	}
	if !options.DisableProbes {
		if err := d.probeRateSet(); err != nil {
			d.Close()
			return nil, err
		}
	} else {
		d.metadata.RateReason = "hardware-no-seeks diagnostic: PTS and cadence probes disabled; snapped header only"
	}
	var filter string
	switch mode {
	case Deinterlace:
		filter = "bwdif=mode=send_field:parity=auto:deint=all"
		d.metadata.Cadence = Interlaced
		d.metadata.FrameRate = rate(d.metadata.FrameRate.Num*2, d.metadata.FrameRate.Den)
	case InverseTelecine:
		// Mixed DVD segments can retain combed frames after field matching. Clean
		// only those frames at frame rate before decimation; matched film is intact.
		filter = "fieldmatch=order=auto:combmatch=full,bwdif=mode=send_frame:deint=interlaced,decimate=cycle=5"
		d.metadata.Cadence = Telecine
		d.metadata.FrameRate = SnapRate(rate(d.metadata.FrameRate.Num*4, d.metadata.FrameRate.Den*5))
	}
	if err := d.setFilter(filter); err != nil {
		d.Close()
		return nil, err
	}
	if d.metadata.DecodePath == "vulkan" && mode == Deinterlace {
		d.metadata.DecodePath = "vulkan-decode/software-bwdif"
		d.metadata.DecodeReason = "shared Vulkan decode; software field-rate filter requires download"
	}
	if d.metadata.DecodePath == "vulkan" && mode == InverseTelecine {
		d.metadata.DecodePath = "vulkan-decode/software-ivtc"
		d.metadata.DecodeReason = "shared Vulkan decode; software fieldmatch/decimate requires download"
	}
	runtime.SetFinalizer(d, (*Decoder).Close)
	return d, nil
}

func color(matrix, rng, primaries, transfer, chroma C.int) Color {
	return Color{C.GoString(C.bp_media_color_name(0, matrix)), C.GoString(C.bp_media_color_name(1, rng)), C.GoString(C.bp_media_color_name(2, primaries)), C.GoString(C.bp_media_color_name(3, transfer)), C.GoString(C.bp_media_color_name(4, chroma))}
}
func ffError(op string, err C.int) error {
	if int(err) == -541478725 {
		return io.EOF
	}
	var buf [256]C.char
	C.bp_media_error(err, &buf[0], C.int(len(buf)))
	return fmt.Errorf("media %s: %s", op, C.GoString(&buf[0]))
}
func (d *Decoder) setFilter(filter string) error {
	text := C.CString(filter)
	defer C.free(unsafe.Pointer(text))
	if err := C.bp_media_filter(d.handle, text); err < 0 {
		return ffError("filter", err)
	}
	return nil
}
func (d *Decoder) next() (*Frame, error) {
	var handle *C.AVFrame
	if err := C.bp_media_next(d.handle, &handle); err < 0 {
		return nil, ffError("decode", err)
	}
	C.bp_media_frame_color(handle, d.colorDefaults[0], d.colorDefaults[1], d.colorDefaults[2], d.colorDefaults[3], d.colorDefaults[4])
	var i C.bp_frame_info
	C.bp_media_frame_info(handle, &i)
	tb := rate(int64(i.time_num), int64(i.time_den))
	m := FrameMetadata{
		Width: int(i.width), Height: int(i.height), PixelFormat: int(i.format), PTS: int64(i.pts), HasPTS: int64(i.pts) != math.MinInt64,
		TimeBase: tb, SAR: rate(int64(i.sar_num), int64(i.sar_den)),
		Color:      color(i.matrix, i._range, i.primaries, i.transfer, i.chroma),
		Interlaced: i.interlaced != 0, TopFieldFirst: i.top_first != 0, RepeatPict: int(i.repeat),
		DecodedInterlaced: i.decoded_interlaced != 0, HasDecodedFieldFlags: i.has_decoded_field_flags != 0,
		Hardware: i.hardware != 0, DecodedHardware: i.decoded_hardware != 0,
		IDetSingle: C.GoString(&i.idet_single[0]), IDetMultiple: C.GoString(&i.idet_multi[0]), IDetRepeat: C.GoString(&i.idet_repeat[0]),
	}
	if m.HasPTS {
		m.Timestamp = timestamp(m.PTS, tb) - d.metadata.Start
		// The container origin has only microsecond precision. Do not turn
		// its rounding error into a whole frame of discarded seek preroll.
		if m.Timestamp < 0 && m.Timestamp > -time.Microsecond {
			m.Timestamp = 0
		}
	}
	m.Duration = timestamp(int64(i.duration), tb)
	f := &Frame{handle: handle, metadata: m}
	if d.metadata.DecodePath == "hardware-device-requested" {
		if m.DecodedHardware {
			d.metadata.DecodePath = "vulkan"
			d.metadata.DecodeReason = "shared Vulkan decoder selected"
		} else {
			d.metadata.DecodePath = "software"
			d.metadata.DecodeReason = "codec/profile rejected shared Vulkan format; software fallback"
		}
	}
	runtime.SetFinalizer(f, (*Frame).Close)
	return f, nil
}
func timestamp(pts int64, tb Rate) time.Duration {
	if tb.Den <= 0 {
		return 0
	}
	return time.Duration(C.timestamp_ns(C.int64_t(pts), C.int64_t(tb.Num), C.int64_t(tb.Den)))
}

func (d *Decoder) Metadata() Metadata { d.mu.Lock(); defer d.mu.Unlock(); return d.metadata }
func (d *Decoder) Next() (*Frame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.quarantined {
		return nil, ErrQuarantined
	}
	if d.handle == nil {
		return nil, errors.New("media: decoder closed")
	}
	for {
		f, err := d.next()
		if err != nil {
			return nil, err
		}
		// A demux seek lands on a keyframe. Discard its preroll on this worker,
		// while the render thread continues scanning its previous field image.
		if d.seeking && f.metadata.HasPTS && f.metadata.Timestamp < d.seekTarget {
			f.Close()
			continue
		}
		d.seeking = false
		return f, nil
	}
}
func (d *Decoder) Seek(position time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.quarantined {
		return ErrQuarantined
	}
	if d.handle == nil {
		return errors.New("media: decoder closed")
	}
	if position < 0 {
		return errors.New("media: negative seek")
	}
	if err := C.bp_media_seek(d.handle, C.int64_t(position/time.Microsecond)); err < 0 {
		return ffError("seek", err)
	}
	d.seekTarget, d.seeking = position, true
	return nil
}
func (d *Decoder) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.quarantined {
		return
	}
	if d.handle != nil {
		C.bp_media_close(&d.handle)
	}
	runtime.SetFinalizer(d, nil)
}

// AVFrame is borrowed until Close. Callers must retain Frame across GPU calls
// (runtime.KeepAlive) and must not close it concurrently with rendering.
func (f *Frame) AVFrame() unsafe.Pointer {
	if f.quarantined.Load() {
		return nil
	}
	return unsafe.Pointer(f.handle)
}
func (f *Frame) Metadata() FrameMetadata { return f.metadata }

// Luma copies normalized code values (Y/maxcode, preserving limited range).
// This offline analysis helper allocates and must not run on the refresh thread.
func (f *Frame) Luma() ([]float32, int, int, error) {
	if f.quarantined.Load() {
		return nil, 0, 0, ErrQuarantined
	}
	if f.handle == nil {
		return nil, 0, 0, errors.New("media: frame closed")
	}
	w, h := f.metadata.Width, f.metadata.Height
	if w <= 0 || h <= 0 {
		return nil, 0, 0, errors.New("media: invalid frame dimensions")
	}
	pixels := make([]float32, w*h)
	code := C.bp_media_frame_luma(f.handle, (*C.float)(unsafe.Pointer(&pixels[0])), C.int(len(pixels)))
	runtime.KeepAlive(f)
	if code < 0 {
		return nil, 0, 0, ffError("copy luma", code)
	}
	return pixels, w, h, nil
}
func (f *Frame) Close() {
	if f.quarantined.Load() {
		return
	}
	if f.handle != nil {
		C.bp_media_frame_free(&f.handle)
	}
	runtime.SetFinalizer(f, nil)
}

// Identify uses actual frame flags, PTS and idet together: a stream's field_order
// alone cannot distinguish film pulldown from genuine 59.94-field video (§4.10).
func (d *Decoder) identify() (Cadence, error) {
	if err := d.setFilter("idet"); err != nil {
		return "", err
	}
	sample := make([]FrameMetadata, 0, 90)
	for len(sample) < cap(sample) {
		f, err := d.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		sample = append(sample, f.metadata)
		f.Close()
	}
	if len(sample) == 0 {
		return "", errors.New("media: video stream contains no decodable frames")
	}
	cadence := Classify(sample, d.metadata.FrameRate, d.metadata.FieldOrder)
	// Rewind before the first delivered frame; the cadence sample is never
	// exposed as playback data. Seekability is required for this file-based API.
	if err := C.bp_media_seek(d.handle, 0); err < 0 {
		return "", ffError("rewind after cadence detection", err)
	}
	return cadence, nil
}

// Classify is pure Go so detection policy can be checked independently of cgo.
func Classify(frames []FrameMetadata, fps Rate, fieldOrder int) Cadence {
	interlaced, decodedFlags, idetTop, idetBottom, top, bottom, repeated, irregular, intervals := 0, 0, 0, 0, 0, 0, 0, 0, 0
	expected := float64(time.Second) / fps.Float64()
	for i, f := range frames {
		fieldFlag := f.Interlaced
		if f.HasDecodedFieldFlags {
			decodedFlags++
			fieldFlag = f.DecodedInterlaced
		}
		if fieldFlag {
			interlaced++
		}
		if f.IDetMultiple == "tff" {
			idetTop++
		} else if f.IDetMultiple == "bff" {
			idetBottom++
		}
		if f.IDetRepeat == "top" {
			top++
		}
		if f.IDetRepeat == "bottom" {
			bottom++
		}
		if f.RepeatPict > 0 {
			repeated++
		}
		if i > 0 && f.HasPTS && frames[i-1].HasPTS && fps.Float64() > 0 {
			delta := float64(f.Timestamp - frames[i-1].Timestamp)
			// Quantized Matroska timestamps alternate 16/17 ms at 59.94.
			if math.Abs(delta-expected) > math.Max(float64(2*time.Millisecond), expected*.1) {
				irregular++
			}
			intervals++
		}
	}
	n := float64(len(frames))
	if n == 0 {
		return Progressive
	}
	ntsc := math.Abs(fps.Float64()/(30000.0/1001)-1) < .002
	if ntsc && ((float64(top+bottom)/n >= .25 && float64(top)/n > .08 && float64(bottom)/n > .08) || float64(repeated)/n >= .2) {
		return Telecine
	}
	// Fine progressive detail can fool idet, even with consistent field order.
	// Trust decoded progressive flags unless the container declares fields;
	// otherwise the idet fallback must agree on one field order.
	if float64(interlaced)/n > .2 || (fieldOrder != 1 && (decodedFlags == 0 || fieldOrder > 1) && float64(max(idetTop, idetBottom))/n > .8) || (fieldOrder > 1 && interlaced > 0) {
		return Interlaced
	}
	if intervals > 4 && float64(irregular)/float64(intervals) > .1 {
		return Variable
	}
	return Progressive
}
