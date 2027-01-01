// Package look holds CPU mask geometry/transmission, tube colour matrices,
// glass kernels and the deflicker filter used by picture preparation.
// Shader counterparts live in shaders/mask.glsl, tube_colour.glsl,
// halation.glsl and diffusion.glsl; these CPU values also feed the light budget.
// From beamplay/, run go test ./internal/look; GPU parity is tested in gpu.
// Passing these tests does not establish the look's appearance on a display.
package look

import (
	"fmt"
	"math"
)

// Mask types (mask.glsl p7.x).
const (
	MaskMG   = 0 // magenta/green aperture grille (guest mask 5), today's default
	MaskRGB  = 1 // true RGB aperture grille
	MaskSlot = 2 // slot mask: RGB stripes broken by staggered dark bars
	MaskDot  = 3 // dot (shadow) mask: staggered rows of triads
)

// MaskTypeIndex maps the config name to the shader's type.
func MaskTypeIndex(name string) (int, error) {
	switch name {
	case "", "mg":
		return MaskMG, nil
	case "rgb":
		return MaskRGB, nil
	case "slot":
		return MaskSlot, nil
	case "dot":
		return MaskDot, nil
	}
	return 0, fmt.Errorf("mask_type must be mg, rgb, slot or dot")
}

// MaskGeometry resolves the stripe width and cell height (panel px) of the
// RGB-based masks. stripe 0 = auto: the triad (3 stripes) matches the mg
// pair's period 2 x maskSize (mask_size 3 -> 2 px stripes, 6 px triads),
// never below 2 px, since 1 px per phosphor fights the QD-OLED subpixels.
// cell 0 = auto: slot rows one triad tall, dot rows two stripes (min 3).
func MaskGeometry(typ int, maskSize float64, stripe, cell int) (int, int) {
	if stripe <= 0 {
		stripe = max(2, int(math.Round(2*maskSize/3)))
	}
	if cell <= 0 {
		switch typ {
		case MaskSlot:
			cell = max(4, 3*stripe)
		default:
			cell = max(3, 2*stripe)
		}
	}
	return stripe, cell
}

// MaskPattern is mask.glsl's mask_pattern for one panel pixel (types 1-3;
// type 0 uses maskSize).
func MaskPattern(typ int, maskSize float64, stripe, cell, x, y int) [3]float64 {
	if typ == MaskMG {
		if maskSize != math.Floor(maskSize) {
			period := 2 * maskSize
			left := math.Mod(float64(x), period)
			right := left + 1
			mg := math.Min(right, maskSize) - math.Min(left, maskSize) + math.Max(right-period, 0)
			return [3]float64{mg, 1 - mg, mg}
		}
		if math.Mod(math.Floor(float64(x)/maskSize), 2) < 1 {
			return [3]float64{1, 0, 1}
		}
		return [3]float64{0, 1, 0}
	}
	stripe, cell = max(stripe, 1), max(cell, 2)
	pitch := 3 * stripe
	bar := false
	switch typ {
	case MaskSlot:
		yy := y
		if (x/pitch)&1 == 1 {
			yy += cell / 2
		}
		bar = yy%cell == cell-1
	case MaskDot:
		if (y/cell)&1 == 1 {
			x += pitch / 2
		}
		bar = y%cell == cell-1
	}
	if bar {
		return [3]float64{}
	}
	var m [3]float64
	m[(x/stripe)%3] = 1
	return m
}

// BT.2020 luminance weights: the field is linear BT.2020.
var Luma2020 = [3]float64{0.2627, 0.6780, 0.0593}

// MaskTransmission is the mean light a full-brightness white field keeps
// through the mask at strength s (the highlight strength, mask_strength),
// weighted by luminance of the given white (nil = neutral). mg is the
// analytic 1 - s/2 the budget has always used; the RGB family is averaged
// exactly over one whole tile.
func MaskTransmission(typ int, maskSize, s float64, stripe, cell int, white *[3]float64) float64 {
	if typ == MaskMG {
		return 1 - s/2
	}
	w := [3]float64{1, 1, 1}
	if white != nil {
		w = *white
	}
	pw, ph := 6*max(stripe, 1), 2*max(cell, 2)
	var mean [3]float64
	for y := range ph {
		for x := range pw {
			m := MaskPattern(typ, maskSize, stripe, cell, x, y)
			for c := range mean {
				mean[c] += 1 + (m[c]-1)*s
			}
		}
	}
	var num, den float64
	for c := range mean {
		mean[c] /= float64(pw * ph)
		num += Luma2020[c] * w[c] * mean[c]
		den += Luma2020[c] * w[c]
	}
	return num / den
}

