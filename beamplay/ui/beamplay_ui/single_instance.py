"""One window per user: a second launch hands its paths to the first.

The running app listens on a unix socket, `$XDG_RUNTIME_DIR/beamplay/ui.sock`
(QLocalServer with a full path). A new launch first tries to connect there
with a plain Python socket (no QApplication yet); if someone answers, it sends
one JSON line `{"paths": [...], "no_play": bool}` and exits. That's how
Dolphin's "Open with" adds to the running app instead of opening a second
window. A leftover socket file with nobody behind it is removed.
"""

import json
import os
import socket

from PySide6.QtCore import QObject, Signal
from PySide6.QtNetwork import QLocalServer

from . import paths as P


def socket_path():
    return str(P.runtime_dir() / "ui.sock")


def hand_off(paths, no_play=False, path=None, timeout=1.0):
    """Send paths to a running instance. True if one took them."""
    path = path or socket_path()
    if not os.path.exists(path):
        return False
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    s.settimeout(timeout)
    try:
        s.connect(path)
        s.sendall((json.dumps({"paths": list(paths), "no_play": bool(no_play)}) + "\n").encode())
        s.shutdown(socket.SHUT_WR)
        # Wait for the ack so we don't exit before the first instance read it.
        ack = s.recv(16)
        return ack.startswith(b"ok")
    except OSError:
        return False
    finally:
        s.close()


class InstanceServer(QObject):
    """Receives hand-offs; emits pathsReceived(list, no_play)."""
    pathsReceived = Signal(list, bool)

    def __init__(self, path=None, parent=None):
        super().__init__(parent)
        self.path = path or socket_path()
        os.makedirs(os.path.dirname(self.path), mode=0o700, exist_ok=True)
        self._server = QLocalServer(self)
        self._server.setSocketOptions(QLocalServer.SocketOption.UserAccessOption)
        self._server.newConnection.connect(self._accept)
        if not self._server.listen(self.path):
            # Stale file (we already know nobody answered): remove and retry.
            QLocalServer.removeServer(self.path)
            if not self._server.listen(self.path):
                raise OSError(f"cannot listen on {self.path}: {self._server.errorString()}")
        self._bufs = {}

    def _accept(self):
        while self._server.hasPendingConnections():
            c = self._server.nextPendingConnection()
            self._bufs[c] = b""
            c.readyRead.connect(lambda c=c: self._read(c))
            c.disconnected.connect(lambda c=c: self._drop(c))

    def _read(self, c):
        self._bufs[c] = self._bufs.get(c, b"") + bytes(c.readAll())
        buf = self._bufs[c]
        if b"\n" not in buf:
            if len(buf) > 1 << 20:
                c.abort()
            return
        line = buf.split(b"\n", 1)[0]
        self._bufs[c] = b""
        try:
            msg = json.loads(line)
            paths = [str(p) for p in msg.get("paths") or []]
            no_play = bool(msg.get("no_play"))
        except (json.JSONDecodeError, AttributeError, TypeError):
            c.abort()
            return
        c.write(b"ok\n")
        c.flush()
        c.disconnectFromServer()
        self.pathsReceived.emit(paths, no_play)

    def _drop(self, c):
        # No deleteLater: the socket is the server's child and goes with it.
        # A deferred delete raced the server's own teardown and segfaulted
        # (QLocalSocket dtor) in the test suite. One small object per hand-off.
        self._bufs.pop(c, None)

    def close(self):
        self._server.close()
        QLocalServer.removeServer(self.path)
