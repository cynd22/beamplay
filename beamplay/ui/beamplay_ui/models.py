"""The playlist model for QML."""

import os

from PySide6.QtCore import (QAbstractListModel, QModelIndex, QByteArray, Qt,
                            Property, Signal, Slot)


def format_time(seconds) -> str:
    if seconds is None or seconds != seconds or seconds < 0:
        return ""
    s = int(seconds + 0.5)
    h, rem = divmod(s, 3600)
    m, s = divmod(rem, 60)
    return f"{h}:{m:02d}:{s:02d}" if h else f"{m}:{s:02d}"


def title_of(path: str) -> str:
    return os.path.splitext(os.path.basename(path))[0]


class PlaylistModel(QAbstractListModel):
    PathRole = Qt.UserRole + 1
    TitleRole = Qt.UserRole + 2
    FolderRole = Qt.UserRole + 3
    DurationRole = Qt.UserRole + 4
    CurrentRole = Qt.UserRole + 5
    ProgressRole = Qt.UserRole + 6

    currentChanged = Signal()
    countChanged = Signal()
    changed = Signal()          # any edit: persist

    def __init__(self, info=None, parent=None):
        super().__init__(parent)
        self._paths = []
        self._current = -1
        self._info = info or (lambda path: {})   # path -> {"duration":..,"progress":..}

    def roleNames(self):
        return {self.PathRole: QByteArray(b"path"), self.TitleRole: QByteArray(b"title"),
                self.FolderRole: QByteArray(b"folder"), self.DurationRole: QByteArray(b"durationText"),
                self.CurrentRole: QByteArray(b"isCurrent"), self.ProgressRole: QByteArray(b"progress")}

    def rowCount(self, parent=QModelIndex()):
        return 0 if parent.isValid() else len(self._paths)

    def data(self, index, role=Qt.DisplayRole):
        if not index.isValid() or not 0 <= index.row() < len(self._paths):
            return None
        p = self._paths[index.row()]
        if role == self.PathRole:
            return p
        if role in (self.TitleRole, Qt.DisplayRole):
            return title_of(p)
        if role == self.FolderRole:
            return os.path.basename(os.path.dirname(p))
        if role == self.DurationRole:
            return format_time(self._info(p).get("duration"))
        if role == self.CurrentRole:
            return index.row() == self._current
        if role == self.ProgressRole:
            return float(self._info(p).get("progress") or 0.0)
        return None

    # ---- state ----
    def _get_current(self):
        return self._current

    def _set_current(self, i):
        i = int(i)
        if not -1 <= i < len(self._paths):
            i = -1
        if i == self._current:
            return
        old, self._current = self._current, i
        for r in (old, i):
            if 0 <= r < len(self._paths):
                idx = self.index(r)
                self.dataChanged.emit(idx, idx, [self.CurrentRole])
        self.currentChanged.emit()
        self.changed.emit()

    current = Property(int, _get_current, _set_current, notify=currentChanged)
    count = Property(int, lambda self: len(self._paths), notify=countChanged)
    currentPath = Property(str, lambda self: self.current_path(), notify=currentChanged)

    def paths(self):
        return list(self._paths)

    def append(self, path):
        n = len(self._paths)
        self.beginInsertRows(QModelIndex(), n, n)
        self._paths.append(path)
        self.endInsertRows()
        self.countChanged.emit()
        if self._current < 0:
            self._set_current(0)
        self.changed.emit()

    def insert(self, row, paths):
        """Insert paths before `row` (clamped; row >= count appends). The current
        item stays the same file. Returns the row the first one landed at."""
        paths = list(paths)
        n = len(self._paths)
        row = max(0, min(n, int(row)))
        if not paths:
            return row
        self.beginInsertRows(QModelIndex(), row, row + len(paths) - 1)
        self._paths[row:row] = paths
        if 0 <= self._current and row <= self._current:
            self._current += len(paths)
        self.endInsertRows()
        self.countChanged.emit()
        if self._current < 0:
            self._set_current(0)
        else:
            self.currentChanged.emit()
        self.changed.emit()
        return row

    def current_path(self):
        return self._paths[self._current] if 0 <= self._current < len(self._paths) else ""

    def set_items(self, paths, current=-1):
        self.beginResetModel()
        self._paths = list(paths)
        self._current = current if -1 <= current < len(self._paths) else -1
        self.endResetModel()
        self.countChanged.emit()
        self.currentChanged.emit()
        self.changed.emit()

    def refresh(self, path=None):
        if not self._paths:
            return
        if path is None:
            self.dataChanged.emit(self.index(0), self.index(len(self._paths) - 1))
            return
        for i, p in enumerate(self._paths):
            if p == path:
                self.dataChanged.emit(self.index(i), self.index(i))

    @Slot(int, int)
    def move(self, src, dst):
        n = len(self._paths)
        if not (0 <= src < n and 0 <= dst < n) or src == dst:
            return
        # Qt's beginMoveRows destination is "insert before", so moving down is +1.
        self.beginMoveRows(QModelIndex(), src, src, QModelIndex(), dst + 1 if dst > src else dst)
        p = self._paths.pop(src)
        self._paths.insert(dst, p)
        cur = self._current
        if cur == src:
            cur = dst
        elif src < cur <= dst:
            cur -= 1
        elif dst <= cur < src:
            cur += 1
        self._current = cur
        self.endMoveRows()
        self.currentChanged.emit()
        self.changed.emit()

    @Slot(int)
    def remove(self, i):
        if not 0 <= i < len(self._paths):
            return
        self.beginRemoveRows(QModelIndex(), i, i)
        del self._paths[i]
        if i < self._current:
            self._current -= 1
        elif i == self._current:
            self._current = min(i, len(self._paths) - 1)
        self.endRemoveRows()
        self.countChanged.emit()
        self.currentChanged.emit()
        if 0 <= self._current < len(self._paths):
            idx = self.index(self._current)
            self.dataChanged.emit(idx, idx, [self.CurrentRole])
        self.changed.emit()

    @Slot()
    def clear(self):
        self.set_items([], -1)
