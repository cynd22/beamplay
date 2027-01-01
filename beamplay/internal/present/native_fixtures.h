// Included by native.c so fixtures use the same static input and render hooks.

// Pure fixture: these exact wrappers call fake PFNs, never Vulkan/SDL devices.
static int fixture_calls, fixture_arguments;
static const VkPresentInfoKHR *fixture_present_info;
static VkQueue fixture_present_queue;
static VKAPI_ATTR VkResult VKAPI_CALL fixture_submit(VkQueue q, uint32_t count,
                                                     const VkSubmitInfo *info, VkFence fence) {
    (void)q;
    (void)info;
    (void)fence;
    fixture_calls++;
    fixture_arguments += (int)count;
    return VK_SUCCESS;
}
static VKAPI_ATTR VkResult VKAPI_CALL fixture_submit2(VkQueue q, uint32_t count,
                                                      const VkSubmitInfo2 *info, VkFence fence) {
    (void)q;
    (void)info;
    (void)fence;
    fixture_calls++;
    fixture_arguments += (int)count;
    return VK_SUCCESS;
}
static VKAPI_ATTR VkResult VKAPI_CALL fixture_present(VkQueue q, const VkPresentInfoKHR *info) {
    fixture_present_queue = q;
    fixture_present_info = info;
    fixture_calls++;
    return VK_SUBOPTIMAL_KHR;
}
int bp_test_submit_hooks(bp_feedback *out) {
    struct bp_queue_entry entry = {0};
    struct bp_queue_entry *q = &entry;
    q->device = (VkDevice)(uintptr_t)1;
    q->queue = (VkQueue)(uintptr_t)2;
    q->submit = fixture_submit;
    q->submit2 = fixture_submit2;
    q->submit2khr = fixture_submit2;
    q->present = fixture_present;
    fixture_queue = q;
    bp_display d = {0};
    pthread_mutex_init(&d.feedback_lock, NULL);
    struct bp_request r = {.owner = &d, .id = 99};
    d.frame_request = &r;
    fixture_calls = fixture_arguments = 0;
    active_frame_owner = NULL;
    int ok = native_submit(q->queue, 7, NULL, VK_NULL_HANDLE) == VK_SUCCESS && r.submit_ns == 0;
    active_frame_owner = &d;
    ok &= native_submit2(q->queue, 8, NULL, VK_NULL_HANDLE) == VK_SUCCESS;
    int64_t first = r.submit_ns;
    active_frame_owner = NULL;
    ok &= native_submit(q->queue, 9, NULL, VK_NULL_HANDLE) == VK_SUCCESS && r.submit_ns == first;
    active_frame_owner = &d;
    ok &=
        native_submit2khr(q->queue, 10, NULL, VK_NULL_HANDLE) == VK_SUCCESS && r.submit_ns == first;
    ok &= native_present(q->queue, NULL) == VK_SUBOPTIMAL_KHR;
    *out = (bp_feedback){.msc = 123,
                         .ns = r.present_call_ns + 1234567,
                         .refresh = 4166667,
                         .hardware = 1,
                         .present_id = r.id,
                         .submit_ns = r.submit_ns,
                         .submit_return_ns = r.submit_return_ns,
                         .present_call_ns = r.present_call_ns};
    active_frame_owner = NULL;
    ok &= fixture_calls == 5 && fixture_arguments == 34 && first > 0 &&
          r.submit_return_ns >= first && r.present_call_ns >= r.submit_return_ns;
    // The fake PFN receives the original maintenance fence chain unchanged.
    VkFence fence = (VkFence)(uintptr_t)3;
    VkSemaphore wait = (VkSemaphore)(uintptr_t)4;
    VkSwapchainKHR swapchain = (VkSwapchainKHR)(uintptr_t)5;
    uint32_t image = 7;
    VkResult result = VK_SUCCESS;
    VkSwapchainPresentFenceInfoKHR maintenance = {
        .sType = VK_STRUCTURE_TYPE_SWAPCHAIN_PRESENT_FENCE_INFO_KHR,
        .swapchainCount = 1,
        .pFences = &fence};
    VkPresentInfoKHR info = {.sType = VK_STRUCTURE_TYPE_PRESENT_INFO_KHR,
                             .pNext = &maintenance,
                             .waitSemaphoreCount = 1,
                             .pWaitSemaphores = &wait,
                             .swapchainCount = 1,
                             .pSwapchains = &swapchain,
                             .pImageIndices = &image,
                             .pResults = &result};
    atomic_store(&d.closing, true);
    active_frame_owner = &d;
    r.present_call_ns = 0;
    ok &= native_present(q->queue, &info) == VK_SUBOPTIMAL_KHR;
    ok &= fixture_calls == 6 && fixture_present_queue == q->queue &&
          fixture_present_info == &info && r.present_call_ns == 0 && r.proxy == NULL;
    ok &= info.pNext == &maintenance && maintenance.pFences == &fence &&
          info.pWaitSemaphores == &wait && info.pSwapchains == &swapchain &&
          info.pImageIndices == &image && info.pResults == &result;
    // Feedback failure also cannot strand an acquired image's WSI fence.
    atomic_store(&d.closing, false);
    d.frame_request = NULL;
    atomic_store(&d.overflow, 0);
    ok &= native_present(q->queue, &info) == VK_SUBOPTIMAL_KHR;
    ok &= fixture_calls == 7 && fixture_present_info == &info && atomic_load(&d.overflow);
    active_frame_owner = NULL;
    fixture_present_info = NULL;
    fixture_present_queue = VK_NULL_HANDLE;
    fixture_queue = NULL;
    pthread_mutex_destroy(&d.feedback_lock);
    fake_output_proxies = 0;
    return ok;
}

