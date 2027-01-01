#pragma once
#include <systemd/sd-bus.h>

// Owned by one playback request. Only the monitoring goroutine uses the bus
// after admission. The inhibitor stays open through player and VT cleanup.
typedef struct {
    sd_bus *bus;
    char *path;
    const char *reason;
    int inhibitor;
    int check_state;
} session_watch;

int peer_pidfd(int socket, int *fd);
int desktop_open(session_watch *w, int peer_pid, int pidfd, unsigned foreground, int hold_sleep);
int desktop_events(session_watch *w);
void desktop_close(session_watch *w);
int verify_console(unsigned vt);
