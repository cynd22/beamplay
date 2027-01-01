package present

import (
	"time"
	"unsafe"
)

// Display owns one output and its GPU. NativeDisplay implements this contract
// for both the Wayland window and direct KMS display; tests can supply offscreen
// images and scripted feedback without opening either backend.
//
// Input methods belong to the input OS thread. Begin/BeginAt, Submit,
// AbortFrame, WaitFeedback, Overlay and EndRenderThread belong to the locked
// render thread. GPUHandle is borrowed: Close must wait until rendering and all
// borrowed GPU resources have retired. RestoreInput can restore a KMS terminal
// even when GPU retirement has failed.
type Display interface {
	Show() error
	Hide()
	PollEvents() (Events, error)
	StartupReady() bool
	SetInputForward(bool)
	DrainInput([]InputEvent) int
	SetCursorVisible(bool)
	DefaultCursorVisible() bool
	StartedFullscreen() bool
	SetFullscreen(bool, int, int) error
	FullscreenSettled() bool
	RestoreInput()
	KMS() bool

	Begin() (NativeFrame, error)
	BeginAt(beginNS int64, snapshotPresentID uint64) (NativeFrame, error)
	Submit() error
	AbortFrame() error
	EndRenderThread()
	WaitFeedback(time.Duration) (bool, error)
	Overlay(NativeFrame, *[192]uint32, float32) error

	NominalHz() float64
	GPUHandle() unsafe.Pointer
	Close()
}

var _ Display = (*NativeDisplay)(nil)