// Chromaticities (CIE xy) of red, green, blue.
type Primaries [3][2]float64

var primaries = map[string]Primaries{
	"bt2020":  {{0.708, 0.292}, {0.170, 0.797}, {0.131, 0.046}},
	"rec709":  {{0.640, 0.330}, {0.300, 0.600}, {0.150, 0.060}},
	"smpte-c": {{0.630, 0.340}, {0.310, 0.595}, {0.155, 0.070}},
	"ebu":     {{0.640, 0.330}, {0.290, 0.600}, {0.150, 0.060}},
	// Typical published P22 consumer-tube phosphors.
	"p22": {{0.625, 0.340}, {0.280, 0.595}, {0.155, 0.070}},
	// Sony Trinitron phosphors as commonly cited for 90s KV/PVM tubes.
	"trinitron": {{0.621, 0.340}, {0.281, 0.606}, {0.152, 0.067}},
}

// SourcePrimaries maps FFmpeg's primaries names to ours (BT.709 otherwise).
func SourcePrimaries(ffmpeg string) string {
	switch ffmpeg {
	case "smpte170m", "smpte240m":
		return "smpte-c"
	case "bt470bg":
		return "ebu"
	case "bt2020":
		return "bt2020"
	}
	return "rec709"
}

var d65 = [2]float64{0.3127, 0.3290}

// WhiteXY is the CIE daylight-locus chromaticity of a colour temperature;
// 6500 K is exactly D65.
func WhiteXY(kelvin float64) [2]float64 {
	if math.Abs(kelvin-6500) < 1 {
		return d65
	}
	t := kelvin
	var x float64
	if t <= 7000 {
		x = -4.6070e9/(t*t*t) + 2.9678e6/(t*t) + 0.09911e3/t + 0.244063
	} else {
		x = -2.0064e9/(t*t*t) + 1.9018e6/(t*t) + 0.24748e3/t + 0.237040
	}
	return [2]float64{x, -3*x*x + 2.870*x - 0.275}
}

type Mat3 [3][3]float64

func (m Mat3) Mul(n Mat3) Mat3 {
	var o Mat3
	for i := range 3 {
		for j := range 3 {
			for k := range 3 {
				o[i][j] += m[i][k] * n[k][j]
			}
		}
	}
	return o
}
func (m Mat3) Apply(v [3]float64) [3]float64 {
	var o [3]float64
	for i := range 3 {
		o[i] = m[i][0]*v[0] + m[i][1]*v[1] + m[i][2]*v[2]
	}
	return o
}
func (m Mat3) Inverse() Mat3 {
	a := m
	det := a[0][0]*(a[1][1]*a[2][2]-a[1][2]*a[2][1]) - a[0][1]*(a[1][0]*a[2][2]-a[1][2]*a[2][0]) + a[0][2]*(a[1][0]*a[2][1]-a[1][1]*a[2][0])
	var o Mat3
	o[0][0] = (a[1][1]*a[2][2] - a[1][2]*a[2][1]) / det
	o[0][1] = (a[0][2]*a[2][1] - a[0][1]*a[2][2]) / det
	o[0][2] = (a[0][1]*a[1][2] - a[0][2]*a[1][1]) / det
	o[1][0] = (a[1][2]*a[2][0] - a[1][0]*a[2][2]) / det
	o[1][1] = (a[0][0]*a[2][2] - a[0][2]*a[2][0]) / det
	o[1][2] = (a[0][2]*a[1][0] - a[0][0]*a[1][2]) / det
	o[2][0] = (a[1][0]*a[2][1] - a[1][1]*a[2][0]) / det
	o[2][1] = (a[0][1]*a[2][0] - a[0][0]*a[2][1]) / det
	o[2][2] = (a[0][0]*a[1][1] - a[0][1]*a[1][0]) / det
	return o
}

// RGBToXYZ for primaries p whose RGB (1,1,1) is white w at Y = 1.
func RGBToXYZ(p Primaries, w [2]float64) Mat3 {
	xyz := func(c [2]float64) [3]float64 { return [3]float64{c[0] / c[1], 1, (1 - c[0] - c[1]) / c[1]} }
	var m Mat3
	for j := range 3 {
		v := xyz(p[j])
		for i := range 3 {
			m[i][j] = v[i]
		}
	}
	s := m.Inverse().Apply(xyz(w))
	for i := range 3 {
		for j := range 3 {
			m[i][j] *= s[j]
		}
	}
	return m
}

