// Package signal implements source-line geometry and the safe guest hook loader.
package signal

import (
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
)

// Rect is the picture's place on the surface. Pitch is panel rows per tube
// line (0 without scanlines); it is fractional only in FitFill. In
// FitOverscan the picture is larger than its visible frame: Clip* is the
// frame (the source's display aspect fitted to the surface), and everything
// outside it, bars included, stays black. Otherwise Clip* equals the picture.
type Rect struct {
	Left, Top, Width, Height                 int
	Pitch                                    float64
	ClipLeft, ClipTop, ClipWidth, ClipHeight int
}

// FitMode chooses how scanline pictures meet the surface.
type FitMode string

const (
	// FitInteger: whole rows per line, largest that fits (may leave a border).
	FitInteger FitMode = "integer"
	// FitFill: fractional rows per line so the picture fills the surface's
	// limiting dimension exactly (e.g. 4.5 for 480 lines on 2160 rows).
	FitFill FitMode = "fill"
	// FitOverscan: whole rows per line, smallest that covers the picture's
	// aspect-correct frame, so its edges are cropped like a CRT TV's
	// overscan; a 4:3 source stays 4:3 (pillarboxed) on a 16:9 surface.
	FitOverscan FitMode = "overscan"
)

// Fit preserves display aspect, and chooses integer source-line pitch when
// scanlines are enabled (§4.2). HD scanlines are off by default at the caller.
func Fit(sourceWidth, sourceLines int, sar float64, surfaceWidth, surfaceHeight int, scanlines bool) (Rect, error) {
	return FitWith(sourceWidth, sourceLines, sar, surfaceWidth, surfaceHeight, scanlines, FitInteger)
}

// FitWith is Fit with an explicit scanline fit mode (ignored without scanlines).
func FitWith(sourceWidth, sourceLines int, sar float64, surfaceWidth, surfaceHeight int, scanlines bool, mode FitMode) (Rect, error) {
	if sourceWidth <= 0 || sourceLines <= 0 || surfaceWidth <= 0 || surfaceHeight <= 0 || !(sar > 0) || math.IsInf(sar, 0) {
		return Rect{}, errors.New("invalid picture geometry")
	}
	dar := float64(sourceWidth) * sar / float64(sourceLines)
	height := math.Min(float64(surfaceHeight), float64(surfaceWidth)/dar)
	pitch := 0.0
	clampWidth := true
	if scanlines {
		switch mode {
		case FitFill:
			pitch = height / float64(sourceLines)
		case FitOverscan:
			pitch = math.Ceil(height/float64(sourceLines) - 1e-9)
			height = pitch * float64(sourceLines)
			clampWidth = false
		default:
			pitch = math.Floor(height / float64(sourceLines))
			height = pitch * float64(sourceLines)
		}
		if pitch < 1 {
			return Rect{}, errors.New("surface cannot fit one panel row per source line")
		}
	}
	h := int(math.Round(height))
	w := int(math.Round(float64(h) * dar))
	if clampWidth && w > surfaceWidth {
		w = surfaceWidth
	}
	r := Rect{Left: (surfaceWidth - w) / 2, Top: (surfaceHeight - h) / 2, Width: w, Height: h, Pitch: pitch}
	r.ClipLeft, r.ClipTop, r.ClipWidth, r.ClipHeight = r.Left, r.Top, r.Width, r.Height
	if mode == FitOverscan && scanlines {
		fh := int(math.Round(math.Min(float64(surfaceHeight), float64(surfaceWidth)/dar)))
		fw := min(surfaceWidth, int(math.Round(float64(fh)*dar)))
		r.ClipLeft, r.ClipTop, r.ClipWidth, r.ClipHeight = (surfaceWidth-fw)/2, (surfaceHeight-fh)/2, fw, fh
	}
	return r, nil
}

// DVD tubes (DESIGN.md: "The chosen model treats all sources as DVD sources"):
// an SD look shows every source as a DVD master on a CRT of the matching shape, a 4:3
// tube for 4:3-ish pictures and a 16:9 widescreen tube for wider ones.
const (
	Tube43  = 4.0 / 3
	Tube169 = 16.0 / 9
)

// TubeAspect is the display aspect of the tube a picture of display aspect
// dar is shown on: 4:3 up to the geometric mean of 4:3 and 16:9 (~1.54:1),
// 16:9 above it.
func TubeAspect(dar float64) float64 {
	if dar <= math.Sqrt(Tube43*Tube169) {
		return Tube43
	}
	return Tube169
}

