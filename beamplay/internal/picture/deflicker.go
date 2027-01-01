package picture

import (
	"beamplay/internal/gpu"
	"beamplay/internal/look"
	"beamplay/internal/player/plan"
	"beamplay/internal/signal"
	"context"
	"time"
	"unsafe"
)

// deflicker is the picture worker's deflicker (look key deflicker,
// look.Deflicker): the measurement grid, its readback and the filter. Per
// source frame, never per refresh: the picture is measured right after
// libplacebo renders it (without the subtitles beamplay draws, which come
// after the gain), the worker waits for the 16 x 16 grid outside the
// GPU-object lock (as it waits for every picture), and the frame's own gain
// is applied in linear light before the signal, scanline and glass passes.
type deflicker struct {
	grid   *gpu.Texture
	rb     *gpu.Readback
	cells  [look.DeflickerCells * 4]float32
	luma   [look.DeflickerCells]float32
	filter look.Deflicker
	// at is the timestamp of the frame drawn next (pictureWorker.deliver).
	at   time.Duration
	last look.DeflickerStep
	history
}

// history is what a redraw of the last frame needs: the filter as it was
// before that frame, and the frame. Every paused redraw (a subtitle track,
// a look or an A/B switch) is a seek back to the same frame; it re-runs
// that frame's own step from before, so the still keeps the gain it was
// shown with (under the new strength or window) instead of jumping to gain
// 1. Any other seek resets the filter.
type history struct {
	before  look.Deflicker
	drawn   time.Duration
	hasLast bool // drawn is valid
	seeked  bool // a seek since the last frame
}

func newDeflicker(d *gpu.Device) (*deflicker, error) {
	grid, err := d.NewTexture(look.DeflickerGrid, look.DeflickerGrid, 32)
	if err != nil {
		return nil, err
	}
	rb, err := d.NewReadback(grid)
	if err != nil {
		grid.Close()
		return nil, err
	}
	return &deflicker{grid: grid, rb: rb}, nil
}

func (f *deflicker) close() {
	if f != nil {
		f.rb.Close()
		f.grid.Close()
	}
}

// gain measures src's picture window and returns this frame's gain.
func (f *deflicker) gain(ctx context.Context, d *gpu.Device, src *gpu.Texture, wn signal.Window, strength, window float64) (float64, error) {
	if err := d.LookMean(f.grid, src, wn.Left, wn.Top, wn.Width, wn.Height); err != nil {
		return 1, err
	}
	if err := f.rb.Start(); err != nil {
		return 1, err
	}
	if err := Wait(ctx, d, func() (bool, error) { return f.rb.Poll(f.cells[:]) }); err != nil {
		return 1, err
	}
	for i := range f.luma {
		f.luma[i] = f.cells[4*i]
	}
	f.step(strength, window)
	return f.last.Gain, nil
}

// step runs the filter on f.luma for the frame at f.at.
func (f *deflicker) step(strength, window float64) {
	switch {
	case f.seeked && f.hasLast && f.at == f.drawn:
		f.filter = f.before // the last frame again: redo its own step
	case f.seeked:
		f.filter.Reset()
	}
	f.seeked = false
	f.before = f.filter
	f.last = f.filter.Update(f.luma[:], f.at, strength, window)
	f.drawn, f.hasLast = f.at, true
}

// deflickerOn: drawPicture runs the deflicker for spec (variant i).
func (lk *LookTextures) deflickerOn(spec plan.PictureSetup, i int) bool {
	return spec.Deflicker > 0 && lk.dfl != nil && i < len(lk.gained) && lk.gained[i] != nil &&
		spec.Window.Width >= look.DeflickerGrid && spec.Window.Height >= look.DeflickerGrid
}

// deflick measures src (the picture inside wn, rendered without
// subtitles), writes it x its gain into target at (left, top) (fill: the
// whole target, black outside src), then draws overlay's subtitles onto the
// picture's crop there, so they are not gained.
func (lk *LookTextures) deflick(ctx context.Context, d *gpu.Device, target, src *gpu.Texture, wn signal.Window, left, top int, fill bool, spec plan.PictureSetup, frame unsafe.Pointer, overlay *gpu.Overlay) error {
	g, err := lk.dfl.gain(ctx, d, src, wn, spec.Deflicker, spec.DeflickerWindow)
	if err != nil {
		return err
	}
	if err := d.LookGain(target, src, left, top, g, fill); err != nil {
		return err
	}
	return d.DrawOverlay(target, frame, left+wn.Left, top+wn.Top, wn.Width, wn.Height, overlay)
}

// FrameAt tells the deflicker the timestamp of the frame drawn next.
func (lk *LookTextures) FrameAt(t time.Duration) {
	if lk != nil && lk.dfl != nil {
		lk.dfl.at = t
	}
}

// ResetDeflicker marks a seek: the next frame starts the filter afresh
// (gain 1), unless it is the last frame drawn again (history).
func (lk *LookTextures) ResetDeflicker() {
	if lk != nil && lk.dfl != nil {
		lk.dfl.seeked = true
	}
}

// ForgetDeflicker is ResetDeflicker for another file: the flicker the old
// one showed is forgotten too (look.Deflicker.Forget).
func (lk *LookTextures) ForgetDeflicker() {
	if lk != nil && lk.dfl != nil {
		lk.dfl.filter.Forget()
		lk.dfl.seeked, lk.dfl.hasLast = true, false
	}
}

// AdoptDeflicker carries old's filter state into lk (a live look switch
// that replaced the textures), so a paused still keeps its gain across it.
func (lk *LookTextures) AdoptDeflicker(old *LookTextures) {
	if lk != nil && lk.dfl != nil && old != nil && old.dfl != nil {
		lk.dfl.filter, lk.dfl.at, lk.dfl.last, lk.dfl.history = old.dfl.filter, old.dfl.at, old.dfl.last, old.dfl.history
	}
}