// Signal is the tube-line signal pass (look.glsl look_signal).
type Signal struct {
	On bool
	// Encode is BT.2020 -> source RGB; EncodeGamma re-encodes it as the
	// signal. Decode is tube RGB -> BT.2020 (tube white included) after the
	// tube's TubeGamma; without tube colour it is Encode's exact inverse.
	Encode, Decode         Mat3
	EncodeGamma, TubeGamma float64
	// SVideo low-passes I and Q (sigma in source pixels); composite also
	// low-passes Y (SigmaY > 0) and widens I.
	SVideo                 bool
	SigmaY, SigmaI, SigmaQ float64
	// White is the BT.2020 field value of signal white (max channel 1) and
	// WhiteY its luminance, which the budget must use.
	White  [3]float64
	WhiteY float64
}

// Signal gamma: libplacebo's linear output is re-encoded with this before
// the chroma filter and tube decode (a pure power, BT.1886 with zero black).
const EncodeGamma = 2.4

// LineSamples is the signal pass's sample reference: Rec. 601's 720
// samples (13.5 MHz) across the tube's line, which the bandwidth sigmas
// below are defined in. The pass scales them by its texture's width over
// this, so every source, SD or HD, gets the same blur per tube width.
const LineSamples = 720

// S-video chroma bandwidth as Gaussian sigma in 13.5 MHz samples (720
// across the tube): I ~1.3 MHz, Q ~0.5 MHz (design doc item 6).
const SigmaI, SigmaQ = 1.4, 3.0

// Composite: the luma a notch/comb decoder leaves (~3 MHz, sigma 0.6 source
// px, the design doc's "cheaper TV" figure) and both chroma axes at the
// narrow ~0.5 MHz consumer decoders used (sigma 3). No subcarrier artefacts
// (dot crawl, rainbows): only the softness and the bleed.
const CompositeSigmaY, CompositeSigmaC = 0.6, 3.0

// NewSignalLink is NewSignal for a video_link name: rgb, svideo or composite.
func NewSignalLink(tube string, whiteK, gamma float64, link, source string) (Signal, error) {
	if link != "rgb" && link != "svideo" && link != "composite" {
		return Signal{}, fmt.Errorf("video_link must be rgb, svideo or composite")
	}
	s, err := NewSignal(tube, whiteK, gamma, link != "rgb", source)
	if link == "composite" {
		s.SigmaY, s.SigmaI, s.SigmaQ = CompositeSigmaY, CompositeSigmaC, CompositeSigmaC
	}
	return s, err
}

// NewSignal builds the signal pass. tube is "off", "source" or a primaries
// name; source is the source's primaries (our name, see SourcePrimaries).
func NewSignal(tube string, whiteK, gamma float64, svideo bool, source string) (Signal, error) {
	s := Signal{EncodeGamma: EncodeGamma, TubeGamma: EncodeGamma, SVideo: svideo, SigmaI: SigmaI, SigmaQ: SigmaQ, White: [3]float64{1, 1, 1}, WhiteY: 1}
	src, ok := primaries[source]
	if !ok {
		return s, fmt.Errorf("unknown source primaries %q", source)
	}
	to2020 := RGBToXYZ(primaries["bt2020"], d65).Inverse()
	s.Encode = RGBToXYZ(src, d65).Inverse().Mul(RGBToXYZ(primaries["bt2020"], d65))
	s.Decode = s.Encode.Inverse()
	colour := tube != "" && tube != "off"
	s.On = colour || svideo
	if !colour {
		return s, nil
	}
	p := src
	if tube != "source" {
		if p, ok = primaries[tube]; !ok {
			return s, fmt.Errorf("unknown tube_primaries %q", tube)
		}
	}
	s.TubeGamma = gamma
	s.Decode = to2020.Mul(RGBToXYZ(p, WhiteXY(whiteK)))
	white := s.Decode.Apply([3]float64{1, 1, 1})
	scale := 1 / math.Max(white[0], math.Max(white[1], white[2]))
	for i := range 3 {
		for j := range 3 {
			s.Decode[i][j] *= scale
		}
		white[i] *= scale
	}
	s.White = white
	s.WhiteY = Luma2020[0]*white[0] + Luma2020[1]*white[1] + Luma2020[2]*white[2]
	return s, nil
}

// Glass sizes. The original diffusion and halation run at one eighth the
// field size. A finer grid resolves an explicitly chosen diffusion radius.
const (
	Downsample      = 8
	FineDownsample  = 2
	DiffusionRadius = 0.008
)

