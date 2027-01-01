"""Still frames of where a video is up to, for the library's now-playing area.

One ffmpeg frame grab (`-ss POS -frames:v 1`, WIDTH px wide at the frame's
display aspect, so a 4:3 or anamorphic DVD is not stretched; under
`nice -n 19 ionice -c 3`) per trigger, cached per file in
`$XDG_CACHE_HOME/beamplay/stills/<sha1(path)>.jpg` (the latest spot replaces
the previous one). The library window letterboxes it into its 16:9 box.

Triggers: the player pauses (after GRAB_DELAY_MS, so a quick pause/resume
costs nothing) and the player exits (Esc back to the library, stop, quit,
Alt+F4, a crash) at the last known position. Never while it plays unpaused: a
pending grab is dropped and a running ffmpeg is killed on resume.

The worker thread only runs ffmpeg; it never touches the db or Qt objects
other than emitting the bridge signal.
"""

import hashlib
import os
import subprocess
import threading
from concurrent.futures import ThreadPoolExecutor

from PySide6.QtCore import QObject, QTimer, QUrl, Property, Signal, Slot

from . import paths as P
from .probe import low_priority

GRAB_DELAY_MS = 600
GRAB_TIMEOUT = 20
WIDTH = 960


def still_name(path):
    return hashlib.sha1(str(path).encode("utf-8", "surrogateescape")).hexdigest() + ".jpg"


def grab_command(path, out, at, width=WIDTH):
    return ["ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
            "-ss", f"{max(0.0, float(at)):.3f}", "-i", str(path), "-frames:v", "1",
            # Square pixels first (display aspect), then the width.
            "-vf", f"scale=trunc(iw*sar/2)*2:ih,setsar=1,scale={int(width)}:-2",
            "-q:v", "4", str(out)]


class _Bridge(QObject):
    done = Signal(str, str, float, int)  # media path, still file ("" = failed), position, generation


class StillGrabber(QObject):
    changed = Signal()

    def __init__(self, session, out_dir=None, delay_ms=GRAB_DELAY_MS, parent=None, command=None):
        super().__init__(parent)
        self.session = session
        self.dir = str(out_dir or P.stills_dir())
        self._command = command or (lambda path, out, at: low_priority(grab_command(path, out, at)))
        self._pool = ThreadPoolExecutor(1, thread_name_prefix="still")
        self._bridge = _Bridge()
        self._bridge.done.connect(self._on_done)
        self._timer = QTimer(self, singleShot=True, interval=delay_ms)
        self._timer.timeout.connect(self._grab_now)
        self._lock = threading.Lock()
        self._proc = None                # the running ffmpeg (worker thread)
        self._generation = 0             # invalidates queued/spawning work and delayed results
        self._last = None                # (path, rounded position) last requested
        self._positions = {}             # path -> position of its cached still
        self._versions = {}              # path -> bump per new still (QML cache-busting)
        self._was_paused = None
        self.grabs = []                  # (path, position) requested; the tests read it
        self._closed = False
        session.statusChanged.connect(self._on_status)
        session.connectedChanged.connect(self._on_connected)
        session.finished.connect(self._on_finished)

    def out_path(self, path):
        return os.path.join(self.dir, still_name(path))

    # ---- triggers ----
    def _playing(self):
        s = self.session
        return bool(s.connected and not s.paused and not s.eof)

    def _on_connected(self):
        if not self.session.connected:
            self._timer.stop()
            self._was_paused = None

    def _on_status(self):
        s = self.session
        if not s.connected:
            return
        paused = bool(s.paused)
        if paused != self._was_paused:
            first = self._was_paused is None
            self._was_paused = paused
            if paused and not first:
                self._timer.start()
            elif not paused:
                self._cancel()

    def _on_finished(self, summary):
        self._timer.stop()
        path = str((summary or {}).get("path") or "")
        pos = (summary or {}).get("position")
        if path and isinstance(pos, (int, float)):
            self.request(path, float(pos))

    def _cancel(self):
        self._timer.stop()
        with self._lock:
            self._generation += 1
            p = self._proc
        if p is not None and p.poll() is None:
            try:
                p.kill()
            except OSError:
                pass

    def _grab_now(self):
        s = self.session
        if self._playing() or not s.connected:
            return
        self.request(s.path, float(s.position))

    # ---- grabbing ----
    def request(self, path, position):
        """Grab path at position unless the player is playing it unpaused."""
        if self._closed or not path or not os.path.isfile(path):
            return False
        s = self.session
        if self._playing() and s.path == path:
            return False
        key = (path, round(position, 1))
        cached = self._positions.get(path)
        # An older file on disk does not mean the last request succeeded.
        # Keep _last too: a different queued spot may still replace this one.
        if (key == self._last and cached is not None and round(cached, 1) == key[1]
                and os.path.exists(self.out_path(path))):
            return False
        self._last = key
        self.grabs.append((path, position))
        out = self.out_path(path)
        cmd = self._command(path, out + ".part.jpg", position)
        with self._lock:
            generation = self._generation

        def job():
            res, p = "", None
            try:
                with self._lock:
                    if generation != self._generation:
                        return
                os.makedirs(os.path.dirname(out), exist_ok=True)
                with self._lock:
                    if generation != self._generation:
                        return
                # Popen can block: let resume/shutdown invalidate this job
                # meanwhile, then kill its child as soon as we have the handle.
                p = subprocess.Popen(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                                     stderr=subprocess.DEVNULL)
                with self._lock:
                    self._proc = p
                    cancelled = generation != self._generation
                if cancelled:
                    try:
                        p.kill()
                    except OSError:
                        pass
                try:
                    code = p.wait(timeout=GRAB_TIMEOUT)
                except subprocess.TimeoutExpired:
                    p.kill()
                    p.wait()
                    code = -1
                tmp = out + ".part.jpg"
                with self._lock:
                    if (generation == self._generation and code == 0
                            and os.path.exists(tmp) and os.path.getsize(tmp) > 0):
                        os.replace(tmp, out)
                        res = out
                if not res and os.path.exists(tmp):
                    os.unlink(tmp)
            except (OSError, ValueError):
                res = ""
            finally:
                with self._lock:
                    if self._proc is p:
                        self._proc = None
                self._bridge.done.emit(path, res, position, generation)
        self._pool.submit(job)
        return True

    def _on_done(self, path, out, position, generation=None):
        if self._closed or not out or (generation is not None and generation != self._generation):
            return
        self._positions[path] = position
        self._versions[path] = self._versions.get(path, 0) + 1
        self.changed.emit()

    # ---- QML ----
    revision = Property(int, lambda self: sum(self._versions.values()), notify=changed)

    @Slot(str, result=str)
    def stillFor(self, path):
        """file:// URL of path's cached still ("" if none), cache-busted."""
        if not path:
            return ""
        out = self.out_path(path)
        if not os.path.exists(out):
            return ""
        return QUrl.fromLocalFile(out).toString() + f"?v={self._versions.get(path, 0)}"

    def wait_idle(self, timeout=10.0):
        """Tests: wait for queued grabs to finish."""
        f = self._pool.submit(lambda: None)
        f.result(timeout)

    def shutdown(self):
        self._closed = True
        self._cancel()
        self._pool.shutdown(wait=False, cancel_futures=True)
