// Package audio owns FFmpeg sound decoding and SDL3 output on a separate worker.
// Playback free-runs at the planned video speed with optional slow drift correction;
// starts and restarts warm the device and align queued sound to a fresh video clock.
// A drained playback queue reuses that alignment, separately from rate correction.
// Positive PCM timestamp gaps over 10 ms become silence in bounded queue blocks.
// The decoder reuses its sample-format converter until format changes or a seek.
// From beamplay/, run go test ./internal/audio; tests use dummy audio output.
// Passing queue, restart and drift tests checks the model, not acoustic sync.
package audio

/*
#cgo pkg-config: sdl3 libavformat libavcodec libavutil libswresample
#include "shim.h"
#include <stdlib.h>
#include <libavutil/error.h>
#include <libavutil/mem.h>
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
	"unsafe"
)

type Stream struct {
	mu             sync.Mutex
	handle         *C.SDL_AudioStream
	rate, channels int
}

// SDL can acknowledge Resume before a cold backend pulls its first buffer.
func (*Stream) NeedsStartupWarmup() bool { return true }

func silenceBlock(rate, channels, frames int) (*Block, error) {
	b := &Block{Rate: rate, Channels: channels, Frames: frames}
	b.pcm.data = (*C.float)(C.av_mallocz(C.size_t(frames*channels) * 4))
	if b.pcm.data == nil {
		return nil, errors.New("audio: allocating silence")
	}
	b.pcm.rate, b.pcm.channels, b.pcm.frames = C.int(rate), C.int(channels), C.int(frames)
	return b, nil
}

// Open initializes audio only. Tests must set SDL_AUDIO_DRIVER=dummy before
// this call; no SDL video subsystem or display object is involved.
func Open(rate, channels int) (*Stream, error) {
	if rate < 8000 || rate > 384000 || channels < 1 || channels > 32 {
		return nil, errors.New("audio: invalid PCM format")
	}
	handle := C.bp_audio_open(C.int(rate), C.int(channels))
	if handle == nil {
		err := sdlError()
		fmt.Fprintf(os.Stderr, "event=audio_device_failed rate=%d channels=%d err=%q\n", rate, channels, err)
		return nil, err
	}
	s := &Stream{handle: handle, rate: rate, channels: channels}
	fmt.Fprintf(os.Stderr, "event=audio_device driver=%q device=%q rate=%d channels=%d\n", C.GoString(C.SDL_GetCurrentAudioDriver()), C.GoString(C.SDL_GetAudioDeviceName(C.SDL_GetAudioStreamDevice(handle))), rate, channels)
	return s, nil
}
func sdlError() error { return fmt.Errorf("audio: SDL: %s", C.GoString(C.SDL_GetError())) }
func (s *Stream) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle != nil {
		C.bp_audio_close(s.handle)
		s.handle = nil
	}
}
func (s *Stream) SetSpeed(ratio float64) error {
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < .01 || ratio > 100 {
		return errors.New("audio: invalid resample ratio")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == nil {
		return errors.New("audio: closed stream")
	}
	if !bool(C.SDL_SetAudioStreamFrequencyRatio(s.handle, C.float(nearestStreamRatio(s.rate, ratio)))) {
		return sdlError()
	}
	return nil
}

// SDL 3.4 consumes at int(float32(sourceRate) * ratio) Hz. Select the
// nearest whole Hz, then round the float ratio upward if needed to keep
// that integer from falling into the preceding bin. Sending an almost
// integral rate also works if SDL later supports fractional rates.
func nearestStreamRatio(rate int, ratio float64) float32 {
	hz := float32(math.Round(float64(rate) * ratio))
	r := hz / float32(rate)
	if float32(rate)*r < hz {
		r = math.Nextafter32(r, float32(math.Inf(1)))
	}
	// For an arbitrary source rate, rounding at SDL's minimum ratio can
	// put the quotient just below 0.01. Keep the public input range valid.
	if r < .01 {
		r = .01
	}
	return r
}

// SetGain scales the stream's output (1 = unity, SDL's default).
func (s *Stream) SetGain(gain float64) error {
	if math.IsNaN(gain) || gain < 0 || gain > 10 {
		return errors.New("audio: invalid gain")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == nil {
		return errors.New("audio: closed stream")
	}
	if !bool(C.SDL_SetAudioStreamGain(s.handle, C.float(gain))) {
		return sdlError()
	}
	return nil
}
func (s *Stream) Speed() (float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == nil {
		return 0, errors.New("audio: closed stream")
	}
	r := C.SDL_GetAudioStreamFrequencyRatio(s.handle)
	if r == 0 {
		return 0, sdlError()
	}
	return float64(r), nil
}
func (s *Stream) Resume() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == nil {
		return errors.New("audio: closed stream")
	}
	if !bool(C.SDL_ResumeAudioStreamDevice(s.handle)) {
		return sdlError()
	}
	return nil
}
func (s *Stream) Pause() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == nil {
		return errors.New("audio: closed stream")
	}
	if !bool(C.SDL_PauseAudioStreamDevice(s.handle)) {
		return sdlError()
	}
	return nil
}
func (s *Stream) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == nil {
		return errors.New("audio: closed stream")
	}
	if !bool(C.SDL_ClearAudioStream(s.handle)) {
		return sdlError()
	}
	return nil
}
func (s *Stream) Driver() string { return C.GoString(C.SDL_GetCurrentAudioDriver()) }
func (s *Stream) DeviceName() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == nil {
		return ""
	}
	return C.GoString(C.SDL_GetAudioDeviceName(C.SDL_GetAudioStreamDevice(s.handle)))
}
func (s *Stream) Queue(samples []float32) error {
	if len(samples) == 0 {
		return nil
	}
	if len(samples)%s.channels != 0 || len(samples) > math.MaxInt32/4 {
		return errors.New("audio: partial or oversized PCM block")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == nil {
		return errors.New("audio: closed stream")
	}
	if !bool(C.SDL_PutAudioStreamData(s.handle, unsafe.Pointer(&samples[0]), C.int(len(samples)*4))) {
		return sdlError()
	}
	return nil
}

// Latency reports SDL's software queue and one backend buffer. SDL does not
// report Bluetooth acoustic latency: DeviceOffset must supply the remainder.
type Latency struct {
	QueueSeconds, BackendBufferSeconds float64
	Estimated                          bool
}

func (l Latency) Seconds() float64 { return l.QueueSeconds + l.BackendBufferSeconds }
func (s *Stream) Latency() (Latency, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == nil {
		return Latency{}, errors.New("audio: closed stream")
	}
	queued := C.SDL_GetAudioStreamQueued(s.handle)
	var rate, frames C.int
	if queued < 0 || C.bp_audio_latency(s.handle, &rate, &frames) == 0 {
		return Latency{}, sdlError()
	}
	ratio := C.SDL_GetAudioStreamFrequencyRatio(s.handle)
	if ratio <= 0 || rate <= 0 {
		return Latency{}, sdlError()
	}
	// The getter returns the requested float, not the rate SDL consumes.
	// Match SDL's whole-Hz conversion, including float32 multiplication.
	sourceHz := int(float32(s.rate) * float32(ratio))
	return Latency{QueueSeconds: float64(queued) / (4 * float64(s.channels) * float64(sourceHz)), BackendBufferSeconds: float64(frames) / float64(rate), Estimated: true}, nil
}

type Decoder struct{ handle *C.bp_audio_decoder }

var ErrNoAudio = errors.New("audio: file has no audio stream")

type Block struct {
	pcm                    C.bp_audio_block
	Frames, Rate, Channels int
	PTS                    float64
}

func avError(code C.int) error {
	var b [256]C.char
	C.bp_audio_error(code, &b[0], 256)
	return fmt.Errorf("audio: FFmpeg: %s", C.GoString(&b[0]))
}

// OpenDecoder opens the file's audio. languages is a comma-separated ISO
// 639 preference list ("jpn,ja"); empty means FFmpeg's default stream.
func OpenDecoder(path, languages string) (*Decoder, error) {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	l := C.CString(languages)
	defer C.free(unsafe.Pointer(l))
	d := &Decoder{}
	if r := C.bp_audio_decoder_open(p, l, &d.handle); r < 0 {
		if r == C.AVERROR_STREAM_NOT_FOUND {
			return nil, ErrNoAudio
		}
		return nil, avError(r)
	}
	fmt.Fprintf(os.Stderr, "event=audio_stream stream=%q wanted=%q\n", d.Stream(), languages)
	return d, nil
}

// Stream reports the chosen stream index and language, e.g. "1 jpn".
func (d *Decoder) Stream() string {
	var b [96]C.char
	C.bp_audio_decoder_stream(d.handle, &b[0], 96)
	return C.GoString(&b[0])
}

// Track is the open stream's index among the file's audio streams.
func (d *Decoder) Track() int { return int(C.bp_audio_decoder_track(d.handle)) }

// OpenTrack opens audio track `track` (index among audio streams, as in
// `inspect --json`). A track the file does not have is an error, not a
// fallback to FFmpeg's default.
func OpenTrack(path string, track int) (*Decoder, error) {
	if track < 0 {
		return nil, fmt.Errorf("audio: track %d out of range", track)
	}
	d, err := OpenDecoder(path, fmt.Sprintf("#%d", track))
	if err != nil {
		return nil, err
	}
	if d.Track() != track {
		d.Close()
		return nil, fmt.Errorf("audio: file has no audio track %d", track)
	}
	return d, nil
}

func (d *Decoder) Close() {
	if d != nil && d.handle != nil {
		C.bp_audio_decoder_close(&d.handle)
	}
}
func (d *Decoder) Next() (*Block, error) {
	if d.handle == nil {
		return nil, errors.New("audio: closed decoder")
	}
	b := &Block{}
	r := C.bp_audio_decoder_next(d.handle, &b.pcm)
	if r < 0 {
		return nil, avError(r)
	}
	if r == 0 {
		return nil, io.EOF
	}
	b.Frames, b.Rate, b.Channels, b.PTS = int(b.pcm.frames), int(b.pcm.rate), int(b.pcm.channels), float64(b.pcm.pts)
	return b, nil
}
func (d *Decoder) Seek(seconds float64) error {
	if d.handle == nil || seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds > float64(math.MaxInt64)/1e6 {
		return errors.New("audio: invalid seek")
	}
	if r := C.bp_audio_decoder_seek(d.handle, C.int64_t(seconds*1e6)); r < 0 {
		return avError(r)
	}
	return nil
}

// samples is the interleaved PCM (tests); nil for a block without C data.
func (b *Block) samples() []float32 {
	if b == nil || b.pcm.data == nil || b.Frames <= 0 {
		return nil
	}
	return unsafe.Slice((*float32)(unsafe.Pointer(b.pcm.data)), b.Frames*b.Channels)
}

func (b *Block) Close()            { C.bp_audio_block_free(&b.pcm) }
func (b *Block) Duration() float64 { return float64(b.Frames) / float64(b.Rate) }

// TrimBefore removes demux preroll on the audio owner while preserving the
// original C allocation for Close. The first queued sample after seek belongs
// at or after the new media clock, rather than an earlier codec packet PTS.
func (b *Block) TrimBefore(seconds float64) {
	if b == nil || b.Frames <= 0 || b.Rate <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= b.PTS {
		return
	}
	remove := int(math.Ceil((seconds-b.PTS)*float64(b.Rate) - 1e-6))
	if remove > b.Frames {
		remove = b.Frames
	}
	if b.pcm.data != nil {
		data := unsafe.Slice((*float32)(unsafe.Pointer(b.pcm.data)), b.Frames*b.Channels)
		copy(data, data[remove*b.Channels:])
	}
	b.Frames -= remove
	b.PTS += float64(remove) / float64(b.Rate)
	if b.Frames > 0 && b.PTS < seconds {
		b.PTS = seconds
	}
	b.pcm.frames, b.pcm.pts = C.int(b.Frames), C.double(b.PTS)
}
func (s *Stream) QueueBlock(b *Block) error {
	if b == nil || b.pcm.data == nil || b.Rate != s.rate || b.Channels != s.channels || b.Frames > math.MaxInt32/(4*s.channels) {
		return errors.New("audio: incompatible or closed decoded block")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == nil {
		return errors.New("audio: closed stream")
	}
	if !bool(C.SDL_PutAudioStreamData(s.handle, unsafe.Pointer(b.pcm.data), C.int(b.Frames*b.Channels*4))) {
		return sdlError()
	}
	return nil
}
