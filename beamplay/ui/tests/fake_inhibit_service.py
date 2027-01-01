"""Fake portal / ScreenSaver / PowerManagement inhibit services on a private bus.

    fake_inhibit_service.py ADDRESS MODE LOG
MODE: portal (only the portal) | desktop (portal + notifications) |
      legacy (ScreenSaver + PowerManagement) |
      hang (owns the portal name, logs calls, never replies: a stuck portal) |
      notifications | notifications-missing (UnknownMethod) |
      notifications-delay (slow reply) | notifications-release-error.
Every call is appended to LOG as a JSON line: [service, member, body...].
Prints "ready" once its names are owned. Exits when the bus goes away.
"""

import json
import sys
import time

from jeepney import HeaderFields, MessageType, new_error, new_method_return
from jeepney.bus_messages import message_bus
from jeepney.io.blocking import open_dbus_connection
from jeepney import new_method_call


def main(addr, mode, log):
    conn = open_dbus_connection(addr)
    names = (["org.freedesktop.portal.Desktop", "org.freedesktop.Notifications"] if mode == "desktop"
             else ["org.freedesktop.Notifications"] if mode.startswith("notifications")
             else ["org.freedesktop.portal.Desktop"] if mode in ("portal", "hang")
             else ["org.freedesktop.ScreenSaver", "org.freedesktop.PowerManagement"])
    for n in names:
        conn.send_and_get_reply(new_method_call(message_bus, "RequestName", "su", (n, 4)))
    print("ready", flush=True)
    cookie = 100
    handles = 0
    while True:
        try:
            msg = conn.receive()
        except (ConnectionError, OSError, EOFError):
            return 0
        if msg.header.message_type != MessageType.method_call:
            continue
        f = msg.header.fields
        dest, member, path = f.get(HeaderFields.destination), f.get(HeaderFields.member), f.get(HeaderFields.path)
        body = list(msg.body)
        if member == "Inhibit" and dest == "org.freedesktop.portal.Desktop":
            body[2] = {k: v[1] for k, v in body[2].items()}
        with open(log, "a") as fh:
            fh.write(json.dumps([dest, path, member, msg.header.fields.get(HeaderFields.signature, "")] + body) + "\n")
        if mode == "notifications-missing":
            reply = new_error(msg, "org.freedesktop.DBus.Error.UnknownMethod", "s", (member,))
        elif mode == "notifications-release-error" and member == "UnInhibit":
            reply = new_error(msg, "org.freedesktop.DBus.Error.Failed", "s", (member,))
        elif member == "Inhibit" and dest == "org.freedesktop.portal.Desktop":
            handles += 1
            reply = new_method_return(msg, "o", (f"/org/freedesktop/portal/desktop/request/x/t{handles}",))
        elif member == "Close":
            reply = new_method_return(msg)
        elif member == "Inhibit":
            cookie += 1
            reply = new_method_return(msg, "u", (cookie,))
        elif member == "UnInhibit":
            reply = new_method_return(msg)
        else:
            reply = new_error(msg, "org.freedesktop.DBus.Error.UnknownMethod", "s", (member,))
        if mode != "hang":
            if mode == "notifications-delay" and member == "Inhibit":
                time.sleep(0.3)
            conn.send(reply)


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:4]))
