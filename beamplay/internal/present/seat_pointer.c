// Direct-mode pointer. libseat borrows devices from the login session and
// handles revocation. The player continues to take all keys from the terminal.
#include "seat_pointer.h"
#include <errno.h>
#include <fcntl.h>
#include <libinput.h>
#include <libseat.h>
#include <libudev.h>
#include <linux/input-event-codes.h>
#include <math.h>
#include <poll.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

struct borrowed {
    int fd, id;
    struct borrowed *next;
};
struct bp_seat_pointer {
    struct udev *udev;
    struct libseat *seat;
    struct libinput *input;
    struct borrowed *devices;
    int active, assigned, width, height, failed;
    double x, y;
};

static int pointer_open_device(const char *path, int flags, void *data) {
    struct bp_seat_pointer *p = data;
    struct stat st;
    if (!p->active || stat(path, &st) != 0 || !S_ISCHR(st.st_mode))
        return -EACCES;
    struct udev_device *dev = udev_device_new_from_devnum(p->udev, 'c', st.st_rdev);
    if (!dev)
        return -ENODEV;
    int pointer = udev_device_get_property_value(dev, "ID_INPUT_MOUSE") ||
                  udev_device_get_property_value(dev, "ID_INPUT_TOUCHPAD") ||
                  udev_device_get_property_value(dev, "ID_INPUT_TRACKBALL");
    udev_device_unref(dev);
    if (!pointer)
        return -ENODEV;
    struct borrowed *b = calloc(1, sizeof *b);
    if (!b)
        return -ENOMEM;
    b->id = libseat_open_device(p->seat, path, &b->fd);
    if (b->id < 0) {
        int err = errno;
        fprintf(
            stderr,
            "event=kms_pointer access=denied device=%s reason=%s; use the active local console login with seat device access\n",
            path, strerror(err));
        free(b);
        return -err;
    }
    int current = fcntl(b->fd, F_GETFL);
    if (current < 0 || fcntl(b->fd, F_SETFL, current | (flags & O_NONBLOCK)) < 0) {
        int err = errno;
        libseat_close_device(p->seat, b->id);
        close(b->fd);
        free(b);
        return -err;
    }
    b->next = p->devices;
    p->devices = b;
    return b->fd;
}
static void pointer_close_device(int fd, void *data) {
    struct bp_seat_pointer *p = data;
    struct borrowed **link = &p->devices;
    while (*link && (*link)->fd != fd)
        link = &(*link)->next;
    if (*link) {
        struct borrowed *b = *link;
        *link = b->next;
        libseat_close_device(p->seat, b->id);
        close(fd);
        free(b);
    }
}
static const struct libinput_interface pointer_ops = {pointer_open_device, pointer_close_device};

static void enable(struct libseat *seat, void *data) {
    struct bp_seat_pointer *p = data;
    p->seat = seat;
    p->active = 1;
    if (p->assigned && libinput_resume(p->input) < 0)
        fprintf(stderr, "event=kms_pointer resume=failed; keyboard remains available\n");
}
static void disable(struct libseat *seat, void *data) {
    struct bp_seat_pointer *p = data;
    p->active = 0;
    if (p->assigned)
        libinput_suspend(p->input);
    libseat_disable_seat(seat);
}
static const struct libseat_seat_listener listener = {enable, disable};

void bp_pointer_close(struct bp_seat_pointer *p) {
    if (!p)
        return;
    if (p->input)
        libinput_unref(p->input);
    if (p->seat)
        libseat_close_seat(p->seat);
    if (p->udev)
        udev_unref(p->udev);
    free(p);
}

struct bp_seat_pointer *bp_pointer_open(int width, int height) {
    struct bp_seat_pointer *p = calloc(1, sizeof *p);
    if (!p)
        return NULL;
    p->udev = udev_new();
    if (!p->udev || !(p->seat = libseat_open_seat(&listener, p)))
        goto fail;
    p->input = libinput_udev_create_context(&pointer_ops, p, p->udev);
    if (!p->input)
        goto fail;
    p->width = width;
    p->height = height;
    p->x = width / 2;
    p->y = height / 2;
    return p;
fail:
    fprintf(
        stderr,
        "event=kms_pointer unavailable: %s; start from the active local text login with LIBSEAT_BACKEND=logind. Keyboard controls remain available.\n",
        strerror(errno));
    bp_pointer_close(p);
    return NULL;
}

