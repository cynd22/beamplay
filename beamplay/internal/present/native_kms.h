// Direct-to-display backend: the player owns the monitor through
// VK_KHR_display (Mesa drives KMS itself), with no window and no compositor
// between a present and the flip. Included at the end of native.c so it
// shares that file's statics. Compiled only: it needs to be the DRM master,
// so it runs from a text VT, never inside the desktop session or in tests.
//
// What replaces the Wayland pieces:
//  - presentation feedback: every present carries a present id; one thread
//    blocks in vkWaitForPresentKHR for the oldest id in flight and, when the
//    flip has happened, reads the kernel's vblank sequence and timestamp for
//    the CRTC (the same read-only ioctl the sequence probe uses).
//  - the window: none. The swapchain is the mode's size and never resizes.
//  - keys: the controlling terminal in raw mode (Esc, letters, digits, arrows).
//  - VT switching is held while the display is ours (see kms_tty_open).

// One direct display per process: the Vulkan hooks have no other way to find it.
bp_display *kms_owner;

// --- swapchain capture -------------------------------------------------------
// libplacebo owns the swapchain; the feedback thread needs its handle, and
// must never be inside vkWaitForPresentKHR on a chain that is being retired.
static void kms_retire_chain(bp_display *d, VkSwapchainKHR chain) {
    struct bp_kms *k = d->k;
    pthread_mutex_lock(&d->feedback_lock);
    if (chain == VK_NULL_HANDLE || k->swapchain == chain)
        k->swapchain = VK_NULL_HANDLE;
    pthread_cond_broadcast(&k->work);
    while (k->waiting)
        pthread_cond_wait(&k->idle, &d->feedback_lock);
    pthread_mutex_unlock(&d->feedback_lock);
}
static VKAPI_ATTR VkResult VKAPI_CALL kms_create_swapchain(VkDevice device,
                                                           const VkSwapchainCreateInfoKHR *info,
                                                           const VkAllocationCallbacks *alloc,
                                                           VkSwapchainKHR *out) {
    PFN_vkCreateSwapchainKHR real =
        (PFN_vkCreateSwapchainKHR)vkGetDeviceProcAddr(device, "vkCreateSwapchainKHR");
    if (!real)
        return VK_ERROR_INITIALIZATION_FAILED;
    bp_display *d = kms_owner;
    if (d)
        kms_retire_chain(d, VK_NULL_HANDLE); // creation retires info->oldSwapchain
    VkResult result = real(device, info, alloc, out);
    if (d && result == VK_SUCCESS) {
        pthread_mutex_lock(&d->feedback_lock);
        d->k->swapchain = *out;
        pthread_mutex_unlock(&d->feedback_lock);
    }
    return result;
}
static VKAPI_ATTR void VKAPI_CALL kms_destroy_swapchain(VkDevice device, VkSwapchainKHR chain,
                                                        const VkAllocationCallbacks *alloc) {
    PFN_vkDestroySwapchainKHR real =
        (PFN_vkDestroySwapchainKHR)vkGetDeviceProcAddr(device, "vkDestroySwapchainKHR");
    if (kms_owner)
        kms_retire_chain(kms_owner, chain);
    if (real)
        real(device, chain, alloc);
}
static PFN_vkVoidFunction kms_hook_proc(const char *name) {
    if (!kms_owner)
        return NULL;
    if (!strcmp(name, "vkCreateSwapchainKHR"))
        return (PFN_vkVoidFunction)kms_create_swapchain;
    if (!strcmp(name, "vkDestroySwapchainKHR"))
        return (PFN_vkVoidFunction)kms_destroy_swapchain;
    return NULL;
}