// Pure atomics fixture: never initializes SDL, Vulkan, or a surface.
int bp_test_pixel_geometry(void) {
    bp_display d = {0};
    atomic_init(&d.pixel_size, 0);
    atomic_init(&d.geometry_started, false);
    if (publish_pixel_size(&d, 1280, 720) || publish_pixel_size(&d, 2560, 1440))
        return 0;
    uint64_t pixels = atomic_load(&d.pixel_size);
    if ((pixels >> 32) != 2560 || (uint32_t)pixels != 1440)
        return 0;
    atomic_store(&d.geometry_started, true);
    if (publish_pixel_size(&d, 2560, 1440) || !publish_pixel_size(&d, 3840, 2160))
        return 0;
    return 1;
}
int bp_test_startup_geometry(void) {
    bp_display d = {0};
    atomic_init(&d.pixel_size, ((uint64_t)1280 << 32) | 720);
    d.pixel_change_ns = 100;
    if (startup_ready_at(&d, 100000100))
        return 0;
    d.window_shown = 1;
    if (startup_ready_at(&d, 100000099) || !startup_ready_at(&d, 100000100))
        return 0;
    d.pixel_change_ns = 200000000;
    if (startup_ready_at(&d, 200000000) || !startup_ready_at(&d, 300000000))
        return 0;
    atomic_store(&d.pixel_size, 0);
    if (startup_ready_at(&d, 300000000))
        return 0;
    return 1;
}
// Pure fixture of the fullscreen <-> window switch: no SDL or Vulkan. While
// windowed, pixel changes do not flag an output change and the swapchain may
// resize anywhere; back at the fullscreen pixels for BP_MODE_SETTLE_NS the
// guard returns (a later change flags again, a resize away is refused).
int bp_test_mode_switch(void) {
    bp_display d = {0};
    atomic_init(&d.pixel_size, 0);
    atomic_init(&d.geometry_started, false);
    atomic_init(&d.windowed, 0);
    int ok = 1;
    ok &= !pixel_change_flags(&d, 3840, 2160);
    atomic_store(&d.geometry_started, true);
    d.home_width = 3840;
    d.home_height = 2160;
    ok &= !resize_allowed(&d, 2560, 1440) && resize_allowed(&d, 3840, 2160);
    d.home_pixels = atomic_load(&d.pixel_size);
    atomic_store(&d.windowed, 1); // fullscreen off
    ok &= !pixel_change_flags(&d, 1920, 1080) && !pixel_change_flags(&d, 2000, 1100) &&
          resize_allowed(&d, 2000, 1100);
    int64_t t = d.pixel_change_ns;
    mode_settle_at(&d, t + BP_MODE_SETTLE_NS, 1);
    ok &= atomic_load(&d.windowed); // not restoring: stays windowed
    d.restoring = 1;
    ok &= !pixel_change_flags(&d, 3840, 2160);
    t = d.pixel_change_ns; // fullscreen on
    mode_settle_at(&d, t + BP_MODE_SETTLE_NS - 1, 1);
    ok &= atomic_load(&d.windowed) && d.restoring;
    // Fullscreen at the right pixels but on the other monitor never settles.
    mode_settle_at(&d, t + BP_MODE_SETTLE_NS, 0);
    ok &= atomic_load(&d.windowed) && d.restoring;
    mode_settle_at(&d, t + BP_MODE_SETTLE_NS, 1);
    ok &= !atomic_load(&d.windowed) && !d.restoring;
    ok &= !resize_allowed(&d, 1920, 1080) && resize_allowed(&d, 3840, 2160);
    ok &= pixel_change_flags(&d, 2560, 1440); // a real change after settling still flags
    // A return whose pixels never reach the fullscreen size keeps the guard off
    // the output check but never settles (the beam stays off).
    bp_display e = {0};
    atomic_init(&e.pixel_size, ((uint64_t)1920 << 32) | 1080);
    atomic_init(&e.geometry_started, true);
    atomic_init(&e.windowed, 1);
    e.home_pixels = ((uint64_t)3840 << 32) | 2160;
    e.restoring = 1;
    mode_settle_at(&e, INT64_MAX / 2, 1);
    ok &= atomic_load(&e.windowed) && e.restoring;
    return ok;
}

