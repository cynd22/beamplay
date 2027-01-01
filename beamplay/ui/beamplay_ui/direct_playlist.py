"""The library's direct-display tab. The M3U owns its order and the player resolves progress."""

import fcntl
import json
import subprocess
from concurrent.futures import ThreadPoolExecutor

from PySide6.QtCore import QObject, Property, Signal, Slot

from . import console_playlist
from .paths import console_service_installed
from .session import KMS_NO_HOST
from .models import title_of
from .track_memory import folder_of


def file_version(path):
    try:
        st = path.stat()
    except FileNotFoundError:
        return None
    return st.st_ino, st.st_mtime_ns, st.st_size


def read_summary(binary, path):
    version = file_version(path)
    if version is None:
        return dict(rows=[], current=0, initial=0, remaining=0, unknown=0, position=0), None
    prog = list(binary) if isinstance(binary, (list, tuple)) else [binary]
    result = subprocess.run(prog + ["list", "--json", "--file", str(path)], capture_output=True,
                            text=True, timeout=120, stdin=subprocess.DEVNULL)
    if result.returncode:
        raise ValueError(result.stderr.strip() or "Could not read the direct playlist.")
    summary = json.loads(result.stdout)
    for row in summary["rows"]:
        row["title"] = title_of(row["path"])
    return summary, version


