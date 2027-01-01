package media

/*
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import "unsafe"

// cgo test files cannot import C. This CPU-only bridge exercises the same
// native feature-chain walker used before decoder initialization, including
// Vulkan core promotion and standalone extension structures. No Vulkan calls.
func nativeFeatureMaskForTest(bits uint32, aggregate, expectExtension bool) uint32 {
	bit := func(value uint32) C.VkBool32 {
		if bits&value != 0 {
			return C.VkBool32(1)
		}
		return 0
	}
	features := C.VkPhysicalDeviceFeatures2{sType: C.VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_FEATURES_2}
	features.features.shaderInt16 = bit(featureShaderInt16)
	if aggregate {
		v11 := (*C.VkPhysicalDeviceVulkan11Features)(C.calloc(1, C.sizeof_VkPhysicalDeviceVulkan11Features))
		v12 := (*C.VkPhysicalDeviceVulkan12Features)(C.calloc(1, C.sizeof_VkPhysicalDeviceVulkan12Features))
		v14 := (*C.VkPhysicalDeviceVulkan14Features)(C.calloc(1, C.sizeof_VkPhysicalDeviceVulkan14Features))
		defer C.free(unsafe.Pointer(v11))
		defer C.free(unsafe.Pointer(v12))
		defer C.free(unsafe.Pointer(v14))
		v11.sType, v12.sType, v14.sType = C.VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_1_FEATURES, C.VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_2_FEATURES, C.VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_4_FEATURES
		v11.storageBuffer16BitAccess = bit(featureStorage16)
		v11.uniformAndStorageBuffer16BitAccess = bit(featureUniformStorage16)
		v11.storagePushConstant16 = bit(featurePushConstant16)
		v12.scalarBlockLayout = bit(featureScalarLayout)
		v14.shaderExpectAssume = bit(featureExpectAssume)
		features.pNext, v11.pNext, v12.pNext = unsafe.Pointer(v11), unsafe.Pointer(v12), unsafe.Pointer(v14)
	} else {
		storage := (*C.VkPhysicalDevice16BitStorageFeatures)(C.calloc(1, C.sizeof_VkPhysicalDevice16BitStorageFeatures))
		scalar := (*C.VkPhysicalDeviceScalarBlockLayoutFeatures)(C.calloc(1, C.sizeof_VkPhysicalDeviceScalarBlockLayoutFeatures))
		expect := (*C.VkPhysicalDeviceShaderExpectAssumeFeaturesKHR)(C.calloc(1, C.sizeof_VkPhysicalDeviceShaderExpectAssumeFeaturesKHR))
		defer C.free(unsafe.Pointer(storage))
		defer C.free(unsafe.Pointer(scalar))
		defer C.free(unsafe.Pointer(expect))
		storage.sType, scalar.sType, expect.sType = C.VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_16BIT_STORAGE_FEATURES, C.VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_SCALAR_BLOCK_LAYOUT_FEATURES, C.VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_SHADER_EXPECT_ASSUME_FEATURES_KHR
		storage.storageBuffer16BitAccess = bit(featureStorage16)
		storage.uniformAndStorageBuffer16BitAccess = bit(featureUniformStorage16)
		storage.storagePushConstant16 = bit(featurePushConstant16)
		scalar.scalarBlockLayout = bit(featureScalarLayout)
		expect.shaderExpectAssume = bit(featureExpectAssume)
		features.pNext, storage.pNext, scalar.pNext = unsafe.Pointer(storage), unsafe.Pointer(scalar), unsafe.Pointer(expect)
	}
	var extension C.int
	if expectExtension {
		extension = 1
	}
	return uint32(C.bp_media_enabled_features(&features, extension))
}
