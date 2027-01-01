package subs

import "fmt"

// libass ASS_YCbCrMatrix values (ass_types.h).
const (
	ycbcrDefault = iota
	ycbcrUnknown
	ycbcrNone
	ycbcrBT601TV
	ycbcrBT601PC
	ycbcrBT709TV
	ycbcrBT709PC
	ycbcr240MTV
	ycbcr240MPC
	ycbcrFCCTV
	ycbcrFCCPC
)

type ycc struct {
	name   string
	kr, kb float64
}

var (
	bt601  = ycc{"BT.601", .299, .114}
	bt709  = ycc{"BT.709", .2126, .0722}
	m240   = ycc{"SMPTE-240M", .212, .087}
	fcc    = ycc{"FCC", .30, .11}
	bt2020 = ycc{"BT.2020", .2627, .0593}
)

func videoYCC(matrix string) (ycc, bool) {
	switch matrix {
	case "bt709":
		return bt709, true
	case "smpte170m", "bt470bg":
		return bt601, true
	case "smpte240m":
		return m240, true
	case "fcc":
		return fcc, true
	case "bt2020nc", "bt2020c":
		return bt2020, true
	}
	return ycc{}, false
}

var identity = [12]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0}

// ColorMatrix returns the 3x4 affine applied to subtitle RGB so colours keep
// the look they had when typeset (VSFilter compatibility). Typesetters pick
// colours against video decoded with the script's "YCbCr Matrix"; when that
// differs from the matrix the video is actually decoded with, re-encode with
// the script's matrix and decode with the video's, like mpv's
// sub-ass-vsfilter-color-compat=full. A missing header means TV.601 (the
// VSFilter assumption); "None" and RGB/unknown video leave colours alone.
func ColorMatrix(header int, videoMatrix, videoRange string) ([12]float32, string) {
	var sub ycc
	subFull := false
	switch header {
	case ycbcrNone:
		return identity, "YCbCr Matrix None: colours unchanged"
	case ycbcrDefault, ycbcrBT601TV:
		sub = bt601
	case ycbcrBT601PC:
		sub, subFull = bt601, true
	case ycbcrBT709TV:
		sub = bt709
	case ycbcrBT709PC:
		sub, subFull = bt709, true
	case ycbcr240MTV:
		sub = m240
	case ycbcr240MPC:
		sub, subFull = m240, true
	case ycbcrFCCTV:
		sub = fcc
	case ycbcrFCCPC:
		sub, subFull = fcc, true
	default:
		return identity, "YCbCr Matrix unparsed: colours unchanged"
	}
	video, ok := videoYCC(videoMatrix)
	if !ok {
		return identity, fmt.Sprintf("video matrix %q: colours unchanged", videoMatrix)
	}
	videoFull := videoRange == "pc"
	if sub == video && subFull == videoFull {
		return identity, fmt.Sprintf("script %s matches video: colours unchanged", sub.name)
	}
	f := func(rgb [3]float64) [3]float64 {
		y, cb, cr := encode(sub, subFull, rgb)
		return decode(video, videoFull, y, cb, cr)
	}
	o := f([3]float64{})
	var m [12]float32
	for c := 0; c < 3; c++ {
		var basis [3]float64
		basis[c] = 1
		col := f(basis)
		for r := 0; r < 3; r++ {
			m[4*r+c] = float32(col[r] - o[r])
		}
	}
	for r := 0; r < 3; r++ {
		m[4*r+3] = float32(o[r])
	}
	return m, fmt.Sprintf("script %s %s -> video %s %s", sub.name, levels(subFull), video.name, levels(videoFull))
}

func levels(full bool) string {
	if full {
		return "PC"
	}
	return "TV"
}

func encode(k ycc, full bool, rgb [3]float64) (y, cb, cr float64) {
	y = k.kr*rgb[0] + (1-k.kr-k.kb)*rgb[1] + k.kb*rgb[2]
	cb = (rgb[2] - y) / (2 * (1 - k.kb))
	cr = (rgb[0] - y) / (2 * (1 - k.kr))
	if full {
		return y, cb + 128./255, cr + 128./255
	}
	return (16 + 219*y) / 255, (128 + 224*cb) / 255, (128 + 224*cr) / 255
}

func decode(k ycc, full bool, y, cb, cr float64) [3]float64 {
	if full {
		cb, cr = cb-128./255, cr-128./255
	} else {
		y, cb, cr = (255*y-16)/219, (255*cb-128)/224, (255*cr-128)/224
	}
	r := y + 2*(1-k.kr)*cr
	b := y + 2*(1-k.kb)*cb
	g := (y - k.kr*r - k.kb*b) / (1 - k.kr - k.kb)
	return [3]float64{r, g, b}
}
