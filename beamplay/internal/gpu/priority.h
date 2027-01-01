#ifndef BEAMPLAY_GPU_PRIORITY_H
#define BEAMPLAY_GPU_PRIORITY_H
#include <libplacebo/vulkan.h>

enum { BP_GPU_PRIORITY_DEFAULT, BP_GPU_PRIORITY_HIGH, BP_GPU_PRIORITY_REALTIME };
typedef struct bp_gpu_priority_result {
    int requested, granted, attempted, strict, cap_sys_nice, result;
    const char *reason;
} bp_gpu_priority_result;

// Default is exactly pl_vulkan_create(log, params). The opt-in path changes
// only vkCreateDevice, through libplacebo's public function resolver. Callers
// supplying their own resolver must forward vkCreateDevice via priority_proc.
pl_vulkan bp_vulkan_create_priority(pl_log log, const struct pl_vulkan_params *params, int priority,
                                    bp_gpu_priority_result *out);
PFN_vkVoidFunction bp_vulkan_priority_proc(const char *name, PFN_vkVoidFunction original);
int bp_gpu_has_sys_nice(void);
typedef struct bp_gpu_priority_family {
    uint32_t flags, queues, count;
    VkQueueGlobalPriorityKHR priorities[VK_MAX_GLOBAL_PRIORITY_SIZE_KHR];
} bp_gpu_priority_family;
// Returns total families, with at most capacity entries written. Queries
// advertised support, not the actual priority of an existing VkQueue.
int bp_vulkan_priority_families(pl_vulkan vk, bp_gpu_priority_family *out, int capacity,
                                int *strict_supported);
#endif