class DirectPlaylist(QObject):
    changed = Signal()
    helperChanged = Signal()
    _done = Signal(object, object, str)

    def __init__(self, extras):
        super().__init__(extras)
        self.extras = extras
        self.backend = extras.backend
        self.path = console_playlist.default_list()
        self._pool = ThreadPoolExecutor(1, thread_name_prefix="direct-playlist")
        self._closed = self._busy = self._helper = False
        self._error = ""
        self._summary = {}
        self._version = None
        self._launch = None
        self._preparing_service = False
        self._done.connect(self._received)
        self.backend.session.finished.connect(self._finished)
        self.reload()

    summary = Property("QVariantMap", lambda self: self._summary, notify=changed)
    busy = Property(bool, lambda self: self._busy, notify=changed)
    error = Property(str, lambda self: self._error, notify=changed)
    helper = Property(bool, lambda self: self._helper, notify=helperChanged)

    @Slot()
    def checkHelper(self):
        available = console_service_installed() or self.backend.kms_host_alive()
        if available != self._helper:
            self._helper = available
            self.helperChanged.emit()

    def shutdown(self):
        self._closed = True
        self._pool.shutdown(wait=True)

    @Slot()
    def reload(self):
        if self._busy or self._closed:
            return
        if self.backend.session.running:
            self.backend._submit("direct-list-read", self.reload)
        elif not self.path.exists():
            self._summary, self._version = read_summary(self.backend.binary, self.path)
            self._error = ""
            self.changed.emit()
        else:
            self._run()

    def _run(self, save=None):
        binary, path, expected_version = self.backend.binary, self.path, self._version
        self._reading = save is None
        self._busy = True
        self._error = ""
        self.changed.emit()

        def work():
            try:
                if save:
                    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
                    with open(str(path) + ".lock", "a") as lock:
                        try:
                            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                        except BlockingIOError:
                            raise ValueError("The direct playlist is already in use.") from None
                        if file_version(path) != expected_version:
                            raise ValueError("The playlist changed on disk. Reopen the tab to refresh it.")
                        save()
                summary, version = read_summary(binary, path)
            except (OSError, ValueError, TypeError, RuntimeError, KeyError, subprocess.TimeoutExpired) as exc:
                self._done.emit(None, None, str(exc))
            else:
                self._done.emit(summary, version, "")
        self._pool.submit(work)

    @Slot(object, object, str)
    def _received(self, summary, version, error):
        if self._closed:
            return
        self._busy = False
        launch, self._launch = self._launch, None
        if summary is not None:
            self._summary, self._version = summary, version
        self._error = error
        self.changed.emit()
        if self._preparing_service:
            self._preparing_service = False
            if error:
                self.backend.session.stop()
            else:
                self.backend.session.playlist_saved()
        if error:
            self.backend.notice.emit(error)
        elif self._reading and not self.backend.session.running and self._library_progress_changed():
            self._save(self._paths(), self._summary["initial"])
        elif launch is not None:
            try:
                self.backend.session.start_list(str(self.path), *launch)
            except (OSError, RuntimeError) as exc:
                self.backend.notice.emit(str(exc))

    def _library_progress_changed(self):
        for entry in self._summary["rows"]:
            row = self.backend.db.file(entry["path"])
            if row is None:
                continue
            updated = row.last_played or 0
            if updated > entry["updated"]:
                return True
            # Manually ticking a file keeps its last playback date.
            if updated == entry["updated"] and row.watched != entry["watched"]:
                return True
        return False

    def _paths(self):
        return [row["path"] for row in self._summary.get("rows", [])]

    def _save_order(self, order):
        paths = self._paths()
        initial = self._summary.get("initial", 0)
        start = order.index(initial) if initial in order else min(initial, len(order) - 1)
        self._save([paths[index] for index in order], max(0, start))

    def _save(self, paths, initial, launch=None):
        if self._busy or self.backend.session.running or self._closed:
            return
        self._launch = launch
        if not paths:
            self._run(lambda: console_playlist.export_list(self.path, {}, 0, []))
            return
        entries = []
        previous = {row["path"]: row for row in self._summary.get("rows", [])}
        for path in paths:
            row = self.backend.db.file(path)
            memory = self.extras.memory.get(folder_of(path))
            look = self.extras.shaders.chosen_for(path) or ""
            entries.append((path, previous.get(path, {}), row, memory, look))
        output, _ = self.extras.outputs.current()
        lights = (self.extras.config.text("reference_nits"), self.extras.config.text("peak_nits"))
        binary = self.backend.binary
        if launch and not launch[1] and console_service_installed():
            # Watch the initiating login while the export reads media and brightness.
            # Only a completed export opens the sender's playback gate.
            self._launch = None
            try:
                self.backend.session.start_list(str(self.path), *launch, service=True)
            except (OSError, RuntimeError) as exc:
                self.backend.notice.emit(str(exc))
                return
            self._preparing_service = True
        self._run(lambda: console_playlist.save_library_list(
            self.path, binary, output, lights, initial, entries))

    @Slot("QVariantList")
    def add(self, items):
        from .extras import expand_paths, to_path
        files = expand_paths([to_path(u) for u in items])
        if files:
            for path in files:
                self.extras._ensure_row(path)
            self._save(self._paths() + files, self._summary.get("initial", 0))
        elif items:
            self.backend.notice.emit("No playable video to add.")

    @Slot(int, int)
    def move(self, src, dst):
        order = list(range(len(self._paths())))
        if 0 <= src < len(order) and 0 <= dst < len(order) and src != dst:
            order.insert(dst, order.pop(src))
            self._save_order(order)

    @Slot(int)
    def remove(self, index):
        order = list(range(len(self._paths())))
        if 0 <= index < len(order):
            del order[index]
            self._save_order(order)

    @Slot(bool, bool)
    def play(self, restart, window):
        if not window:
            self.checkHelper()
            if not self.helper:
                return
        paths = self._paths()
        if paths:
            self._save(paths, self._summary.get("initial", 0), (restart, window))

    def _finished(self, result):
        if self._closed or not result.get("list"):
            return
        self._preparing_service = False
        try:
            console_playlist.import_resume(self.backend.db, self.path.with_name(self.path.name + ".resume.json"))
            self.backend.playlist.refresh()
            self.extras._rebuild_continue()
        except (ValueError, OSError) as exc:
            self.backend.notice.emit(f"Could not read the saved positions: {exc}")
        self.checkHelper()
        self.reload()
        if result.get("exit_code") == KMS_NO_HOST and result.get("direct") and not console_service_installed():
            self._helper = False
            self.helperChanged.emit()
        elif result.get("error"):
            self.backend.notice.emit(result["error"])
        self.extras.raiseRequested.emit()
