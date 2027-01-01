"""PlayerSession: one `beamplay play --control SOCK FILE` process and its socket.

Speaks PROTOCOL.md section 1 (newline-delimited JSON over a unix stream socket).
Everything runs on the Qt event loop (spawn.Process + QLocalSocket). The player
is forked by spawn.py's launcher thread so it runs at nice 0 although the
shell is at nice 5.

Resume passes `play --start S`, so there is no visible seek. `load` replaces
the media in the running player (no window close/reopen); its `loaded` event
switches path, duration, chapters and position here and emits `loaded`.

Every run's stderr goes to a log file (`$XDG_STATE_HOME/beamplay/logs/
player-YYYYmmdd-HHMMSS.log`, the newest LOG_KEEP kept): a header (time,
file, argv), every stderr line as it arrives (line-buffered, from the same
stderr reader, no extra thread), shell notes as `# ui: …` lines (note()),
and the exit. The in-memory tail (stderr_tail) stays for error messages.
"""

import collections
import json
import os
import sys
import time

from PySide6.QtCore import QObject, QTimer, Property, Signal, Slot
from PySide6.QtNetwork import QLocalSocket

from . import paths as P
from . import spawn
from .player_client import PlayerClient, Status

# 0 = no periodic save during playback: the 5 s saves lined up with a
# ~10 s beat of KWin missed DP-1 flips. The spot is still saved on stop, Esc,
# load of the next item and player exit.
SAVE_INTERVAL_MS = 0
# The loudest volume: 100 %. The player clamps to it too.
MAX_VOLUME = 1.0
SERVICE_START_SECONDS = 20      # extra wait for the first connection through the console service
KMS_NO_HOST = 69                # kms-send could not reach the helper
STOP_GRACE_MS = 3000
LOG_KEEP = 20                   # player logs kept (newest)
TIMING_LOG_KEEP = 20            # timing logs kept (newest), also limited by bytes
TIMING_LOG_MAX_BYTES = 8 * 1024**3  # 8 GiB: about five measured 1.7 GB sessions
_RETRYABLE = (QLocalSocket.LocalSocketError.ServerNotFoundError,
              QLocalSocket.LocalSocketError.ConnectionRefusedError,
              QLocalSocket.LocalSocketError.SocketTimeoutError)


