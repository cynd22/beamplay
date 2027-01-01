#include "session_guard.h"
#include <errno.h>
#include <fcntl.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <systemd/sd-login.h>
#include <unistd.h>

#define LOGIN "org.freedesktop.login1"
#define MANAGER LOGIN ".Manager"
#define SESSION LOGIN ".Session"
#define ROOT "/org/freedesktop/login1"

static int equals(int (*get)(const char *, char **), const char *id, const char *want) {
    char *value = NULL;
    int r = get(id, &value);
    if (r >= 0)
        r = strcmp(value, want) == 0;
    free(value);
    return r;
}

int verify_console(unsigned vt) {
    char *id = NULL;
    unsigned actual = 0;
    uid_t uid;
    int r = sd_pid_get_session(0, &id);
    if (r >= 0 &&
        (sd_session_get_vt(id, &actual) < 0 || actual != vt || sd_session_get_uid(id, &uid) < 0 ||
         uid != getuid() || equals(sd_session_get_class, id, "user") != 1 ||
         equals(sd_session_get_type, id, "tty") != 1 ||
         equals(sd_session_get_seat, id, "seat0") != 1 || sd_session_is_active(id) != 0))
        r = -EPERM;
    // A detached session can still own this VT even without a controlling
    // process. A new session or a failed lookup is grounds to refuse.
    char **sessions = NULL;
    if (r >= 0) {
        r = sd_seat_get_sessions("seat0", &sessions, NULL, NULL);
        for (int i = 0; sessions && sessions[i]; i++) {
            if (strcmp(sessions[i], id) != 0 &&
                (sd_session_get_vt(sessions[i], &actual) < 0 || actual == vt))
                r = -EBUSY;
            free(sessions[i]);
        }
    }
    free(sessions);
    free(id);
    return r;
}

static int stop_event(sd_bus_message *m, void *userdata, sd_bus_error *error) {
    (void)error;
    session_watch *w = userdata;
    if (sd_bus_message_is_signal(m, MANAGER, "PrepareForSleep"))
        w->reason = "sleep transition";
    else if (sd_bus_message_is_signal(m, SESSION, "Lock"))
        w->reason = "desktop lock requested";
    else if (sd_bus_message_is_signal(m, MANAGER, "SessionRemoved")) {
        const char *id, *path;
        if (sd_bus_message_read(m, "so", &id, &path) <= 0 || strcmp(path, w->path) == 0)
            w->reason = "desktop session went away";
    } else
        w->reason = "login service went away";
    return 0;
}

// Do not lose a lock followed immediately by an unlock, even if the current
// property now reads false. Active changes when the VT switches normally.
static int properties(sd_bus_message *m, void *userdata, sd_bus_error *error) {
    (void)error;
    session_watch *w = userdata;
    const char *interface, *key;
    if (sd_bus_message_read(m, "s", &interface) <= 0)
        goto unknown;
    if (strcmp(interface, SESSION) != 0)
        return 0;
    if (sd_bus_message_enter_container(m, 'a', "{sv}") <= 0)
        goto unknown;
    int r;
    while ((r = sd_bus_message_enter_container(m, 'e', "sv")) > 0) {
        if (sd_bus_message_read(m, "s", &key) <= 0)
            goto unknown;
        if (strcmp(key, "LockedHint") == 0) {
            int locked;
            if (sd_bus_message_read(m, "v", "b", &locked) <= 0)
                goto unknown;
            if (locked)
                w->reason = "desktop locked";
        } else if (strcmp(key, "State") == 0) {
            const char *state;
            if (sd_bus_message_read(m, "v", "s", &state) <= 0)
                goto unknown;
            if (strcmp(state, "closing") == 0)
                w->reason = "desktop logging out";
        } else if (sd_bus_message_skip(m, "v") < 0)
            goto unknown;
        if (sd_bus_message_exit_container(m) < 0)
            goto unknown;
    }
    if (r < 0 || sd_bus_message_exit_container(m) < 0 ||
        sd_bus_message_enter_container(m, 'a', "s") <= 0)
        goto unknown;
    while ((r = sd_bus_message_read(m, "s", &key)) > 0) {
        if (strcmp(key, "LockedHint") == 0)
            goto unknown;
        if (strcmp(key, "State") == 0)
            w->check_state = 1;
    }
    if (r >= 0)
        return 0;
unknown:
    w->reason = "desktop state became unknown";
    return 0;
}

static int watch_signals(session_watch *w) {
    int r = sd_bus_match_signal(w->bus, NULL, LOGIN, w->path, SESSION, "Lock", stop_event, w);
    if (r >= 0)
        r = sd_bus_match_signal(w->bus, NULL, LOGIN, w->path, "org.freedesktop.DBus.Properties",
                                "PropertiesChanged", properties, w);
    if (r >= 0)
        r = sd_bus_match_signal(w->bus, NULL, LOGIN, ROOT, MANAGER, "PrepareForSleep", stop_event,
                                w);
    if (r >= 0)
        r = sd_bus_add_match(
            w->bus, NULL,
            "type='signal',sender='org.freedesktop.DBus',"
            "interface='org.freedesktop.DBus',member='NameOwnerChanged',arg0='" LOGIN "'",
            stop_event, w);
    if (r >= 0)
        r = sd_bus_match_signal(w->bus, NULL, LOGIN, ROOT, MANAGER, "SessionRemoved", stop_event,
                                w);
    if (r >= 0)
        r = sd_bus_match_signal(w->bus, NULL, NULL, "/org/freedesktop/DBus/Local",
                                "org.freedesktop.DBus.Local", "Disconnected", stop_event, w);
    return r;
}

