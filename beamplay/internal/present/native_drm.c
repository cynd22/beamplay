// Optional sequence diagnostics and calling-thread priority.
#include "native_private.h"

// Read-only sequence diagnostics own their fd independently of SDL/Vulkan.
// No master/authentication, modesets, queue events, or render submission.
struct bp_drm_probe {
    int fd;
    uint32_t connector, crtc;
    drmModeModeInfo mode;
    char reason[192];
};
static int drm_mapping(bp_drm_probe *p) {
    drmModeConnector *c = drmModeGetConnectorCurrent(p->fd, p->connector);
    if (!c) {
        snprintf(p->reason, sizeof(p->reason), "connector %u query failed", p->connector);
        return 0;
    }
    int ok = c->connection == DRM_MODE_CONNECTED;
    drmModeEncoder *e = c->encoder_id ? drmModeGetEncoder(p->fd, c->encoder_id) : NULL;
    uint32_t actual = e ? e->crtc_id : 0;
    ok = ok && e && actual == p->crtc;
    if (e)
        drmModeFreeEncoder(e);
    drmModeFreeConnector(c);
    if (!ok) {
        snprintf(p->reason, sizeof(p->reason),
                 "connector %u disconnected/encoder CRTC changed: expected=%u actual=%u",
                 p->connector, p->crtc, actual);
        return 0;
    }
    drmModeCrtc *crtc = drmModeGetCrtc(p->fd, p->crtc);
    ok = crtc && crtc->mode_valid && memcmp(&crtc->mode, &p->mode, sizeof(p->mode)) == 0;
    if (crtc)
        drmModeFreeCrtc(crtc);
    if (!ok) {
        snprintf(p->reason, sizeof(p->reason), "CRTC %u inactive/mode changed", p->crtc);
        return 0;
    }
    // Refuse cloned outputs: a CRTC counter cannot identify a unique connector.
    drmModeRes *res = drmModeGetResources(p->fd);
    int attached = 0;
    if (!res)
        ok = 0;
    if (res) {
        for (int i = 0; i < res->count_connectors; i++) {
            drmModeConnector *other = drmModeGetConnectorCurrent(p->fd, res->connectors[i]);
            if (!other) {
                ok = 0;
                continue;
            }
            drmModeEncoder *encoder =
                other->encoder_id ? drmModeGetEncoder(p->fd, other->encoder_id) : NULL;
            if (other->connection == DRM_MODE_CONNECTED && encoder && encoder->crtc_id == p->crtc)
                attached++;
            if (encoder)
                drmModeFreeEncoder(encoder);
            drmModeFreeConnector(other);
        }
        drmModeFreeResources(res);
    }
    if (!ok || attached != 1) {
        snprintf(p->reason, sizeof(p->reason),
                 "CRTC %u connector audit failed: attached=%d expected=1", p->crtc, attached);
        return 0;
    }
    drmModeObjectProperties *props =
        drmModeObjectGetProperties(p->fd, p->crtc, DRM_MODE_OBJECT_CRTC);
    int vrr_known = 0;
    uint64_t vrr = 0;
    if (props) {
        for (uint32_t i = 0; i < props->count_props; i++) {
            drmModePropertyRes *prop = drmModeGetProperty(p->fd, props->props[i]);
            if (prop) {
                if (!strcmp(prop->name, "VRR_ENABLED")) {
                    vrr_known = 1;
                    vrr = props->prop_values[i];
                }
                drmModeFreeProperty(prop);
            }
        }
        drmModeFreeObjectProperties(props);
    }
    if (!vrr_known || vrr) {
        snprintf(p->reason, sizeof(p->reason), "CRTC %u VRR_ENABLED known=%d value=%llu", p->crtc,
                 vrr_known, (unsigned long long)vrr);
        return 0;
    }
    p->reason[0] = 0;
    return 1;
}
bp_drm_probe *bp_display_drm_open(bp_display *d) {
    if (d->kms) {
        SDL_strlcpy(d->drm_reason,
                    "direct display: every present already carries the kernel flip sequence",
                    sizeof(d->drm_reason));
        return NULL;
    }
    SDL_strlcpy(d->drm_reason, "DRM physical-device extension unavailable", sizeof(d->drm_reason));
    uint32_t ext_count = 0;
    if (vkEnumerateDeviceExtensionProperties(d->vk->phys_device, NULL, &ext_count, NULL) !=
        VK_SUCCESS)
        return NULL;
    VkExtensionProperties *extensions = calloc(ext_count, sizeof(*extensions));
    if (!extensions)
        return NULL;
    int supported = 0;
    if (vkEnumerateDeviceExtensionProperties(d->vk->phys_device, NULL, &ext_count, extensions) ==
        VK_SUCCESS)
        for (uint32_t i = 0; i < ext_count; i++)
            if (!strcmp(extensions[i].extensionName, VK_EXT_PHYSICAL_DEVICE_DRM_EXTENSION_NAME))
                supported = 1;
    free(extensions);
    if (!supported)
        return NULL;
    VkPhysicalDeviceDrmPropertiesEXT drm = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_DRM_PROPERTIES_EXT};
    VkPhysicalDeviceProperties2 props = {.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PROPERTIES_2,
                                         .pNext = &drm};
    vkGetPhysicalDeviceProperties2(d->vk->phys_device, &props);
    SDL_strlcpy(d->drm_reason, "DRM exact primary node unavailable or unreadable",
                sizeof(d->drm_reason));
    if (!drm.hasPrimary)
        return NULL;
    int fd = -1;
    for (int i = 0; i < 64; i++) {
        char path[64];
        snprintf(path, sizeof(path), "/dev/dri/card%d", i);
        int candidate = open(path, O_RDONLY | O_CLOEXEC | O_NONBLOCK);
        if (candidate < 0)
            continue;
        struct stat st;
        if (fstat(candidate, &st) == 0 && S_ISCHR(st.st_mode) &&
            major(st.st_rdev) == drm.primaryMajor && minor(st.st_rdev) == drm.primaryMinor) {
            fd = candidate;
            break;
        }
        close(candidate);
    }
    if (fd < 0)
        return NULL;
    SDL_strlcpy(d->drm_reason, "DRM monotonic timestamp capability unavailable",
                sizeof(d->drm_reason));
    uint64_t monotonic = 0;
    if (drmGetCap(fd, DRM_CAP_TIMESTAMP_MONOTONIC, &monotonic) || monotonic != 1) {
        close(fd);
        return NULL;
    }
    bp_drm_probe *p = calloc(1, sizeof(*p));
    if (!p) {
        close(fd);
        return NULL;
    }
    p->fd = fd;
    SDL_strlcpy(d->drm_reason, "DRM connector/CRTC/mode/clone/VRR qualification failed",
                sizeof(d->drm_reason));
    drmModeRes *res = drmModeGetResources(fd);
    int found = 0;
    if (res) {
        for (int i = 0; i < res->count_connectors; i++) {
            drmModeConnector *c = drmModeGetConnectorCurrent(fd, res->connectors[i]);
            if (!c)
                continue;
            const char *type = drmModeGetConnectorTypeName(c->connector_type);
            char name[256];
            snprintf(name, sizeof(name), "%s-%u", type ? type : "?", c->connector_type_id);
            if (!strcmp(name, d->output_name) && c->connection == DRM_MODE_CONNECTED) {
                found++;
                p->connector = c->connector_id;
                drmModeEncoder *e = c->encoder_id ? drmModeGetEncoder(fd, c->encoder_id) : NULL;
                if (e) {
                    p->crtc = e->crtc_id;
                    drmModeFreeEncoder(e);
                }
            }
            drmModeFreeConnector(c);
        }
        drmModeFreeResources(res);
    }
    drmModeCrtc *crtc = p->crtc ? drmModeGetCrtc(fd, p->crtc) : NULL;
    const SDL_DisplayMode *mode = SDL_GetCurrentDisplayMode(d->target_output);
    int ok = found == 1 && crtc && crtc->mode_valid && mode && d->output_width > 0 &&
             d->output_height > 0 && crtc->mode.hdisplay == d->output_width &&
             crtc->mode.vdisplay == d->output_height &&
             !(crtc->mode.flags & (DRM_MODE_FLAG_INTERLACE | DRM_MODE_FLAG_DBLSCAN));
    snprintf(
        d->drm_reason, sizeof(d->drm_reason),
        "DRM mode qualification: matches=%d crtc=%u valid=%d drm=%ux%u SDL=%dx%d density=%.6g estimate=%dx%d wl=%dx%d flags=0x%x",
        found, p->crtc, crtc ? crtc->mode_valid : 0, crtc ? crtc->mode.hdisplay : 0,
        crtc ? crtc->mode.vdisplay : 0, mode ? mode->w : 0, mode ? mode->h : 0,
        mode ? mode->pixel_density : 0,
        mode ? physical_mode_pixels(mode->w, mode->pixel_density) : 0,
        mode ? physical_mode_pixels(mode->h, mode->pixel_density) : 0, d->output_width,
        d->output_height, crtc ? crtc->mode.flags : 0);
    if (crtc) {
        p->mode = crtc->mode;
        drmModeFreeCrtc(crtc);
    }
    if (!ok) {
        close(fd);
        free(p);
        return NULL;
    }
    if (!drm_mapping(p)) {
        SDL_strlcpy(d->drm_reason, p->reason, sizeof(d->drm_reason));
        close(fd);
        free(p);
        return NULL;
    }
    SDL_strlcpy(d->drm_reason, "DRM observed counter diagnostics active", sizeof(d->drm_reason));
    return p;
}
int bp_drm_check(bp_drm_probe *p) {
    return drm_mapping(p);
}
int bp_drm_sample(bp_drm_probe *p, uint64_t *sequence, int64_t *ns) {
    struct drm_crtc_get_sequence seq = {.crtc_id = p->crtc};
    if (drmIoctl(p->fd, DRM_IOCTL_CRTC_GET_SEQUENCE, &seq) || !seq.active || !seq.sequence ||
        seq.sequence_ns <= 0) {
        snprintf(p->reason, sizeof(p->reason),
                 "CRTC %u GET_SEQUENCE failed/inactive/invalid timestamp", p->crtc);
        return 0;
    }
    *sequence = seq.sequence;
    *ns = seq.sequence_ns;
    return 1;
}
void bp_drm_close(bp_drm_probe *p) {
    if (p) {
        close(p->fd);
        free(p);
    }
}

