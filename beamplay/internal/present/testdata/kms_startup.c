// Drive the real startup path through the HDR format query, without a tty or GPU.
#include "../native_private.h"
#include <assert.h>

bp_display *kms_owner;
static const char *fault;
static int live[16], closed;
static int fake_open(const char *path, int flags) {
    int card;
    if (!strcmp(path, "/dev/tty"))
        return 100;
    if (sscanf(path, "/dev/dri/card%d", &card) != 1 || (card != 2 && card != 10))
        return -1;
    live[card]++;
    return card;
}
static int fake_close(int fd) {
    if (fd != 100)
        assert(--live[fd] == 0);
    return 0;
}
static int get_raw(int fd, struct termios *t) {
    return 0;
}
static int set_raw(int fd, int op, const struct termios *t) {
    return 0;
}
#define open fake_open
#define close fake_close
#define ioctl(...) 0
#define tcgetattr get_raw
#define tcsetattr set_raw
static uint32_t id = 1;
static drmModeRes resources = {.count_connectors = 1, .connectors = &id};
static drmModeConnector *fake_connector(int fd) {
    static drmModeConnector c = {.connector_type_id = 1, .connector_id = 1};
    c.connection =
        fd == 10 || !strcmp(fault, "duplicate") ? DRM_MODE_CONNECTED : DRM_MODE_DISCONNECTED;
    return &c;
}
#define drmDropMaster(fd) ((void)0)
#define drmModeGetResources(fd) (&resources)
#define drmModeGetConnectorCurrent(fd, id) fake_connector(fd)
#define drmModeGetConnectorTypeName(type) "DP"
#define drmModeFreeConnector(c) ((void)0)
#define drmModeFreeResources(r) ((void)0)
static struct pl_vk_inst_t inst;
#undef pl_log_create
#define pl_log_create(...) NULL
#define pl_vk_inst_create(...) (&inst)
static VkResult fake_get_display(VkPhysicalDevice device, int32_t fd, uint32_t conn,
                                 VkDisplayKHR *out) {
    *out = (VkDisplayKHR)1;
    return VK_SUCCESS;
}
#define vkGetInstanceProcAddr(...) fake_get_display
// Even a plausible first entry must never be used after a failed or partial query.
#define QUERY(name, n, value) (*(n) = 1, value, !strcmp(fault, name) ? failure : VK_SUCCESS)
static VkResult failure;
static VkResult fake_devices(uint32_t *n, VkPhysicalDevice *v) {
    v[0] = (VkPhysicalDevice)1;
    v[1] = (VkPhysicalDevice)2;
    *n = !strcmp(fault, "other-device") ? 2 : 1;
    return !strcmp(fault, "devices") ? failure : VK_SUCCESS;
}
// "other-device": the first device cannot list displays, the second has the monitor.
static VkResult fake_displays(VkPhysicalDevice device, uint32_t *n) {
    *n = 1;
    int silent = !strcmp(fault, "other-device") && device == (VkPhysicalDevice)1;
    return silent || !strcmp(fault, "displays") ? failure : VK_SUCCESS;
}
#define vkEnumeratePhysicalDevices(i, n, v) fake_devices(n, v)
#define vkGetPhysicalDeviceDisplayPropertiesKHR(d, n, v) fake_displays(d, n)
#define vkGetDisplayModePropertiesKHR(d, h, n, v)                                                  \
    QUERY("modes", n, (v)[0] = (VkDisplayModePropertiesKHR){.parameters.refreshRate = 60000})
#define vkGetPhysicalDeviceDisplayPlanePropertiesKHR(d, n, v)                                      \
    QUERY("planes", n, (v)[0] = (VkDisplayPlanePropertiesKHR){0})
#define vkGetDisplayPlaneSupportedDisplaysKHR(d, p, n, v)                                          \
    QUERY("supported", n, (v)[0] = (VkDisplayKHR)1)
#define vkCreateDisplayPlaneSurfaceKHR(...) VK_SUCCESS
static struct pl_vulkan_t gpu;
#define bp_vulkan_create_priority(...) (&gpu)
static VkResult fake_formats(uint32_t *count, VkSurfaceFormatKHR *values) {
    *count = 1;
    if (values)
        values[0].colorSpace = VK_COLOR_SPACE_HDR10_ST2084_EXT;
    return !strcmp(fault, values ? "formats" : "format-count") ? failure : VK_SUCCESS;
}
#define vkGetPhysicalDeviceSurfaceFormatsKHR(d, s, n, v) fake_formats(n, v)
#define pl_vulkan_create_swapchain(...) NULL
#include "../native_kms_lifetime.c"

void bp_display_close(bp_display *d) {
    kms_free(d);
    free(d);
    closed++;
}
int main(int argc, char **argv) {
    fault = argv[1];
    for (int i = 0; i < 2; i++) {
        failure = i ? VK_INCOMPLETE : VK_ERROR_INITIALIZATION_FAILED;
        assert(!bp_display_open_kms("DP-1", 60, 3, 100, 500, 0));
        assert(closed == i + 1 && !kms_owner && !live[2] && !live[10]);
        const char *error = SDL_GetError();
        fprintf(stderr, "%s\n", error);
        if (!strcmp(fault, "unique") || !strcmp(fault, "other-device")) {
            if (!strstr(error, "swapchain creation"))
                return 1;
        } else if (!strcmp(fault, "duplicate")) {
            if (!strstr(error, "duplicate"))
                return 1;
        } else if (!strstr(error, "cannot enumerate") ||
                   !strstr(error, !strcmp(fault, "format-count") ? "formats" : fault))
            return 1;
    }
    return 0;
}
