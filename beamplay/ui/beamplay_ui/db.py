"""sqlite store (library.db): files (resume position, watched, last played,
cached probe), settings, playlist. The folder and series memory tables live
on the same connection (track_memory.py, shaders.py, hotkeys).

The library uses a folder browser and playlist.
A db from the earlier indexed library still opens: its `roots` table is simply ignored, and the
`files.root` column stays (always NULL for new rows).

Only ever touched from the GUI thread; workers hand results back via signals.
"""

import json
import os
import sqlite3
from dataclasses import dataclass, field
from typing import Optional

SCHEMA_VERSION = 1

_SCHEMA = """
CREATE TABLE IF NOT EXISTS files (
    path TEXT PRIMARY KEY,
    root TEXT,
    size INTEGER NOT NULL DEFAULT 0,
    mtime REAL NOT NULL DEFAULT 0,
    duration REAL,
    tracks TEXT,
    probe_error TEXT,
    probed_size INTEGER,
    probed_mtime REAL,
    last_position REAL NOT NULL DEFAULT 0,
    watched INTEGER NOT NULL DEFAULT 0,
    last_played REAL
);
CREATE TABLE IF NOT EXISTS settings (
    key TEXT PRIMARY KEY,
    value TEXT
);
CREATE TABLE IF NOT EXISTS playlist (
    pos INTEGER PRIMARY KEY,
    path TEXT NOT NULL
);
"""


@dataclass
class FileRow:
    path: str
    root: Optional[str] = None
    size: int = 0
    mtime: float = 0.0
    duration: Optional[float] = None
    tracks: Optional[dict] = None
    probe_error: Optional[str] = None
    probed_size: Optional[int] = None
    probed_mtime: Optional[float] = None
    last_position: float = 0.0
    watched: bool = False
    last_played: Optional[float] = None

    @property
    def probe_fresh(self) -> bool:
        """Cached probe (success or error) matches the file's current size+mtime."""
        return (self.probed_size is not None and self.probed_size == self.size
                and self.probed_mtime == self.mtime)

    @property
    def progress(self) -> float:
        if self.watched:
            return 1.0
        if not self.duration or self.duration <= 0:
            return 0.0
        return max(0.0, min(1.0, self.last_position / self.duration))


_COLS = ("path", "root", "size", "mtime", "duration", "tracks", "probe_error",
         "probed_size", "probed_mtime", "last_position", "watched", "last_played")


def _row(r) -> FileRow:
    d = dict(zip(_COLS, r))
    d["tracks"] = json.loads(d["tracks"]) if d["tracks"] else None
    d["watched"] = bool(d["watched"])
    return FileRow(**d)


class Library:
    def __init__(self, path):
        self.path = str(path)
        if self.path != ":memory:":
            os.makedirs(os.path.dirname(self.path), exist_ok=True)
        self.conn = sqlite3.connect(self.path)
        self.conn.execute("PRAGMA journal_mode=WAL")
        # WAL + NORMAL: commits no longer fsync; still durable across app crashes.
        self.conn.execute("PRAGMA synchronous=NORMAL")
        self.conn.executescript(_SCHEMA)
        self.conn.execute("PRAGMA user_version=%d" % SCHEMA_VERSION)
        self.conn.commit()

    def close(self):
        self.conn.close()

    # files
    def file(self, path) -> Optional[FileRow]:
        r = self.conn.execute(f"SELECT {','.join(_COLS)} FROM files WHERE path=?", (path,)).fetchone()
        return _row(r) if r else None

    def files(self, root=None, *, played_only=False):
        # Continue watching/recent items cannot use an unplayed file. Filter
        # before materializing rows and decoding their cached track JSON.
        played = " WHERE last_played IS NOT NULL" if played_only else ""
        if root is None:
            q = self.conn.execute(f"SELECT {','.join(_COLS)} FROM files{played}")
        else:
            played = " AND last_played IS NOT NULL" if played_only else ""
            q = self.conn.execute(f"SELECT {','.join(_COLS)} FROM files WHERE root=?{played}", (root,))
        return [_row(r) for r in q]

    def files_in(self, folder):
        """Rows of the files directly in folder (a range scan on the key)."""
        want = folder.rstrip(os.sep) or os.sep
        lo = want.rstrip(os.sep) + os.sep
        hi = lo[:-1] + chr(ord(os.sep) + 1)
        q = self.conn.execute(f"SELECT {','.join(_COLS)} FROM files WHERE path >= ? AND path < ?", (lo, hi))
        return [r for r in map(_row, q) if os.path.dirname(r.path) == want]

    def set_duration(self, path, duration):
        """The player's duration for a file no probe has measured (Continue
        watching and the browser's progress marks need it)."""
        with self.conn:
            self.conn.execute("UPDATE files SET duration=? WHERE path=?", (duration, path))

    def ensure_file(self, path, size, mtime):
        """A row for a file the UI has seen (opened, queued, marked)."""
        with self.conn:
            self.conn.execute(
                "INSERT INTO files(path, size, mtime) VALUES (?,?,?) "
                "ON CONFLICT(path) DO UPDATE SET size=excluded.size, mtime=excluded.mtime",
                (path, size, mtime))

    def ensure_files(self, rows):
        """Record a batch of seen files with the same policy as ensure_file."""
        if not rows:
            return
        with self.conn:
            self.conn.executemany(
                "INSERT INTO files(path, size, mtime) VALUES (?,?,?) "
                "ON CONFLICT(path) DO UPDATE SET size=excluded.size, mtime=excluded.mtime",
                rows)

    def set_probe(self, path, size, mtime, duration=None, tracks=None, error=None):
        with self.conn:
            self.conn.execute(
                "UPDATE files SET duration=?, tracks=?, probe_error=?, probed_size=?, probed_mtime=? "
                "WHERE path=?",
                (duration, json.dumps(tracks) if tracks is not None else None, error,
                 size, mtime, path))

    def set_position(self, path, position, watched=None, played_at=None):
        with self.conn:
            if watched is None:
                self.conn.execute("UPDATE files SET last_position=?, last_played=COALESCE(?, last_played) WHERE path=?",
                                  (position, played_at, path))
            else:
                self.conn.execute("UPDATE files SET last_position=?, watched=?, last_played=COALESCE(?, last_played) WHERE path=?",
                                  (position, int(bool(watched)), played_at, path))

    # settings
    def setting(self, key, default=None):
        r = self.conn.execute("SELECT value FROM settings WHERE key=?", (key,)).fetchone()
        return r[0] if r else default

    def set_setting(self, key, value):
        with self.conn:
            self.conn.execute("INSERT INTO settings(key, value) VALUES (?,?) "
                              "ON CONFLICT(key) DO UPDATE SET value=excluded.value", (key, value))

    def del_setting(self, key):
        with self.conn:
            self.conn.execute("DELETE FROM settings WHERE key=?", (key,))

    # playlist
    def playlist(self):
        return [r[0] for r in self.conn.execute("SELECT path FROM playlist ORDER BY pos")]

    def save_playlist(self, paths, current=-1):
        with self.conn:
            self.conn.execute("DELETE FROM playlist")
            self.conn.executemany("INSERT INTO playlist(pos, path) VALUES (?,?)",
                                  list(enumerate(paths)))
            self.conn.execute("INSERT INTO settings(key, value) VALUES ('playlist_current', ?) "
                              "ON CONFLICT(key) DO UPDATE SET value=excluded.value", (str(current),))

    def playlist_current(self) -> int:
        try:
            return int(self.setting("playlist_current", "-1"))
        except ValueError:
            return -1
