// Direct-display acquisition, pointer setup and terminal restoration.
#include "native_private.h"

struct bp_tty_ops {
    int (*open)(void);
    int (*getattr)(int, struct termios *);
    int (*setattr)(int, int, const struct termios *);
    int (*getmode)(int, struct vt_mode *);
    int (*setmode)(int, const struct vt_mode *);
    int (*close)(int);
};
static int tty_open_fd(void) {
    return open("/dev/tty", O_RDWR | O_NONBLOCK | O_CLOEXEC | O_NOCTTY);
}
static int tty_getmode(int fd, struct vt_mode *mode) {
    return ioctl(fd, VT_GETMODE, mode);
}
static int tty_setmode(int fd, const struct vt_mode *mode) {
    return ioctl(fd, VT_SETMODE, mode);
}
static const struct bp_tty_ops tty_ops = {tty_open_fd, tcgetattr,   tcsetattr,
                                          tty_getmode, tty_setmode, close};
// Normally restore in kms_free, after GPU teardown, just before releasing the
// VT hold. Go also calls this on exits that must retain live GPU owners.
static void kms_restore_input(bp_display *d, const struct bp_tty_ops *ops) {
    struct bp_kms *k = d->k;
    if (k->tty < 0 || !k->tty_raw)
        return;
    if (ops->setattr(k->tty, TCSAFLUSH, &k->saved) == 0)
        k->tty_raw = 0;
    else
        fprintf(stderr, "event=kms_keyboard restore_failed=true error=\"%s\"\n", strerror(errno));
}
// Acquiring a logind controller may change a console's keyboard or VT
// mode. Keep the existing terminal decoder and its Esc/back behaviour.
static int keep_pointer_tty(int tty, int keyboard, const struct vt_mode *hold,
                            const struct termios *raw) {
    int current;
    struct vt_mode vt;
    if (ioctl(tty, KDGKBMODE, &current) || ioctl(tty, VT_GETMODE, &vt))
        return 0;
    if (current != keyboard && ioctl(tty, KDSKBMODE, keyboard))
        return 0;
    if ((vt.mode != hold->mode || vt.relsig != hold->relsig || vt.acqsig != hold->acqsig) &&
        ioctl(tty, VT_SETMODE, hold))
        return 0;
    return tcsetattr(tty, TCSANOW, raw) == 0;
}
int bp_display_enable_pointer(bp_display *d) {
    int keyboard;
    struct vt_mode hold;
    struct termios raw;
    int tty = d->k->tty;
    if (ioctl(tty, KDGKBMODE, &keyboard) || ioctl(tty, VT_GETMODE, &hold) || tcgetattr(tty, &raw)) {
        fprintf(
            stderr,
            "event=kms_pointer unavailable: cannot inspect the active console keyboard; using terminal keys\n");
        return 1;
    }
    d->pointer = bp_pointer_open(d->output_width, d->output_height);
    if (keep_pointer_tty(tty, keyboard, &hold, &raw))
        return 1;
    bp_pointer_close(d->pointer);
    d->pointer = NULL;
    if (keep_pointer_tty(tty, keyboard, &hold, &raw)) {
        fprintf(
            stderr,
            "event=kms_pointer unavailable: the seat provider changed the terminal keyboard; using terminal keys\n");
        return 1;
    }
    SDL_SetError("cannot restore terminal keyboard and VT ownership after opening the mouse");
    return 0;
}
void bp_display_restore_input(bp_display *d) {
    if (d && d->kms) {
        bp_pointer_close(d->pointer);
        d->pointer = NULL;
        kms_restore_input(d, &tty_ops);
    }
}
static int kms_tty_open_with(bp_display *d, const struct bp_tty_ops *ops) {
    struct bp_kms *k = d->k;
    const char *step = "open /dev/tty";
    k->tty = ops->open();
    if (k->tty < 0)
        goto fail;
    step = "read terminal settings";
    if (ops->getattr(k->tty, &k->saved))
        goto fail;
    struct termios raw = k->saved;
    raw.c_lflag &= ~(tcflag_t)(ICANON | ECHO | ISIG | IEXTEN);
    raw.c_iflag &= ~(tcflag_t)(IXON | ICRNL | INLCR);
    raw.c_cc[VMIN] = 0;
    raw.c_cc[VTIME] = 0;
    k->tty_raw = 1; // restore saved input even if setting raw mode fails partway
    step = "set raw terminal input";
    if (ops->setattr(k->tty, TCSANOW, &raw))
        goto fail;
    // The kernel asks before switching (SIGUSR1) and receives no answer: Go
    // catches and ignores SIGUSR1/SIGUSR2. Process death releases the hold.
    step = "read VT mode";
    if (ops->getmode(k->tty, &k->saved_vt))
        goto fail;
    struct vt_mode hold = {.mode = VT_PROCESS, .relsig = SIGUSR1, .acqsig = SIGUSR2};
    step = "hold VT switching";
    if (ops->setmode(k->tty, &hold))
        goto fail;
    k->vt_held = 1;
    fprintf(stderr, "event=kms_keyboard ok=1 vt_switch_held=1\n");
    return 1;
fail:
    SDL_SetError("direct display requires raw keyboard input and a VT hold: cannot %s: %s", step,
                 strerror(errno));
    return 0; // open's failure cleanup restores partial setup
}
static void kms_tty_close_with(bp_display *d, const struct bp_tty_ops *ops) {
    struct bp_kms *k = d->k;
    if (k->tty < 0)
        return;
    kms_restore_input(d, ops);
    if (k->vt_held) {
        if (ops->setmode(k->tty, &k->saved_vt))
            fprintf(stderr, "event=kms_keyboard vt_release_failed=true error=\"%s\"\n",
                    strerror(errno));
        else
            fprintf(stderr, "event=kms_keyboard vt_switch_held=0\n");
        k->vt_held = 0;
    }
    ops->close(k->tty);
    k->tty = -1;
}