// Window-call fixture for bp_test_window_switch: records every call in
// order; no SDL window exists (the window pointer is NULL).
static char fixture_window_log[512];
static SDL_DisplayID fixture_window_display;
static void fixture_log(const char *fmt, int a, int b) {
    size_t n = strlen(fixture_window_log);
    if (n < sizeof(fixture_window_log))
        snprintf(fixture_window_log + n, sizeof(fixture_window_log) - n, fmt, a, b);
}
static void fixture_pump(void) {
    fixture_log("pump;", 0, 0);
}
static bool fixture_resizable(SDL_Window *w, bool on) {
    (void)w;
    fixture_log("resizable %d;", on, 0);
    return true;
}
static bool fixture_size(SDL_Window *w, int x, int y) {
    (void)w;
    fixture_log("size %dx%d;", x, y);
    return true;
}
// Wayland refuses to position a toplevel; the switch must not care.
static bool fixture_position(SDL_Window *w, int x, int y) {
    (void)w;
    fixture_log("position %x,%x;", x, y);
    return false;
}
static bool fixture_mode(SDL_Window *w, const SDL_DisplayMode *m) {
    (void)w;
    fixture_log("mode %d;", m ? (int)m->displayID : 0, 0);
    return true;
}
static bool fixture_fullscreen(SDL_Window *w, bool on) {
    (void)w;
    fixture_log("fullscreen %d;", on, 0);
    return true;
}
static SDL_DisplayID fixture_display(SDL_Window *w) {
    (void)w;
    return fixture_window_display;
}
static const struct bp_window_ops fixture_window_ops = {
    fixture_pump, fixture_resizable,  fixture_size,   fixture_position,
    fixture_mode, fixture_fullscreen, fixture_display};

// Window-switch fixture, no SDL or Vulkan: the beam output is display 3, the other
// monitor 4. Windowed, the window on display 4 is no output change; going
// back asks for fullscreen on display 3 explicitly (a position on it right
// before the desktop-mode fullscreen request, after pumping queued moves);
// fullscreen at the right pixels on display 4 never settles; on display 3
// it settles and the display guard is back in force.
int bp_test_window_switch(char *log, int len) {
    bp_display d = {0};
    atomic_init(&d.pixel_size, ((uint64_t)3840 << 32) | 2160);
    atomic_init(&d.geometry_started, true);
    atomic_init(&d.windowed, 0);
    d.ops = &fixture_window_ops;
    d.target_output = 3;
    fixture_window_display = 3;
    fixture_window_log[0] = 0;
    int ok = display_check(&d, 0, "x") == 0;
    fixture_window_display = 4;
    ok &= display_check(&d, 0, "x") == 16 &&
          strstr(d.properties_reason, "expected 3, actual 4") != NULL; // fullscreen: still exits
    fixture_window_display = 3;
    ok &= bp_display_set_fullscreen(&d, 0, 1280, 720) == 1 && atomic_load(&d.windowed);
    fixture_window_display = 4; // KWin put the window on the other monitor
    ok &= display_check(&d, 0, "x") == 0 && !pixel_change_flags(&d, 1280, 720);
    mode_settle_at(&d, INT64_MAX / 2, fixture_display(NULL) == d.target_output);
    ok &= atomic_load(&d.windowed);
    size_t off = strlen(fixture_window_log);
    ok &= bp_display_set_fullscreen(&d, 1, 0, 0) == 1 && d.restoring && atomic_load(&d.windowed);
    snprintf(log, (size_t)len, "%s", fixture_window_log + off);
    char want[192];
    snprintf(want, sizeof want, "resizable 0;pump;position %x,%x;mode 0;fullscreen 1;",
             SDL_WINDOWPOS_CENTERED_DISPLAY(3), SDL_WINDOWPOS_CENTERED_DISPLAY(3));
    ok &= strcmp(fixture_window_log + off, want) == 0;
    // Fullscreen at the home pixels, but on display 4: tolerated, never settled.
    ok &= !pixel_change_flags(&d, 3840, 2160) && display_check(&d, 0, "x") == 0;
    int64_t t = d.pixel_change_ns;
    mode_settle_at(&d, t + BP_MODE_SETTLE_NS, fixture_display(NULL) == d.target_output);
    ok &= atomic_load(&d.windowed) && !bp_display_fullscreen_settled(&d);
    fixture_window_display = 3;
    mode_settle_at(&d, t + BP_MODE_SETTLE_NS, fixture_display(NULL) == d.target_output);
    ok &= !atomic_load(&d.windowed) && bp_display_fullscreen_settled(&d);
    fixture_window_display = 4;
    ok &= display_check(&d, 0, "x") == 16; // settled: the guard is back
    return ok;
}

