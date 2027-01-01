#ifndef BEAMPLAY_GPU_PRIORITY_INTERNAL_H
#define BEAMPLAY_GPU_PRIORITY_INTERNAL_H
#include "priority.h"
// Startup-only dependencies, also used by GPU-free fault-injection checks.
typedef struct bp_priority_ops {
    PFN_vkCreateDevice create;
    PFN_vkDestroyDevice destroy;
    PFN_vkEnumerateDeviceExtensionProperties extensions;
    PFN_vkGetPhysicalDeviceFeatures2 features;
    PFN_vkGetPhysicalDeviceQueueFamilyProperties2 families;
} bp_priority_ops;
VkResult bp_priority_create(const bp_priority_ops *ops, VkPhysicalDevice physical,
                            const VkDeviceCreateInfo *info, const VkAllocationCallbacks *alloc,
                            VkDevice *device, bp_gpu_priority_result *out);
int bp_test_gpu_priority(void);
#endif