// --- present ids -------------------------------------------------------------
// Render thread, inside native_present: chain this frame's id onto the
// present. The copies live in the caller's frame for the duration of the call.
static const VkPresentInfoKHR *kms_present_info(bp_display *d, const VkPresentInfoKHR *info,
                                                VkPresentInfoKHR *copy, VkPresentIdKHR *pid,
                                                uint64_t *id) {
    if (!d->k->wait || !d->frame_request || !info || info->swapchainCount != 1)
        return info;
    *id = d->frame_request->id;
    *pid = (VkPresentIdKHR){.sType = VK_STRUCTURE_TYPE_PRESENT_ID_KHR,
                            .pNext = info->pNext,
                            .swapchainCount = 1,
                            .pPresentIds = id};
    *copy = *info;
    copy->pNext = pid;
    return copy;
}
static void kms_complete(bp_display *d, struct bp_request *r, int shown, uint64_t seq, int64_t ns);
// Render thread, after vkQueuePresentKHR returned: the id is now waitable.
static void kms_presented(bp_display *d, VkResult result) {
    struct bp_kms *k = d->k;
    pthread_mutex_lock(&d->feedback_lock);
    struct bp_request *r = d->frame_request;
    if (r && r->proxy && !r->kms_presented) {
        if (result < 0)
            kms_complete(d, r, 0, 0, 0); // the image was never queued
        else {
            r->kms_presented = 1;
            r->kms_chain = k->swapchain;
            pthread_cond_signal(&k->work);
        }
    }
    pthread_mutex_unlock(&d->feedback_lock);
}

// --- kernel vblank readback --------------------------------------------------
// The connector's CRTC exists only once the driver has set the mode, so it
// is resolved after the first flip, on the read-only fd opened at start.
static int kms_attach(bp_display *d) {
    struct bp_kms *k = d->k;
    if (k->drm_fd < 0 || k->attach_abandoned)
        return 0;
    k->attach_tries++;
    drmModeConnector *c = drmModeGetConnectorCurrent(k->drm_fd, k->connector);
    drmModeEncoder *e = c && c->encoder_id ? drmModeGetEncoder(k->drm_fd, c->encoder_id) : NULL;
    drmModeCrtc *crtc = e && e->crtc_id ? drmModeGetCrtc(k->drm_fd, e->crtc_id) : NULL;
    int ok = crtc && crtc->mode_valid && crtc->mode.hdisplay == d->output_width &&
             crtc->mode.vdisplay == d->output_height;
    if (ok) {
        k->crtc = crtc->crtc_id;
        fprintf(stderr, "event=kms_sequence connector=%u crtc=%u mode=%ux%u@%u\n", k->connector,
                k->crtc, crtc->mode.hdisplay, crtc->mode.vdisplay, crtc->mode.vrefresh);
    }
    if (crtc)
        drmModeFreeCrtc(crtc);
    if (e)
        drmModeFreeEncoder(e);
    if (c)
        drmModeFreeConnector(c);
    if (!ok && k->attach_tries >= 200) {
        k->attach_abandoned = 1;
        fprintf(
            stderr,
            "event=kms_sequence abandoned=true restart_required=true reason=crtc_attachment_exhausted attempts=%d\n",
            k->attach_tries);
    }
    return ok;
}
static int kms_sample(bp_display *d, uint64_t *seq, int64_t *ns) {
    struct bp_kms *k = d->k;
    if (!k->crtc && !kms_attach(d))
        return 0;
    struct drm_crtc_get_sequence s = {.crtc_id = k->crtc};
    if (drmIoctl(k->drm_fd, DRM_IOCTL_CRTC_GET_SEQUENCE, &s) || !s.active || !s.sequence ||
        s.sequence_ns <= 0)
        return 0;
    *seq = s.sequence;
    *ns = s.sequence_ns;
    return 1;
}

