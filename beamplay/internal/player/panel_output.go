package player

import (
	"context"
	"errors"
	"image"
	"sync"
)

// PanelOutput is the input thread's mailbox. A size of zero means the output
// is still starting. SetPanel copies the image and returns without waiting
// for an upload, a refresh, or a GPU object lock.
type PanelOutput interface {
	PanelSize() image.Point
	SetPanel(*image.RGBA, ...image.Rectangle) error
	SetPanelCursor(at image.Point, scale int)
}

type panelOutput struct {
	mu             sync.Mutex
	size           image.Point
	wake           chan struct{}
	pending, spare *image.RGBA
	regions        [3]image.Rectangle
	regionCount    int
	dirty, visible bool
	cursorAt       image.Point
	cursorScale    int
	cursorDirty    bool
}

func (r *NativeRenderer) PanelSize() image.Point {
	p := &r.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.size
}

func (r *NativeRenderer) SetPanel(img *image.RGBA, regions ...image.Rectangle) error {
	p := &r.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wake == nil {
		return errors.New("settings output is unavailable")
	}
	if len(regions) > len(p.regions) {
		return errors.New("too many interface regions")
	}
	p.regionCount = copy(p.regions[:], regions)
	p.visible = img != nil
	if img == nil {
		p.pending, p.spare = nil, nil
		p.cursorDirty = p.cursorScale != 0 || p.cursorDirty
		p.cursorScale = 0
	} else {
		if p.pending == nil {
			p.pending, p.spare = p.spare, nil
		}
		if p.pending == nil || p.pending.Rect != img.Rect {
			p.pending = image.NewRGBA(img.Rect)
		}
		if img.Stride == p.pending.Stride {
			copy(p.pending.Pix, img.Pix)
		} else {
			for y := 0; y < img.Rect.Dy(); y++ {
				row := p.pending.Stride
				copy(p.pending.Pix[y*row:(y+1)*row], img.Pix[y*img.Stride:y*img.Stride+row])
			}
		}
	}
	p.dirty = true
	p.notify()
	return nil
}

func (r *NativeRenderer) SetPanelCursor(at image.Point, scale int) {
	p := &r.panel
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wake == nil || (at == p.cursorAt && scale == p.cursorScale) {
		return
	}
	p.cursorAt, p.cursorScale, p.cursorDirty = at, scale, true
	p.notify()
}

func (p *panelOutput) notify() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// start runs only after shader warmup. At most one bitmap is uploading and
// one newer change is waiting. A slow GPU cannot build up pointer history.
func (p *panelOutput) start(ctx context.Context, size image.Point, upload func(*image.RGBA, ...image.Rectangle) error, cursor func(image.Point, int), failed func(error)) <-chan struct{} {
	wake := make(chan struct{}, 1)
	done := make(chan struct{})
	p.mu.Lock()
	p.wake, p.size = wake, size
	p.mu.Unlock()
	go func() {
		defer close(done)
		defer func() {
			p.mu.Lock()
			p.wake, p.size = nil, image.Point{}
			p.pending, p.spare = nil, nil
			p.dirty, p.visible = false, false
			p.cursorDirty, p.cursorScale = false, 0
			p.mu.Unlock()
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			if ctx.Err() != nil {
				return
			}
			p.mu.Lock()
			at, scale, moved := p.cursorAt, p.cursorScale, p.cursorDirty
			p.cursorDirty = false
			img, dirty := p.pending, p.dirty
			regions, count := p.regions, p.regionCount
			p.pending, p.dirty = nil, false
			p.mu.Unlock()
			if !dirty {
				if moved {
					cursor(at, scale)
				}
				continue
			}
			err := upload(img, regions[:count]...)
			if err != nil {
				_ = upload(nil)
				failed(err)
			} else if moved {
				cursor(at, scale)
			}
			p.mu.Lock()
			if p.visible && img != nil {
				p.spare = img
			}
			p.mu.Unlock()
		}
	}()
	return done
}
