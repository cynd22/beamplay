package media

/*
#include "shim.h"
*/
import "C"

import (
	"errors"
	"io"
)

func (d *Decoder) configureColor(info C.bp_stream_info, profile string) {
	matrix, primaries := C.int(C.AVCOL_SPC_SMPTE170M), C.int(C.AVCOL_PRI_SMPTE170M)
	transfer, rng, chroma := C.int(C.AVCOL_TRC_BT709), C.int(C.AVCOL_RANGE_MPEG), C.int(C.AVCHROMA_LOC_LEFT)
	reason := "untagged SD: BT.601/SMPTE-C Japanese-origin default (override per series)"
	if info.height > 576 || info.width >= 1280 || profile == "bt709" {
		matrix, primaries = C.AVCOL_SPC_BT709, C.AVCOL_PRI_BT709
		reason = "untagged HD: BT.709"
	} else if profile == "pal" {
		matrix, primaries = C.AVCOL_SPC_BT470BG, C.AVCOL_PRI_BT470BG
		reason = "untagged SD: PAL BT.601/EBU series override"
	}
	if info.matrix == C.AVCOL_SPC_RGB {
		matrix, primaries, transfer, rng = C.AVCOL_SPC_RGB, C.AVCOL_PRI_BT709, C.AVCOL_TRC_IEC61966_2_1, C.AVCOL_RANGE_JPEG
		reason = "untagged RGB image: sRGB"
	}
	if info.matrix != C.AVCOL_SPC_UNSPECIFIED {
		matrix = info.matrix
	}
	if info._range != C.AVCOL_RANGE_UNSPECIFIED {
		rng = info._range
	}
	if info.primaries != C.AVCOL_PRI_UNSPECIFIED {
		primaries = info.primaries
	}
	if info.transfer != C.AVCOL_TRC_UNSPECIFIED {
		transfer = info.transfer
	}
	if info.chroma != C.AVCHROMA_LOC_UNSPECIFIED {
		chroma = info.chroma
	}
	d.colorDefaults = [5]C.int{matrix, rng, primaries, transfer, chroma}
	d.metadata.Color = color(matrix, rng, primaries, transfer, chroma)
	if d.metadata.Color.Matrix == d.metadata.RawColor.Matrix && d.metadata.Color.Range == d.metadata.RawColor.Range && d.metadata.Color.Primaries == d.metadata.RawColor.Primaries && d.metadata.Color.Transfer == d.metadata.RawColor.Transfer {
		d.metadata.ColorReason = "stream color metadata; unspecified chroma location defaults left"
	} else if d.metadata.Color != d.metadata.RawColor {
		d.metadata.ColorReason = reason
	} else {
		d.metadata.ColorReason = "stream color metadata"
	}
}

func (d *Decoder) probeRateSet() error {
	// Extend the rate-set sample beyond decoded idet without decoding 1024
	// video frames. This finite launch probe is reported, not an exhaustive
	// assertion that a long file can never introduce another rate later.
	pts := make([]int64, 0, 1024)
	for len(pts) < cap(pts) {
		var value C.int64_t
		code := C.bp_media_packet_pts(d.handle, &value)
		if code < 0 {
			if errors.Is(ffError("rate packet probe", code), io.EOF) {
				break
			}
			return ffError("rate packet probe", code)
		}
		pts = append(pts, int64(value))
	}
	observed, set, variable := IdentifyRates(pts, d.metadata.TimeBase, d.metadata.SourceRate)
	d.metadata.ObservedRate, d.metadata.RateSet = observed, set
	if observed.Num > 0 {
		d.metadata.FrameRate = SnapRate(observed)
		d.metadata.RateReason = "measured 1024-packet PTS interval probe (header retained as SourceRate)"
	} else {
		d.metadata.RateReason = "too few PTS intervals; stream header fallback"
		d.metadata.RateSet = []Rate{d.metadata.FrameRate}
	}
	if variable && d.metadata.Cadence != Interlaced && d.metadata.Cadence != Telecine {
		d.metadata.Cadence = Variable
	}
	if code := C.bp_media_seek(d.handle, 0); code < 0 {
		return ffError("rewind after rate probe", code)
	}
	return nil
}