// Pure ring fixture: an input thread that misses 32 polls (133 ms at 240 Hz)
// while the render thread keeps dispatching must not lose timing; the drain
// returns every feedback in order. One past capacity still overflows.
int bp_test_feedback_ring(int pushes) {
    bp_display d = {0};
    pthread_mutex_init(&d.feedback_lock, NULL);
    atomic_init(&d.overflow, 0);
    for (int i = 0; i < pushes; i++)
        push_feedback(&d, (bp_feedback){.present_id = (uint64_t)i + 1});
    int ok = !atomic_load(&d.overflow);
    bp_feedback f;
    uint64_t want = 1;
    while (bp_display_feedback(&d, &f)) {
        if (f.present_id != want)
            ok = 0;
        want++;
    }
    if (want != (uint64_t)pushes + 1)
        ok = 0;
    int overflowed = 0;
    for (int i = 0; i <= BP_FEEDBACK_RING; i++)
        push_feedback(&d, (bp_feedback){0});
    overflowed = atomic_load(&d.overflow);
    pthread_mutex_destroy(&d.feedback_lock);
    return ok && overflowed;
}
// Synthetic SDL events only; no window. Forwarding off records nothing,
// motion coalesces, key names and mods map, and a full ring drops.
int bp_test_input_ring(void) {
    static struct bp_input_ring r;
    memset(&r, 0, sizeof r);
    int ok = 1;
    FILE *summary = tmpfile();
    if (!summary)
        return 0;
    input_summary(&r, summary);
    ok &= ftell(summary) == 0;
    SDL_Event e;
    memset(&e, 0, sizeof e);
    e.type = SDL_EVENT_KEY_DOWN;
    e.key.key = SDLK_SPACE;
    e.key.mod = SDL_KMOD_LSHIFT;
    input_push(&r, &e);
    ok &= r.count == 0;
    r.forward = 1;
    input_push(&r, &e);
    ok &= r.count == 1 && r.ev[0].kind == BP_INPUT_KEY && !strcmp(r.ev[0].name, "Space") &&
          r.ev[0].mods == 1 && !r.ev[0].repeat;
    memset(&e, 0, sizeof e);
    e.type = SDL_EVENT_MOUSE_MOTION;
    e.motion.x = 10;
    e.motion.y = 20;
    e.motion.xrel = 1;
    e.motion.yrel = 2;
    input_push(&r, &e);
    e.motion.x = 11;
    e.motion.y = 22;
    input_push(&r, &e);
    ok &= r.count == 2 && r.ev[1].x == 11 && r.ev[1].y == 22 && r.ev[1].dx == 2 && r.ev[1].dy == 4;
    memset(&e, 0, sizeof e);
    e.type = SDL_EVENT_MOUSE_BUTTON_DOWN;
    e.button.button = 1;
    e.button.x = 5;
    input_push(&r, &e);
    memset(&e, 0, sizeof e);
    e.type = SDL_EVENT_MOUSE_WHEEL;
    e.wheel.y = -1;
    e.wheel.mouse_x = 3;
    input_push(&r, &e);
    ok &= r.count == 4 && r.ev[2].kind == BP_INPUT_DOWN && r.ev[2].button == 1 &&
          r.ev[3].kind == BP_INPUT_WHEEL && r.ev[3].dy == -1 && r.ev[3].x == 3;
    memset(&e, 0, sizeof e);
    e.type = SDL_EVENT_KEY_UP;
    input_push(&r, &e);
    ok &= r.count == 4;
    memset(&e, 0, sizeof e);
    e.type = SDL_EVENT_WINDOW_MOUSE_LEAVE;
    input_push(&r, &e);
    ok &= r.count == 5 && r.ev[4].kind == BP_INPUT_LEAVE;
    memset(&e, 0, sizeof e);
    e.type = SDL_EVENT_MOUSE_BUTTON_UP;
    for (int i = 0; i < BP_INPUT_RING + 5; i++)
        input_push(&r, &e);
    ok &= r.count == BP_INPUT_RING && r.dropped == 10;
    input_summary(&r, summary);
    rewind(summary);
    char line[64] = {0};
    ok &=
        fgets(line, sizeof line, summary) != NULL && !strcmp(line, "event=input_drops count=10\n");
    fclose(summary);
    // Queue separate button presses together: their original SDL timestamps
    // survive buffering, including the gap that rules out a double-click.
    memset(&r, 0, sizeof r);
    r.forward = 1;
    memset(&e, 0, sizeof e);
    e.type = SDL_EVENT_MOUSE_BUTTON_DOWN;
    e.button.timestamp = UINT64_C(1234567890123456);
    input_push(&r, &e);
    e.type = SDL_EVENT_MOUSE_BUTTON_UP;
    e.button.timestamp += 1000000;
    input_push(&r, &e);
    e.type = SDL_EVENT_MOUSE_BUTTON_DOWN;
    e.button.timestamp += 649000000;
    input_push(&r, &e);
    ok &= r.count == 3 && r.ev[0].timestamp_ns == UINT64_C(1234567890123456) &&
          r.ev[1].timestamp_ns == r.ev[0].timestamp_ns + 1000000 &&
          r.ev[2].timestamp_ns - r.ev[0].timestamp_ns == 650000000;
    return ok;
}
int bp_test_physical_mode_pixels(void) {
    return physical_mode_pixels(2648, 1.45f) == 3840 && physical_mode_pixels(1490, 1.45f) == 2161 &&
           physical_mode_pixels(1920, 2) == 3840 && physical_mode_pixels(3840, 1) == 3840 &&
           physical_mode_pixels(0, 1) == 0 && physical_mode_pixels(3840, 0) == 0;
}
// Synthetic proxy identities only; no Wayland connection or SDL init.
int bp_test_feedback_output_identity(void) {
    fake_output_proxies = 1;
    bp_display d = {0};
    pthread_mutex_init(&d.feedback_lock, NULL);
    int ok = 1;
    d.output_count = 1;
    d.output_width = 3840;
    d.output_height = 2160;
    SDL_strlcpy(d.output_name, "DP-1", 256);
    struct bp_named_output *o = &d.outputs[0];
    SDL_strlcpy(o->name, "DP-1", 256);
    o->proxy = (struct wl_output *)(uintptr_t)1;
    o->width = 3840;
    o->height = 2160;
    d.sdl_output = (struct wl_output *)(uintptr_t)2;
    struct wl_output *foreign = (struct wl_output *)(uintptr_t)3;
    struct bp_request r = {.owner = &d};
    if (r.sync_verified)
        ok = 0;
    sync_output(&r, NULL, o->proxy);
    if (!r.sync_verified)
        ok = 0;
    r = (struct bp_request){.owner = &d};
    sync_output(&r, NULL, d.sdl_output);
    if (!r.sync_verified)
        ok = 0;
    r = (struct bp_request){.owner = &d};
    sync_output(&r, NULL, o->proxy);
    sync_output(&r, NULL, d.sdl_output);
    if (!r.sync_verified)
        ok = 0;
    r = (struct bp_request){.owner = &d};
    sync_output(&r, NULL, d.sdl_output);
    sync_output(&r, NULL, o->proxy);
    if (!r.sync_verified)
        ok = 0;
    r = (struct bp_request){.owner = &d};
    sync_output(&r, NULL, foreign);
    sync_output(&r, NULL, d.sdl_output);
    if (r.sync_verified)
        ok = 0;
    r = (struct bp_request){.owner = &d};
    sync_output(&r, NULL, d.sdl_output);
    sync_output(&r, NULL, foreign);
    sync_output(&r, NULL, o->proxy);
    if (r.sync_verified)
        ok = 0;
    r = (struct bp_request){.owner = &d};
    o->transform = WL_OUTPUT_TRANSFORM_90;
    sync_output(&r, NULL, d.sdl_output);
    if (r.sync_verified)
        ok = 0;
    o->transform = WL_OUTPUT_TRANSFORM_NORMAL;
    r = (struct bp_request){.owner = &d};
    o->width = 2648;
    sync_output(&r, NULL, d.sdl_output);
    if (r.sync_verified)
        ok = 0;
    o->width = 3840;
    r = (struct bp_request){.owner = &d};
    d.outputs[1] = *o;
    d.output_count = 2;
    sync_output(&r, NULL, d.sdl_output);
    if (r.sync_verified)
        ok = 0;
    pthread_mutex_destroy(&d.feedback_lock);
    fake_output_proxies = 0;
    return ok;
}