// --- feedback ----------------------------------------------------------------
// feedback_lock held. shown: 0 never displayed (or unknowable), 1 displayed
// with a kernel sequence, 2 displayed but the sequence could not be read.
static void kms_complete(bp_display *d, struct bp_request *r, int shown, uint64_t seq, int64_t ns) {
    struct bp_kms *k = d->k;
    if (shown == 1) {
        atomic_store(&k->sequence_failed, 0); // a transient sample failure can recover
        // This is an independent latency cross-check, not exact flip attribution.
        int64_t latency = ns - r->present_return_ns, expected = (int64_t)d->nreq * k->refresh_ns;
        if (r->present_return_ns && k->refresh_ns &&
            llabs(latency - expected) > k->refresh_ns / 2) {
            k->attribution_suspect++;
            // Real runs flag the first three presents during the mode-set delay.
            // Bound stderr work under feedback_lock; kms_stop reports the full count.
            if (k->attribution_suspect <= 3)
                fprintf(
                    stderr,
                    "event=kms_attribution_suspect reason=\"attribution suspect\" present_id=%llu sampled_sequence=%llu return_to_sample_ns=%lld expected_ns=%lld deviation_ns=%lld\n",
                    (unsigned long long)r->id, (unsigned long long)seq, (long long)latency,
                    (long long)expected, (long long)(latency - expected));
        }
    }
    bp_feedback f = {.present_id = r->id,
                     .submit_ns = r->submit_ns,
                     .submit_return_ns = r->submit_return_ns,
                     .present_call_ns = r->present_call_ns,
                     .output_generation = atomic_load(&d->output_generation)};
    wake_fields(&f, r);
    r->freed = (struct bp_wake){.dispatch_ns = monotonic_ns(), .present_id = r->id};
    if (shown == 1 && seq > k->last_seq) {
        // This is the CURRENT sequence sampled after the flip, not the flip's
        // recorded sequence. Changing readback delay can invent OR hide misses
        // (including their burst timing); RT priority only reduces that risk.
        if (k->last_seq && seq > k->last_seq + 1)
            k->skipped += seq - k->last_seq - 1;
        k->last_seq = seq;
        f.msc = seq;
        f.ns = ns;
        f.refresh = k->refresh_ns;
        f.hardware = 1;
        f.vsync = 1;
        f.output_verified = 1;
        r->freed.scanout_ns = ns;
        SDL_strlcpy(f.output_reason, "direct display: sampled kernel refresh sequence",
                    sizeof f.output_reason);
    } else if (shown == 2) {
        // No hardware time: the clock refuses the beam until this recovers.
        f.ns = monotonic_ns();
        f.refresh = k->refresh_ns;
        atomic_store(&k->sequence_failed, 1);
        SDL_strlcpy(f.output_reason, "direct display: kernel vblank sequence unreadable",
                    sizeof f.output_reason);
    } else {
        // Not displayed, or two presents read back the same refresh (the earlier
        // one was read late): no usable time for this one.
        f.discarded = 1;
        k->dropped++;
    }
    push_feedback(d, f);
    r->proxy = NULL;
    r->kms_presented = 0;
    pthread_cond_broadcast(&k->slot);
}
void *kms_feedback_thread(void *p) {
    bp_display *d = p;
    struct bp_kms *k = d->k;
    char priority[256];
    int ok = bp_thread_priority(2, priority, sizeof priority);
    fprintf(stderr, "event=thread_priority thread=kms_feedback ok=%d %s\n", ok, priority);
    pthread_mutex_lock(&d->feedback_lock);
    while (!k->stop) {
        struct bp_request *r = NULL;
        for (int i = 0; i < d->nreq; i++) {
            struct bp_request *c = &d->requests[i];
            if (c->proxy && c->kms_presented && (!r || c->id < r->id))
                r = c;
        }
        if (!r) {
            pthread_cond_wait(&k->work, &d->feedback_lock);
            continue;
        }
        if (!k->wait || k->swapchain == VK_NULL_HANDLE || r->kms_chain != k->swapchain) {
            kms_complete(d, r, 0, 0, 0);
            continue;
        }
        uint64_t id = r->id;
        VkSwapchainKHR chain = k->swapchain;
        VkDevice device = d->vk->device;
        k->waiting = 1;
        pthread_mutex_unlock(&d->feedback_lock);
        // Short slices so close and swapchain retirement never wait long on us.
        VkResult result = k->wait(device, chain, id, 20000000);
        int flipped = result == VK_SUCCESS || result == VK_SUBOPTIMAL_KHR;
        uint64_t seq = 0;
        int64_t ns = 0;
        int sampled = flipped && kms_sample(d, &seq, &ns);
        pthread_mutex_lock(&d->feedback_lock);
        k->waiting = 0;
        pthread_cond_broadcast(&k->idle);
        if (result == VK_TIMEOUT) {
            if (monotonic_ns() - r->present_call_ns < 1000000000)
                continue;
            // A second without a flip is a dead display, not a late frame.
            k->timeouts++;
            atomic_store(&d->overflow, 1);
            kms_complete(d, r, 0, 0, 0);
            continue;
        }
        if (!flipped) {
            fprintf(stderr, "event=kms_feedback_error VkResult=%d present_id=%llu\n", result,
                    (unsigned long long)id);
            atomic_store(&d->overflow, 1);
            kms_complete(d, r, 0, 0, 0);
            continue;
        }
        k->presents++;
        kms_complete(d, r, sampled ? 1 : 2, seq, ns);
    }
    pthread_mutex_unlock(&d->feedback_lock);
    return NULL;
}
// Render thread: wait for a free slot (the feedback thread frees them).
static int kms_wait_feedback(bp_display *d, int timeout_us) {
    struct bp_kms *k = d->k;
    struct timespec until;
    clock_gettime(CLOCK_MONOTONIC, &until);
    until.tv_nsec += (long)timeout_us * 1000;
    if (until.tv_nsec >= 1000000000) {
        until.tv_sec++;
        until.tv_nsec -= 1000000000;
    }
    pthread_mutex_lock(&d->feedback_lock);
    while (!slot_free(d) && !atomic_load(&d->overflow))
        if (pthread_cond_timedwait(&k->slot, &d->feedback_lock, &until))
            break;
    int has_slot = slot_free(d);
    pthread_mutex_unlock(&d->feedback_lock);
    return has_slot ? 1 : atomic_load(&d->overflow) ? -1 : 0;
}
static int kms_timing_ready(bp_display *d) {
    return d->k->wait && !atomic_load(&d->overflow) && !atomic_load(&d->k->sequence_failed);
}

