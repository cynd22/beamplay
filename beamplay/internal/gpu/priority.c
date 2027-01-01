#include "priority_internal.h"
#include <linux/capability.h>
#include <sys/syscall.h>
#include <unistd.h>
#include <stdlib.h>
#include <stdio.h>
#include <string.h>

int bp_gpu_has_sys_nice(void) {
    struct __user_cap_header_struct header = {.version = _LINUX_CAPABILITY_VERSION_3};
    struct __user_cap_data_struct data[2] = {{0}};
    return syscall(SYS_capget, &header, data) == 0 &&
           (data[CAP_SYS_NICE / 32].effective & (1u << (CAP_SYS_NICE % 32))) != 0;
}
static int has_extension(const VkExtensionProperties *ext, uint32_t n, const char *name) {
    for (uint32_t i = 0; i < n; i++)
        if (!strcmp(ext[i].extensionName, name))
            return 1;
    return 0;
}
static const char *priority_name(int priority) {
    switch (priority) {
    case BP_GPU_PRIORITY_HIGH:
        return "high";
    case BP_GPU_PRIORITY_REALTIME:
        return "realtime";
    default:
        return "default";
    }
}

VkResult bp_priority_create(const bp_priority_ops *ops, VkPhysicalDevice physical,
                            const VkDeviceCreateInfo *info, const VkAllocationCallbacks *alloc,
                            VkDevice *device, bp_gpu_priority_result *out) {
    // Never mutate the caller's feature, extension or queue chains. In
    // particular the fallback receives the original request byte for byte.
    uint32_t ne = 0, nf = 0;
    VkExtensionProperties *ext = NULL;
    VkQueueFamilyProperties2 *families = NULL;
    VkQueueFamilyGlobalPriorityPropertiesKHR *supported = NULL;
    VkDeviceQueueCreateInfo *queues = NULL;
    VkDeviceQueueGlobalPriorityCreateInfoKHR *priorities = NULL;
    const char **extensions = NULL;
    out->granted = BP_GPU_PRIORITY_DEFAULT;
    out->reason = "priority-extension-unavailable";
    out->result = VK_ERROR_EXTENSION_NOT_PRESENT;
    if (ops->extensions(physical, NULL, &ne, NULL) != VK_SUCCESS)
        goto fallback;
    ext = calloc(ne, sizeof(*ext));
    if (!ext || ops->extensions(physical, NULL, &ne, ext) != VK_SUCCESS)
        goto fallback;
    int khr = has_extension(ext, ne, VK_KHR_GLOBAL_PRIORITY_EXTENSION_NAME);
    if (!khr && !has_extension(ext, ne, VK_EXT_GLOBAL_PRIORITY_EXTENSION_NAME))
        goto fallback;
    int query = khr || has_extension(ext, ne, VK_EXT_GLOBAL_PRIORITY_QUERY_EXTENSION_NAME);
    VkPhysicalDeviceGlobalPriorityQueryFeaturesKHR strict = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_GLOBAL_PRIORITY_QUERY_FEATURES_KHR};
    VkPhysicalDeviceFeatures2 features = {.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_FEATURES_2,
                                          .pNext = &strict};
    if (query)
        ops->features(physical, &features);
    // No VkQueue query returns a granted priority. Enabling this feature makes
    // success a strict guarantee; without it drivers may silently downgrade.
    out->strict = strict.globalPriorityQuery;
    int add_feature = out->strict;
    for (const VkBaseInStructure *p = info->pNext; p; p = p->pNext) {
        if (p->sType == VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_4_FEATURES) {
            out->strict = ((const VkPhysicalDeviceVulkan14Features *)p)->globalPriorityQuery;
            add_feature = 0;
        }
        if (p->sType == VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_GLOBAL_PRIORITY_QUERY_FEATURES_KHR) {
            out->strict =
                ((const VkPhysicalDeviceGlobalPriorityQueryFeaturesKHR *)p)->globalPriorityQuery;
            add_feature = 0;
        }
    }
    ops->families(physical, &nf, NULL);
    families = calloc(nf, sizeof(*families));
    supported = calloc(nf, sizeof(*supported));
    queues = calloc(info->queueCreateInfoCount, sizeof(*queues));
    priorities = calloc(info->queueCreateInfoCount, sizeof(*priorities));
    extensions = calloc(info->enabledExtensionCount + 2, sizeof(*extensions));
    if (!families || !supported || !queues || !priorities || !extensions) {
        out->reason = "priority-allocation-failed";
        out->result = VK_ERROR_OUT_OF_HOST_MEMORY;
        goto fallback;
    }
    for (uint32_t i = 0; i < nf; i++) {
        supported[i].sType = VK_STRUCTURE_TYPE_QUEUE_FAMILY_GLOBAL_PRIORITY_PROPERTIES_KHR;
        families[i].sType = VK_STRUCTURE_TYPE_QUEUE_FAMILY_PROPERTIES_2;
        families[i].pNext = query ? &supported[i] : NULL;
    }
    ops->families(physical, &nf, families);
    VkQueueGlobalPriorityKHR wanted = out->requested == BP_GPU_PRIORITY_REALTIME
                                          ? VK_QUEUE_GLOBAL_PRIORITY_REALTIME_KHR
                                          : VK_QUEUE_GLOBAL_PRIORITY_HIGH_KHR;
    int render_queues = 0;
    for (uint32_t i = 0; i < info->queueCreateInfoCount; i++) {
        queues[i] = info->pQueueCreateInfos[i];
        uint32_t f = queues[i].queueFamilyIndex;
        if (f >= nf) {
            out->reason = "invalid-queue-family";
            goto fallback;
        }
        // Decoder-only and transfer-only queues keep their existing priority.
        if (!(families[f].queueFamilyProperties.queueFlags &
              (VK_QUEUE_GRAPHICS_BIT | VK_QUEUE_COMPUTE_BIT)))
            continue;
        render_queues++;
        if (query) {
            int found = 0;
            for (uint32_t j = 0; j < supported[f].priorityCount; j++)
                found |= supported[f].priorities[j] == wanted;
            if (!found) {
                out->reason = "queue-priority-unsupported";
                out->result = VK_ERROR_INITIALIZATION_FAILED;
                goto fallback;
            }
        }
        for (const VkBaseInStructure *p = queues[i].pNext; p; p = p->pNext)
            if (p->sType == VK_STRUCTURE_TYPE_DEVICE_QUEUE_GLOBAL_PRIORITY_CREATE_INFO_KHR) {
                out->reason = "queue-priority-already-specified";
                goto fallback;
            }
        priorities[i] = (VkDeviceQueueGlobalPriorityCreateInfoKHR){
            .sType = VK_STRUCTURE_TYPE_DEVICE_QUEUE_GLOBAL_PRIORITY_CREATE_INFO_KHR,
            .pNext = queues[i].pNext,
            .globalPriority = wanted};
        queues[i].pNext = &priorities[i];
    }
    if (!render_queues) {
        out->reason = "no-render-queue";
        goto fallback;
    }
    uint32_t count = info->enabledExtensionCount;
    for (uint32_t i = 0; i < count; i++)
        extensions[i] = info->ppEnabledExtensionNames[i];
    const char *extra[] = {khr ? VK_KHR_GLOBAL_PRIORITY_EXTENSION_NAME
                               : VK_EXT_GLOBAL_PRIORITY_EXTENSION_NAME,
                           !khr && query ? VK_EXT_GLOBAL_PRIORITY_QUERY_EXTENSION_NAME : NULL};
    for (int i = 0; i < 2; i++) {
        if (!extra[i])
            continue;
        int found = 0;
        for (uint32_t j = 0; j < count; j++)
            found |= !strcmp(extensions[j], extra[i]);
        if (!found)
            extensions[count++] = extra[i];
    }
    VkDeviceCreateInfo request = *info;
    request.pQueueCreateInfos = queues;
    request.enabledExtensionCount = count;
    request.ppEnabledExtensionNames = extensions;
    if (add_feature) {
        strict.pNext = (void *)info->pNext;
        request.pNext = &strict;
    }
    out->attempted = 1;
    out->result = ops->create(physical, &request, alloc, device);
    if (out->result == VK_SUCCESS && out->cap_sys_nice && out->strict) {
        out->granted = out->requested;
        out->reason = "accepted-strict";
        goto done;
    }
    if (out->result == VK_SUCCESS) {
        // A successful legacy request can hide a downgrade. Be conservative:
        // discard it and recreate at the known default, rather than claiming
        // an effective priority that Vulkan cannot read back.
        ops->destroy(*device, alloc);
        *device = VK_NULL_HANDLE;
        out->reason = !out->cap_sys_nice ? "CAP_SYS_NICE-missing-unverified-success"
                                         : "strict-priority-unavailable";
    } else {
        out->reason = out->result == VK_ERROR_NOT_PERMITTED_KHR ? "priority-not-permitted"
                                                                : "priority-device-create-failed";
    }
