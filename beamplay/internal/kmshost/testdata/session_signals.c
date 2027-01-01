// Exercise the real logind signal decoder using sealed local D-Bus messages.
// The socket pair has no address. No system bus or login session is involved.
#include "../session_guard.c"
#include <assert.h>
#include <sys/socket.h>

static sd_bus_message *signal_on(sd_bus *bus, const char *interface, const char *signal) {
    sd_bus_message *m = NULL;
    assert(sd_bus_message_new_signal(bus, &m, ROOT, interface, signal) >= 0);
    return m;
}

static void deliver(session_watch *w, sd_bus_message *m, int expect_cancel) {
    assert(sd_bus_message_seal(m, 1, 0) >= 0);
    assert(sd_bus_message_rewind(m, 1) >= 0);
    if (sd_bus_message_is_signal(m, "org.freedesktop.DBus.Properties", "PropertiesChanged"))
        properties(m, w, NULL);
    else
        stop_event(m, w, NULL);
    assert(!!w->reason == expect_cancel);
    sd_bus_message_unref(m);
}

static void prop(session_watch *w, const char *key, int value, int cancel) {
    sd_bus_message *m = signal_on(w->bus, "org.freedesktop.DBus.Properties", "PropertiesChanged");
    assert(sd_bus_message_append(m, "sa{sv}as", SESSION, 1, key, "b", value, 0) >= 0);
    deliver(w, m, cancel);
}

int main(void) {
    session_watch w = {.path = ROOT "/session/_39"};
    int fds[2];
    assert(socketpair(AF_UNIX, SOCK_STREAM, 0, fds) == 0);
    assert(sd_bus_new(&w.bus) >= 0);
    assert(sd_bus_set_fd(w.bus, fds[0], fds[0]) >= 0);
    assert(sd_bus_set_server(w.bus, 1, SD_ID128_NULL) >= 0);
    assert(sd_bus_start(w.bus) >= 0);
    prop(&w, "Active", 0, 0);
    prop(&w, "LockedHint", 0, 0);
    prop(&w, "LockedHint", 1, 1);
    prop(&w, "LockedHint", 0, 1); // unlocking never revives the request
    w.reason = NULL;
    sd_bus_message *m = signal_on(w.bus, "org.freedesktop.DBus.Properties", "PropertiesChanged");
    assert(sd_bus_message_append(m, "sa{sv}as", SESSION, 0, 1, "LockedHint") >= 0);
    deliver(&w, m, 1);
    w.reason = NULL;
    m = signal_on(w.bus, "org.freedesktop.DBus.Properties", "PropertiesChanged");
    assert(sd_bus_message_append(m, "sa{sv}as", SESSION, 1, "State", "s", "closing", 0) >= 0);
    deliver(&w, m, 1);
    w.reason = NULL;
    deliver(&w, signal_on(w.bus, SESSION, "Lock"), 1);
    w.reason = NULL;
    for (int ours = 0; ours <= 1; ours++) {
        m = signal_on(w.bus, MANAGER, "SessionRemoved");
        assert(sd_bus_message_append(m, "so", "id", ours ? w.path : ROOT "/session/other") >= 0);
        deliver(&w, m, ours);
    }
    w.reason = NULL;
    m = signal_on(w.bus, MANAGER, "PrepareForSleep");
    assert(sd_bus_message_append(m, "b", 1) >= 0);
    deliver(&w, m, 1);
    w.reason = NULL;
    deliver(&w, signal_on(w.bus, "org.freedesktop.DBus.Local", "Disconnected"), 1);
    close(fds[1]);
    sd_bus_close_unref(w.bus);
}
