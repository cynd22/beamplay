// Included by native_kms.h for access to its static hooks and terminal decoder.

// Pure fixtures below: no terminal, display or Vulkan calls.
void *bp_test_tty_parser_new(void) {
    return calloc(1, sizeof(struct bp_tty_parser));
}
int bp_test_tty_decode(void *parser, const unsigned char *bytes, int len, int64_t now,
                       bp_input_event *out, int *quit) {
    struct bp_tty_key keys[BP_INPUT_RING];
    struct bp_input_ring ring = {.forward = 1};
    int n = tty_decode(parser, bytes, len, now, keys, BP_INPUT_RING, quit);
    for (int i = 0; i < n; i++) {
        SDL_Event e = {0};
        e.type = SDL_EVENT_KEY_DOWN;
        e.key.key = keys[i].key;
        e.key.mod = keys[i].mod;
        input_push(&ring, &e);
    }
    memcpy(out, ring.ev, (size_t)ring.count * sizeof *out);
    return ring.count;
}
int bp_test_tty_keys(void) {
    struct bp_tty_key keys[256];
    struct bp_tty_parser p = {0};
    int quit = 0, ok = 1, n;
    n = tty_decode(&p, (const unsigned char *)"\x1b", 1, 0, keys, 256, &quit);
    ok &= n == 0 && !quit;
    n = tty_decode(&p, NULL, 0, BP_TTY_ESCAPE_NS - 1, keys, 256, &quit);
    ok &= n == 0;
    n = tty_decode(&p, NULL, 0, BP_TTY_ESCAPE_NS, keys, 256, &quit);
    ok &= n == 1 && keys[0].key == SDLK_ESCAPE && !quit;
    n = tty_decode(&p, NULL, 0, 2 * BP_TTY_ESCAPE_NS, keys, 256, &quit);
    ok &= n == 0;
    // An expired lone Esc survives a non-empty read after an input stall.
    p = (struct bp_tty_parser){0};
    n = tty_decode(&p, (const unsigned char *)"\x1b", 1, 0, keys, 256, &quit);
    ok &= n == 0;
    n = tty_decode(&p, (const unsigned char *)"x", 1, BP_TTY_ESCAPE_NS + 1, keys, 256, &quit);
    ok &= n == 2 && keys[0].key == SDLK_ESCAPE && keys[1].key == SDLK_X && !quit &&
          p.state == TTY_IDLE;
    // A raw C1 CSI byte is ignored, never interpreted as a key.
    n = tty_decode(&p, (const unsigned char *)"\x9b", 1, 2 * BP_TTY_ESCAPE_NS, keys, 256, &quit);
    ok &= n == 0 && !quit && p.state == TTY_IDLE;
    // Every split and single-byte delivery, including console/SS3 function keys,
    // unsupported modifiers and unknown control strings. Navigation additions are
    // also checked by the Go table through bp_test_tty_decode.
    const char *sequences[] = {"\x1b[A",
                               "\x1b[B",
                               "\x1b[C",
                               "\x1b[D",
                               "\x1bOA",
                               "\x1bOB",
                               "\x1bOC",
                               "\x1bOD",
                               "\x1b[[A",
                               "\x1b[[B",
                               "\x1b[[C",
                               "\x1b[[D",
                               "\x1b[[E",
                               "\x1bOP",
                               "\x1bOQ",
                               "\x1bOR",
                               "\x1bOS",
                               "\x1b[11~",
                               "\x1b[12~",
                               "\x1b[13~",
                               "\x1b[14~",
                               "\x1b[15~",
                               "\x1b[17~",
                               "\x1b[18~",
                               "\x1b[19~",
                               "\x1b[20~",
                               "\x1b[21~",
                               "\x1b[23~",
                               "\x1b[24~",
                               "\x1b[?25h",
                               "\x1b[999z",
                               "\x1b b",
                               "\x1b"
                               "b",
                               "\x1b]B123\007",
                               "\x1bPB123\x1b\\",
                               "\x1bNB",
                               "\x1b[\003B"};
    for (unsigned s = 0; s < sizeof sequences / sizeof sequences[0]; s++) {
        int len = (int)strlen(sequences[s]);
        for (int split = 0; split <= len; split++) {
            p = (struct bp_tty_parser){0};
            quit = 0;
            n = tty_decode(&p, (const unsigned char *)sequences[s], split, 0, keys, 256, &quit);
            // Empty poll before the deadline must never turn a prefix into quit.
            n += tty_decode(&p, NULL, 0, 1000000, keys + n, 256 - n, &quit);
            n += tty_decode(&p, (const unsigned char *)sequences[s] + split, len - split, 2000000,
                            keys + n, 256 - n, &quit);
            n += tty_decode(&p, NULL, 0, 2 * BP_TTY_ESCAPE_NS, keys + n, 256 - n, &quit);
            ok &= !quit && p.state == TTY_IDLE && n == (s < 8 ? 1 : 0);
            if (n == 1)
                ok &= keys[0].key == (s % 4 == 0   ? SDLK_UP
                                      : s % 4 == 1 ? SDLK_DOWN
                                      : s % 4 == 2 ? SDLK_RIGHT
                                                   : SDLK_LEFT);
        }
        p = (struct bp_tty_parser){0};
        quit = 0;
        n = 0;
        for (int i = 0; i < len; i++)
            n += tty_decode(&p, (const unsigned char *)sequences[s] + i, 1, i * 1000000, keys + n,
                            256 - n, &quit);
        ok &= !quit && p.state == TTY_IDLE && n == (s < 8 ? 1 : 0);
    }
    // CSI/SS3/string prefixes survive arbitrarily long gaps without a quit.
    const char *prefixes[] = {"\x1b[", "\x1b[1;", "\x1bO", "\x1b[[", "\x1b]B123", "\x1b "};
    for (unsigned i = 0; i < sizeof prefixes / sizeof prefixes[0]; i++) {
        p = (struct bp_tty_parser){0};
        quit = 0;
        n = tty_decode(&p, (const unsigned char *)prefixes[i], (int)strlen(prefixes[i]), 0, keys,
                       256, &quit);
        n += tty_decode(&p, NULL, 0, 100 * BP_TTY_ESCAPE_NS, keys + n, 256 - n, &quit);
        ok &= n == 0 && !quit && p.state != TTY_IDLE;
        const unsigned char tail = i == 4 ? 7 : 'B';
        n = tty_decode(&p, &tail, 1, 100 * BP_TTY_ESCAPE_NS + 1, keys, 256, &quit);
        ok &= !quit && p.state == TTY_IDLE && n == (i == 0 || i == 2);
        if (n)
            ok &= keys[0].key == SDLK_DOWN;
        // A new deliberate Esc must still leave an unfinished sequence.
        p = (struct bp_tty_parser){0};
        n = tty_decode(&p, (const unsigned char *)prefixes[i], (int)strlen(prefixes[i]), 0, keys,
                       256, &quit);
        n += tty_decode(&p, (const unsigned char *)"\x1b", 1, 1000000, keys + n, 256 - n, &quit);
        ok &= n == 0 && !quit;
        n = tty_decode(&p, NULL, 0, BP_TTY_ESCAPE_NS + 1000000, keys, 256, &quit);
        ok &= n == 1 && keys[0].key == SDLK_ESCAPE && !quit;
    }
    // Long bursts at every read size, including the real 64-byte boundary.
    unsigned char burst[1536];
    for (int i = 0; i < 512; i++)
        memcpy(burst + i * 3, "\x1b[B", 3);
    for (int chunk = 1; chunk <= 129; chunk++) {
        p = (struct bp_tty_parser){0};
        quit = 0;
        int total = 0;
        for (int offset = 0; offset < (int)sizeof burst; offset += chunk) {
            int size = (int)sizeof burst - offset;
            if (size > chunk)
                size = chunk;
            n = tty_decode(&p, burst + offset, size, offset, keys, 256, &quit);
            total += n;
            for (int i = 0; i < n; i++)
                ok &= keys[i].key == SDLK_DOWN;
        }
        ok &= total == 512 && !quit && p.state == TTY_IDLE;
    }
    // Output exhaustion must still consume a trailing prefix, never leak B.
    p = (struct bp_tty_parser){0};
    quit = 0;
    n = tty_decode(&p, (const unsigned char *)" b\x1b[", 4, 0, keys, 1, &quit);
    ok &= n == 1;
    n = tty_decode(&p, (const unsigned char *)"B", 1, 1000000, keys, 1, &quit);
    ok &= n == 1 && keys[0].key == SDLK_DOWN && !quit;
    p = (struct bp_tty_parser){0};
    n = tty_decode(&p, (const unsigned char *)" bB1-=\x7f\r\t", 9, 0, keys, 256, &quit);
    ok &= n == 9 && keys[0].key == SDLK_SPACE && keys[1].key == SDLK_B &&
          keys[1].mod == SDL_KMOD_NONE && keys[2].key == SDLK_B && keys[2].mod == SDL_KMOD_LSHIFT &&
          keys[3].key == SDLK_1 && keys[4].key == SDLK_MINUS && keys[5].key == SDLK_EQUALS &&
          keys[6].key == SDLK_BACKSPACE && keys[7].key == SDLK_RETURN && keys[8].key == SDLK_TAB;
    n = tty_decode(&p, (const unsigned char *)"\x1b[Z", 3, 0, keys, 256, &quit);
    ok &= n == 1 && keys[0].key == SDLK_TAB && keys[0].mod == SDL_KMOD_LSHIFT;
    n = tty_decode(&p, (const unsigned char *)"\x03", 1, 0, keys, 256, &quit);
    ok &= n == 0 && quit;
    return ok;
}
static VkResult VKAPI_CALL kms_test_wait(VkDevice device, VkSwapchainKHR chain, uint64_t id,
                                         uint64_t timeout) {
    (void)device;
    (void)chain;
    (void)id;
    (void)timeout;
    return VK_SUCCESS;
}
int bp_test_kms_feedback(void) {
    bp_display d = {0};
    struct bp_kms k = {0};
    d.k = &k;
    d.nreq = 3;
    k.refresh_ns = 4000000;
    k.wait = kms_test_wait;
    atomic_init(&k.sequence_failed, 0);
    atomic_init(&d.overflow, 0);
    atomic_init(&d.output_generation, 1);
    pthread_cond_init(&k.slot, NULL);
    struct bp_request r = {.id = 1};
    kms_complete(&d, &r, 2, 0, 0);
    int ok = !kms_timing_ready(&d);
    kms_complete(&d, &r, 1, 100, 400000000);
    ok &= kms_timing_ready(&d) && k.last_seq == 100;
    kms_complete(&d, &r, 2, 0, 0);
    ok &= !kms_timing_ready(&d);
    kms_complete(&d, &r, 1, 100, 400000000);
    ok &= kms_timing_ready(&d) && d.feedback[3].discarded;
    // Review counterexample: actual flips 100,103, sampled at 102,103. No gap
    // in accepted samples, but the delayed first sample is independently suspect.
    k.last_seq = 0;
    d.read = d.write = 0;
    r.present_return_ns = (100 - d.nreq) * (int64_t)k.refresh_ns;
    kms_complete(&d, &r, 1, 102, 102 * (int64_t)k.refresh_ns);
    r.present_return_ns = (103 - d.nreq) * (int64_t)k.refresh_ns;
    kms_complete(&d, &r, 1, 103, 103 * (int64_t)k.refresh_ns);
    ok &= k.skipped == 0 && k.attribution_suspect == 1;
    // Both signs, and the strict half-refresh boundary.
    r.present_return_ns =
        104 * (int64_t)k.refresh_ns - (d.nreq * (int64_t)k.refresh_ns + k.refresh_ns / 2);
    kms_complete(&d, &r, 1, 104, 104 * (int64_t)k.refresh_ns);
    ok &= k.attribution_suspect == 1;
    r.present_return_ns =
        105 * (int64_t)k.refresh_ns - (d.nreq * (int64_t)k.refresh_ns - k.refresh_ns / 2 - 1);
    kms_complete(&d, &r, 1, 105, 105 * (int64_t)k.refresh_ns);
    ok &= k.attribution_suspect == 2;
    pthread_cond_destroy(&k.slot);
    return ok;
}

