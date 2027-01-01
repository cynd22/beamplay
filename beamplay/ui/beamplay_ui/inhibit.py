"""Belt-and-braces sleep/idle inhibit while a session is playing.

The player already keeps the screen awake: SDL3 disables the screensaver by
default (Wayland idle-inhibit on its visible window) and beamplay sets no
SDL_HINT_VIDEO_ALLOW_SCREENSAVER. That doesn't stop a suspend timer, though,
and only holds while SDL's window is mapped. So the shell also holds an
inhibitor while a session is connected, not paused and not at EOF, and
releases it on pause, stop, EOF and exit.

Order of attempts:
  1. org.freedesktop.portal.Inhibit.Inhibit(window "", flags idle|suspend (8|4))
     -> a Request handle; released with org.freedesktop.portal.Request.Close.
  2. Fallback: org.freedesktop.ScreenSaver.Inhibit (idle) and
     org.freedesktop.PowerManagement.Inhibit (suspend) -> cookies; released
     with UnInhibit(cookie).

`set_playing()` (what play/pause drives) never blocks: the calls go out with
BusConnection.call_async and the replies arrive on the Qt loop. It records the
wanted state; one inhibit or release runs at a time, and whatever is wanted
when it finishes runs next. `inhibit()` / `release()` are the blocking forms,
used at shutdown (`close()`).
"""

from jeepney import new_method_call

from PySide6.QtCore import QObject, Property, Signal, Slot

from .dbus_qt import BusConnection, DBusError, address

PORTAL = ("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop",
          "org.freedesktop.portal.Inhibit")
REQUEST_IFACE = "org.freedesktop.portal.Request"
SCREENSAVER = ("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver",
               "org.freedesktop.ScreenSaver")
POWER = ("org.freedesktop.PowerManagement", "/org/freedesktop/PowerManagement/Inhibit",
         "org.freedesktop.PowerManagement.Inhibit")
FLAG_SUSPEND = 4
FLAG_IDLE = 8
APP = "beamplay"
REASON = "Playing video"


def _msg(svc, method, sig=None, body=()):
    name, path, iface = svc
    return new_method_call(address(path, name, iface), method, sig, body)


class Inhibitor(QObject):
    activeChanged = Signal()

    def __init__(self, bus="SESSION", parent=None, timeout=2.0):
        super().__init__(parent)
        self._bus_arg = bus
        self._bus = bus if isinstance(bus, BusConnection) else None
        self.timeout = timeout
        self._portal_handle = None
        self._cookies = []          # [(service tuple, cookie)]
        self.last_error = ""
        self._want = False
        self._busy = False          # an async inhibit is in flight
        self._failed = False        # inhibit failed for this "want": no retry storm
        self._closed = False
        if self._bus is None:
            # Connect now (app start), not on the first play.
            self._bus = BusConnection(self._bus_arg, self)

    def _conn(self):
        if self._bus is None or self._bus.closed:
            self._bus = BusConnection(self._bus_arg, self)
        return self._bus

    def _call(self, svc, method, sig=None, body=()):
        return self._conn().call(_msg(svc, method, sig, body), timeout=self.timeout)

    @property
    def active(self):
        return self._portal_handle is not None or bool(self._cookies)

    @property
    def busy(self):
        return self._busy

    activeProp = Property(bool, lambda self: self.active, notify=activeChanged)

    # ---- non-blocking (playback) ----
    @Slot(bool)
    def set_playing(self, playing):
        playing = bool(playing)
        if not playing:
            self._failed = False
        self._want = playing
        self._kick()

    def _kick(self):
        if self._busy or self._closed:
            return
        if self._want and not self.active and not self._failed:
            self._inhibit_async()
        elif not self._want and self.active:
            self._release_async()

    def _inhibit_async(self):
        try:
            conn = self._conn()
        except (OSError, ValueError, DBusError) as e:
            self.last_error = f"bus: {e}"
            self._failed = True
            return
        self._busy = True
        errors = []
        legacy = [SCREENSAVER, POWER]

        def finish():
            self._busy = False
            self._failed = not self.active
            self.last_error = "" if self.active else "; ".join(errors)
            self.activeChanged.emit()
            self._kick()

        def next_legacy():
            if not legacy:
                finish()
                return
            svc = legacy.pop(0)

            def done(body, err):
                if err is None and body:
                    self._cookies.append((svc, body[0]))
                else:
                    errors.append(f"{svc[0]}: {err}")
                next_legacy()
            conn.call_async(_msg(svc, "Inhibit", "ss", (APP, REASON)), done, self.timeout)

        def portal_done(body, err):
            if err is None and body:
                self._portal_handle = body[0]
                finish()
            else:
                errors.append(f"portal: {err}")
                next_legacy()
        conn.call_async(_msg(PORTAL, "Inhibit", "sua{sv}",
                             ("", FLAG_IDLE | FLAG_SUSPEND, {"reason": ("s", REASON)})),
                        portal_done, self.timeout)

    def _release_async(self):
        """Send the Close/UnInhibit calls and forget them: nothing waits."""
        conn = self._bus
        handle, self._portal_handle = self._portal_handle, None
        cookies, self._cookies = self._cookies, []
        if conn is not None and not conn.closed:
            if handle is not None:
                conn.call_async(_msg(("org.freedesktop.portal.Desktop", handle, REQUEST_IFACE), "Close"),
                                None, self.timeout)
            for svc, cookie in cookies:
                conn.call_async(_msg(svc, "UnInhibit", "u", (cookie,)), None, self.timeout)
        self.activeChanged.emit()

    # ---- blocking (shutdown, tests) ----
    def inhibit(self):
        if self.active:
            return True
        errors = []
        try:
            res = self._call(PORTAL, "Inhibit", "sua{sv}",
                             ("", FLAG_IDLE | FLAG_SUSPEND, {"reason": ("s", REASON)}))
            self._portal_handle = res[0]
        except (DBusError, OSError, ValueError) as e:
            errors.append(f"portal: {e}")
        if self._portal_handle is None:
            for svc in (SCREENSAVER, POWER):
                try:
                    res = self._call(svc, "Inhibit", "ss", (APP, REASON))
                    self._cookies.append((svc, res[0]))
                except (DBusError, OSError, ValueError) as e:
                    errors.append(f"{svc[0]}: {e}")
        self.last_error = "" if self.active else "; ".join(errors)
        self.activeChanged.emit()
        return self.active

    def release(self):
        if self._portal_handle is not None:
            handle, self._portal_handle = self._portal_handle, None
            try:
                self._call(("org.freedesktop.portal.Desktop", handle, REQUEST_IFACE), "Close")
            except (DBusError, OSError):
                pass
        cookies, self._cookies = self._cookies, []
        for svc, cookie in cookies:
            try:
                self._call(svc, "UnInhibit", "u", (cookie,))
            except (DBusError, OSError):
                pass
        self.activeChanged.emit()

    def close(self):
        self._closed = True
        self._want = False
        if self.active:
            self.release()
        if self._bus is not None and not isinstance(self._bus_arg, BusConnection):
            self._bus.close()
            self._bus = None
