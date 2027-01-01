// Window startup, connector names and shared display shutdown.
#include "native_private.h"

// SDL's public display name is wl_output.description, not its connector name.
// Resolve the explicitly requested connector without creating a surface or
// relying on primary-display order. Ambiguous descriptions are refused below.
struct bp_output_name {
    struct wl_output *proxy;
    char name[256], description[512];
};
struct bp_output_names {
    struct bp_output_name outputs[32];
    int count;
};
static void name_geometry(void *p, struct wl_output *o, int32_t x, int32_t y, int32_t pw,
                          int32_t ph, int32_t sub, const char *make, const char *model,
                          int32_t transform) {
    (void)o;
    (void)x;
    (void)y;
    (void)pw;
    (void)ph;
    (void)sub;
    (void)make;
    (void)transform;
    struct bp_output_name *n = p;
    if (!n->description[0] && model)
        SDL_strlcpy(n->description, model, sizeof(n->description));
}
static void name_mode(void *p, struct wl_output *o, uint32_t flags, int32_t w, int32_t h,
                      int32_t hz) {
    (void)p;
    (void)o;
    (void)flags;
    (void)w;
    (void)h;
    (void)hz;
}
static void name_done(void *p, struct wl_output *o) {
    (void)p;
    (void)o;
}
static void name_scale(void *p, struct wl_output *o, int32_t scale) {
    (void)p;
    (void)o;
    (void)scale;
}
static void output_name(void *p, struct wl_output *o, const char *name) {
    (void)o;
    struct bp_output_name *n = p;
    SDL_strlcpy(n->name, name, sizeof(n->name));
}
static void output_description(void *p, struct wl_output *o, const char *description) {
    (void)o;
    struct bp_output_name *n = p;
    SDL_strlcpy(n->description, description, sizeof(n->description));
}
static const struct wl_output_listener output_name_listener = {
    name_geometry, name_mode, name_done, name_scale, output_name, output_description};
static void names_global(void *p, struct wl_registry *r, uint32_t name, const char *interface,
                         uint32_t version) {
    struct bp_output_names *names = p;
    if (strcmp(interface, "wl_output") || version < 4 || names->count >= 32)
        return;
    struct bp_output_name *n = &names->outputs[names->count++];
    n->proxy = wl_registry_bind(r, name, &wl_output_interface, 4);
    wl_output_add_listener(n->proxy, &output_name_listener, n);
}
static void names_remove(void *p, struct wl_registry *r, uint32_t name) {
    (void)p;
    (void)r;
    (void)name;
}
static const struct wl_registry_listener names_listener = {names_global, names_remove};
static int connector_description(const char *requested, char description[512]) {
    struct wl_display *connection = wl_display_connect(NULL);
    if (!connection)
        return 0;
    struct bp_output_names names = {0};
    struct wl_registry *registry = wl_display_get_registry(connection);
    wl_registry_add_listener(registry, &names_listener, &names);
    int ok = wl_display_roundtrip(connection) >= 0 && wl_display_roundtrip(connection) >= 0,
        found = 0;
    if (ok)
        for (int i = 0; i < names.count; i++)
            if (!strcmp(names.outputs[i].name, requested)) {
                SDL_strlcpy(description, names.outputs[i].description, 512);
                found++;
            }
    for (int i = 0; i < names.count; i++)
        wl_output_destroy(names.outputs[i].proxy);
    wl_registry_destroy(registry);
    wl_display_disconnect(connection);
    return found == 1 && description[0];
}