// Window is the picture's place inside a tube image (texels and lines, or
// panel pixels relative to the tube rectangle).
type Window struct{ Left, Top, Width, Height int }

// TubeWindow places a picture of display aspect dar inside a tube image of
// aspect tube that is width x height: a wider picture is letterboxed in
// lines (all width samples, round(height x tube/dar) lines), a narrower one
// pillarboxed in samples, both centred; the rest of the tube is black
// signal, as on an anamorphic DVD.
func TubeWindow(dar, tube float64, width, height int) Window {
	w, h := width, height
	if dar > tube {
		h = min(max(int(math.Round(float64(height)*tube/dar)), 1), height)
	} else if dar < tube {
		w = min(max(int(math.Round(float64(width)*dar/tube)), 1), width)
	}
	return Window{Left: (width - w) / 2, Top: (height - h) / 2, Width: w, Height: h}
}

// Sigma is deliberately bounded by a normalized Gaussian peak. This avoids
// scanline amplification escaping the §4.5 brightness budget.
const DefaultSigma = .32

func ProfileNormalization(sigma float64) float64 { return 1 + 2*math.Exp(-.5/(sigma*sigma)) }
func Weight(lo, hi, center, pitch, sigma float64) float64 {
	return pitch * .5 * math.Sqrt(2*math.Pi) * sigma / ProfileNormalization(sigma) * (math.Erf((hi-center)/(math.Sqrt2*sigma)) - math.Erf((lo-center)/(math.Sqrt2*sigma)))
}

// ThirdLineSigma: wider beams (beam_sigma above this) also sum the second
// neighbour line; below it that line's weight is under 1% and is skipped,
// keeping the default profile exactly as before.
const ThirdLineSigma = .36

// SpotSigma is the brightness-dependent beam width (roadmap item 1): dark
// pixels draw a thin line (sigmaDark), white ones a wide one (sigmaWhite),
// growing as c^(1/3) like Royale's spot.
func SpotSigma(c, sigmaWhite, sigmaDark float64) float64 {
	if sigmaDark >= sigmaWhite || c >= 1 {
		return sigmaWhite
	}
	return sigmaDark + (sigmaWhite-sigmaDark)*math.Cbrt(math.Max(c, 0))
}

// SpotLight is one line's light in an output row for channel value c with a
// brightness-dependent spot: energy-conserving, so a line's total light is
// c x the white profile's (tone unchanged), and never above the white peak.
func SpotLight(c, lo, hi, center, pitch, sigmaWhite, sigmaDark float64) float64 {
	s := SpotSigma(c, sigmaWhite, sigmaDark)
	return c * sigmaWhite / ProfileNormalization(sigmaWhite) * pitch * .5 * math.Sqrt(2*math.Pi) * (math.Erf((hi-center)/(math.Sqrt2*s)) - math.Erf((lo-center)/(math.Sqrt2*s)))
}

// HSpotSigma is the horizontal spot width for channel value c: the
// white width hSigmaWhite scaled like the vertical spot, so the spot is round
// at every brightness (hSigmaWhite is white's vertical sigma in the same
// units).
func HSpotSigma(c, hSigmaWhite, sigmaWhite, sigmaDark float64) float64 {
	return hSigmaWhite * SpotSigma(c, sigmaWhite, sigmaDark) / sigmaWhite
}

// HSpotRow is the CPU reference of the horizontal spot pre-pass
// (scanline.glsl line_spot, gpu.BlurHorizontalSpot): one row of src texels
// resampled to outWidth samples, each texel scattering with its own width
// HSpotSigma(c). Each texel's kernel is normalised by the window sum of its
// own sigma, so a uniform sigma is the plain normalised Gaussian (a flat
// field stays flat) and, at an integer resampling ratio, every texel's
// light summed over the row is the same whatever its width.
func HSpotRow(src []float64, outWidth int, hSigmaWhite, sigmaWhite, sigmaDark float64) []float64 {
	out := make([]float64, outWidth)
	r := int(math.Ceil(2.5 * hSigmaWhite))
	for x := range out {
		centre := (float64(x)+.5)*float64(len(src))/float64(outWidth) - .5
		base := math.Floor(centre)
		f := centre - base
		dmin := math.Min(f, 1-f)
		for k := -r; k <= r+1; k++ {
			c := src[min(max(int(base)+k, 0), len(src)-1)]
			s := HSpotSigma(c, hSigmaWhite, sigmaWhite, sigmaDark)
			ws := 0.0
			for j := -r; j <= r+1; j++ {
				dj := float64(j) - f
				ws += math.Exp(-(dj*dj - dmin*dmin) / (2 * s * s))
			}
			d := float64(k) - f
			out[x] += c * math.Exp(-(d*d-dmin*dmin)/(2*s*s)) / ws
		}
	}
	return out
}

