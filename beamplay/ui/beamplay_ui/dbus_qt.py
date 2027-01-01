"""A small D-Bus connection on the Qt event loop (jeepney wire + QSocketNotifier).

Why not QtDBus: PySide6 6.12 marshals every Python int as int32 (or uint16
through QDBusArgument <<) and crashes on numpy ints, so it can't send the
int64 (`x`) MPRIS needs for Position and mpris:length, nor the uint32 flags
of the portal's Inhibit. jeepney (a system package, pure Python) lets us
state each signature exactly. Reads are driven by a QSocketNotifier;
`call_async()` never blocks the GUI thread (inhibit uses it); `call()` waits
with a timeout and is only for startup and shutdown.

`BusConnection(address)` takes "SESSION" or an explicit bus address; tests
always pass the address of a private dbus-daemon.
"""

import socket

from jeepney import DBusAddress, HeaderFields, MessageType, new_error, new_method_call
from jeepney.bus_messages import message_bus
from jeepney.io.blocking import open_dbus_connection
from jeepney.low_level import Message

from PySide6.QtCore import QObject, QSocketNotifier, QTimer, Signal


class DBusError(Exception):
    def __init__(self, name, text=""):
        super().__init__(f"{name}: {text}" if text else name)
        self.name = name


def header(msg, field):
    return msg.header.fields.get(field)


