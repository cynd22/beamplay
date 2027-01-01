package shaders

import (
	"regexp"
	"strings"
)

// CommonBeamHeader selects the common SD/PAL/WEGA control-flow paths while
// leaving all light arithmetic, geometry and timing values as uniforms.
// gpu.commonBeamParameters is the matching eligibility contract. Custom
// calibration headers keep the generic path.
// The fixes for fractional MG widths, unequal strengths and narrow fixed
// spots are generic-only. Remove the guarded source itself so the compiled
// beam programs and their shader cache keys keep the original bytes.
var genericCorrections = regexp.MustCompile(`(?ms)^#ifndef BP_LEGACY_BEAM\n.*?^#endif // BP_LEGACY_BEAM\n`)

var commonBeamHeader = specializeCommonBeam(genericCorrections.ReplaceAllString(nativeHeader, ""))
var defaultGrilleHeader = specializeDefaultGrille(commonBeamHeader)

func CommonBeamHeader() string { return commonBeamHeader }

// DefaultGrilleHeader additionally fixes only the default MG grille: three
// pixels wide, both strengths one half. Other settings use CommonBeamHeader.
func DefaultGrilleHeader() string { return defaultGrilleHeader }

func specializeDefaultGrille(header string) string {
	for _, pair := range [][2]string{
		{"U_MASK_SIZE p2.x", "U_MASK_SIZE 3.0"},
		{"U_MASK_STRENGTH p2.y", "U_MASK_STRENGTH 0.5"},
		{"U_MASK_CUT p2.z", "U_MASK_CUT 0.5"},
	} {
		before, after := "#define "+pair[0]+"\n", "#define "+pair[1]+"\n"
		if strings.Count(header, before) != 1 {
			panic("default grille specialization: uniform layout changed: " + pair[0])
		}
		header = strings.Replace(header, before, after, 1)
	}
	return header
}

func specializeCommonBeam(header string) string {
	// These are flags or disabled features, not physical-light constants.
	for _, pair := range [][2]string{
		{"U_BEAM_ENABLED p0.w", "U_BEAM_ENABLED 1.0"},
		{"U_MASK_ENABLED p2.w", "U_MASK_ENABLED 1.0"},
		{"U_MASK_TYPE p7.x", "U_MASK_TYPE 0.0"},
		{"U_DAMPER_STRENGTH p8.z", "U_DAMPER_STRENGTH 0.0"},
		{"U_FLASH_BALANCE p9.x", "U_FLASH_BALANCE 0.0"},
		{"U_ENCODE_ENABLED p3.z", "U_ENCODE_ENABLED 1.0"},
		{"U_DITHER_ENABLED p3.x", "U_DITHER_ENABLED 1.0"},
		{"U_ABSOLUTE_PQ p1.w", "U_ABSOLUTE_PQ 1.0"},
		{"U_MIN_FLASH p4.y", "U_MIN_FLASH 0.0"},
		{"U_SEAM_SOFTEN p4.x", "U_SEAM_SOFTEN 0.0"},
	} {
		before, after := "#define "+pair[0]+"\n", "#define "+pair[1]+"\n"
		if strings.Count(header, before) != 1 {
			panic("default beam specialization: uniform layout changed: " + pair[0])
		}
		header = strings.Replace(header, before, after, 1)
	}
	for _, pair := range [][2]string{
		{"U_DECAY_TAU > 0.0", "true"},
		{"tau > 0.0", "true"},
		{"U_HALO_PEAK_NITS > 0.0", "true"},
		{"U_HALO_NITS <= 0.0", "false"},
		{"U_HALO_MASK > 0.0", "true"},
	} {
		if !strings.Contains(header, pair[0]) {
			panic("default beam specialization: branch changed: " + pair[0])
		}
		header = strings.ReplaceAll(header, pair[0], pair[1])
	}
	// Encoded bars are exact zero. Keep counted programs unchanged because
	// their diagnostic atomic still examines light before output clipping.
	const entry = "vec4 beamplay(ivec2 pos) {"
	if strings.Count(header, entry) != 1 {
		panic("common beam specialization: entry changed")
	}
	header = strings.Replace(header, entry, entry+"\n#ifndef BP_COUNT_CLAMPS\n    if (!inside_picture(pos)) return vec4(0.0, 0.0, 0.0, 1.0);\n#endif\n", 1)
	// A flash cannot light a window ending before it starts. Positive decay
	// only extends its tail. Retain the oldest halo; skip newer reads and their
	// flash calculations only outside the window. The conservative margin
	// covers rounding of t+length-tau, including unusually large FPH values.
	const haloBefore = `        vec3 l = halo_flash(halo_bilinear(halo2, pos), tube-U_BEAM_FPH, start)
               + halo_flash(halo_bilinear(halo1, pos), tube, start)
               + halo_flash(halo_bilinear(halo0, pos), tube+U_BEAM_FPH, start);`
	const haloAfter = `        vec3 l = halo_flash(halo_bilinear(halo2, pos), tube-U_BEAM_FPH, start)
               + (tube < start+1.0+(1e-4+U_BEAM_FPH*1e-6) ? halo_flash(halo_bilinear(halo1, pos), tube, start) : vec3(0.0))
               + (tube+U_BEAM_FPH < start+1.0+(1e-4+U_BEAM_FPH*1e-6) ? halo_flash(halo_bilinear(halo0, pos), tube+U_BEAM_FPH, start) : vec3(0.0));`
	if strings.Count(header, haloBefore) != 1 {
		panic("common beam specialization: halo expression changed")
	}
	header = strings.Replace(header, haloBefore, haloAfter, 1)
	return header
}