// Pure input-owner diagnostic fixture: no window, sound or Vulkan.
int bp_test_window_events(void) {
    bp_display d = {0};
    bp_window_event out[BP_WINDOW_EVENTS];
    uint64_t dropped = 0;
    window_event(&d, BP_WINDOW_FOCUS, 1, 10);
    window_event(&d, BP_WINDOW_FOCUS, 0, 11);
    window_event(&d, BP_WINDOW_FULLSCREEN, 0, 12);
    int n = bp_display_window_events(&d, out, 2, &dropped);
    if (n != 2 || dropped || out[0].kind != BP_WINDOW_FOCUS || !out[0].on || out[1].on ||
        out[1].ns != 11)
        return 0;
    n = bp_display_window_events(&d, out, BP_WINDOW_EVENTS, &dropped);
    if (n != 1 || out[0].kind != BP_WINDOW_FULLSCREEN || out[0].on || out[0].ns != 12)
        return 0;
    for (int i = 0; i < BP_WINDOW_EVENTS + 2; i++)
        window_event(&d, BP_WINDOW_FOCUS, i % 2, i + 100);
    n = bp_display_window_events(&d, out, BP_WINDOW_EVENTS, &dropped);
    return n == BP_WINDOW_EVENTS && dropped == 2 && !d.window_event_count;
}