// BlurSigma converts a radius (fraction of picture height) to low-res texels.
func BlurSigma(radius float64, pictureHeight int) float64 {
	return radius * float64(pictureHeight) / Downsample
}

// Ring halation (halation_kernel ring): the faceplate's internal-reflection
// halo, an annulus around each highlight plus a little near haze. The
// annulus is a non-negative difference of Gaussians, G(outer) - c x
// G(inner) with c = (inner/outer)^2, exactly zero at the centre (2D
// Gaussians peak at 1/(2 pi sigma^2)); its radial profile peaks at
// RingPeak x outer, which is put at the halation radius.
const (
	RingInnerRatio = 0.8  // inner sigma / outer sigma: closer to 1 = thinner ring
	RingHaze       = 0.1  // share of the halo in the near haze
	RingHazeRatio  = 0.25 // haze sigma / halation radius
)

// RingPeak is where e^-x - e^-(x/c) peaks (x = r^2 / 2 outer^2), as r/outer.
var RingPeak = func() float64 {
	c := RingInnerRatio * RingInnerRatio
	return math.Sqrt(2 * math.Log(1/c) / (1/c - 1))
}()

// RingKernel is the ring halo as blur sigmas (low-res texels) and weights:
// halo = Outer x B(OuterSigma) - Inner x B(InnerSigma) + Haze x B(HazeSigma).
// Outer - Inner + Haze = 1, so flat white stays 1 (energy-normalised).
type RingKernel struct {
	OuterSigma, InnerSigma, HazeSigma float64
	Outer, Inner, Haze                float64
}

// NewRingKernel puts the annulus' peak at radius (low-res texels: the
// halation_radius the Gaussian kernel uses as its sigma).
func NewRingKernel(radius float64) RingKernel {
	c := RingInnerRatio * RingInnerRatio
	outer := radius / RingPeak
	return RingKernel{OuterSigma: outer, InnerSigma: RingInnerRatio * outer, HazeSigma: RingHazeRatio * radius,
		Outer: (1 - RingHaze) / (1 - c), Inner: (1 - RingHaze) * c / (1 - c), Haze: RingHaze}
}

// Kernel3 is a halation kernel made of three normalised low-res blurs:
// halo = Weight[0] x B(Sigma[0]) + Weight[1] x B(Sigma[1]) + Weight[2] x
// B(Sigma[2]) (texels), weights summing to 1 (energy-normalised: flat
// white stays 1). The GPU combines terms 0 and 1 first, then adds term 2.
type Kernel3 struct {
	Sigma, Weight [3]float64
}

// Terms is the ring as a Kernel3 (haze, -inner, outer), the order ApplyGlass
// has always combined them in.
func (k RingKernel) Terms() Kernel3 {
	return Kernel3{Sigma: [3]float64{k.HazeSigma, k.InnerSigma, k.OuterSigma}, Weight: [3]float64{k.Haze, -k.Inner, k.Outer}}
}

// Disc halation (halation_kernel disc): plain faceplate glass. US4310784
// describes the halo as "a nearly uniformly illuminated area with a clearly
// defined outer edge", of diameter about 3.5 x the glass thickness. Three
// Gaussians (sigma DiscSigmas x the disc radius, weights DiscWeights) fit a
// disc with a soft edge: within about 12 % of flat out to 0.6 x the radius,
// half height near 0.92 x, a third at 1 x and 0.11 at 1.25 x (82 % of the
// light inside the radius), non-negative everywhere, and the weights sum to 1. Fitted offline (least squares
// against an erfc-edged disc, edge width 0.12 x radius); the edge is as sharp
// as three blurs allow.
var (
	DiscSigmas  = [3]float64{0.2, 0.3, 0.48}
	DiscWeights = [3]float64{0.15, -0.77, 1.62}
)

// NewDiscKernel is the disc of the given radius (low-res texels).
func NewDiscKernel(radius float64) Kernel3 {
	var k Kernel3
	for i := range 3 {
		k.Sigma[i], k.Weight[i] = DiscSigmas[i]*radius, DiscWeights[i]
	}
	return k
}

// Profile is the kernel's continuous 2D radial value at r texels (the
// normalised Gaussians' sum; it integrates to the weights' sum over the plane).
func (k Kernel3) Profile(r float64) float64 {
	v := 0.0
	for i := range 3 {
		s := k.Sigma[i]
		v += k.Weight[i] * math.Exp(-r*r/(2*s*s)) / (2 * math.Pi * s * s)
	}
	return v
}
