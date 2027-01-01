"""Plasma's notification hold, from player start to exit (including pause/EOF).

Inhibit/UnInhibit are KDE extensions to org.freedesktop.Notifications, not
part of the base notification spec. Calls during playback are asynchronous.
A dedicated connection also lets Plasma drop the hold if the UI crashes or
closes while an Inhibit reply is still pending.
"""

import sys

from PySide6.QtCore import QObject, Property, Signal, Slot

from .dbus_qt import BusConnection
from .inhibit import _msg

SETTING = "hold_notifications"
SERVICE = ("org.freedesktop.Notifications", "/org/freedesktop/Notifications",
           "org.freedesktop.Notifications")
DESKTOP_ENTRY = "beamplay-ui"
REASON = "Playing video"


class NotificationHold(QObject):
    changed = Signal()

    def __init__(self, backend, parent=None, timeout=2.0):
        super().__init__(parent)
        self.backend = backend
        self.timeout = timeout
        self._bus = None
        self._cookie = None
        self._busy = False
        self._failed = False
        self._logged = False
        self._closed = False
        backend.session.runningChanged.connect(self._update)

    def _get_enabled(self):
        return self.backend.setting(SETTING) != "0"

    @Slot(bool)
    def setEnabled(self, on):
        self.backend.setSetting(SETTING, "1" if on else "0")
        self.changed.emit()
        self._update()

    enabled = Property(bool, _get_enabled, notify=changed)

    @property
    def active(self):
        return self._cookie is not None

    def _log_once(self, error):
        if not self._logged:
            self._logged = True
            print(f"beamplay-ui: notification hold unavailable: {error}", file=sys.stderr)

    def start(self, bus="SESSION"):
        try:
            self._bus = BusConnection(bus, self)
        except Exception as e:  # noqa: BLE001 - optional desktop integration
            self._failed = True
            self._log_once(e)
        self._update()

    def _update(self):
        if self._closed or self._busy or self._bus is None:
            return
        want = self._get_enabled() and self.backend.session.running
        if want and not self.active and not self._failed:
            self._busy = True

            def done(body, error):
                self._busy = False
                if self._closed:
                    return
                if error is not None or not body:
                    self._failed = True       # unsupported service: no retry storm
                    self._log_once(error or "Inhibit returned no cookie")
                    self._bus.close()         # a late reply must not leave a hold behind
                else:
                    self._cookie = body[0]
                self._update()                # stop/setting may have changed meanwhile

            self._bus.call_async(_msg(SERVICE, "Inhibit", "ssa{sv}",
                                      (DESKTOP_ENTRY, REASON, {})), done, self.timeout)
        elif not want and self.active:
            cookie, self._cookie = self._cookie, None
            self._busy = True

            def released(_body, error):
                self._busy = False
                if self._closed:
                    return
                if error is not None:
                    self._log_once(error)
                    # Drop our connection as well: even a failed UnInhibit
                    # must not leave Plasma holding notifications for us.
                    self._failed = True
                    self._bus.close()
                self._update()

            self._bus.call_async(_msg(SERVICE, "UnInhibit", "u", (cookie,)),
                                 released, self.timeout)

    def close(self):
        self._closed = True
        bus = self._bus
        if bus is None:
            return
        cookie, self._cookie = self._cookie, None
        try:
            if cookie is not None and not bus.closed:
                bus.call(_msg(SERVICE, "UnInhibit", "u", (cookie,)), self.timeout)
        except Exception as e:  # noqa: BLE001 - shutdown must finish
            self._log_once(e)
        finally:
            bus.close()     # also releases an Inhibit whose reply hasn't arrived
