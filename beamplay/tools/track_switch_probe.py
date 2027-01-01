#!/usr/bin/env python3
"""Switch tracks on a running player without the UI.

  python3 -I tools/track_switch_probe.py SOCKET [STEPS]

Connects to `beamplay play --control SOCKET`, waits 10 s, then sends one
step every 8 s and quits the player 8 s after the last. STEPS (default
"s9 s10 a1 a0 s9 a2 s-") are sN = sub_track N, s- = subtitles off, aN =
audio_track N. Each line printed carries CLOCK_MONOTONIC ns, the clock of
the timing log's feedback.TimestampNS, so misses can be lined up with the
switches. No overlay window is involved: what misses remain at the
switches are the player's (or KWin's on its own). While this is connected
the player forwards its keys here, so Esc on the player makes this send
quit; Ctrl+C here disconnects, and the player's own Esc works again.
"""
import json, socket, sys, time

path = sys.argv[1]
steps = (sys.argv[2] if len(sys.argv) > 2 else "s9 s10 a1 a0 s9 a2 s-").split()
s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
s.connect(path)
s.settimeout(0.2)


buf = b""


def drain():
    """Reads the player's events. While a client is connected the player
    forwards Esc instead of quitting, so Esc here sends quit at once."""
    global buf
    try:
        while True:
            data = s.recv(65536)
            if not data:
                sys.exit("player closed the socket")
            buf += data
            *lines, buf = buf.split(b"\n")
            for line in lines:
                try:
                    ev = json.loads(line)
                except ValueError:
                    continue
                if ev.get("ev") == "exit":
                    sys.exit("player exited")
                if ev.get("ev") == "key" and ev.get("key") == "Escape":
                    send({"cmd": "quit"})
                    sys.exit("Esc: quit")
    except (socket.timeout, BlockingIOError):
        pass


def send(cmd):
    s.sendall((json.dumps(cmd) + "\n").encode())
    print(f"mono_ns={time.clock_gettime_ns(time.CLOCK_MONOTONIC)} sent {json.dumps(cmd)}", flush=True)


def wait(seconds):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        drain()


wait(10)
for step in steps:
    if step == "s-":
        send({"cmd": "sub_track", "index": None})
    elif step[0] == "s":
        send({"cmd": "sub_track", "index": int(step[1:])})
    elif step[0] == "a":
        send({"cmd": "audio_track", "index": int(step[1:])})
    else:
        sys.exit(f"unknown step {step!r}")
    wait(8)
send({"cmd": "quit"})
wait(1)