const char *bp_display_drm_reason(bp_display *d) {
    return d->drm_reason;
}

const char *bp_drm_reason(bp_drm_probe *p) {
    return p->reason;
}

// Thread priority through SDL (rtkit on desktop Linux, no privileges needed).
// level: 0 normal, 1 high, 2 time-critical (real-time SCHED_RR via rtkit).
// Writes "policy=... priority=... nice=..." describing the result into out.
#include <sched.h>
#ifndef SCHED_RESET_ON_FORK
#define SCHED_RESET_ON_FORK 0x40000000
#endif
#include <sys/resource.h>
#include <errno.h>
int bp_thread_priority(int level, char *out, int n) {
    SDL_SetHint(SDL_HINT_THREAD_FORCE_REALTIME_TIME_CRITICAL, "1");
    SDL_ThreadPriority p = level >= 2   ? SDL_THREAD_PRIORITY_TIME_CRITICAL
                           : level == 1 ? SDL_THREAD_PRIORITY_HIGH
                                        : SDL_THREAD_PRIORITY_NORMAL;
    bool ok = SDL_SetCurrentThreadPriority(p);
    int pol = sched_getscheduler(0) & ~SCHED_RESET_ON_FORK;
    struct sched_param sp = {0};
    sched_getparam(0, &sp);
    errno = 0;
    int nice = getpriority(PRIO_PROCESS, 0);
    snprintf(out, n, "policy=%s priority=%d nice=%d%s%s",
             pol == SCHED_RR      ? "rr"
             : pol == SCHED_FIFO  ? "fifo"
             : pol == SCHED_OTHER ? "other"
                                  : "?",
             sp.sched_priority, nice, ok ? "" : " err=", ok ? "" : SDL_GetError());
    return ok;
}

bp_gpu_priority_result bp_display_priority(bp_display *d) {
    return d->priority;
}
