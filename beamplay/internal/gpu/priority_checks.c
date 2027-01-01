// GPU-free fault injection for startup negotiation. No Vulkan loader calls.
#include "priority_internal.h"
#include <string.h>
#include <stdint.h>

static _Thread_local struct {
    int extension, strict, supported, calls, destroyed, bad;
    VkResult elevated_result, default_result;
    const VkDeviceCreateInfo *original;
    VkQueueGlobalPriorityKHR wanted;
} mock;
static VKAPI_ATTR VkResult VKAPI_CALL mock_extensions(VkPhysicalDevice p, const char *layer,
                                                      uint32_t *n, VkExtensionProperties *out) {
    (void)p;
    (void)layer;
    const char *names[2];
    uint32_t count = 0;
    if (mock.extension == 1)
        names[count++] = VK_KHR_GLOBAL_PRIORITY_EXTENSION_NAME;
    if (mock.extension >= 2)
        names[count++] = VK_EXT_GLOBAL_PRIORITY_EXTENSION_NAME;
    if (mock.extension == 3)
        names[count++] = VK_EXT_GLOBAL_PRIORITY_QUERY_EXTENSION_NAME;
    if (out)
        for (uint32_t i = 0; i < count; i++)
            strcpy(out[i].extensionName, names[i]);
    *n = count;
    return VK_SUCCESS;
}
static VKAPI_ATTR void VKAPI_CALL mock_features(VkPhysicalDevice p,
                                                VkPhysicalDeviceFeatures2 *out) {
    (void)p;
    ((VkPhysicalDeviceGlobalPriorityQueryFeaturesKHR *)out->pNext)->globalPriorityQuery =
        mock.strict;
}
static VKAPI_ATTR void VKAPI_CALL mock_families(VkPhysicalDevice p, uint32_t *n,
                                                VkQueueFamilyProperties2 *out) {
    (void)p;
    if (out)
        for (uint32_t i = 0; i < 4; i++) {
            out[i].queueFamilyProperties.queueFlags =
                i == 0   ? VK_QUEUE_GRAPHICS_BIT | VK_QUEUE_COMPUTE_BIT
                : i == 1 ? VK_QUEUE_COMPUTE_BIT
                : i == 2 ? VK_QUEUE_TRANSFER_BIT
                         : VK_QUEUE_VIDEO_DECODE_BIT_KHR;
            VkQueueFamilyGlobalPriorityPropertiesKHR *priorities = out[i].pNext;
            if (priorities) {
                priorities->priorityCount = mock.supported ? 2 : 1;
                priorities->priorities[0] = VK_QUEUE_GLOBAL_PRIORITY_MEDIUM_KHR;
                priorities->priorities[1] = mock.wanted;
            }
        }
    *n = 4;
}
static VKAPI_ATTR VkResult VKAPI_CALL mock_create(VkPhysicalDevice p,
                                                  const VkDeviceCreateInfo *info,
                                                  const VkAllocationCallbacks *alloc,
                                                  VkDevice *device) {
    (void)p;
    (void)alloc;
    mock.calls++;
    if (info == mock.original) {
        *device = (VkDevice)(uintptr_t)12;
        return mock.default_result;
    }
    if (info->queueCreateInfoCount != mock.original->queueCreateInfoCount ||
        info->pEnabledFeatures != mock.original->pEnabledFeatures ||
        info->flags != mock.original->flags ||
        strcmp(info->ppEnabledExtensionNames[0], mock.original->ppEnabledExtensionNames[0]))
        mock.bad = 1;
    for (uint32_t i = 0; i < info->queueCreateInfoCount; i++) {
        const VkDeviceQueueCreateInfo *q = &info->pQueueCreateInfos[i];
        const VkDeviceQueueCreateInfo *old = &mock.original->pQueueCreateInfos[i];
        if (q->queueCount != old->queueCount || q->queueFamilyIndex != old->queueFamilyIndex ||
            q->pQueuePriorities != old->pQueuePriorities || q->flags != old->flags)
            mock.bad = 2;
        if (i >= 2) {
            if (q->pNext != old->pNext)
                mock.bad = 3;
        } else {
            const VkDeviceQueueGlobalPriorityCreateInfoKHR *gp = q->pNext;
            if (!gp ||
                gp->sType != VK_STRUCTURE_TYPE_DEVICE_QUEUE_GLOBAL_PRIORITY_CREATE_INFO_KHR ||
                gp->globalPriority != mock.wanted || gp->pNext != old->pNext)
                mock.bad = 4;
        }
    }
    const VkBaseInStructure *chain = info->pNext;
    if (mock.strict && mock.original->pNext != chain) {
        if (chain->sType != VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_GLOBAL_PRIORITY_QUERY_FEATURES_KHR ||
            !((const VkPhysicalDeviceGlobalPriorityQueryFeaturesKHR *)chain)->globalPriorityQuery ||
            (const void *)chain->pNext != mock.original->pNext)
            mock.bad = 5;
    } else if (mock.original->pNext != chain)
        mock.bad = 6;
    *device = (VkDevice)(uintptr_t)11;
    return mock.elevated_result;
}
static VKAPI_ATTR void VKAPI_CALL mock_destroy(VkDevice device,
                                               const VkAllocationCallbacks *alloc) {
    (void)alloc;
    if (device != (VkDevice)(uintptr_t)11)
        mock.bad = 7;
    mock.destroyed++;
}
#define CHECK(x)                                                                                   \
    do {                                                                                           \
        if (!(x))                                                                                  \
            return __LINE__;                                                                       \
    } while (0)
