"""The folder browser: the library window's top half (a Dolphin-like folder list).

  * FolderModel lists one folder: its subfolders, then its videos (is_video),
    each group in natural order (natsort), hidden names skipped. Listing runs
    on a worker thread with os.scandir (no stat per file: the dirent type is
    enough), so a big folder or a slow drive never blocks the UI; a newer
    request drops an older result. Each video row carries its progress /
    watched mark from the db's positions (one range query per folder, GUI
    thread). Back / up keep a history and re-select the folder you came from.
    A QFileSystemWatcher relists the folder when it changes (debounced).
  * Browser (extras.browser) owns the window's FolderModel, remembers its last
    folder (settings.browser_folder) and builds the Places list: Home, mounted
    drives (/run/media/$USER/*, /media/$USER/*, /mnt/*: mount points only) and
    recent folders (folders of recently played files). Continue watching is
    extras.continueItems.
"""

import os
import sqlite3
from concurrent.futures import ThreadPoolExecutor

from PySide6.QtCore import (QAbstractListModel, QByteArray, QFileSystemWatcher, QModelIndex,
                            QObject, Qt, QTimer, Property, Signal, Slot)

from .models import title_of
from .natsort import natural_key
from .scanner import is_video

LAST_FOLDER_SETTING = "browser_folder"
RECENT_FOLDERS_MAX = 8
HISTORY_MAX = 50
RELIST_MS = 300


def list_folder(path):
    """(subfolder names, video names) of path, each in natural order. Hidden
    names are skipped; entries that can't be read are left out. Raises OSError
    when the folder itself can't be listed."""
    dirs, files = [], []
    with os.scandir(path) as it:
        for e in it:
            name = e.name
            if name.startswith("."):
                continue
            try:
                if e.is_dir():
                    dirs.append(name)
                elif is_video(name) and e.is_file():
                    files.append(name)
            except OSError:
                continue
    dirs.sort(key=natural_key)
    files.sort(key=natural_key)
    return dirs, files


def drive_bases(user=None):
    user = user or os.environ.get("USER") or os.path.basename(os.path.expanduser("~"))
    return [f"/run/media/{user}", f"/media/{user}", "/mnt"]


def mounted_drives(bases=None, is_mount=os.path.ismount):
    """[(name, path)] of the mount points directly under bases, natural order."""
    out = []
    for base in bases if bases is not None else drive_bases():
        try:
            names = sorted(os.listdir(base), key=natural_key)
        except OSError:
            continue
        for n in names:
            p = os.path.join(base, n)
            if not n.startswith(".") and os.path.isdir(p) and is_mount(p):
                out.append((n, p))
    return out


def recent_folders(rows, limit=RECENT_FOLDERS_MAX, exists=os.path.isdir):
    """Folders of the most recently played files, newest first, no repeats."""
    seen, out = set(), []
    for r in sorted((r for r in rows if r.last_played), key=lambda r: -r.last_played):
        f = os.path.dirname(r.path)
        if f in seen:
            continue
        seen.add(f)
        if exists(f):
            out.append(f)
            if len(out) >= limit:
                break
    return out


def db_marks(db):
    """marks(folder) -> {path: (progress, watched)} from the db's positions."""
    def marks(folder):
        try:
            return {r.path: (r.progress, r.watched) for r in db.files_in(folder)}
        except sqlite3.ProgrammingError:
            return {}               # shutting down: the db is closed already
    return marks


class _Bridge(QObject):
    listed = Signal(int, str, object)          # generation, folder, (dirs, files) | Exception