static int pointer_event(struct bp_seat_pointer *p, struct libinput_event *e, bp_input_event *out) {
    enum libinput_event_type type = libinput_event_get_type(e);
    if (type < LIBINPUT_EVENT_POINTER_MOTION || type > LIBINPUT_EVENT_POINTER_SCROLL_CONTINUOUS)
        return 0;
    struct libinput_event_pointer *v = libinput_event_get_pointer_event(e);
    bp_input_event o = {0};
    switch (type) {
    case LIBINPUT_EVENT_POINTER_MOTION:
        p->x += libinput_event_pointer_get_dx(v);
        p->y += libinput_event_pointer_get_dy(v);
        o.kind = BP_INPUT_MOVE;
        break;
    case LIBINPUT_EVENT_POINTER_MOTION_ABSOLUTE:
        p->x = libinput_event_pointer_get_absolute_x_transformed(v, p->width);
        p->y = libinput_event_pointer_get_absolute_y_transformed(v, p->height);
        o.kind = BP_INPUT_MOVE;
        break;
    case LIBINPUT_EVENT_POINTER_BUTTON:
        switch (libinput_event_pointer_get_button(v)) {
        case BTN_LEFT:
            o.button = 1;
            break;
        case BTN_MIDDLE:
            o.button = 2;
            break;
        case BTN_RIGHT:
            o.button = 3;
            break;
        default:
            return 0;
        }
        o.kind = libinput_event_pointer_get_button_state(v) == LIBINPUT_BUTTON_STATE_PRESSED
                     ? BP_INPUT_DOWN
                     : BP_INPUT_UP;
        break;
    case LIBINPUT_EVENT_POINTER_SCROLL_WHEEL:
    case LIBINPUT_EVENT_POINTER_SCROLL_FINGER:
    case LIBINPUT_EVENT_POINTER_SCROLL_CONTINUOUS:
        if (!libinput_event_pointer_has_axis(v, LIBINPUT_POINTER_AXIS_SCROLL_VERTICAL))
            return 0;
        o.dy = -libinput_event_pointer_get_scroll_value(v, LIBINPUT_POINTER_AXIS_SCROLL_VERTICAL);
        if (!o.dy)
            return 0;
        o.kind = BP_INPUT_WHEEL;
        break;
    default:
        return 0; // legacy axis events duplicate the newer scroll events
    }
    p->x = fmin(p->width - 1, fmax(0, p->x));
    p->y = fmin(p->height - 1, fmax(0, p->y));
    o.x = p->x;
    o.y = p->y;
    o.timestamp_ns = libinput_event_pointer_get_time_usec(v) * 1000;
    *out = o;
    return 1;
}

int bp_pointer_read(struct bp_seat_pointer *p, bp_input_event *out, int max) {
    if (!p || p->failed || max <= 0)
        return 0;
    if (libseat_dispatch(p->seat, 0) < 0)
        goto fail;
    if (!p->active)
        return 0;
    if (!p->assigned) {
        if (libinput_udev_assign_seat(p->input, libseat_seat_name(p->seat)) < 0)
            goto fail;
        p->assigned = 1;
        if (!p->devices)
            fprintf(
                stderr,
                "event=kms_pointer no accessible pointing device on this seat; connect a mouse or use the keyboard\n");
    }
    if (libinput_dispatch(p->input) < 0)
        goto fail;
    int n = 0;
    struct libinput_event *e;
    while (n < max && (e = libinput_get_event(p->input))) {
        n += pointer_event(p, e, out + n);
        libinput_event_destroy(e);
    }
    return n;
fail:
    fprintf(
        stderr,
        "event=kms_pointer disabled: seat or pointer dispatch failed; keyboard controls remain available\n");
    if (p->assigned)
        libinput_suspend(p->input);
    p->failed = 1;
    return 0;
}
