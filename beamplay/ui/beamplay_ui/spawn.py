"""Start the player at normal priority although the shell runs at nice 5.

The shell lowers its own priority at startup (app.lower_own_priority, README
"Overhead"). On Linux, nice is per thread and a child inherits the nice of the
thread that forks it, and an unprivileged process can't lower it again. So a
launcher thread is started *before* the shell renices itself; it stays at nice
0 and does the fork/exec for `beamplay play`. Without a launcher (tests, or if
start_launcher() was never called) the calling thread spawns.

`Process` is the small part of QProcess that PlayerSession used, on top of
subprocess.Popen: stderr is read through a QSocketNotifier and the exit is
seen through a pidfd (os.pidfd_open), so everything is still driven by the Qt
event loop and nothing polls.
"""

import enum
import os
import queue
import signal
import subprocess
import threading

from PySide6.QtCore import QObject, QSocketNotifier, QTimer, Signal

_launcher = None


class _Launcher:
    def __init__(self):
        self._q = queue.Queue()
        self.thread = threading.Thread(target=self._run, name="beamplay-launcher", daemon=True)
        self.thread.start()

    def _run(self):
        while True:
            fn, box, done = self._q.get()
            try:
                box.append((True, fn()))
            except BaseException as e:  # noqa: BLE001 - handed back to the caller
                box.append((False, e))
            done.set()

    def call(self, fn):
        box, done = [], threading.Event()
        self._q.put((fn, box, done))
        done.wait()
        ok, val = box[0]
        if not ok:
            raise val
        return val


def start_launcher():
    """Call before renicing the shell; idempotent."""
    global _launcher
    if _launcher is None:
        _launcher = _Launcher()
    return _launcher


def popen(args, **kw):
    if _launcher is not None and threading.current_thread() is not _launcher.thread:
        return _launcher.call(lambda: subprocess.Popen(args, **kw))
    return subprocess.Popen(args, **kw)


class State(enum.Enum):
    NotRunning = 0
    Running = 2


class Process(QObject):
    """Popen with Qt signals. finished(exit code, crashed) once; errorOccurred(str)
    if the program can't be started (then finished(-1, False) follows)."""
    finished = Signal(int, bool)
    errorOccurred = Signal(str)
    readyReadStandardError = Signal()

    def __init__(self, parent=None):
        super().__init__(parent)
        self._p = None
        self._pidfd = None
        self._exit_n = None
        self._err_n = None
        self._err_buf = b""
        self._done = False
        self.error_string = ""

    def start(self, program, args, *, keep_stdin=False):
        try:
            self._p = popen([program] + list(args), stdin=subprocess.PIPE if keep_stdin else subprocess.DEVNULL,
                            stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        except OSError as e:
            self.error_string = str(e)
            QTimer.singleShot(0, self, self._failed_to_start)
            return
        os.set_blocking(self._p.stderr.fileno(), False)
        self._err_n = QSocketNotifier(self._p.stderr.fileno(), QSocketNotifier.Type.Read, self)
        self._err_n.activated.connect(self._read_err)
        try:
            self._pidfd = os.pidfd_open(self._p.pid)
            self._exit_n = QSocketNotifier(self._pidfd, QSocketNotifier.Type.Read, self)
            self._exit_n.activated.connect(self._exited)
        except (AttributeError, OSError):
            # No pidfd: fall back to a slow check (only on very old kernels).
            self._poll = QTimer(self, interval=200)
            self._poll.timeout.connect(lambda: self._p.poll() is not None and self._exited())
            self._poll.start()

    def send_stdin(self, data):
        if self._p and self._p.stdin:
            try:
                os.write(self._p.stdin.fileno(), data)
            except BrokenPipeError:
                pass  # exit and its diagnostic are delivered by the notifier

    def _failed_to_start(self):
        self.errorOccurred.emit(self.error_string)
        self._finish(-1, False)

    def state(self):
        if self._p is None or self._done:
            return State.NotRunning
        return State.Running

    @property
    def pid(self):
        return self._p.pid if self._p is not None else None

    def _read_err(self, *_):
        if self._p is None or self._p.stderr is None or self._p.stderr.closed:
            return
        got = False
        while True:
            try:
                data = os.read(self._p.stderr.fileno(), 65536)
            except BlockingIOError:
                break
            except (OSError, ValueError):
                data = b""
            if not data:                      # EOF
                if self._err_n is not None:
                    self._err_n.setEnabled(False)
                break
            self._err_buf += data
            got = True
        if got:
            self.readyReadStandardError.emit()

    def readAllStandardError(self):
        data, self._err_buf = self._err_buf, b""
        return data

    def _exited(self, *_):
        if self._done or self._p is None:
            return
        code = self._p.wait()
        self._read_err()
        crashed = code < 0
        self._finish(code if not crashed else 128 - code, crashed)

    def _finish(self, code, crashed):
        if self._done:
            return
        self._done = True
        for n in (self._exit_n, self._err_n):
            if n is not None:
                n.setEnabled(False)
        if self._pidfd is not None:
            try:
                os.close(self._pidfd)
            except OSError:
                pass
            self._pidfd = None
        if self._p is not None and self._p.stdin is not None:
            self._p.stdin.close()
        if self._p is not None and self._p.stderr is not None:
            try:
                self._p.stderr.close()
            except OSError:
                pass
        self.finished.emit(int(code), bool(crashed))

    def terminate(self):
        self._signal(signal.SIGTERM)

    def kill(self):
        self._signal(signal.SIGKILL)

    def _signal(self, sig):
        if self._p is not None and not self._done:
            try:
                self._p.send_signal(sig)
            except OSError:
                pass

    def waitForFinished(self, ms=30000):
        if self._p is None:
            return True
        if self._done:
            return True
        try:
            self._p.wait(timeout=max(0, ms) / 1000.0)
        except subprocess.TimeoutExpired:
            return False
        self._exited()
        return True