class FolderModel(QAbstractListModel):
    """One folder's rows: subfolders, then videos.

    QML reads `selectIndex` after `listed` to put the cursor on the folder you
    came from (up / back), the file asked for (show(path)), or where it was
    (a relist)."""
    NameRole = Qt.UserRole + 1
    PathRole = Qt.UserRole + 2
    KindRole = Qt.UserRole + 3          # "dir" | "file"
    TitleRole = Qt.UserRole + 4
    ProgressRole = Qt.UserRole + 5
    WatchedRole = Qt.UserRole + 6

    folderChanged = Signal()
    loadingChanged = Signal()
    listed = Signal()                    # rows replaced; selectIndex is fresh

    def __init__(self, marks=None, watch=True, parent=None):
        super().__init__(parent)
        self._marks_fn = marks or (lambda folder: {})
        self._folder = ""
        self._rows = []                  # [(kind, name, path)]
        self._marks = {}
        self._history = []
        self._gen = 0
        self._loading = False
        self._error = ""
        self._select_path = ""
        self._select_index = -1
        self._current_path = ""          # the view's cursor (noteCurrent), kept over relists
        self._closed = False
        self._pool = ThreadPoolExecutor(1, thread_name_prefix="list")
        self._bridge = _Bridge()
        self._bridge.listed.connect(self._on_listed)
        self._watcher = None
        if watch:
            self._watcher = QFileSystemWatcher(self)
            self._relist = QTimer(self, singleShot=True, interval=RELIST_MS)
            self._relist.timeout.connect(self.refresh)
            self._watcher.directoryChanged.connect(lambda _p: self._relist.start())

    # ---- Qt model ----
    def roleNames(self):
        return {self.NameRole: QByteArray(b"name"), self.PathRole: QByteArray(b"path"),
                self.KindRole: QByteArray(b"kind"), self.TitleRole: QByteArray(b"title"),
                self.ProgressRole: QByteArray(b"progress"), self.WatchedRole: QByteArray(b"watched")}

    def rowCount(self, parent=QModelIndex()):
        return 0 if parent.isValid() else len(self._rows)

    def data(self, index, role=Qt.DisplayRole):
        if not index.isValid() or not 0 <= index.row() < len(self._rows):
            return None
        kind, name, path = self._rows[index.row()]
        if role in (self.NameRole, Qt.DisplayRole):
            return name
        if role == self.PathRole:
            return path
        if role == self.KindRole:
            return kind
        if role == self.TitleRole:
            return title_of(path) if kind == "file" else name
        if role == self.ProgressRole:
            return float(self._marks.get(path, (0.0, False))[0]) if kind == "file" else 0.0
        if role == self.WatchedRole:
            return bool(self._marks.get(path, (0.0, False))[1]) if kind == "file" else False
        return None

    # ---- properties ----
    def _parent_of(self, folder):
        p = os.path.dirname(folder)
        return p if p and p != folder else ""

    folder = Property(str, lambda self: self._folder, notify=folderChanged)
    folderName = Property(str, lambda self: os.path.basename(self._folder) or self._folder,
                          notify=folderChanged)
    canUp = Property(bool, lambda self: bool(self._parent_of(self._folder)), notify=folderChanged)
    canBack = Property(bool, lambda self: bool(self._history), notify=folderChanged)
    loading = Property(bool, lambda self: self._loading, notify=loadingChanged)
    error = Property(str, lambda self: self._error, notify=listed)
    count = Property(int, lambda self: len(self._rows), notify=listed)
    selectIndex = Property(int, lambda self: self._select_index, notify=listed)

    def rows(self):
        return list(self._rows)

    # ---- navigation ----
    @Slot(str, result=bool)
    def setFolder(self, path):
        """Go to path (a folder; a file shows its folder with it selected)."""
        return self._go(path, push=True)

    def _go(self, path, push=True, select=""):
        p = os.path.abspath(os.path.expanduser(str(path or "").strip() or "~"))
        if os.path.isfile(p):
            select, p = p, os.path.dirname(p)
        if not os.path.isdir(p):
            self._error = f"Not a folder: {p}"
            self.listed.emit()
            return False
        if push and self._folder and p != self._folder:
            self._history.append(self._folder)
            del self._history[:-HISTORY_MAX]
        if p != self._folder:
            self._current_path = ""
        self._list(p, select)
        return True

    @Slot(str, result=bool)
    def show(self, path):
        """A file's folder with the file selected (Continue watching)."""
        return self._go(path, push=True)

    @Slot(result=bool)
    def up(self):
        parent = self._parent_of(self._folder)
        if not parent:
            return False
        return self._go(parent, push=True, select=self._folder)

    @Slot(result=bool)
    def back(self):
        while self._history:
            prev = self._history.pop()
            if os.path.isdir(prev):
                came = self._folder
                self._current_path = ""
                self._list(prev, came if os.path.dirname(came) == prev else "")
                return True
        self.folderChanged.emit()
        return False

    @Slot()
    def refresh(self):
        if self._folder:
            self._list(self._folder, self._current_path)

    def _list(self, folder, select):
        if self._closed:
            return
        self._gen += 1
        gen = self._gen
        changed = folder != self._folder
        self._folder = folder
        self._select_path = select
        if self._watcher is not None:
            old = self._watcher.directories()
            if old != [folder]:
                if old:
                    self._watcher.removePaths(old)
                self._watcher.addPath(folder)
        if not self._loading:
            self._loading = True
            self.loadingChanged.emit()
        if changed:
            self.folderChanged.emit()

        def job():
            try:
                res = list_folder(folder)
            except Exception as e:  # listing failures must always finish the request
                res = e
            if not self._closed:
                self._bridge.listed.emit(gen, folder, res)
        self._pool.submit(job)

    def _on_listed(self, gen, folder, res):
        if self._closed or gen != self._gen:
            return                         # a newer listing is on its way
        rows = []
        if isinstance(res, Exception):
            detail = res.strerror if isinstance(res, OSError) and res.strerror else str(res)
            self._error = f"Can't open {folder}: {detail}"
            dirs, files = [], []
        else:
            self._error = ""
            dirs, files = res
        rows += [("dir", n, os.path.join(folder, n)) for n in dirs]
        rows += [("file", n, os.path.join(folder, n)) for n in files]
        self.beginResetModel()
        self._rows = rows
        self._marks = self._marks_fn(folder) if files else {}
        self.endResetModel()
        paths = [r[2] for r in rows]
        want = self._select_path or self._current_path
        if want in paths:
            self._select_index = paths.index(want)
        else:
            self._select_index = 0 if rows else -1
        self._select_path = ""
        self._loading = False
        self.loadingChanged.emit()
        self.listed.emit()

    # ---- marks and rows ----
    def refresh_marks(self):
        """Positions or watched changed: re-read the marks (no relisting)."""
        if not self._rows or not any(r[0] == "file" for r in self._rows):
            return
        self._marks = self._marks_fn(self._folder)
        self.dataChanged.emit(self.index(0), self.index(len(self._rows) - 1),
                              [self.ProgressRole, self.WatchedRole])

    @Slot(int)
    def noteCurrent(self, i):
        """The view's cursor moved to row i: kept when the folder is relisted."""
        self._current_path = self._rows[i][2] if 0 <= i < len(self._rows) else ""

    @Slot(int, result=str)
    def pathAt(self, i):
        return self._rows[i][2] if 0 <= i < len(self._rows) else ""

    @Slot(int, result=str)
    def kindAt(self, i):
        return self._rows[i][0] if 0 <= i < len(self._rows) else ""

    @Slot(str, result=int)
    def indexOfPath(self, path):
        for i, r in enumerate(self._rows):
            if r[2] == path:
                return i
        return -1

    def shutdown(self):
        self._closed = True
        self._pool.shutdown(wait=False, cancel_futures=True)


