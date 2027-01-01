// The queues handed to libplacebo, so that its submits and presents can be
// timed. Included by native.c, and by testdata/queue_slots.c without a GPU.
//
// A slot belongs to one queue until its device is gone, then it is free again.
// Lookups take no lock: the render thread does one for every submit. That is
// safe because a caller only looks for a queue of a device it is still using,
// and Vulkan forbids destroying a device in use. So the slot it wants is never
// retired or refilled under it. While it scans past other slots they may be
// refilled, which is why the queue handle it compares is atomic.
#define BP_QUEUE_SLOTS 64

static struct bp_queue_entry native_queues[BP_QUEUE_SLOTS];
static pthread_mutex_t native_queues_lock = PTHREAD_MUTEX_INITIALIZER;
static _Thread_local struct bp_queue_entry *fixture_queue;

static struct bp_queue_entry *queue_entry(VkQueue queue) {
    if (fixture_queue && fixture_queue->queue == queue)
        return fixture_queue;
    for (int i = 0; i < BP_QUEUE_SLOTS; i++)
        if (atomic_load_explicit(&native_queues[i].active, memory_order_acquire) &&
            native_queues[i].queue == queue)
            return &native_queues[i];
    return NULL;
}
// Every call that returns a queue must come through here: submitting to an
// unknown queue fails. Returns 0, and says so, when no slot is left.
static int register_queue(VkDevice device, VkQueue queue) {
    if (!queue)
        return 1;
    pthread_mutex_lock(&native_queues_lock);
    struct bp_queue_entry *hole = NULL;
    // Look through all of them first: the queue may already have a slot after
    // one that has since been freed.
    for (int i = 0; i < BP_QUEUE_SLOTS; i++) {
        struct bp_queue_entry *q = &native_queues[i];
        if (!atomic_load(&q->active)) {
            if (!hole)
                hole = q;
        } else if (q->queue == queue) {
            pthread_mutex_unlock(&native_queues_lock);
            return 1;
        }
    }
    if (hole) {
        hole->device = device;
        hole->queue = queue;
        hole->submit = (PFN_vkQueueSubmit)vkGetDeviceProcAddr(device, "vkQueueSubmit");
        hole->submit2 = (PFN_vkQueueSubmit2)vkGetDeviceProcAddr(device, "vkQueueSubmit2");
        hole->submit2khr = (PFN_vkQueueSubmit2KHR)vkGetDeviceProcAddr(device, "vkQueueSubmit2KHR");
        hole->present = (PFN_vkQueuePresentKHR)vkGetDeviceProcAddr(device, "vkQueuePresentKHR");
        atomic_store_explicit(&hole->active, true, memory_order_release);
    } else {
        fprintf(stderr, "event=display_queue_slots_full slots=%d\n", BP_QUEUE_SLOTS);
    }
    pthread_mutex_unlock(&native_queues_lock);
    return hole != NULL;
}
// Free a device's slots. Call it after the device is destroyed.
void retire_queues(VkDevice device) {
    pthread_mutex_lock(&native_queues_lock);
    for (int i = 0; i < BP_QUEUE_SLOTS; i++)
        if (atomic_load(&native_queues[i].active) && native_queues[i].device == device)
            atomic_store(&native_queues[i].active, false);
    pthread_mutex_unlock(&native_queues_lock);
}