static int drain(session_watch *w) {
    int r;
    while (!w->reason && (r = sd_bus_process(w->bus, NULL)) > 0) {
    }
    if (!w->reason && r >= 0 && w->check_state) {
        char *state = NULL;
        w->check_state = 0;
        r = sd_bus_get_property_string(w->bus, LOGIN, w->path, SESSION, "State", NULL, &state);
        if (r >= 0 && strcmp(state, "closing") == 0)
            w->reason = "desktop logging out";
        free(state);
    }
    return w->reason ? -ECANCELED : r;
}

static int inhibit(session_watch *w) {
    sd_bus_message *reply = NULL;
    int fd;
    int r = sd_bus_call_method(w->bus, LOGIN, ROOT, MANAGER, "Inhibit", NULL, &reply, "ssss",
                               "sleep", "beamplay", "Return the console to the desktop", "delay");
    if (r >= 0)
        r = sd_bus_message_read(reply, "h", &fd);
    if (r > 0 && (w->inhibitor = fcntl(fd, F_DUPFD_CLOEXEC, 3)) < 0)
        r = -errno;
    sd_bus_message_unref(reply);
    return r == 0 ? -EBADMSG : r;
}

// Older libsystemd versions need the numeric PID path.
extern int sd_pidfd_get_session(int, char **) __attribute__((weak));
extern int sd_pidfd_get_owner_uid(int, uid_t *) __attribute__((weak));

int peer_pidfd(int socket, int *fd) {
    *fd = -1;
#ifdef SO_PEERPIDFD
    if (sd_pidfd_get_session) {
        socklen_t size = sizeof(*fd);
        if (getsockopt(socket, SOL_SOCKET, SO_PEERPIDFD, fd, &size) < 0) {
            if (errno != ENOPROTOOPT && errno != EOPNOTSUPP && errno != ENOSYS)
                return -errno;
            *fd = -1;
        }
    }
#endif
    return 0;
}

static int sender_session(int pid, int pidfd, char **id) {
    int r = -EOPNOTSUPP;
    if (pidfd >= 0 && sd_pidfd_get_session)
        r = sd_pidfd_get_session(pidfd, id);
    if (r == -EOPNOTSUPP || r == -ENOSYS)
        r = sd_pid_get_session(pid, id);
    // Plasma normally starts its applications under the user manager. Only
    // a missing session permits the display fallback; a dead peer does not.
    if (r != -ENODATA)
        return r;
    uid_t owner;
    r = -EOPNOTSUPP;
    if (pidfd >= 0 && sd_pidfd_get_owner_uid)
        r = sd_pidfd_get_owner_uid(pidfd, &owner);
    if (r == -EOPNOTSUPP || r == -ENOSYS)
        r = sd_pid_get_owner_uid(pid, &owner);
    if (r < 0 || owner != getuid())
        return r < 0 ? r : -EPERM;
    return sd_uid_get_display(owner, id);
}

int desktop_open(session_watch *w, int peer_pid, int pidfd, unsigned foreground, int hold_sleep) {
    w->inhibitor = -1;
    char *id = NULL;
    unsigned vt = 0;
    uid_t uid;
    int locked, sleeping, can_lock;
    w->reason = "cannot identify the sender's graphical login";
    int r = sender_session(peer_pid, pidfd, &id);
    if (r < 0)
        goto out;
    if (sd_session_get_uid(id, &uid) < 0 || uid != getuid() || sd_session_is_remote(id) != 0 ||
        equals(sd_session_get_seat, id, "seat0") != 1 ||
        equals(sd_session_get_class, id, "user") != 1 ||
        (equals(sd_session_get_type, id, "wayland") != 1 &&
         equals(sd_session_get_type, id, "x11") != 1)) {
        r = -EPERM;
        goto out;
    }
    w->reason = "cannot watch the desktop login";
    if ((r = sd_bus_open_system(&w->bus)) < 0 ||
        (r = sd_bus_set_method_call_timeout(w->bus, 1500000)) < 0 ||
        (r = sd_bus_path_encode(ROOT "/session", id, &w->path)) < 0)
        goto out;
    w->reason = NULL;
    if ((r = watch_signals(w)) < 0)
        goto out;
    if (hold_sleep && (r = inhibit(w)) < 0) {
        w->reason = "cannot delay sleep for console cleanup";
        goto out;
    }
    if ((r = sd_bus_get_property_trivial(w->bus, LOGIN, ROOT, MANAGER, "PreparingForSleep", NULL,
                                         'b', &sleeping)) < 0 ||
        (r = sd_bus_get_property_trivial(w->bus, LOGIN, w->path, SESSION, "CanLock", NULL, 'b',
                                         &can_lock)) < 0 ||
        (r = sd_bus_get_property_trivial(w->bus, LOGIN, w->path, SESSION, "LockedHint", NULL, 'b',
                                         &locked)) < 0)
        goto out;
    if (sleeping || !can_lock || locked || sd_session_is_active(id) != 1 ||
        equals(sd_session_get_state, id, "active") != 1 || sd_session_get_vt(id, &vt) < 0 ||
        (!vt || (foreground && vt != foreground))) {
        w->reason = "desktop cannot lock, is locked, inactive, closing, or preparing for sleep";
        r = -EPERM;
        goto out;
    }
    r = drain(w);
out:
    free(id);
    return r;
}

int desktop_events(session_watch *w) {
    int r = sd_bus_wait(w->bus, 100000);
    if (r == -EINTR)
        return 0;
    return r < 0 ? r : drain(w);
}

void desktop_close(session_watch *w) {
    if (w->inhibitor >= 0)
        close(w->inhibitor);
    sd_bus_close_unref(w->bus);
    free(w->path);
}