// --- open / close ------------------------------------------------------------
// The driver names displays by their EDID product name, not by connector,
// so "DP-1" is resolved through the kernel and handed to the driver as a
// connector id. Call only after the driver has enumerated its devices: it
// opens the card, becomes DRM master and releases it again, and the next
// open of a card with no master becomes the master itself. This fd must
// give that straight back, or the driver could never take the display.
static int kms_find_connector(const char *output, int *out_fd, uint32_t *connector) {
    int match = -1;
    for (int card = 0; card < 16; card++) {
        char path[32];
        snprintf(path, sizeof path, "/dev/dri/card%d", card);
        int fd = open(path, O_RDONLY | O_CLOEXEC);
        if (fd < 0)
            continue;
        drmDropMaster(fd); // fails harmlessly when this fd is not the master
        drmModeRes *res = drmModeGetResources(fd);
        int found = 0;
        for (int i = 0; res && i < res->count_connectors; i++) {
            drmModeConnector *c = drmModeGetConnectorCurrent(fd, res->connectors[i]);
            if (!c)
                continue;
            const char *type = drmModeGetConnectorTypeName(c->connector_type);
            char name[64];
            snprintf(name, sizeof name, "%s-%u", type ? type : "?", c->connector_type_id);
            if (!strcmp(name, output) && c->connection == DRM_MODE_CONNECTED) {
                found++;
                *connector = c->connector_id;
            }
            drmModeFreeConnector(c);
        }
        if (res)
            drmModeFreeResources(res);
        if (found > 1 || (found && match >= 0)) {
            if (match >= 0)
                close(match);
            close(fd);
            return -1;
        }
        if (found)
            match = fd;
        else
            close(fd);
    }
    *out_fd = match;
    return match >= 0;
}
// A truncated list (VK_INCOMPLETE) could hide the requested display or
// its best mode. Never choose from a partial result.
static int kms_inventory(VkResult result, const char *what) {
    if (result == VK_SUCCESS)
        return 1;
    SDL_SetError("cannot enumerate %s (Vulkan result %d)", what, (int)result);
    return 0;
}
static int kms_feature_enabled(const VkPhysicalDeviceFeatures2 *features, VkStructureType type) {
    for (const VkBaseInStructure *s = features ? features->pNext : NULL; s; s = s->pNext)
        if (s->sType == type)
            return ((const VkPhysicalDevicePresentWaitFeaturesKHR *)s)->presentWait == VK_TRUE;
    return 0;
}
bp_display *bp_display_open_kms(const char *output, double hz, int queue, double reference,
                                double peak, int gpu_priority) {
    (void)reference;
    if (kms_owner) {
        SDL_SetError("a direct display is already open in this process");
        return NULL;
    }
    bp_display *d = calloc(1, sizeof(*d));
    struct bp_kms *k = calloc(1, sizeof(*k));
    if (!d || !k) {
        free(d);
        free(k);
        SDL_SetError("out of memory");
        return NULL;
    }
    d->kms = 1;
    d->k = k;
    k->drm_fd = k->tty = -1;
    atomic_init(&k->sequence_failed, 0);
    d->nreq = queue;
    SDL_strlcpy(d->output_name, output, sizeof(d->output_name));
    atomic_init(&d->output_generation, 1);
    atomic_init(&d->clock_id, CLOCK_MONOTONIC);
    atomic_init(&d->overflow, 0);
    atomic_init(&d->closing, false);
    atomic_init(&d->pixel_size, 0);
    atomic_init(&d->geometry_started, false);
    atomic_init(&d->windowed, 0);
    pthread_mutexattr_t feedback_attr;
    pthread_mutexattr_init(&feedback_attr);
    pthread_mutexattr_settype(&feedback_attr, PTHREAD_MUTEX_RECURSIVE);
    pthread_mutex_init(&d->feedback_lock, &feedback_attr);
    pthread_mutexattr_destroy(&feedback_attr);
    pthread_condattr_t cond_attr;
    pthread_condattr_init(&cond_attr);
    pthread_condattr_setclock(&cond_attr, CLOCK_MONOTONIC);
    pthread_cond_init(&k->work, &cond_attr);
    pthread_cond_init(&k->slot, &cond_attr);
    pthread_cond_init(&k->idle, &cond_attr);
    pthread_condattr_destroy(&cond_attr);
    if (!kms_tty_open_with(d, &tty_ops))
        goto fail;
    kms_owner = d; // from here the Vulkan hooks capture this display's swapchain
    const char *required[] = {VK_KHR_SURFACE_EXTENSION_NAME, VK_KHR_DISPLAY_EXTENSION_NAME,
                              VK_EXT_DIRECT_MODE_DISPLAY_EXTENSION_NAME,
                              VK_EXT_ACQUIRE_DRM_DISPLAY_EXTENSION_NAME};
    const char *optional[] = {VK_EXT_SWAPCHAIN_COLOR_SPACE_EXTENSION_NAME,
                              VK_KHR_GET_SURFACE_CAPABILITIES_2_EXTENSION_NAME};
    d->log =
        pl_log_create(PL_API_VER, pl_log_params(.log_cb = display_log, .log_level = PL_LOG_WARN));
    d->instance = pl_vk_inst_create(
        d->log, pl_vk_inst_params(.get_proc_addr = native_instance_proc, .extensions = required,
                                  .num_extensions = 4, .opt_extensions = optional,
                                  .num_opt_extensions = 2));
    if (!d->instance) {
        SDL_SetError("Vulkan instance with VK_KHR_display and VK_EXT_acquire_drm_display failed");
        goto fail;
    }
    VkInstance instance = d->instance->instance;
    VkPhysicalDevice devices[8], physical = VK_NULL_HANDLE;
    uint32_t device_count = 8;
    if (!kms_inventory(vkEnumeratePhysicalDevices(instance, &device_count, devices),
                       "physical devices"))
        goto fail;
    int found = kms_find_connector(output, &k->drm_fd, &k->connector);
    if (found < 0) {
        SDL_SetError("duplicate connected output name \"%s\" on graphics cards", output);
        goto fail;
    }
    if (!found) {
        SDL_SetError("no connected output named \"%s\" on any graphics card", output);
        goto fail;
    }
    PFN_vkGetDrmDisplayEXT get_display =
        (PFN_vkGetDrmDisplayEXT)vkGetInstanceProcAddr(instance, "vkGetDrmDisplayEXT");
    VkDisplayKHR display = VK_NULL_HANDLE;
    VkDisplayModePropertiesKHR mode = {0};
    int owned = 0, have_mode = 0;
    VkResult unanswered = VK_SUCCESS;
    for (uint32_t i = 0; get_display && i < device_count && !have_mode; i++) {
        // The driver lists displays only when it can own them: nothing else may
        // be the DRM master, which inside a desktop session the compositor is.
        uint32_t listed = 0;
        // A device that cannot answer may not be the one with this monitor (a
        // software renderer, another vendor): ask the others before refusing.
        VkResult answer = vkGetPhysicalDeviceDisplayPropertiesKHR(devices[i], &listed, NULL);
        if (answer != VK_SUCCESS) {
            unanswered = answer;
            continue;
        }
        if (listed)
            owned = 1;
        if (!listed || get_display(devices[i], k->drm_fd, k->connector, &display) != VK_SUCCESS ||
            display == VK_NULL_HANDLE)
            continue;
        VkDisplayModePropertiesKHR modes[256];
        uint32_t mode_count = 256;
        if (!kms_inventory(vkGetDisplayModePropertiesKHR(devices[i], display, &mode_count, modes),
                           "display modes"))
            goto fail;
        // The largest mode; among those the requested refresh, else the fastest.
        int pick = -1;
        for (uint32_t m = 0; m < mode_count; m++) {
            VkExtent2D e = modes[m].parameters.visibleRegion;
            double rate = modes[m].parameters.refreshRate / 1000.0;
            if (pick < 0) {
                pick = (int)m;
                continue;
            }
            VkExtent2D best = modes[pick].parameters.visibleRegion;
            double best_rate = modes[pick].parameters.refreshRate / 1000.0;
            uint64_t area = (uint64_t)e.width * e.height,
                     best_area = (uint64_t)best.width * best.height;
            if (area > best_area ||
                (area == best_area &&
                 (hz > 0 ? fabs(rate - hz) < fabs(best_rate - hz) : rate > best_rate)))
                pick = (int)m;
        }
        if (pick < 0)
            continue;
        physical = devices[i];
        mode = modes[pick];
        have_mode = 1;
    }
    if (!have_mode && !kms_inventory(unanswered, "displays"))
        goto fail;
    if (!owned) {
        SDL_SetError(
            "the graphics driver cannot take \"%s\": another program (the desktop) owns the displays. Run from a text VT",
            output);
        goto fail;
    }
    if (!have_mode) {
        SDL_SetError("the graphics driver offers no mode for \"%s\"", output);
        goto fail;
    }
    d->output_width = (int)mode.parameters.visibleRegion.width;
    d->output_height = (int)mode.parameters.visibleRegion.height;
    d->nominal_hz = mode.parameters.refreshRate / 1000.0;
    if (!(d->nominal_hz > 0)) {
        SDL_SetError("direct display mode has no refresh rate");
        goto fail;
    }
    k->refresh_ns = (uint32_t)(1e9 / d->nominal_hz + 0.5);
    VkDisplayPlanePropertiesKHR planes[32];
    uint32_t plane_count = 32;
    int plane = -1;
    if (!kms_inventory(vkGetPhysicalDeviceDisplayPlanePropertiesKHR(physical, &plane_count, planes),
                       "display planes"))
        goto fail;
    for (uint32_t p = 0; p < plane_count && plane < 0; p++) {
        if (planes[p].currentDisplay && planes[p].currentDisplay != display)
            continue;
        VkDisplayKHR supported[16];
        uint32_t supported_count = 16;
        if (!kms_inventory(
                vkGetDisplayPlaneSupportedDisplaysKHR(physical, p, &supported_count, supported),
                "supported displays"))
            goto fail;
        for (uint32_t s = 0; s < supported_count; s++)
            if (supported[s] == display)
                plane = (int)p;
    }
    if (plane < 0) {
        SDL_SetError("no display plane can show the direct display");
        goto fail;
    }
    VkDisplaySurfaceCreateInfoKHR surface_info = {
        .sType = VK_STRUCTURE_TYPE_DISPLAY_SURFACE_CREATE_INFO_KHR,
        .displayMode = mode.displayMode,
        .planeIndex = (uint32_t)plane,
        .planeStackIndex = planes[plane].currentStackIndex,
        .transform = VK_SURFACE_TRANSFORM_IDENTITY_BIT_KHR,
        .globalAlpha = 1.0f,
        .alphaMode = VK_DISPLAY_PLANE_ALPHA_OPAQUE_BIT_KHR,
        .imageExtent = mode.parameters.visibleRegion};
    if (vkCreateDisplayPlaneSurfaceKHR(instance, &surface_info, NULL, &d->surface) != VK_SUCCESS) {
        SDL_SetError("direct display surface creation failed");
        goto fail;
    }
    // Present ids and waits are how a flip is attributed to a present.
    static const char *const device_optional[] = {VK_KHR_PRESENT_ID_EXTENSION_NAME,
                                                  VK_KHR_PRESENT_WAIT_EXTENSION_NAME};
    VkPhysicalDevicePresentWaitFeaturesKHR want_wait = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PRESENT_WAIT_FEATURES_KHR,
        .presentWait = VK_TRUE};
    VkPhysicalDevicePresentIdFeaturesKHR want_id = {
        .sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PRESENT_ID_FEATURES_KHR,
        .pNext = &want_wait,
        .presentId = VK_TRUE};
    VkPhysicalDeviceFeatures2 want = {.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_FEATURES_2,
                                      .pNext = &want_id};
    d->vk = bp_vulkan_create_priority(d->log,
                                      pl_vulkan_params(.get_proc_addr = native_instance_proc,
                                                       .instance = instance, .device = physical,
                                                       .surface = d->surface,
                                                       .opt_extensions = device_optional,
                                                       .num_opt_extensions = 2, .features = &want),
                                      gpu_priority, &d->priority);
    if (!d->vk) {
        SDL_SetError("Vulkan present device creation failed");
        goto fail;
    }
    // Both feature structs start with sType, pNext and one VkBool32.
    int ext_id = 0, ext_wait = 0;
    for (int i = 0; i < d->vk->num_extensions; i++) {
        if (!strcmp(d->vk->extensions[i], VK_KHR_PRESENT_ID_EXTENSION_NAME))
            ext_id = 1;
        if (!strcmp(d->vk->extensions[i], VK_KHR_PRESENT_WAIT_EXTENSION_NAME))
            ext_wait = 1;
    }
    int feature_id = kms_feature_enabled(d->vk->features,
                                         VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PRESENT_ID_FEATURES_KHR),
        feature_wait = kms_feature_enabled(
            d->vk->features, VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PRESENT_WAIT_FEATURES_KHR);
    if (ext_id && ext_wait && feature_id && feature_wait)
        k->wait =
            (PFN_vkWaitForPresentKHR)vkGetDeviceProcAddr(d->vk->device, "vkWaitForPresentKHR");
    if (d->nreq < 3 && !k->wait) {
        SDL_SetError(
            "present_queue 1 or 2 requires Vulkan present ID and present wait in direct mode");
        goto fail;
    }
    // Without it no present can be timed: the picture still shows, the beam never qualifies.
    fprintf(
        stderr,
        "event=kms_present_wait usable=%d extension_id=%d extension_wait=%d feature_id=%d feature_wait=%d\n",
        k->wait != NULL, ext_id, ext_wait, feature_id, feature_wait);
    uint32_t format_count = 0;
    if (!kms_inventory(vkGetPhysicalDeviceSurfaceFormatsKHR(d->vk->phys_device, d->surface,
                                                            &format_count, NULL),
                       "surface formats"))
        goto fail;
    VkSurfaceFormatKHR *formats = calloc(format_count ? format_count : 1, sizeof(*formats));
    if (!formats) {
        SDL_SetError("cannot query HDR formats");
        goto fail;
    }
    VkResult result = vkGetPhysicalDeviceSurfaceFormatsKHR(d->vk->phys_device, d->surface,
                                                           &format_count, formats);
    if (!kms_inventory(result, "surface formats")) {
        free(formats);
        goto fail;
    }
    int hdr = 0;
    for (uint32_t i = 0; i < format_count; i++)
        if (formats[i].colorSpace == VK_COLOR_SPACE_HDR10_ST2084_EXT)
            hdr = 1;
    free(formats);
    if (!hdr) {
        SDL_SetError("direct display surface exposes no HDR10 ST2084 colorspace");
        goto fail;
    }
    d->swapchain = pl_vulkan_create_swapchain(
        d->vk,
        pl_vulkan_swapchain_params(.surface = d->surface, .present_mode = VK_PRESENT_MODE_FIFO_KHR,
                                   .swapchain_depth = swapchain_depth(d->nreq), .color_bits = 10));
    if (!d->swapchain) {
        SDL_SetError("HDR swapchain creation failed");
        goto fail;
    }
    d->overlay = pl_dispatch_create(d->log, d->vk->gpu);
    if (!d->overlay) {
        SDL_SetError("OSD dispatch creation failed");
        goto fail;
    }
    struct pl_color_space colors = {.primaries = PL_COLOR_PRIM_BT_2020,
                                    .transfer = PL_COLOR_TRC_PQ,
                                    .hdr = {.min_luma = 0, .max_luma = peak}};
    pl_swapchain_colorspace_hint(d->swapchain, &colors);
    publish_pixel_size(d, d->output_width, d->output_height);
    d->window_shown = 1;
    d->fullscreen = 1;
    for (int i = 0; i < d->nreq; i++)
        d->requests[i].owner = d;
    fprintf(
        stderr,
        "event=kms_display output=%s mode=%dx%d refresh_hz=%.3f frames_in_flight=%d present_wait=%d\n",
        d->output_name, d->output_width, d->output_height, d->nominal_hz, d->nreq, k->wait != NULL);
    if (pthread_create(&k->thread, NULL, kms_feedback_thread, d)) {
        SDL_SetError("direct display feedback thread failed to start");
        goto fail;
    }
    k->thread_started = 1;
    return d;