class PlayerSession(QObject):
    # lifecycle
    runningChanged = Signal()
    connectedChanged = Signal()
    helloReceived = Signal("QVariantMap")
    statusChanged = Signal()
    replyReceived = Signal("QVariant", bool, str)        # id, ok, error
    keyEvent = Signal("QVariantMap")
    mouseEvent = Signal("QVariantMap")
    playlistStep = Signal(int)
    beamChosen = Signal(bool)                            # the viewer switched it in the player's controls
    exitEvent = Signal(str, str)                         # reason, error (the `exit` event)
    errorOccurred = Signal(str)
    savePosition = Signal(str, float, float)             # path, position, duration
    finished = Signal("QVariantMap")                     # summary, once per start()
    commandDone = Signal(str, "QVariantMap", bool, str)  # cmd, fields, ok, error (every reply)
    commandSent = Signal(str, "QVariantMap")             # cmd, fields (as it is written)
    loaded = Signal("QVariantMap")                       # the `loaded` event (new media)
    chaptersChanged = Signal()

    def __init__(self, binary, parent=None, extra_args=None, connect_timeout=15.0,
                 retry_ms=100, fullscreen=True, max_reconnects=5, log_dir=None):
        super().__init__(parent)
        self.client = PlayerClient(self)
        self.binary = binary
        self.extra_args = list(extra_args or [])
        self.fullscreen = fullscreen
        self.connect_timeout = connect_timeout
        self.retry_ms = retry_ms
        self.max_reconnects = max_reconnects

        self._proc = None
        self._sock = None
        self._buf = b""
        self._next_id = 1
        self._callbacks = {}
        self._stderr = collections.deque(maxlen=40)
        self._err_partial = ""
        self.log_dir = log_dir         # None: P.player_logs_dir() at each start
        self._log = None
        self._log_path = ""
        self._retry = QTimer(self, singleShot=True, interval=retry_ms)
        self._retry.timeout.connect(self._try_connect)
        self._save_timer = QTimer(self, interval=max(SAVE_INTERVAL_MS, 1000))
        self._save_timer.timeout.connect(self._periodic_save)
        self._reset_state()

    def _reset_state(self):
        self._callbacks.clear()
        self._path = ""
        self._timing_log_path = ""
        self._socket_path = ""
        self._start_at = 0.0
        self._deadline = 0.0
        self._connected = False
        self._got_hello = False
        self._refused = False
        self._reconnects = 0
        self._exit_reason = ""
        self._exit_error = ""
        self._last_error = ""
        self._last_saved = None
        self._outgoing_position = None  # accepted load: status may already describe new media
        self._finished_emitted = False
        self._hello = {}
        self._status = Status()
        self._volume_request = None     # latest requested level until its reply and status
        self._position = 0.0
        self._duration = 0.0
        self._paused = False
        self._eof = False
        self._chapters = []
        self._direct = False
        self._list = False

    # ---- properties for QML ----
    def _get_running(self):
        return self._proc is not None and self._proc.state() != spawn.State.NotRunning

    running = Property(bool, _get_running, notify=runningChanged)
    connected = Property(bool, lambda self: self._connected, notify=connectedChanged)
    position = Property(float, lambda self: self._position, notify=statusChanged)
    duration = Property(float, lambda self: self._duration, notify=statusChanged)
    paused = Property(bool, lambda self: self._paused, notify=statusChanged)
    eof = Property(bool, lambda self: self._eof, notify=statusChanged)
    volume = Property(float, lambda self: min(MAX_VOLUME, float(self._status.volume or 0.0)),
                      notify=statusChanged)
    muted = Property(bool, lambda self: bool(self._status.muted), notify=statusChanged)
    beam = Property(bool, lambda self: bool(self._status.beam), notify=statusChanged)
    message = Property(str, lambda self: str(self._status.message or ""), notify=statusChanged)
    path = Property(str, lambda self: self._path, notify=runningChanged)
    lastError = Property(str, lambda self: self._last_error, notify=runningChanged)
    # This run plays in direct display mode (kms-send; the overlay can't be seen).
    direct = Property(bool, lambda self: self._direct, notify=runningChanged)

    def _get_chapters(self):
        return list(self._chapters)

    chapters = Property("QVariantList", _get_chapters, notify=chaptersChanged)

    def _set_chapters(self, raw):
        out = []
        for c in raw if isinstance(raw, list) else []:
            try:
                out.append({"start": float(c.get("start")),
                            "end": float(c["end"]) if c.get("end") is not None else None,
                            "title": str(c.get("title") or "")})
            except (AttributeError, TypeError, ValueError):
                continue
        out.sort(key=lambda c: c["start"])
        if out != self._chapters:
            self._chapters = out
            self.chaptersChanged.emit()

    @property
    def status(self) -> Status:
        return self._status

    @property
    def hello(self):
        return dict(self._hello)

    @property
    def socket_path(self):
        return self._socket_path

    def stderr_tail(self):
        return list(self._stderr)

    @property
    def log_path(self):
        """This (or the last) run's log file ("" if none could be written)."""
        return self._log_path

    def note(self, text):
        """A shell line in the player log (`# ui: text`)."""
        self._log_write(f"# ui: {time.strftime('%H:%M:%S')} {text}\n")

    # ---- the player log ----
    def _open_log(self, argv):
        self._close_log("")
        self._log_path = ""
        d = os.fspath(self.log_dir) if self.log_dir else os.fspath(P.player_logs_dir())
        try:
            os.makedirs(d, mode=0o700, exist_ok=True)
            stamp = time.strftime("%Y%m%d-%H%M%S")
            path, n = os.path.join(d, f"player-{stamp}.log"), 1
            while os.path.exists(path):
                n += 1
                path = os.path.join(d, f"player-{stamp}-{n}.log")
            self._log = open(path, "x", buffering=1, encoding="utf-8", errors="replace")
            self._log_path = path
            self._log.write(f"# beamplay player log\n# time: {time.strftime('%Y-%m-%d %H:%M:%S %z')}\n"
                            f"# file: {self._path}\n# argv: {json.dumps(argv)}\n"
                            "# note: this log names what you played. To share it, use View → Make a problem report.\n")
        except OSError as e:
            print(f"beamplay-ui: player log: {e}", file=sys.stderr)
            self._log = None
            return
        rotate_logs(d, LOG_KEEP, active_timing=self._timing_log_path)

    def _log_write(self, text):
        if self._log is None:
            return
        try:
            self._log.write(text)
        except (OSError, ValueError) as e:
            print(f"beamplay-ui: player log: {e}", file=sys.stderr)
            self._close_log("")

    def _close_log(self, footer):
        if self._log is None:
            return
        if footer:
            self._log_write(footer)
        try:
            if self._log is not None:
                self._log.close()
        except OSError:
            pass
        self._log = None

    # ---- lifecycle ----
    def start(self, path, socket_path, start_at=0.0, extra_args=None, direct=False, service=False):
        """Spawn the player for path, starting at start_at seconds (`--start`).
        extra_args go before FILE for this run only (track memory, --config).
        direct: run `beamplay kms-send -- <play args>` instead, which has
        `beamplay kms-host` on a text VT play it in direct display mode
        (docs/kms.md). kms-send relays the player's stderr and exit code, and
        the control socket is the same, so nothing else here changes.
        service: have kms-send start the installed console service first."""
        self._prepare(path, direct)
        self._socket_path = socket_path
        self._start_at = max(0.0, float(start_at or 0.0))
        # Unique per spawn, but clear a stale leftover so the player doesn't refuse.
        if os.path.exists(socket_path):
            probe = QLocalSocket()
            probe.connectToServer(socket_path)
            live = probe.waitForConnected(200)
            probe.abort()
            if live:
                raise RuntimeError(f"control socket {socket_path} is live")
            os.unlink(socket_path)

        args = ["play", "--control", socket_path]
        if self.fullscreen:
            args.append("--fullscreen")
        if self._start_at > 0:
            args += ["--start", f"{self._start_at:.3f}"]
        args += self._timing_args()
        args += self.extra_args + [str(a) for a in (extra_args or [])] + [path]
        if self._direct:
            args = ["kms-send"] + (["--start-service"] if service else []) + ["--"] + args[1:]
        service = service and self._direct
        self._spawn(args, keep_stdin=service)
        if service:
            # Opening the console and switching to it take up to 12 + 5 s
            # before the player can open its control socket.
            self._deadline += SERVICE_START_SECONDS
            self._proc.send_stdin(b"P")   # kms-send's gate: nothing left to save first

    def start_list(self, path, restart, window, service=False):
        """The list player owns its keys and checkpoints on either display."""
        self._prepare(path, direct=not window)
        self._list = True
        if window:
            args = ["list", "play", "--window", "--restart" if restart else "--resume"]
            args += self._timing_args() + ["--file", path]
        else:
            args = ["kms-send", "--list"]
            if service:
                args.append("--start-service")
            if restart:
                args.append("--restart")
            args += self._timing_args() + ["--", path]
        self._spawn(args, keep_stdin=service)

    def playlist_saved(self):
        if self._get_running() and self._list:
            self._proc.send_stdin(b"P")

    def _prepare(self, path, direct):
        if self._get_running():
            raise RuntimeError("session already running")
        self._reset_state()
        self._stderr.clear()
        self._direct = bool(direct)
        self._path = path

    def _timing_args(self):
        if os.environ.get("BEAMPLAY_TIMING_LOG"):
            # Per-present JSONL next to the player logs: every refresh, exact
            # timestamps and misses (read with tools/kwin_join.py).
            d = os.fspath(self.log_dir) if self.log_dir else os.fspath(P.player_logs_dir())
            os.makedirs(d, mode=0o700, exist_ok=True)
            # Compressed while written; BEAMPLAY_TIMING_LOG=plain for
            # tools/miss_watch.py, which follows the file live.
            ext = ".jsonl" if os.environ["BEAMPLAY_TIMING_LOG"] == "plain" else ".jsonl.gz"
            stamp = time.strftime("%Y%m%d-%H%M%S")
            self._timing_log_path = os.path.join(d, f"timing-{stamp}{ext}")
            n = 1
            while os.path.exists(self._timing_log_path):
                n += 1
                self._timing_log_path = os.path.join(d, f"timing-{stamp}-{n}{ext}")
            return ["--timing-log", self._timing_log_path]
        return []

    def _spawn(self, args, *, keep_stdin=False):
        prog = self.binary if isinstance(self.binary, (list, tuple)) else [self.binary]
        self._err_partial = ""
        self._open_log([str(a) for a in prog] + args)
        self._proc = spawn.Process(self)
        self._proc.readyReadStandardError.connect(self._read_stderr)
        self._proc.errorOccurred.connect(self._proc_error)
        self._proc.finished.connect(self._proc_finished)
        # binary may be a list (program + leading args), e.g. [python, fake_player.py].
        self._proc.start(str(prog[0]), [str(a) for a in prog[1:]] + args,
                         keep_stdin=keep_stdin)
        if self._socket_path:
            self._deadline = time.monotonic() + self.connect_timeout
        self.runningChanged.emit()
        if self._socket_path:
            self._retry.start()

    def stop(self):
        """Ask the player to quit; terminate, then kill, if it ignores us."""
        if not self._get_running():
            return
        if self._connected:
            self.client.quit()
        else:
            self._proc.terminate()
        proc = self._proc
        direct = self._direct

        def escalate(step=0):
            try:
                if proc.state() == spawn.State.NotRunning:
                    return
            except RuntimeError:     # Process already deleted with its parent
                return
            if step == 0:
                proc.terminate()
                QTimer.singleShot(STOP_GRACE_MS, proc, lambda: escalate(1))
            elif step == 1 and direct:
                # A second SIGTERM tells kms-send to ask the host for SIGKILL.
                # Keep the relay alive to report the exit after VT restoration.
                proc.terminate()
                QTimer.singleShot(STOP_GRACE_MS, proc, lambda: escalate(2))
            else:
                proc.kill()
        # proc as context: the timer is dropped if the Process is deleted first.
        QTimer.singleShot(STOP_GRACE_MS, proc, lambda: escalate(0))

    def wait_finished(self, ms=5000):
        if self._proc is not None:
            return self._proc.waitForFinished(ms)
        return True

    # ---- commands ----
    @Slot()
    def togglePause(self):
        self.client.pause()

    @Slot()
    def play(self):
        """Resume, or restart the finished file from its beginning."""
        self.setPaused(False)
        if self.eof:
            self.seekTo(0.0)

    @Slot()
    def playPause(self):
        if self.eof:
            self.play()
        else:
            self.togglePause()

    @Slot(bool)
    def setPaused(self, paused):
        self.client.pause(paused=bool(paused))

    @Slot(float)
    def seekTo(self, seconds):
        self.client.seek(to=float(seconds))

    @Slot(float)
    def seekBy(self, seconds):
        self.client.seek(by=float(seconds))

    @Slot(float)
    def setVolume(self, level):
        level = max(0.0, min(MAX_VOLUME, float(level)))
        request = [level, False]
        self._volume_request = request

        def done(ok, _err, _msg):
            if self._volume_request is request:
                if ok:
                    request[1] = True
                else:
                    self._volume_request = None
        if self.client.volume(level=level, callback=done) is None:
            self._volume_request = None

    @Slot(float)
    def adjustVolume(self, by):
        """Keys/wheel step from the latest request while status is catching up."""
        base = self._volume_request[0] if self._volume_request is not None else self.volume
        self.setVolume(round(base + by, 3))

    @Slot()
    def toggleMute(self):
        self.client.mute()

    @Slot()
    def toggleBeam(self):
        self.client.beam()

    @Slot(int)
    def chapterStep(self, by):
        self.client.chapter(by=-1 if by < 0 else 1)

    @Slot()
    def quit(self):
        self.stop()

    # ---- socket ----
    def _try_connect(self):
        if not self._get_running() or self._refused:
            return
        if self._sock is not None:
            self._sock.abort()
            self._sock.deleteLater()
        self._buf = b""
        self._sock = QLocalSocket(self)
        self._sock.connected.connect(self._on_connected)
        self._sock.readyRead.connect(self._on_ready_read)
        self._sock.disconnected.connect(self._on_disconnected)
        self._sock.errorOccurred.connect(self._on_sock_error)
        self._sock.connectToServer(self._socket_path)

    def _on_sock_error(self, err):
        if self._connected:
            return  # disconnected handler deals with it
        if err in _RETRYABLE and self._get_running() and not self._refused:
            if time.monotonic() < self._deadline:
                self._retry.start()
                return
            self._fail(f"player did not open its control socket within {self.connect_timeout:g} s")
            return
        if self._get_running() and not self._refused:
            self._fail(f"control socket: {self._sock.errorString()}")

    def _on_connected(self):
        # The socket is open but the player may still refuse (one client at a time);
        # we count as connected only after `hello`.
        pass

    def _on_ready_read(self):
        self._on_ready_read_from(self.sender() or self._sock)

    def _on_ready_read_from(self, sock):
        if sock is not self._sock:
            sock.readAll()  # a stale connection from before a retry
            return
        self._buf += bytes(sock.readAll())
        while b"\n" in self._buf:
            line, self._buf = self._buf.split(b"\n", 1)
            line = line.strip()
            if not line:
                continue
            try:
                msg = json.loads(line)
            except (json.JSONDecodeError, UnicodeDecodeError):
                continue
            if isinstance(msg, dict):
                self._handle(msg)

    def _on_disconnected(self):
        self._volume_request = None
        was = self._connected
        if was:
            self._connected = False
            self._save_timer.stop()
            self._emit_save()
            self.connectedChanged.emit()
        # Reconnect if the player is still alive and didn't say goodbye.
        if (self._get_running() and not self._exit_reason and not self._refused
                and self._reconnects < self.max_reconnects):
            self._reconnects += 1
            self._deadline = time.monotonic() + self.connect_timeout
            self._retry.start()

    def _handle(self, msg):
        ev = msg.get("ev")
        if not self._got_hello and ev != "hello":
            # Anything but hello first is a refusal (PROTOCOL.md: "a second
            # connection is refused with an error line"; the line's shape isn't
            # specified, so accept any error-ish object).
            if "error" in msg or ev in ("error", "reply", "exit"):
                self._refused = True
                self._fail("player refused the control connection: "
                           + str(msg.get("error") or msg))
                if self._sock is not None:
                    self._sock.abort()
            return
        if ev == "hello":
            if self._got_hello and msg.get("file") and str(msg["file"]) != self._path:
                # A load can finish while disconnected, losing its `loaded`
                # event. The new hello is the media boundary in that case.
                self._emit_save()
                self._outgoing_position = None
                self._last_saved = None
            self._got_hello = True
            self._hello = msg
            if msg.get("file"):
                self._path = str(msg["file"])
            self._duration = float(msg.get("duration") or 0.0)
            self._connected = True
            self._reconnects = 0
            self.connectedChanged.emit()
            if "position" in msg:
                try:
                    self._position = float(msg.get("position") or 0.0)
                except (TypeError, ValueError):
                    pass
            self._set_chapters(msg.get("chapters") or [])
            self.helloReceived.emit(msg)
            self.client.status()
            if SAVE_INTERVAL_MS > 0:
                self._save_timer.start()
        elif ev == "status":
            self._apply_status(msg)
        elif ev == "reply":
            rid = msg.get("id")
            ok = bool(msg.get("ok"))
            err = str(msg.get("error") or "")
            cb = self._callbacks.pop(rid, None) if isinstance(rid, (int, str)) else None
            if cb is not None:
                cb(ok, err, msg)
            self.replyReceived.emit(rid, ok, err)
        elif ev == "loaded":
            self._on_loaded(msg)
        elif ev == "key":
            self.keyEvent.emit(msg)
        elif ev == "mouse":
            self.mouseEvent.emit(msg)
        elif ev == "playlist_step":
            direction = msg.get("direction")
            if type(direction) is int and direction in (-1, 1):
                self.playlistStep.emit(direction)
        elif ev == "beam_choice":
            if type(msg.get("on")) is bool:
                self.beamChosen.emit(msg["on"])
        elif ev == "exit":
            self._exit_reason = str(msg.get("reason") or "")
            self._exit_error = str(msg.get("error") or "")
            if self._exit_error:
                self._last_error = self._exit_error
            self.exitEvent.emit(self._exit_reason, self._exit_error)

    def _on_loaded(self, msg):
        """New media in the same player: save the old file, then switch over."""
        self._save_timer.stop()
        self._emit_save()
        self._outgoing_position = None
        f = str(msg.get("file") or "")
        if f:
            self._path = f
        try:
            self._duration = float(msg.get("duration") or 0.0)
        except (TypeError, ValueError):
            self._duration = 0.0
        try:
            self._position = float(msg.get("position") or 0.0)
        except (TypeError, ValueError):
            self._position = 0.0
        self._eof = False
        self._last_saved = None
        self._status = self._status.after_load()
        self._hello = dict(self._hello, file=self._path, duration=self._duration,
                           chapters=msg.get("chapters") or [])
        self._set_chapters(msg.get("chapters") or [])
        self.runningChanged.emit()          # path
        self.statusChanged.emit()
        self.loaded.emit(msg)
        if SAVE_INTERVAL_MS > 0:
            self._save_timer.start()

    def load(self, path, start=0.0, callback=None, audio_track=None, sub_track=(),
             audio_offset=None):
        """Send `load` (PROTOCOL.md). sub_track=() leaves it out, None = off.
        Returns the command id, or None if not connected."""
        outgoing = (self._position, self._duration)

        def done(ok, err, msg):
            # A successful reply precedes the new file's status, but `loaded`
            # comes later. Keep saving the outgoing spot under the old path.
            if ok and self._outgoing_position is None:
                self._outgoing_position = outgoing
            if callback is not None:
                callback(ok, err, msg)

        return self.client.load(path, start=start, callback=done, audio_track=audio_track,
                                sub_track=sub_track, audio_offset=audio_offset)

    def _apply_status(self, msg):
        self._status = self._status.merged(msg)
        status = Status.from_wire(msg)
        if status.has_volume and self._volume_request is not None and self._volume_request[1]:
            self._volume_request = None
        try:
            self._position = float((status.position if status.has_position else self._position) or 0.0)
        except (TypeError, ValueError):
            pass
        try:
            d = float((status.duration if status.has_duration else self._duration) or 0.0)
            if d > 0:
                self._duration = d
        except (TypeError, ValueError):
            pass
        self._paused = bool(status.paused if status.has_paused else self._paused)
        self._eof = bool(status.eof if status.has_eof else self._eof)
        self.statusChanged.emit()

    # ---- saving ----
    def _emit_save(self):
        if not self._path or not self._got_hello:
            return
        position, duration = self._outgoing_position or (self._position, self._duration)
        key = (round(position, 1), round(duration, 1))
        if key == self._last_saved:
            return
        self._last_saved = key
        self.savePosition.emit(self._path, position, duration)

    @Slot()
    def save_now(self):
        """Save the position now (Esc back to the library: "remembers spot")."""
        self._emit_save()

    def _periodic_save(self):
        self._emit_save()

    # ---- process ----
    def _read_stderr(self, final=False):
        data = self._err_partial + bytes(self._proc.readAllStandardError()).decode("utf-8", "replace")
        lines = data.split("\n")
        self._err_partial = "" if final else lines.pop()
        for line in lines:
            line = line.rstrip("\r")
            if final and not line:
                continue
            self._log_write(line + "\n")
            if line.strip():
                self._stderr.append(line)

    def _proc_error(self, err):
        """spawn.Process reports only a failed start here."""
        self._fail(f"could not start {self.binary}: {err}")
        self._finish(-1)

    def _proc_finished(self, code, _status):
        self._read_stderr(final=True)
        self._retry.stop()
        # The process can be reaped before the socket's last lines (the `exit`
        # event) were dispatched; drain them so the summary has the reason.
        sock = self._sock
        if sock is not None:
            for _ in range(20):
                if sock.bytesAvailable() == 0 and not sock.waitForReadyRead(50):
                    break
                if sock.bytesAvailable():
                    self._on_ready_read_from(sock)
        self._finish(code)

    def _fail(self, text):
        self._last_error = text
        self.errorOccurred.emit(text)
        self.runningChanged.emit()

    def _finish(self, code):
        if self._finished_emitted:
            return
        self._finished_emitted = True
        self._callbacks.clear()
        self._save_timer.stop()
        self._emit_save()
        if self._connected:
            self._connected = False
            self.connectedChanged.emit()
        if self._sock is not None:
            self._sock.abort()
        if self._socket_path and os.path.exists(self._socket_path):
            try:
                os.unlink(self._socket_path)
            except OSError:
                pass
        # The relay can report a missing host after a control connection failed.
        if self._direct and code == KMS_NO_HOST and self._stderr:
            self._last_error = self._stderr[-1]
        if code != 0 and not self._last_error:
            tail = [l for l in self._stderr if "error" in l.lower()] or list(self._stderr)
            self._last_error = tail[-1] if tail else f"player exited with code {code}"
        summary = {
            "path": self._path, "position": self._position, "duration": self._duration,
            "eof": self._eof, "reason": self._exit_reason, "error": self._last_error,
            "exit_code": int(code), "connected": self._got_hello, "direct": self._direct,
        }
        if self._list:
            summary["list"] = True
        self._close_log(f"# exit: code {int(code)} reason {self._exit_reason or '-'}"
                        f"{' error ' + self._last_error if self._last_error else ''}"
                        f" at {time.strftime('%H:%M:%S')}\n")
        if self._timing_log_path:
            # The player has closed its file; account for growth during this run.
            rotate_logs(os.path.dirname(self._timing_log_path))
        self.runningChanged.emit()
        self.finished.emit(summary)


