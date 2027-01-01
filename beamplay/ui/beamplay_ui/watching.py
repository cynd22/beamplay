"""Continue watching and "next unwatched in this folder" (pure, no Qt)."""

import os

from .natsort import natural_key
from .scanner import folder_siblings

RESUME_MIN_SECONDS = 5.0
WATCHED_FRACTION = 0.92


def is_unfinished(row):
    if row.watched or row.last_played is None or row.last_position <= RESUME_MIN_SECONDS:
        return False
    if row.duration and row.last_position >= row.duration * WATCHED_FRACTION:
        return False
    return True


def continue_watching(rows, limit=12, exists=os.path.isfile):
    """Recently played unfinished files, newest first, one per folder.

    One per folder: the row is "where you are" in each show, not every
    abandoned episode.
    """
    seen, out = set(), []
    for r in sorted((r for r in rows if is_unfinished(r)), key=lambda r: -(r.last_played or 0)):
        folder = os.path.dirname(r.path)
        if folder in seen or not exists(r.path):
            continue
        seen.add(folder)
        out.append(r)
        if len(out) >= limit:
            break
    return out


def next_unwatched(folder, rows_by_path, files=None):
    """The file to play next in folder, or "".

    In natural order: an unfinished file that was played most recently wins;
    otherwise the first unwatched file after the last watched one; otherwise the
    first unwatched file at all.
    """
    if files is None:
        files = folder_siblings(os.path.join(folder, "x"))
        files = [f for f in files if os.path.isfile(f)]
    files = sorted(files, key=lambda p: natural_key(os.path.basename(p)))
    rows = [rows_by_path.get(p) for p in files]
    if not files:
        return ""
    started = [(r.last_played or 0, p) for p, r in zip(files, rows) if r is not None and is_unfinished(r)]
    if started:
        return max(started)[1]
    last_watched = -1
    for i, r in enumerate(rows):
        if r is not None and r.watched:
            last_watched = i
    for i in list(range(last_watched + 1, len(files))) + list(range(0, last_watched + 1)):
        r = rows[i]
        if r is None or not r.watched:
            return files[i]
    return ""