fail:
    bp_display_close(d);
    return NULL;
}
// First step of close: no thread may wait on the swapchain once it goes.
void kms_stop(bp_display *d) {
    struct bp_kms *k = d->k;
    if (k->thread_started) {
        pthread_mutex_lock(&d->feedback_lock);
        k->stop = 1;
        pthread_cond_broadcast(&k->work);
        pthread_mutex_unlock(&d->feedback_lock);
        pthread_join(k->thread, NULL);
        k->thread_started = 0;
        fprintf(
            stderr,
            "event=kms_feedback presents=%llu skipped_or_late=%llu dropped=%llu timeouts=%llu attribution_suspect=%llu\n",
            (unsigned long long)k->presents, (unsigned long long)k->skipped,
            (unsigned long long)k->dropped, (unsigned long long)k->timeouts,
            (unsigned long long)k->attribution_suspect);
    }
}
// Last step of close, after the swapchain and device are gone.
void kms_free(bp_display *d) {
    struct bp_kms *k = d->k;
    kms_tty_close_with(d, &tty_ops); // swapchain and device have relinquished display
    if (k->drm_fd >= 0)
        close(k->drm_fd);
    pthread_cond_destroy(&k->work);
    pthread_cond_destroy(&k->slot);
    pthread_cond_destroy(&k->idle);
    free(k);
    d->k = NULL;
    if (kms_owner == d)
        kms_owner = NULL;
}

