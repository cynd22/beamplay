"""Filesystem scanning for playable video files (no Qt, runs in a worker)."""

import os
from dataclasses import dataclass

from .natsort import natural_key, path_key

VIDEO_EXTENSIONS = frozenset({
    ".mkv", ".mp4", ".m4v", ".avi", ".mov", ".webm", ".ts", ".m2ts", ".mts",
    ".mpg", ".mpeg", ".wmv", ".flv", ".ogv", ".ogm", ".vob", ".3gp",
})


def is_video(path: str) -> bool:
    name = os.path.basename(path)
    if name.startswith("."):
        return False
    return os.path.splitext(name)[1].lower() in VIDEO_EXTENSIONS


@dataclass(frozen=True)
class ScannedFile:
    path: str
    size: int
    mtime: float


def scan(root: str):
    """Recursively list video files under root, naturally sorted by path.

    Hidden directories are skipped; unreadable directories are ignored. Symlinked
    directories are not followed (avoids loops); symlinked files are.
    """
    root = os.path.abspath(root)
    found = []

    def onerror(_err):
        pass

    for dirpath, dirnames, filenames in os.walk(root, onerror=onerror):
        dirnames[:] = [d for d in dirnames if not d.startswith(".")]
        for name in filenames:
            if not is_video(name):
                continue
            full = os.path.join(dirpath, name)
            try:
                st = os.stat(full)
            except OSError:
                continue
            if not os.path.isfile(full):
                continue
            found.append(ScannedFile(full, st.st_size, st.st_mtime))
    found.sort(key=lambda f: path_key(f.path))
    return found


def folder_siblings(path: str):
    """Playable files in path's folder, naturally sorted by name."""
    folder = os.path.dirname(os.path.abspath(path))
    try:
        names = os.listdir(folder)
    except OSError:
        return [os.path.abspath(path)]
    files = [os.path.join(folder, n) for n in names
             if is_video(n) and os.path.isfile(os.path.join(folder, n))]
    files.sort(key=lambda p: natural_key(os.path.basename(p)))
    return files


def autoload_queue(path: str):
    """The file plus the playable siblings that come after it (natural order)."""
    path = os.path.abspath(path)
    sibs = folder_siblings(path)
    if path not in sibs:
        return [path]
    i = sibs.index(path)
    return sibs[i:]
