package media

import (
	"fmt"
	"strings"
)

const (
	featureScalarLayout = 1 << iota
	featureShaderInt16
	featureStorage16
	featureUniformStorage16
	featureExpectAssume
	featurePushConstant16
	ffv1RequiredFeatures = (1 << iota) - 1
)

func decodeCapabilityPolicy(requested bool, blocked int, missing uint32, version string) (path, reason, unavailable string) {
	// Missing actual device features remain a separate earlier gate. Future
	// validated dependencies must not bypass that device capability requirement.
	if requested && blocked == 3 && missing == 0 {
		unavailable = fmt.Sprintf("FFV1 shared Vulkan compute decode unavailable with FFmpeg %s: native integer setup descriptor path is gated after FFmpeg 9.0.2 validation failure (VUID-08114, set 1 binding 3; upstream fix d42cd604d02c); software fallback before native shader initialization until a corrected library is validated", version)
		return "software", unavailable, unavailable
	}
	return decodeCapabilityFeatures(requested, blocked == 1, missing, version)
}

func decodeCapabilityFeatures(requested, hevcBlocked bool, missing uint32, version string) (path, reason, unavailable string) {
	if requested && missing != 0 {
		var names []string
		for _, feature := range [...]struct {
			bit  uint32
			name string
		}{{featureScalarLayout, "scalarBlockLayout"}, {featureShaderInt16, "shaderInt16"}, {featureStorage16, "storageBuffer16BitAccess"}, {featureUniformStorage16, "uniformAndStorageBuffer16BitAccess"}, {featureExpectAssume, "shaderExpectAssume (Vulkan 1.4 or enabled VK_KHR_shader_expect_assume)"}, {featurePushConstant16, "storagePushConstant16"}} {
			if missing&feature.bit != 0 {
				names = append(names, feature.name)
			}
		}
		unavailable = fmt.Sprintf("FFV1 shared Vulkan compute decode unavailable with FFmpeg %s: required device features are not enabled: %s; software fallback before native shader initialization", version, strings.Join(names, ", "))
		return "software", unavailable, unavailable
	}
	return decodeCapability(requested, hevcBlocked, version)
}

// decodeCapability records a denied native request separately from a caller
// choosing software. FFmpeg 9.0.2 includes UNAVAILABLE HEVC CRA references in
// native DPB slots (VUID-slotIndex-07239); upstream PR24953 repairs the slot
// bookkeeping. We cannot patch the system library and have not validated a
// replacement, so there is no version guess or unsafe opt-out of this gate.
func decodeCapability(requested, blocked bool, version string) (path, reason, unavailable string) {
	if !requested {
		return "software", "shared Vulkan AVHWDeviceContext not supplied", ""
	}
	if blocked {
		unavailable = fmt.Sprintf("HEVC shared Vulkan decode unavailable with FFmpeg %s: native DPB path is gated after FFmpeg 9.0.2 missing-reference validation failure (VUID-slotIndex-07239; upstream PR24953); software fallback until a corrected library is validated", version)
		return "software", unavailable, unavailable
	}
	return "hardware-device-requested", "decoder format selection determines hardware use", ""
}