def _logs_newest_first(d, prefix="player-", suffix=".log"):
    """Matching log names in d, newest (last written) first."""
    try:
        names = [n for n in os.listdir(d) if n.startswith(prefix) and n.endswith(suffix)]
    except OSError:
        return []

    def key(n):
        try:
            return (os.stat(os.path.join(d, n)).st_mtime_ns, n)
        except OSError:
            return (0, n)
    return sorted(names, key=key, reverse=True)


def rotate_logs(d, keep=LOG_KEEP, *, timing_keep=TIMING_LOG_KEEP,
                timing_max_bytes=TIMING_LOG_MAX_BYTES, active_timing=""):
    """Prune oldest logs to their limits; never unlink active_timing.

    The active timing file counts toward both limits, but can exceed them
    until the player exits. Call only at session boundaries, not periodically.
    """
    for n in _logs_newest_first(d)[keep:]:
        try:
            os.unlink(os.path.join(d, n))
        except OSError:
            pass
    timing = []
    for n in _logs_newest_first(d, "timing-", (".jsonl", ".jsonl.gz")):
        path = os.path.join(d, n)
        try:
            timing.append((path, os.stat(path).st_size))
        except OSError:
            pass
    active = os.path.abspath(active_timing) if active_timing else ""
    # At startup the player has not created its timing file yet: reserve its slot.
    count = len(timing) + int(bool(active) and not any(
        os.path.abspath(path) == active for path, _ in timing))
    size = sum(s for _, s in timing)
    for path, file_size in reversed(timing):
        if count <= timing_keep and size <= timing_max_bytes:
            break
        if os.path.abspath(path) == active:
            continue
        try:
            os.unlink(path)
        except OSError:
            continue
        count -= 1
        size -= file_size


def newest_log(d=None):
    """The newest player log in d (default the logs dir), or ""."""
    d = os.fspath(d) if d else os.fspath(P.player_logs_dir())
    names = _logs_newest_first(d)
    return os.path.join(d, names[0]) if names else ""