// --- keyboard: the controlling terminal --------------------------------------
struct bp_tty_key {
    SDL_Keycode key;
    SDL_Keymod mod;
};
enum { TTY_IDLE, TTY_ESC, TTY_CSI, TTY_SS3, TTY_INTERMEDIATE, TTY_STRING };
// 30 ms is ~30 input polls: enough for a local VT sequence split over reads,
// while standalone Esc still leaves promptly. No timeout on incomplete CSI,
// SS3 or strings: dropping their state would turn a delayed B into beam-on.
#define BP_TTY_ESCAPE_NS 30000000LL
// Recognise only exact navigation sequences. Parameters longer than this
// small allowlist remain invalid until the final byte; never reset on overflow.
static SDL_Keycode tty_navigation(const struct bp_tty_parser *p, unsigned char c, SDL_Keymod *mod) {
    if (p->state != TTY_CSI && p->state != TTY_SS3)
        return 0;
    if (p->parameters) {
        if (p->state != TTY_CSI)
            return 0;
        if (c == '~' && p->parameters == 1)
            switch (p->parameter[0]) {
            case '1':
            case '7':
                return SDLK_HOME;
            case '4':
            case '8':
                return SDLK_END;
            case '5':
                return SDLK_PAGEUP;
            case '6':
                return SDLK_PAGEDOWN;
            }
        if (p->parameters != 3 || p->parameter[0] != '1' || p->parameter[1] != ';' || c < 'A' ||
            c > 'D')
            return 0;
        if (p->parameter[2] == '2')
            *mod = SDL_KMOD_LSHIFT;
        else if (p->parameter[2] == '5')
            *mod = SDL_KMOD_LCTRL;
        else
            return 0; // including Alt combinations
    }
    if (p->state == TTY_CSI && !p->parameters && c == 'Z') {
        *mod = SDL_KMOD_LSHIFT;
        return SDLK_TAB;
    }
    // rxvt sends CSI a/b/c/d for Shift+arrows, SS3 a/b/c/d for Ctrl.
    if (!p->parameters && c >= 'a' && c <= 'd') {
        *mod = p->state == TTY_CSI ? SDL_KMOD_LSHIFT : SDL_KMOD_LCTRL;
        c -= 32;
    }
    switch (c) {
    case 'A':
        return SDLK_UP;
    case 'B':
        return SDLK_DOWN;
    case 'C':
        return SDLK_RIGHT;
    case 'D':
        return SDLK_LEFT;
    case 'H':
        return SDLK_HOME;
    case 'F':
        return SDLK_END;
    }
    return 0;
}
static int tty_decode(struct bp_tty_parser *p, const unsigned char *b, int n, int64_t now,
                      struct bp_tty_key *out, int max, int *quit) {
    int count = 0;
    if (p->state == TTY_ESC && now - p->escape_ns >= BP_TTY_ESCAPE_NS) {
        p->state = TTY_IDLE;
        if (max > 0)
            out[count++] = (struct bp_tty_key){.key = SDLK_ESCAPE};
    }
    // Always consume ALL bytes, even if output is full, to retain parser state.
    for (int i = 0; i < n; i++) {
        unsigned char c = b[i];
        SDL_Keycode key = 0;
        SDL_Keymod mod = SDL_KMOD_NONE;
        // A fresh Esc cancels an unfinished sequence and starts a new deadline:
        // Esc must still leave after malformed input. Esc + backslash also ends
        // a control string here, consuming both bytes without emitting a key.
        if (c == 0x1b) {
            p->state = TTY_ESC;
            p->escape_ns = now;
            continue;
        }
        if (p->state == TTY_STRING) {
            if (c == 7)
                p->state = TTY_IDLE;
            continue;
        }
        if (p->state == TTY_ESC) {
            p->parameters = 0;
            if (c == '[')
                p->state = TTY_CSI;
            else if (c == 'O' || c == 'N') {
                p->state = TTY_SS3;
                p->parameters = c == 'N' ? 4 : 0;
            } else if (c == ']' || c == 'P' || c == 'X' || c == '^' || c == '_')
                p->state = TTY_STRING;
            else if (c >= 0x20 && c <= 0x2f)
                p->state = TTY_INTERMEDIATE;
            else
                p->state = TTY_IDLE; // unknown/Alt sequence: swallow its final too
            continue;
        }
        if (p->state == TTY_CSI || p->state == TTY_SS3 || p->state == TTY_INTERMEDIATE) {
            if (p->state == TTY_CSI && c == '[' && !p->parameters) {
                p->parameters = 4;
                continue;
            } // Linux F1-F5
            if (c >= 0x40 && c <= 0x7e) {
                key = tty_navigation(p, c, &mod);
                p->state = TTY_IDLE;
            } else {
                if (p->parameters < 3)
                    p->parameter[p->parameters++] = c;
                else
                    p->parameters = 4; // saturate: unknown/overlong sequences stay swallowed
                continue;
            }
        } else if (c == 0x03) {
            *quit = 1;
            continue;
        } else if (c == 0x7f || c == 0x08)
            key = SDLK_BACKSPACE;
        else if (c == '\r' || c == '\n')
            key = SDLK_RETURN;
        else if (c == '\t')
            key = SDLK_TAB;
        else if (c >= 'A' && c <= 'Z') {
            key = (SDL_Keycode)(c + 32);
            mod = SDL_KMOD_LSHIFT;
        } else if (c >= 0x20 && c < 0x7f)
            key = (SDL_Keycode)c;
        // Ctrl+B is not a literal beam press: plain-player bindings ignore modifiers.
        else if (c >= 1 && c <= 26 && c != 2) {
            key = (SDL_Keycode)('a' + c - 1);
            mod = SDL_KMOD_LCTRL;
        }
        if (key && count < max)
            out[count++] = (struct bp_tty_key){key, mod};
    }
    return count;
}

// Input thread, from bp_display_poll.
static int kms_poll_keys(bp_display *d, int keys) {
    struct bp_kms *k = d->k;
    if (k->tty < 0)
        return keys;
    unsigned char bytes[64];
    ssize_t n = read(k->tty, bytes, sizeof bytes);
    if (n < 0)
        n = 0;
    struct bp_tty_key decoded[64];
    int quit = 0, count = tty_decode(&k->parser, bytes, (int)n, monotonic_ns(), decoded, 64, &quit);
    if (quit)
        keys |= 1 | (1 << 26);
    for (int i = 0; i < count; i++) {
        SDL_Event e;
        memset(&e, 0, sizeof e);
        e.type = SDL_EVENT_KEY_DOWN;
        e.key.key = decoded[i].key;
        e.key.mod = decoded[i].mod;
        input_push(&d->input, &e);
        keys |= key_push(d, &e);
    }
    return keys;
}

#include "native_kms_fixtures.h"
