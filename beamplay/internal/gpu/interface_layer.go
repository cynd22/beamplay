package gpu

/*
#include "shim.h"
*/
import "C"
import (
	"errors"
	"image"
	"unsafe"
)

// SetInterface replaces the bottom-right image in the final beam output. Call
// only on a change, from outside the refresh loop. nil restores the original
// shader and descriptor list. The storage belongs to the GPU after return.
func (d *Device) SetInterface(img *image.RGBA) error {
	return d.SetInterfaceRegions(img)
}

// SetInterfaceRegions places vertically packed regions at their output
// rectangles. Without regions, the bitmap is anchored to the bottom right.
func (d *Device) SetInterfaceRegions(img *image.RGBA, regions ...image.Rectangle) error {
	var pixels *C.uint8_t
	var w, h int
	if img != nil {
		w, h = img.Rect.Dx(), img.Rect.Dy()
		if w <= 0 || h <= 0 || w > 16384 || h > 16384 || img.Stride != 4*w || len(img.Pix) < h*img.Stride {
			return errors.New("interface requires a packed RGBA image")
		}
		pixels = (*C.uint8_t)(unsafe.Pointer(&img.Pix[0]))
	}
	var layout [12]C.float
	if len(regions) > len(layout)/4 || (img == nil && len(regions) != 0) {
		return errors.New("invalid interface region count")
	}
	y := 0
	for i, rect := range regions {
		if rect == (image.Rectangle{}) {
			continue
		}
		if rect.Min.X < 0 || rect.Min.Y < 0 || rect.Empty() || rect.Dx() > w || rect.Dy() > h-y {
			return errors.New("invalid interface region")
		}
		layout[4*i], layout[4*i+1] = C.float(rect.Min.X), C.float(rect.Min.Y)
		layout[4*i+2], layout[4*i+3] = C.float(rect.Dx()), C.float(rect.Dy())
		y += rect.Dy()
	}
	if len(regions) > 0 && y != h {
		return errors.New("interface regions do not fill atlas height")
	}
	if C.bp_set_interface(d.handle, C.int(w), C.int(h), pixels, &layout[0]) == 0 {
		return errors.New("GPU interface image update failed")
	}
	return nil
}

// SetSubtitleTop records the first possible subtitle row in this picture.
// A negative row means no subtitles. Set it before publishing the texture.
func (t *Texture) SetSubtitleTop(row int) {
	top := row + 1
	if top != t.subtitleTop {
		t.subtitleTop = top
		C.bp_texture_set_subtitle_top(t.handle, C.int(top))
	}
}

// SetInterfaceCursor moves the direct-mode arrow without uploading pixels.
// Scale zero hides it. The hidden interface shader never reads these values.
func (d *Device) SetInterfaceCursor(at image.Point, scale int) {
	C.bp_set_interface_cursor(d.handle, C.int(at.X), C.int(at.Y), C.int(scale))
}