void display_log(void *priv, enum pl_log_level level, const char *msg) {
    (void)priv;
    fprintf(stderr, "libplacebo-display level=%d msg=%.512s\n", level, msg);
}
bp_display *bp_display_open(const char *output, int width, int height, int fullscreen, int queue,
                            double reference, double peak, int gpu_priority) {
    if (!SDL_InitSubSystem(SDL_INIT_VIDEO))
        return NULL;
    bp_display *d = calloc(1, sizeof(*d));
    if (!d) {
        SDL_QuitSubSystem(SDL_INIT_VIDEO);
        SDL_SetError("out of memory");
        return NULL;
    }
    d->nreq = queue;
    SDL_strlcpy(d->output_name, output, sizeof(d->output_name));
    atomic_init(&d->output_generation, 1);
    atomic_init(&d->clock_id, UINT32_MAX);
    atomic_init(&d->overflow, 0);
    atomic_init(&d->closing, false);
    atomic_init(&d->pixel_size, 0);
    atomic_init(&d->geometry_started, false);
    pthread_mutexattr_t feedback_attr;
    pthread_mutexattr_init(&feedback_attr);
    pthread_mutexattr_settype(&feedback_attr, PTHREAD_MUTEX_RECURSIVE);
    pthread_mutex_init(&d->feedback_lock, &feedback_attr);
    pthread_mutexattr_destroy(&feedback_attr);
    int count = 0, matches = 0;
    SDL_DisplayID selected = 0;
    SDL_DisplayID *displays = SDL_GetDisplays(&count);
    char description[512] = {0};
    connector_description(output, description);
    for (int i = 0; displays && i < count; i++) {
        const char *name = SDL_GetDisplayName(displays[i]);
        if (name && (!strcmp(name, output) || (description[0] && !strcmp(name, description)))) {
            selected = displays[i];
            matches++;
        }
    }
    SDL_free(displays);
    if (!selected || matches != 1) {
        SDL_SetError("requested beam output name is absent or ambiguous");
        goto fail;
    }
    d->target_output = selected;
    const SDL_DisplayMode *mode = SDL_GetCurrentDisplayMode(selected);
    if (!mode || mode->refresh_rate <= 0) {
        SDL_SetError("selected output has no refresh mode");
        goto fail;
    }
    d->output_width = physical_mode_pixels(mode->w, mode->pixel_density);
    d->output_height = physical_mode_pixels(mode->h, mode->pixel_density);
    d->sdl_output = SDL_GetPointerProperty(SDL_GetDisplayProperties(selected),
                                           SDL_PROP_DISPLAY_WAYLAND_WL_OUTPUT_POINTER, NULL);
    d->nominal_hz = mode->refresh_rate_denominator > 0
                        ? (double)mode->refresh_rate_numerator / mode->refresh_rate_denominator
                        : mode->refresh_rate;
    if (!SDL_GetBooleanProperty(SDL_GetDisplayProperties(selected),
                                SDL_PROP_DISPLAY_HDR_ENABLED_BOOLEAN, false)) {
        SDL_SetError("requested output is not HDR enabled");
        goto fail;
    }
    SDL_PropertiesID props = SDL_CreateProperties();
    SDL_SetStringProperty(props, SDL_PROP_WINDOW_CREATE_TITLE_STRING,
                          "beamplay — B beam, Esc quits");
    // Fullscreen is borderless desktop fullscreen on the selected output at its
    // native pixels, chosen at creation so geometry settles once before the
    // first frame (later size changes still require a restart).
    if (fullscreen) {
        width = mode->w;
        height = mode->h;
        SDL_SetBooleanProperty(props, SDL_PROP_WINDOW_CREATE_FULLSCREEN_BOOLEAN, true);
    }
    SDL_SetNumberProperty(props, SDL_PROP_WINDOW_CREATE_WIDTH_NUMBER, width);
    SDL_SetNumberProperty(props, SDL_PROP_WINDOW_CREATE_HEIGHT_NUMBER, height);
    SDL_SetNumberProperty(props, SDL_PROP_WINDOW_CREATE_X_NUMBER,
                          SDL_WINDOWPOS_CENTERED_DISPLAY(selected));
    SDL_SetNumberProperty(props, SDL_PROP_WINDOW_CREATE_Y_NUMBER,
                          SDL_WINDOWPOS_CENTERED_DISPLAY(selected));
    SDL_SetBooleanProperty(props, SDL_PROP_WINDOW_CREATE_HIGH_PIXEL_DENSITY_BOOLEAN, true);
    SDL_SetBooleanProperty(props, SDL_PROP_WINDOW_CREATE_VULKAN_BOOLEAN, true);
    SDL_SetBooleanProperty(props, SDL_PROP_WINDOW_CREATE_HIDDEN_BOOLEAN, true);
    d->window = SDL_CreateWindowWithProperties(props);
    SDL_DestroyProperties(props);
    if (!d->window)
        goto fail;
    if (fullscreen)
        SDL_HideCursor();
    d->fullscreen = fullscreen != 0;
    atomic_init(&d->windowed, 0);
    d->ops = &sdl_window_ops;
    int pixel_width, pixel_height;
    SDL_GetWindowSizeInPixels(d->window, &pixel_width, &pixel_height);
    publish_pixel_size(d, pixel_width, pixel_height);
    if (SDL_GetDisplayForWindow(d->window) != selected) {
        SDL_SetError("window did not target requested beam output");
        goto fail;
    }
    uint32_t ext_count = 0;
    const char *const *ext = SDL_Vulkan_GetInstanceExtensions(&ext_count);
    if (!ext)
        goto fail;
    const char *optional[] = {VK_EXT_SWAPCHAIN_COLOR_SPACE_EXTENSION_NAME};
    // Swapchain/present warnings and errors go to stderr: an intermittent abort
    // otherwise leaves no message about what libplacebo objected to.
    d->log =
        pl_log_create(PL_API_VER, pl_log_params(.log_cb = display_log, .log_level = PL_LOG_WARN));
    d->instance = pl_vk_inst_create(
        d->log, pl_vk_inst_params(.get_proc_addr = native_instance_proc, .extensions = ext,
                                  .num_extensions = ext_count, .opt_extensions = optional,
                                  .num_opt_extensions = 1));
    if (!d->instance) {
        SDL_SetError("Vulkan instance creation failed");
        goto fail;
    }
    if (!SDL_Vulkan_CreateSurface(d->window, d->instance->instance, NULL, &d->surface))
        goto fail;
    d->vk = bp_vulkan_create_priority(d->log,
                                      pl_vulkan_params(.get_proc_addr = native_instance_proc,
                                                       .instance = d->instance->instance,
                                                       .surface = d->surface),
                                      gpu_priority, &d->priority);
    if (!d->vk) {
        SDL_SetError("Vulkan present device creation failed");
        goto fail;
    }
    uint32_t nformats = 0;
    vkGetPhysicalDeviceSurfaceFormatsKHR(d->vk->phys_device, d->surface, &nformats, NULL);
    VkSurfaceFormatKHR *formats = calloc(nformats, sizeof(*formats));
    if (!formats) {
        SDL_SetError("cannot query HDR formats");
        goto fail;
    }
    VkResult result =
        vkGetPhysicalDeviceSurfaceFormatsKHR(d->vk->phys_device, d->surface, &nformats, formats);
    int hdr = 0;
    for (uint32_t i = 0; result == VK_SUCCESS && i < nformats; i++)
        if (formats[i].colorSpace == VK_COLOR_SPACE_HDR10_ST2084_EXT)
            hdr = 1;
    free(formats);
    if (!hdr) {
        SDL_SetError("surface exposes no HDR10 ST2084 colorspace");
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
    (void)reference;
    SDL_PropertiesID wp = SDL_GetWindowProperties(d->window);
    d->wayland = SDL_GetPointerProperty(wp, SDL_PROP_WINDOW_WAYLAND_DISPLAY_POINTER, NULL);
    d->wl_surface = SDL_GetPointerProperty(wp, SDL_PROP_WINDOW_WAYLAND_SURFACE_POINTER, NULL);
    if (d->wayland && d->wl_surface) {
        d->queue = wl_display_create_queue(d->wayland);
        struct wl_proxy *wrapper = wl_proxy_create_wrapper(d->wayland);
        wl_proxy_set_queue(wrapper, d->queue);
        d->registry = wl_display_get_registry((struct wl_display *)wrapper);
        wl_proxy_wrapper_destroy(wrapper);
        wl_registry_add_listener(d->registry, &registry_listener, d);
        if (wl_display_roundtrip_queue(d->wayland, d->queue) < 0 ||
            wl_display_roundtrip_queue(d->wayland, d->queue) < 0) {
            SDL_SetError("wp_presentation initialization failed");
            goto fail;
        }
    }
    if (d->nreq < 3 && !d->presentation) {
        SDL_SetError("present_queue 1 or 2 requires Wayland presentation feedback");
        goto fail;
    }
    // wl_output current mode is physical and avoids fractional-scale rounding.
    d->output_width = d->output_height = 0;
    int physical_matches = 0;
    for (int i = 0; i < d->output_count; i++) {
        struct bp_named_output *o = &d->outputs[i];
        if (!strcmp(o->name, d->output_name)) {
            physical_matches++;
            if (o->transform == WL_OUTPUT_TRANSFORM_NORMAL) {
                d->output_width = o->width;
                d->output_height = o->height;
            }
        }
    }
    if (physical_matches != 1) {
        d->output_width = d->output_height = 0;
    }
    for (int i = 0; i < d->nreq; i++)
        d->requests[i].owner = d;
    return d;
fail:
    bp_display_close(d);
    return NULL;
}
void bp_display_close(bp_display *d) {
    if (!d)
        return;
    bp_pointer_close(d->pointer);
    d->pointer = NULL;
    int kms = d->kms;
    if (kms)
        kms_stop(d);
    input_summary(&d->input, stderr);
    free(d->keys.extra);
    if (d->overlay) {
        fprintf(stderr, "event=display_native_close phase=overlay_begin\n");
        pl_dispatch_destroy(&d->overlay);
        fprintf(stderr, "event=display_native_close phase=overlay_end\n");
    }
    if (d->swapchain) {
        fprintf(stderr, "event=display_native_close phase=swapchain_begin\n");
        pl_swapchain_destroy(&d->swapchain);
        fprintf(stderr, "event=display_native_close phase=swapchain_end\n");
    }
    if (d->vk) {
        VkDevice device = d->vk->device;
        fprintf(stderr, "event=display_native_close phase=vulkan_begin\n");
        pl_vulkan_destroy(&d->vk);
        fprintf(stderr, "event=display_native_close phase=vulkan_end\n");
        retire_queues(device);
    }
    if (d->surface) {
        if (kms)
            vkDestroySurfaceKHR(d->instance->instance, d->surface, NULL);
        else
            SDL_Vulkan_DestroySurface(d->instance->instance, d->surface, NULL);
    }
    if (d->instance)
        pl_vk_inst_destroy(&d->instance);
    for (int i = 0; i < d->nreq && !kms; i++)
        if (d->requests[i].proxy)
            wl_proxy_destroy(d->requests[i].proxy);
    if (d->presentation)
        wl_proxy_marshal_flags(d->presentation, 0, NULL, wl_proxy_get_version(d->presentation),
                               WL_MARSHAL_FLAG_DESTROY);
    for (int i = 0; i < d->output_count; i++)
        if (d->outputs[i].proxy)
            wl_output_destroy(d->outputs[i].proxy);
    if (d->registry)
        wl_registry_destroy(d->registry);
    if (d->queue)
        wl_event_queue_destroy(d->queue);
    if (d->log)
        pl_log_destroy(&d->log);
    if (d->window) {
        fprintf(stderr, "event=display_native_close phase=window_begin\n");
        SDL_DestroyWindow(d->window);
        fprintf(stderr, "event=display_native_close phase=window_end\n");
    }
    if (kms)
        kms_free(d);
    pthread_mutex_destroy(&d->feedback_lock);
    free(d);
    if (!kms)
        SDL_QuitSubSystem(SDL_INIT_VIDEO);
}
