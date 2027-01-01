// Package osd draws bitmap text into offline images and encodes glyphs for
// the player's unstrobed GPU overlay; it needs no font service or libass.
package osd

import (
	"image"
	"image/color"
	"strings"
)

// Original 3x5 glyphs keep OSD independent of a font service or libass.
var glyphs = map[rune][5]uint8{
	'A': {2, 5, 7, 5, 5}, 'B': {6, 5, 6, 5, 6}, 'C': {3, 4, 4, 4, 3}, 'D': {6, 5, 5, 5, 6}, 'E': {7, 4, 6, 4, 7}, 'F': {7, 4, 6, 4, 4}, 'G': {3, 4, 5, 5, 3}, 'H': {5, 5, 7, 5, 5}, 'I': {7, 2, 2, 2, 7}, 'J': {1, 1, 1, 5, 2}, 'K': {5, 5, 6, 5, 5}, 'L': {4, 4, 4, 4, 7}, 'M': {5, 7, 7, 5, 5}, 'N': {5, 7, 7, 7, 5}, 'O': {2, 5, 5, 5, 2}, 'P': {6, 5, 6, 4, 4}, 'Q': {2, 5, 5, 3, 1}, 'R': {6, 5, 6, 5, 5}, 'S': {3, 4, 2, 1, 6}, 'T': {7, 2, 2, 2, 2}, 'U': {5, 5, 5, 5, 7}, 'V': {5, 5, 5, 5, 2}, 'W': {5, 5, 7, 7, 5}, 'X': {5, 5, 2, 5, 5}, 'Y': {5, 5, 2, 2, 2}, 'Z': {7, 1, 2, 4, 7},
	'0': {7, 5, 5, 5, 7}, '1': {2, 6, 2, 2, 7}, '2': {6, 1, 2, 4, 7}, '3': {6, 1, 2, 1, 6}, '4': {5, 5, 7, 1, 1}, '5': {7, 4, 6, 1, 6}, '6': {3, 4, 6, 5, 2}, '7': {7, 1, 2, 2, 2}, '8': {2, 5, 2, 5, 2}, '9': {2, 5, 3, 1, 6}, ' ': {}, ':': {0, 2, 0, 2, 0}, '.': {0, 0, 0, 0, 2}, '-': {0, 0, 7, 0, 0}, '/': {1, 1, 2, 4, 4}, '=': {0, 7, 0, 7, 0}, '?': {6, 1, 2, 0, 2},
}

// Encode fills the fixed GPU overlay cells outside the refresh path. Each
// packed glyph uses five rows of three bits, matching Draw's original font.
func Encode(dst *[192]uint32, text string) {
	clear(dst[:])
	x, y := 0, 0
	for _, ch := range strings.ToUpper(text) {
		if ch == '\n' {
			x = 0
			y++
			continue
		}
		if y >= 3 {
			break
		}
		if x >= 64 {
			continue
		}
		g, ok := glyphs[ch]
		if !ok {
			g = glyphs['?']
		}
		for row, bits := range g {
			dst[y*64+x] |= uint32(bits) << uint(row*3)
		}
		x++
	}
}

func Draw(dst *image.NRGBA64, x, y, scale int, text string, code uint16) {
	if scale < 1 {
		return
	}
	start := x
	for _, ch := range strings.ToUpper(text) {
		if ch == '\n' {
			y += 7 * scale
			x = start
			continue
		}
		g, ok := glyphs[ch]
		if !ok {
			g = glyphs['?']
		}
		for row, bits := range g {
			for col := 0; col < 3; col++ {
				if bits&(1<<uint(2-col)) == 0 {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						dst.SetNRGBA64(x+col*scale+dx, y+row*scale+dy, color.NRGBA64{R: code, G: code, B: code, A: 65535})
					}
				}
			}
		}
		x += 4 * scale
	}
}