func Transmission(pitch float64, sigma float64) float64 {
	return scanTransmission(pitch, sigma, 0)
}

func scanTransmission(pitch, sigma, offset float64) float64 {
	// Exact sampled nearest-line transmission for a white periodic image,
	// averaged over enough rows that fractional pitches repeat (or nearly).
	rows := int(math.Round(pitch))
	if pitch != math.Floor(pitch) {
		rows = int(math.Round(pitch * 64))
	}
	total := 0.0
	for row := 0; row < rows; row++ {
		lo := (float64(row) + offset) / pitch
		hi := lo + 1/pitch
		mid := (lo + hi) * .5
		line := math.Floor(mid)
		other := line + 1.5
		if mid-line < .5 {
			other = line - .5
		}
		total += Weight(lo, hi, line+.5, pitch, sigma) + Weight(lo, hi, other, pitch, sigma)
		if sigma > ThirdLineSigma {
			total += Weight(lo, hi, 2*(line+.5)-other, pitch, sigma)
		}
	}
	return total / float64(rows)
}

var define = regexp.MustCompile(`(?m)^\s*#define\s+(shadowMask|PR|PG|PB)\s+[^\n]+`)
var binding = regexp.MustCompile(`(?m)^//!BIND\s+(\w+)`)
var saved = regexp.MustCompile(`(?m)^//!(?:SAVE|TEXTURE)\s+(\w+)`)

// T5 checks guest-shader loading with its required LUT sidecar; a missing LUT
// can silently skip the entire preset in libplacebo.
// LoadGuest reads the mandatory LUT sidecar first; missing dependencies never
// turn into libplacebo's silent entire-preset skip observed in T5.
func LoadGuest(presetPath, lutPath string) (string, error) {
	if lutPath == "" {
		return "", errors.New("guest preset requires its -textures.glsl LUT sidecar")
	}
	lut, err := os.ReadFile(lutPath)
	if err != nil {
		return "", fmt.Errorf("guest LUT sidecar: %w", err)
	}
	preset, err := os.ReadFile(presetPath)
	if err != nil {
		return "", fmt.Errorf("guest preset: %w", err)
	}
	// Keep texture bodies last: the parser treats everything until the next
	// directive as hex data, including a following preset's license comments.
	text := string(preset) + "\n" + string(lut)
	known := map[string]bool{"HOOKED": true, "MAIN": true, "LUMA": true, "CHROMA": true, "RGB": true, "NATIVE": true, "LINEAR": true, "SIGMOID": true, "SCALED": true, "OUTPUT": true, "PREKERNEL": true, "POSTKERNEL": true, "ALPHA": true}
	for _, m := range saved.FindAllStringSubmatch(text, -1) {
		known[m[1]] = true
	}
	for _, m := range binding.FindAllStringSubmatch(text, -1) {
		if !known[m[1]] {
			return "", fmt.Errorf("guest preset unresolved texture %s (LUT sidecar incomplete)", m[1])
		}
	}
	mask := false
	phosphor := map[string]bool{}
	text = define.ReplaceAllStringFunc(text, func(line string) string {
		m := define.FindStringSubmatch(line)
		if m[1] == "shadowMask" {
			mask = true
			return "#define shadowMask -1.0"
		}
		phosphor[m[1]] = true
		return "#define " + m[1] + " 0.0"
	})
	if !mask || !phosphor["PR"] || !phosphor["PG"] || !phosphor["PB"] {
		return "", errors.New("guest preset missing mask/afterglow controls; refusing unsafe hook set")
	}
	// Guest indexes its mask-width table before the mask-enabled branch. With
	// the required -1 switch, GLSL constant folding rejects that unused index.
	text = strings.ReplaceAll(text, "mwidths[int(shadowMask)]", "mwidths[int(max(shadowMask, 0.0))]")
	if !strings.Contains(text, "//!HOOK") {
		return "", errors.New("guest preset contains no hooks")
	}
	return text, nil
}