// Input-only poll fixture: SDL's event queue, no video/audio subsystem, terminal,
// Vulkan device or window. The real Go PollEvents can exercise a quiet poll too.
bp_display *bp_test_poll_open(void) {
    if (!SDL_InitSubSystem(SDL_INIT_EVENTS))
        return NULL;
    bp_display *d = calloc(1, sizeof *d);
    struct bp_kms *k = calloc(1, sizeof *k);
    if (!d || !k) {
        free(d);
        free(k);
        SDL_QuitSubSystem(SDL_INIT_EVENTS);
        return NULL;
    }
    d->kms = 1;
    d->k = k;
    k->tty = -1;
    pthread_mutex_init(&d->feedback_lock, NULL);
    return d;
}
void bp_test_poll_close(bp_display *d) {
    free(d->keys.extra);
    pthread_mutex_destroy(&d->feedback_lock);
    free(d->k);
    free(d);
    SDL_QuitSubSystem(SDL_INIT_EVENTS);
}
int bp_test_poll_key(int key, int mods, int repeat) {
    SDL_Event e = {0};
    e.type = SDL_EVENT_KEY_DOWN;
    e.key.key = (SDL_Keycode)key;
    e.key.mod = ((mods & 1) ? SDL_KMOD_LSHIFT : 0) | ((mods & 2) ? SDL_KMOD_LCTRL : 0) |
                ((mods & 4) ? SDL_KMOD_LALT : 0) | ((mods & 8) ? SDL_KMOD_LGUI : 0);
    e.key.repeat = repeat;
    return SDL_PushEvent(&e);
}
int bp_test_poll_audio(int kind, int recording) {
    SDL_Event e = {0};
    e.type = kind == 0   ? SDL_EVENT_AUDIO_DEVICE_ADDED
             : kind == 1 ? SDL_EVENT_AUDIO_DEVICE_REMOVED
                         : SDL_EVENT_AUDIO_DEVICE_FORMAT_CHANGED;
    e.adevice.recording = recording;
    return SDL_PushEvent(&e);
}
