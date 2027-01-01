package media

import (
	"strings"
	"testing"
)

func TestDecodeCapabilityDistinguishesUnavailableFromSoftwareRequest(t *testing.T) {
	path, reason, unavailable := decodeCapability(false, false, "9.0.2")
	if path != "software" || reason != "shared Vulkan AVHWDeviceContext not supplied" || unavailable != "" {
		t.Fatalf("software request: %q %q %q", path, reason, unavailable)
	}
	path, reason, unavailable = decodeCapability(true, true, "9.0.2")
	if path != "software" || reason != unavailable || !strings.Contains(unavailable, "FFmpeg 9.0.2") || !strings.Contains(unavailable, "VUID-slotIndex-07239") {
		t.Fatalf("unavailable native path: %q %q %q", path, reason, unavailable)
	}
	path, _, unavailable = decodeCapability(true, false, "9.0.2")
	if path != "hardware-device-requested" || unavailable != "" {
		t.Fatalf("eligible codec request: %q %q", path, unavailable)
	}
}

func TestDecodeCapabilityDoesNotGuessFutureLibraryFix(t *testing.T) {
	path, _, unavailable := decodeCapability(true, true, "99.0.0")
	if path != "software" || unavailable == "" {
		t.Fatalf("unvalidated version enabled native HEVC: %q %q", path, unavailable)
	}
}

func TestFFV1NativeRequiresEveryActuallyEnabledFeature(t *testing.T) {
	for _, aggregate := range []bool{false, true} {
		for _, feature := range []struct {
			bit  uint32
			name string
		}{{featureScalarLayout, "scalarBlockLayout"}, {featureShaderInt16, "shaderInt16"}, {featureStorage16, "storageBuffer16BitAccess"}, {featureUniformStorage16, "uniformAndStorageBuffer16BitAccess"}, {featurePushConstant16, "storagePushConstant16"}, {featureExpectAssume, "shaderExpectAssume"}} {
			enabled := nativeFeatureMaskForTest(ffv1RequiredFeatures&^feature.bit, aggregate, true)
			missing := uint32(ffv1RequiredFeatures) &^ enabled
			path, reason, unavailable := decodeCapabilityFeatures(true, false, missing, "9.0.2")
			if missing != feature.bit || path != "software" || reason != unavailable || !strings.Contains(unavailable, feature.name) || !strings.Contains(unavailable, "before native shader initialization") {
				t.Fatalf("aggregate=%t missing %s: mask=%#x path=%q reason=%q", aggregate, feature.name, missing, path, unavailable)
			}
		}
		enabled := nativeFeatureMaskForTest(ffv1RequiredFeatures, aggregate, true)
		path, _, unavailable := decodeCapabilityFeatures(true, false, uint32(ffv1RequiredFeatures)&^enabled, "9.0.2")
		if enabled != ffv1RequiredFeatures || path != "hardware-device-requested" || unavailable != "" {
			t.Fatalf("aggregate=%t complete enabled chain rejected: %#x %q %q", aggregate, enabled, path, unavailable)
		}
	}
}

func TestExpectAssumeRequiresCorePromotionOrEnabledExtension(t *testing.T) {
	standalone := nativeFeatureMaskForTest(ffv1RequiredFeatures, false, false)
	if standalone != ffv1RequiredFeatures&^featureExpectAssume {
		t.Fatalf("standalone feature without enabled extension admitted: %#x", standalone)
	}
	core := nativeFeatureMaskForTest(ffv1RequiredFeatures, true, false)
	if core != ffv1RequiredFeatures {
		t.Fatalf("actual Vulkan14 promoted feature rejected: %#x", core)
	}
	if enabled := nativeFeatureMaskForTest(0, true, true); enabled != 0 {
		t.Fatalf("disabled feature fields became enabled from version/extension presence: %#x", enabled)
	}
}

func TestFFV1DescriptorGateRemainsAfterFeatureChecks(t *testing.T) {
	for _, version := range []string{"9.0.2", "99.0.0"} {
		path, reason, unavailable := decodeCapabilityPolicy(true, 3, 0, version)
		if path != "software" || reason != unavailable || !strings.Contains(unavailable, "VUID-08114") || !strings.Contains(unavailable, "binding 3") {
			t.Fatalf("unvalidated FFV1 dependency admitted: %q %q %q", path, reason, unavailable)
		}
	}
	_, reason, _ := decodeCapabilityPolicy(true, 2, featureShaderInt16, "9.0.2")
	if !strings.Contains(reason, "shaderInt16") || strings.Contains(reason, "VUID-08114") {
		t.Fatalf("missing enabled feature conflated with descriptor defect: %q", reason)
	}
	path, _, unavailable := decodeCapabilityPolicy(true, 0, 0, "9.0.2")
	if path != "hardware-device-requested" || unavailable != "" {
		t.Fatalf("unaffected codec native request blocked: %q %q", path, unavailable)
	}
}