// Failure injection through terminal operations: no actual fd or ioctl.
static struct {
    int step, fail, restored, released, closed, raw, restore_action;
    tcflag_t saved_flags;
} tty_test;
static int tty_test_step(void) {
    if (++tty_test.step == tty_test.fail) {
        errno = EIO;
        return -1;
    }
    return 0;
}
static int tty_test_open(void) {
    return tty_test_step() ? -1 : 42;
}
static int tty_test_getattr(int fd, struct termios *t) {
    (void)fd;
    memset(t, 0, sizeof(*t));
    t->c_lflag = tty_test.saved_flags;
    return tty_test_step();
}
static int tty_test_setattr(int fd, int action, const struct termios *t) {
    (void)fd;
    if (t->c_lflag == tty_test.saved_flags) {
        tty_test.restored++;
        tty_test.raw = 0;
        tty_test.restore_action = action;
        return 0;
    }
    if (tty_test_step())
        return -1;
    tty_test.raw = 1;
    return 0;
}
static int tty_test_getmode(int fd, struct vt_mode *m) {
    (void)fd;
    *m = (struct vt_mode){.mode = VT_AUTO};
    return tty_test_step();
}
static int tty_test_setmode(int fd, const struct vt_mode *m) {
    (void)fd;
    if (m->mode == VT_PROCESS)
        return tty_test_step();
    tty_test.released++;
    return 0;
}
static int tty_test_close(int fd) {
    (void)fd;
    tty_test.closed++;
    return 0;
}
int bp_test_kms_terminal(void) {
    const struct bp_tty_ops ops = {tty_test_open,    tty_test_getattr, tty_test_setattr,
                                   tty_test_getmode, tty_test_setmode, tty_test_close};
    int ok = 1;
    for (int fail = 0; fail <= 5; fail++) {
        memset(&tty_test, 0, sizeof tty_test);
        tty_test.fail = fail;
        tty_test.saved_flags = ICANON | ECHO | ISIG | IEXTEN;
        struct bp_kms k = {.tty = -1};
        bp_display d = {.kms = 1, .k = &k};
        int opened = kms_tty_open_with(&d, &ops);
        ok &= opened == (fail == 0);
        if (!opened)
            ok &= strstr(SDL_GetError(), "requires raw keyboard input and a VT hold") != NULL;
        if (opened) {
            ok &= k.tty_raw && k.vt_held && tty_test.raw;
            kms_restore_input(&d, &ops); // retained GPU owners: restore input ONLY
            ok &=
                !k.tty_raw && !tty_test.raw && k.vt_held && !tty_test.released && !tty_test.closed;
            kms_restore_input(&d, &ops);
            ok &= tty_test.restored == 1;
        }
        kms_tty_close_with(&d, &ops);
        ok &= k.tty == -1 && !k.tty_raw && !k.vt_held && !tty_test.raw;
        ok &= tty_test.closed == (fail != 1) && tty_test.released == (fail == 0) &&
              tty_test.restored == (fail == 0 || fail >= 3);
        if (tty_test.restored)
            ok &= tty_test.restore_action == TCSAFLUSH;
        kms_tty_close_with(&d, &ops);
        ok &= tty_test.closed == (fail != 1);
    }
    return ok;
}