fallback:;
    VkResult result = ops->create(physical, info, alloc, device);
    free(ext);
    free(families);
    free(supported);
    free(queues);
    free(priorities);
    free(extensions);
    return result;
done:
    free(ext);
    free(families);
    free(supported);
    free(queues);
    free(priorities);
    free(extensions);
    return VK_SUCCESS;
}

// libplacebo creates the device synchronously on this thread. Nested creation
// restores the previous scope; independent threads never share request state.
static _Thread_local bp_gpu_priority_result *creating;
static _Thread_local PFN_vkCreateDevice create_device;
static VKAPI_ATTR VkResult VKAPI_CALL priority_create_device(VkPhysicalDevice physical,
                                                             const VkDeviceCreateInfo *info,
                                                             const VkAllocationCallbacks *alloc,
                                                             VkDevice *device) {
    const bp_priority_ops ops = {.create = create_device,
                                 .destroy = vkDestroyDevice,
                                 .extensions = vkEnumerateDeviceExtensionProperties,
                                 .features = vkGetPhysicalDeviceFeatures2,
                                 .families = vkGetPhysicalDeviceQueueFamilyProperties2};
    return bp_priority_create(&ops, physical, info, alloc, device, creating);
}
PFN_vkVoidFunction bp_vulkan_priority_proc(const char *name, PFN_vkVoidFunction original) {
    if (creating && original && !strcmp(name, "vkCreateDevice")) {
        create_device = (PFN_vkCreateDevice)original;
        return (PFN_vkVoidFunction)priority_create_device;
    }
    return original;
}
static VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL priority_instance_proc(VkInstance instance,
                                                                       const char *name) {
    return bp_vulkan_priority_proc(name, vkGetInstanceProcAddr(instance, name));
}
pl_vulkan bp_vulkan_create_priority(pl_log log, const struct pl_vulkan_params *params, int priority,
                                    bp_gpu_priority_result *out) {
    if (priority == BP_GPU_PRIORITY_DEFAULT)
        return pl_vulkan_create(log, params);
    *out = (bp_gpu_priority_result){.requested = priority,
                                    .cap_sys_nice = bp_gpu_has_sys_nice(),
                                    .reason = "device-creation-not-reached"};
    bp_gpu_priority_result *previous = creating;
    PFN_vkCreateDevice previous_create = create_device;
    creating = out;
    struct pl_vulkan_params request = *params;
    if (!request.get_proc_addr)
        request.get_proc_addr = priority_instance_proc;
    // Let libplacebo merge/filter the strict feature into its versioned
    // feature chain. Adding it only at vkCreateDevice would conflict with
    // its Vulkan 1.4 structure (which otherwise leaves this bit disabled).
    VkPhysicalDeviceGlobalPriorityQueryFeaturesKHR strict = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_GLOBAL_PRIORITY_QUERY_FEATURES_KHR,
        .globalPriorityQuery = VK_TRUE};
    VkPhysicalDeviceFeatures2 features =
        params->features
            ? *params->features
            : (VkPhysicalDeviceFeatures2){.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_FEATURES_2};
    strict.pNext = features.pNext;
    features.pNext = &strict;
    request.features = &features;
    // Advertise these to libplacebo too, so its feature normalizer can use
    // the extension form on Vulkan < 1.4, and its exported enabled-extension
    // list continues to describe the device correctly.
    const char **optional = calloc(params->num_opt_extensions + 3, sizeof(*optional));
    pl_vulkan vk;
    if (optional) {
        for (int i = 0; i < params->num_opt_extensions; i++)
            optional[i] = params->opt_extensions[i];
        optional[params->num_opt_extensions] = VK_KHR_GLOBAL_PRIORITY_EXTENSION_NAME;
        optional[params->num_opt_extensions + 1] = VK_EXT_GLOBAL_PRIORITY_EXTENSION_NAME;
        optional[params->num_opt_extensions + 2] = VK_EXT_GLOBAL_PRIORITY_QUERY_EXTENSION_NAME;
        request.opt_extensions = optional;
        request.num_opt_extensions += 3;
        vk = pl_vulkan_create(log, &request);
        free(optional);
    } else {
        creating = NULL;
        out->reason = "priority-allocation-failed";
        out->result = VK_ERROR_OUT_OF_HOST_MEMORY;
        vk = pl_vulkan_create(log, params);
    }
    creating = previous;
    create_device = previous_create;
    fprintf(
        stderr,
        "event=gpu_priority requested=%s granted=%s strict=%d cap_sys_nice=%d attempted=%d vk_result=%d device=%s reason=%s need=%s\n",
        priority_name(priority), priority_name(out->granted), out->strict, out->cap_sys_nice,
        out->attempted, out->result, vk ? "ready" : "failed", out->reason,
        out->granted == priority ? "none" : "CAP_SYS_NICE-and-driver-strict-priority-support");
    return vk;
}