int bp_test_gpu_priority(void) {
    const bp_priority_ops ops = {.create = mock_create,
                                 .destroy = mock_destroy,
                                 .extensions = mock_extensions,
                                 .features = mock_features,
                                 .families = mock_families};
    float normal = 1;
    VkDeviceQueueCreateInfo queues[4];
    for (int i = 0; i < 4; i++)
        queues[i] = (VkDeviceQueueCreateInfo){.sType = VK_STRUCTURE_TYPE_DEVICE_QUEUE_CREATE_INFO,
                                              .queueFamilyIndex = i,
                                              .queueCount = 1,
                                              .pQueuePriorities = &normal};
    const char *extension = "VK_KHR_swapchain";
    VkPhysicalDeviceFeatures enabled = {.shaderInt16 = VK_TRUE};
    VkDeviceCreateInfo original = {.sType = VK_STRUCTURE_TYPE_DEVICE_CREATE_INFO,
                                   .pEnabledFeatures = &enabled,
                                   .queueCreateInfoCount = 4,
                                   .pQueueCreateInfos = queues,
                                   .enabledExtensionCount = 1,
                                   .ppEnabledExtensionNames = &extension};
    VkDevice device;
    // All combinations of KHR, EXT+query, legacy EXT and absent extensions;
    // strict feature, permission and explicit rejection / silent success.
    for (int ext = 0; ext < 4; ext++)
        for (int strict = 0; strict < 2; strict++)
            for (int cap = 0; cap < 2; cap++)
                for (int fail = 0; fail < 3; fail++)
                    for (int priority = BP_GPU_PRIORITY_HIGH; priority <= BP_GPU_PRIORITY_REALTIME;
                         priority++) {
                        memset(&mock, 0, sizeof(mock));
                        mock.extension = ext;
                        mock.strict = strict;
                        mock.supported = 1;
                        mock.original = &original;
                        mock.elevated_result = fail == 1   ? VK_ERROR_NOT_PERMITTED_KHR
                                               : fail == 2 ? VK_ERROR_DEVICE_LOST
                                                           : VK_SUCCESS;
                        mock.wanted = priority == BP_GPU_PRIORITY_HIGH
                                          ? VK_QUEUE_GLOBAL_PRIORITY_HIGH_KHR
                                          : VK_QUEUE_GLOBAL_PRIORITY_REALTIME_KHR;
                        bp_gpu_priority_result out = {.requested = priority, .cap_sys_nice = cap};
                        CHECK(bp_priority_create(&ops, VK_NULL_HANDLE, &original, NULL, &device,
                                                 &out) == VK_SUCCESS);
                        int accepted = ext && ext != 2 && strict && cap && !fail;
                        CHECK(out.granted == (accepted ? priority : BP_GPU_PRIORITY_DEFAULT));
                        CHECK(mock.calls == (!ext || accepted ? 1 : 2));
                        CHECK(mock.destroyed == (ext && !fail && !accepted ? 1 : 0));
                        CHECK(device == (VkDevice)(uintptr_t)(accepted ? 11 : 12));
                        CHECK(!mock.bad);
                        CHECK(queues[0].pNext == NULL && queues[1].pNext == NULL &&
                              original.pNext == NULL);
                    }
    // Unsupported family priority is rejected before device creation. Failure
    // of the normal retry propagates to the caller rather than faking success.
    memset(&mock, 0, sizeof(mock));
    mock.extension = 1;
    mock.strict = 1;
    mock.original = &original;
    mock.default_result = VK_ERROR_OUT_OF_DEVICE_MEMORY;
    bp_gpu_priority_result out = {.requested = BP_GPU_PRIORITY_HIGH, .cap_sys_nice = 1};
    CHECK(bp_priority_create(&ops, VK_NULL_HANDLE, &original, NULL, &device, &out) ==
          VK_ERROR_OUT_OF_DEVICE_MEMORY);
    CHECK(!out.attempted && !strcmp(out.reason, "queue-priority-unsupported") && mock.calls == 1);
    // Existing core feature structures are preserved without introducing a
    // duplicate extension feature structure.
    VkPhysicalDeviceVulkan14Features core = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_4_FEATURES,
        .globalPriorityQuery = VK_TRUE};
    original.pNext = &core;
    for (int on = 0; on < 2; on++) {
        core.globalPriorityQuery = on;
        memset(&mock, 0, sizeof(mock));
        mock.extension = 1;
        mock.strict = 1;
        mock.supported = 1;
        mock.original = &original;
        mock.wanted = VK_QUEUE_GLOBAL_PRIORITY_HIGH_KHR;
        out = (bp_gpu_priority_result){.requested = BP_GPU_PRIORITY_HIGH, .cap_sys_nice = 1};
        CHECK(bp_priority_create(&ops, VK_NULL_HANDLE, &original, NULL, &device, &out) ==
              VK_SUCCESS);
        CHECK(out.granted == (on ? BP_GPU_PRIORITY_HIGH : BP_GPU_PRIORITY_DEFAULT));
        CHECK(!mock.bad && core.pNext == NULL && core.globalPriorityQuery == (VkBool32)on);
    }
    // No active scope means no interception, including an absent loader proc.
    CHECK(bp_vulkan_priority_proc("vkCreateDevice", (PFN_vkVoidFunction)mock_create) ==
          (PFN_vkVoidFunction)mock_create);
    CHECK(bp_vulkan_priority_proc("vkCreateDevice", NULL) == NULL);
    return 0;
}