class BusConnection(QObject):
    """One bus connection. Method calls to registered paths go to handlers;
    signals and stray replies are ignored; `call()` waits for its reply."""
    disconnected = Signal()

    def __init__(self, address="SESSION", parent=None, auth_timeout=1.0):
        super().__init__(parent)
        self._conn = open_dbus_connection(address, auth_timeout=auth_timeout)
        self._conn.sock.settimeout(5.0)
        self.unique_name = self._conn.unique_name
        self._handlers = {}              # path -> handler(msg, conn) -> reply Message | None
        self._waiting = {}               # serial -> reply (filled by _pump)
        self._async = {}                 # serial -> (callback, timeout timer)
        self._serial = 1000          # jeepney used its own counter for Hello
        self._notifier = QSocketNotifier(self._conn.sock.fileno(), QSocketNotifier.Type.Read, self)
        self._notifier.activated.connect(self._readable)
        self._closed = False

    # ---- sending ----
    def _next_serial(self):
        self._serial += 1
        return self._serial

    def send(self, msg: Message):
        if self._closed:
            return None
        serial = self._next_serial()
        try:
            self._conn.send(msg, serial=serial)
        except OSError:
            self.close()
            return None
        return serial

    def call(self, msg: Message, timeout=2.0):
        """Send a method call and wait (up to timeout s) for its reply body.
        Incoming method calls that arrive meanwhile are still dispatched."""
        if self._closed:
            raise DBusError("org.beamplay.Error.Closed", "connection closed")
        serial = self.send(msg)
        if serial is None:
            raise DBusError("org.beamplay.Error.Closed", "send failed")
        import time
        deadline = time.monotonic() + timeout
        while serial not in self._waiting:
            left = deadline - time.monotonic()
            if left <= 0:
                raise DBusError("org.freedesktop.DBus.Error.NoReply", "timed out")
            self._conn.sock.settimeout(left)
            try:
                data = self._conn.sock.recv(65536)
            except socket.timeout:
                continue
            except OSError:
                self.close()
                raise DBusError("org.beamplay.Error.Closed", "connection lost")
            finally:
                if not self._closed:
                    self._conn.sock.settimeout(5.0)
            if not data:
                self.close()
                raise DBusError("org.beamplay.Error.Closed", "connection lost")
            self._feed(data)
        reply = self._waiting.pop(serial)
        if reply.header.message_type == MessageType.error:
            body = reply.body[0] if reply.body else ""
            raise DBusError(header(reply, HeaderFields.error_name) or "error", str(body))
        return reply.body

    def call_async(self, msg: Message, callback=None, timeout=2.0):
        """Send a method call and return at once; callback(body, error) runs on
        the Qt loop when the reply arrives (error: DBusError or None), or with a
        NoReply error after timeout s. Nothing blocks the GUI thread."""
        serial = self.send(msg)
        if serial is None:
            if callback is not None:
                err = DBusError("org.beamplay.Error.Closed", "send failed")
                QTimer.singleShot(0, self, lambda: callback(None, err))
            return None
        timer = QTimer(self)
        timer.setSingleShot(True)
        timer.timeout.connect(lambda s=serial: self._async_done(s, None))
        timer.start(int(timeout * 1000))
        self._async[serial] = (callback, timer)
        return serial

    def _async_done(self, serial, reply):
        entry = self._async.pop(serial, None)
        if entry is None:
            return
        callback, timer = entry
        timer.stop()
        timer.deleteLater()
        if callback is None:
            return
        if reply is None:
            callback(None, DBusError("org.freedesktop.DBus.Error.NoReply", "timed out"))
        elif reply.header.message_type == MessageType.error:
            body = reply.body[0] if reply.body else ""
            callback(None, DBusError(header(reply, HeaderFields.error_name) or "error", str(body)))
        else:
            callback(reply.body, None)

    def bus_call(self, method, signature=None, body=(), timeout=2.0):
        return self.call(new_method_call(message_bus, method, signature, body), timeout)

    def request_name(self, name, flags=4):
        """RequestName with DO_NOT_QUEUE (4); True if we are the primary owner."""
        res = self.bus_call("RequestName", "su", (name, flags))
        return res[0] in (1, 4)   # PRIMARY_OWNER, ALREADY_OWNER

    def release_name(self, name):
        try:
            self.bus_call("ReleaseName", "s", (name,))
        except DBusError:
            pass

    # ---- receiving ----
    def register(self, path, handler):
        self._handlers[path] = handler

    def _readable(self, *_):
        try:
            self._conn.sock.setblocking(False)
            data = self._conn.sock.recv(65536)
        except BlockingIOError:
            return
        except OSError:
            self.close()
            return
        finally:
            if not self._closed:
                self._conn.sock.settimeout(5.0)
        if not data:
            self.close()
            return
        self._feed(data)

    def _feed(self, data):
        parser = self._conn.parser
        parser.add_data(data)
        while True:
            msg = parser.get_next_message()
            if msg is None:
                break
            self._dispatch(msg)

    def _dispatch(self, msg):
        t = msg.header.message_type
        if t in (MessageType.method_return, MessageType.error):
            rs = header(msg, HeaderFields.reply_serial)
            if rs is not None and rs in self._async:
                self._async_done(rs, msg)
                return
            if rs is not None:
                self._waiting[rs] = msg
                if len(self._waiting) > 64:          # replies nobody waits for
                    for k in sorted(self._waiting)[:-32]:
                        self._waiting.pop(k, None)
            return
        if t != MessageType.method_call:
            return
        path = header(msg, HeaderFields.path)
        handler = self._handlers.get(path)
        if handler is None:
            reply = new_error(msg, "org.freedesktop.DBus.Error.UnknownObject", "s", (f"no object at {path}",))
        else:
            try:
                reply = handler(msg)
            except DBusError as e:
                reply = new_error(msg, e.name, "s", (str(e),))
            except Exception as e:  # noqa: BLE001 - must answer the caller
                reply = new_error(msg, "org.freedesktop.DBus.Error.Failed", "s", (str(e),))
        if reply is not None and not (msg.header.flags & 1):   # NO_REPLY_EXPECTED
            self.send(reply)

    def close(self):
        if self._closed:
            return
        self._closed = True
        self._notifier.setEnabled(False)
        try:
            self._conn.close()
        except OSError:
            pass
        self.disconnected.emit()

    @property
    def closed(self):
        return self._closed


def method_parts(msg):
    return (header(msg, HeaderFields.interface) or "", header(msg, HeaderFields.member) or "",
            msg.body)


def address(path, bus_name, interface):
    return DBusAddress(path, bus_name=bus_name, interface=interface)