int bp_vulkan_priority_families(pl_vulkan vk, bp_gpu_priority_family *out, int capacity,
                                int *strict_supported) {
    uint32_t ne = 0;
    *strict_supported = 0;
    if (vkEnumerateDeviceExtensionProperties(vk->phys_device, NULL, &ne, NULL) != VK_SUCCESS)
        return -1;
    VkExtensionProperties *ext = calloc(ne, sizeof(*ext));
    if (!ext ||
        vkEnumerateDeviceExtensionProperties(vk->phys_device, NULL, &ne, ext) != VK_SUCCESS) {
        free(ext);
        return -1;
    }
    int query = has_extension(ext, ne, VK_KHR_GLOBAL_PRIORITY_EXTENSION_NAME) ||
                has_extension(ext, ne, VK_EXT_GLOBAL_PRIORITY_QUERY_EXTENSION_NAME);
    free(ext);
    if (query) {
        VkPhysicalDeviceGlobalPriorityQueryFeaturesKHR strict = {
            .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_GLOBAL_PRIORITY_QUERY_FEATURES_KHR};
        VkPhysicalDeviceFeatures2 features = {.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_FEATURES_2,
                                              .pNext = &strict};
        vkGetPhysicalDeviceFeatures2(vk->phys_device, &features);
        *strict_supported = strict.globalPriorityQuery;
    }
    uint32_t n = 0;
    vkGetPhysicalDeviceQueueFamilyProperties2(vk->phys_device, &n, NULL);
    if (!out || capacity <= 0)
        return (int)n;
    VkQueueFamilyProperties2 *families = calloc(n, sizeof(*families));
    VkQueueFamilyGlobalPriorityPropertiesKHR *priorities = calloc(n, sizeof(*priorities));
    if (!families || !priorities) {
        free(families);
        free(priorities);
        return -1;
    }
    for (uint32_t i = 0; i < n; i++) {
        priorities[i].sType = VK_STRUCTURE_TYPE_QUEUE_FAMILY_GLOBAL_PRIORITY_PROPERTIES_KHR;
        families[i].sType = VK_STRUCTURE_TYPE_QUEUE_FAMILY_PROPERTIES_2;
        families[i].pNext = query ? &priorities[i] : NULL;
    }
    vkGetPhysicalDeviceQueueFamilyProperties2(vk->phys_device, &n, families);
    for (uint32_t i = 0; i < n && i < (uint32_t)capacity; i++) {
        out[i] = (bp_gpu_priority_family){.flags = families[i].queueFamilyProperties.queueFlags,
                                          .queues = families[i].queueFamilyProperties.queueCount,
                                          .count = priorities[i].priorityCount};
        memcpy(out[i].priorities, priorities[i].priorities, sizeof(out[i].priorities));
    }
    free(families);
    free(priorities);
    return (int)n;
}