class Browser(QObject):
    """extras.browser: the window's folder list, its Places and its memory."""
    placesChanged = Signal()

    def __init__(self, db, parent=None, bases=None, is_mount=os.path.ismount, home=None):
        super().__init__(parent)
        self.db = db
        self._bases = bases if bases is not None else drive_bases()
        self._is_mount = is_mount
        self._home = home or os.path.expanduser("~")
        self._model = FolderModel(db_marks(db), parent=self)
        self._model.folderChanged.connect(self._remember)
        self._recent = []
        self._drives = []
        # Drives come and go: watch bases and their existing ancestors, so a
        # first mount can create the per-user base after the UI has started.
        self._mounts = QFileSystemWatcher(self)
        self._mounts.directoryChanged.connect(lambda _p: self._refresh_drives())
        self._refresh_drives()
        start = db.setting(LAST_FOLDER_SETTING, "") or ""
        if not start or not os.path.isdir(start):
            start = self._home
        self._model.setFolder(start)

    model = Property(QObject, lambda self: self._model, constant=True)

    def _remember(self):
        f = self._model.folder
        if f and f != (self.db.setting(LAST_FOLDER_SETTING, "") or ""):
            self.db.set_setting(LAST_FOLDER_SETTING, f)

    def _refresh_drives(self):
        wanted = set()
        for base in self._bases:
            base = os.path.abspath(base)
            for path in (base, os.path.dirname(base)):
                while not os.path.isdir(path):
                    parent = os.path.dirname(path)
                    if parent == path:
                        break
                    path = parent
                if os.path.isdir(path):
                    wanted.add(path)
        watched = set(self._mounts.directories())
        if watched - wanted:
            self._mounts.removePaths(sorted(watched - wanted))
        if wanted - watched:
            self._mounts.addPaths(sorted(wanted - watched))
        self._drives = mounted_drives(self._bases, self._is_mount)
        self.placesChanged.emit()

    def set_recent(self, rows):
        """From the db's file rows (extras rebuilds this with Continue watching)."""
        rec = recent_folders(rows)
        if rec != self._recent:
            self._recent = rec
            self.placesChanged.emit()

    def _places(self):
        out = [{"kind": "home", "name": "Home", "path": self._home, "icon": "user-home"}]
        out += [{"kind": "drive", "name": n, "path": p, "icon": "drive-harddisk"} for n, p in self._drives]
        return out

    places = Property("QVariantList", _places, notify=placesChanged)
    recentFolders = Property("QVariantList", lambda self: [
        {"kind": "recent", "name": os.path.basename(f) or f, "path": f, "icon": "folder-videos"}
        for f in self._recent], notify=placesChanged)

    def shutdown(self):
        self._model.shutdown()