// A real device made the way the window and direct displays make theirs, but
// without a surface: libplacebo gets its queues and submits through the hooks
// above. 1 = work reached the GPU, 0 = a hook refused it, -1 = no Vulkan here.
int bp_test_hooked_device(void) {
    pl_log log = pl_log_create(PL_API_VER, NULL);
    pl_vk_inst inst =
        pl_vk_inst_create(log, pl_vk_inst_params(.get_proc_addr = native_instance_proc));
    pl_vulkan vk =
        inst ? pl_vulkan_create(log, pl_vulkan_params(.get_proc_addr = native_instance_proc,
                                                      .instance = inst->instance))
             : NULL;
    int result = -1;
    if (vk) {
        float want[4] = {.25f, .5f, .75f, 1}, got[4] = {0};
        pl_fmt fmt = pl_find_fmt(vk->gpu, PL_FMT_FLOAT, 4, 32, 32,
                                 PL_FMT_CAP_BLITTABLE | PL_FMT_CAP_HOST_READABLE);
        pl_tex tex =
            fmt ? pl_tex_create(vk->gpu, pl_tex_params(.w = 1, .h = 1, .format = fmt,
                                                       .blit_dst = true, .host_readable = true))
                : NULL;
        result = 0;
        if (tex) {
            pl_tex_clear(vk->gpu, tex, want);
            pl_gpu_flush(vk->gpu);
            // Refused work never completes: waiting for it, even to destroy
            // the device, would hang. Leave it all to process exit.
            if (pl_gpu_is_failed(vk->gpu))
                return 0;
            if (pl_tex_download(vk->gpu, pl_tex_transfer_params(.tex = tex, .ptr = got)) &&
                !pl_gpu_is_failed(vk->gpu))
                result = got[0] == want[0] && got[1] == want[1] && got[2] == want[2];
        }
        pl_tex_destroy(vk->gpu, &tex);
    }
    pl_vulkan_destroy(&vk);
    pl_vk_inst_destroy(&inst);
    pl_log_destroy(&log);
    return result;
}

// Which layouts count as only touching the neighbour (only_touches).
int bp_test_only_touches(const int home[6], const int other[6], int width, int height) {
    struct bp_display_area a = {{home[0], home[1], home[2], home[3]}, home[4], home[5]};
    struct bp_display_area b = {{other[0], other[1], other[2], other[3]}, other[4], other[5]};
    return only_touches(&a, &b, width, height);
}
