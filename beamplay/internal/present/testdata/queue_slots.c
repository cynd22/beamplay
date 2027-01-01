// The real queue registry through many device lifetimes, without a GPU.
// Cases are named by argv[1].
#include <assert.h>
#include <stdio.h>
#include <string.h>
#include "../native_private.h"
static void fake_proc(void) {
}
#define vkGetDeviceProcAddr(device, name) ((PFN_vkVoidFunction)fake_proc)
#include "../native_queues.h"

#define DEVICE(n) ((VkDevice)(uintptr_t)(0x1000 + (n)))
#define QUEUE(n) ((VkQueue)(uintptr_t)(0x9000 + (n)))

static int active_for(VkQueue queue) {
    int n = 0;
    for (int i = 0; i < BP_QUEUE_SLOTS; i++)
        n += atomic_load(&native_queues[i].active) && native_queues[i].queue == queue;
    return n;
}
// One device lifetime: register twice (libplacebo asks again), use, retire.
static void lifetime(VkDevice device, VkQueue queue) {
    assert(register_queue(device, queue) && register_queue(device, queue));
    assert(active_for(queue) == 1);
    struct bp_queue_entry *q = queue_entry(queue);
    assert(q && q->device == device && q->submit && q->present);
    retire_queues(device);
    assert(!queue_entry(queue));
}
int main(int argc, char **argv) {
    const char *name = argv[1];
    if (!strcmp(name, "lifetimes")) {
        for (int i = 0; i < 10 * BP_QUEUE_SLOTS; i++)
            lifetime(DEVICE(i), QUEUE(i));
    } else if (!strcmp(name, "recycled")) { // the driver hands out the same handle again
        for (int i = 0; i < 10 * BP_QUEUE_SLOTS; i++)
            lifetime(DEVICE(i), QUEUE(0));
    } else if (!strcmp(name,
                       "hole")) { // a free slot before the one in use is no reason to add it twice
        assert(register_queue(DEVICE(1), QUEUE(1)) && register_queue(DEVICE(2), QUEUE(2)));
        retire_queues(DEVICE(1));
        assert(register_queue(DEVICE(2), QUEUE(2)) && active_for(QUEUE(2)) == 1);
    } else if (!strcmp(name, "full")) { // refused aloud, and nobody else is pushed out
        for (int i = 0; i < BP_QUEUE_SLOTS; i++)
            assert(register_queue(DEVICE(1), QUEUE(i)));
        assert(!register_queue(DEVICE(2), QUEUE(BP_QUEUE_SLOTS)));
        for (int i = 0; i < BP_QUEUE_SLOTS; i++)
            assert(queue_entry(QUEUE(i)) && queue_entry(QUEUE(i))->device == DEVICE(1));
        retire_queues(DEVICE(1));
        assert(register_queue(DEVICE(2), QUEUE(BP_QUEUE_SLOTS)));
    } else {
        return 2;
    }
    return 0;
}
