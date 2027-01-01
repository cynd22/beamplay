// Drive desktop_open with a private model of logind, including a user-manager
// process with no session. No system bus, lock, or real login is touched.
#include "../session_guard.c"
#include <assert.h>

static int peer_result = -ENODATA, display_exists = 1, locked, active = 1, remote;
static int pid_calls, fd_calls, display_calls, fd_error;
static uid_t owner;
static int owner_error;
static int peer_login(char **id) {
    if (peer_result == 0)
        *id = strdup("direct");
    return peer_result;
}
int sd_pid_get_session(pid_t pid, char **id) {
    assert(pid == 42);
    pid_calls++;
    return peer_login(id);
}
int sd_pidfd_get_session(int fd, char **id) {
    assert(fd == 17);
    fd_calls++;
    return fd_error ? fd_error : peer_login(id);
}
int sd_pid_get_owner_uid(pid_t pid, uid_t *uid) {
    assert(pid == 42);
    *uid = owner;
    return owner_error;
}
int sd_pidfd_get_owner_uid(int fd, uid_t *uid) {
    assert(fd == 17);
    *uid = owner;
    return owner_error;
}
int sd_uid_get_display(uid_t uid, char **id) {
    assert(uid == getuid());
    display_calls++;
    if (!display_exists)
        return -ENODATA;
    *id = strdup("display");
    return 0;
}
int sd_session_get_uid(const char *id, uid_t *uid) {
    assert(strcmp(id, peer_result == 0 ? "direct" : "display") == 0);
    *uid = getuid();
    return 0;
}
int sd_session_is_remote(const char *id) {
    return remote;
}
int sd_session_is_active(const char *id) {
    return active;
}
int sd_session_get_vt(const char *id, unsigned *vt) {
    *vt = 2;
    return 0;
}
int sd_session_get_state(const char *id, char **v) {
    *v = strdup("active");
    return 0;
}
int sd_session_get_class(const char *id, char **v) {
    *v = strdup("user");
    return 0;
}
int sd_session_get_seat(const char *id, char **v) {
    *v = strdup("seat0");
    return 0;
}
int sd_session_get_type(const char *id, char **v) {
    *v = strdup("wayland");
    return 0;
}

int sd_bus_open_system(sd_bus **bus) {
    return sd_bus_new(bus);
}
int sd_bus_match_signal(sd_bus *b, sd_bus_slot **s, const char *sender, const char *path,
                        const char *iface, const char *member, sd_bus_message_handler_t cb,
                        void *p) {
    return 0;
}
int sd_bus_add_match(sd_bus *b, sd_bus_slot **s, const char *match, sd_bus_message_handler_t cb,
                     void *p) {
    return 0;
}
int sd_bus_get_property_trivial(sd_bus *b, const char *dest, const char *path, const char *iface,
                                const char *key, sd_bus_error *e, char type, void *value) {
    assert(type == 'b');
    if (!strcmp(key, "LockedHint"))
        *(int *)value = locked;
    else if (!strcmp(key, "CanLock"))
        *(int *)value = 1;
    else {
        assert(!strcmp(key, "PreparingForSleep"));
        *(int *)value = 0;
    }
    return 0;
}
int sd_bus_process(sd_bus *b, sd_bus_message **m) {
    return 0;
}

static void check(int fd, int expected, int fallback) {
    session_watch w = {0};
    pid_calls = fd_calls = display_calls = 0;
    assert(desktop_open(&w, 42, fd, 2, 0) == expected);
    assert(pid_calls == (fd < 0) && fd_calls == (fd >= 0));
    assert(display_calls == fallback);
    desktop_close(&w);
}

#ifdef SO_PEERPIDFD
static int sock_error;
int getsockopt(int sock, int level, int opt, void *fd, socklen_t *len) {
    assert(sock == 9 && level == SOL_SOCKET && opt == SO_PEERPIDFD && *len == sizeof(int));
    if (sock_error) {
        errno = sock_error;
        return -1;
    }
    *(int *)fd = 17;
    return 0;
}
#endif

int main(void) {
#ifdef SO_PEERPIDFD
    int peerfd;
    assert(peer_pidfd(9, &peerfd) == 0 && peerfd == 17);
    sock_error = ENOPROTOOPT;
    assert(peer_pidfd(9, &peerfd) == 0 && peerfd == -1);
    sock_error = EMFILE;
    assert(peer_pidfd(9, &peerfd) == -EMFILE);
#endif
    for (int i = 0; i < 2; i++) {
        int fd = i ? 17 : -1;
        peer_result = -ENODATA;
        owner = getuid() + 1;
        check(fd, -EPERM, 0);
        owner = getuid();
        owner_error = -ENODATA;
        check(fd, -ENODATA, 0);
        owner_error = 0;
        check(fd, 0, 1);
        locked = 1;
        check(fd, -EPERM, 1);
        locked = 0;
        active = 0;
        check(fd, -EPERM, 1);
        active = 1;
        display_exists = 0;
        check(fd, -ENODATA, 1);
        display_exists = 1;
        peer_result = -ESRCH;
        check(fd, -ESRCH, 0);
        peer_result = 0;
        check(fd, 0, 0);
        remote = 1;
        check(fd, -EPERM, 0);
        remote = 0;
    }
    // The library can export the call even if the kernel cannot service it.
    fd_error = -EOPNOTSUPP;
    pid_calls = fd_calls = display_calls = 0;
    session_watch w = {0};
    assert(desktop_open(&w, 42, 17, 2, 0) == 0);
    assert(pid_calls == 1 && fd_calls == 1 && display_calls == 0);
    desktop_close(&w);
}
