"""Exchange the library playlist and console resume positions with the standalone player."""

import json
import math
import os
import tempfile
from pathlib import Path

from . import paths as P


def default_list():
    return P.state_dir() / "list.m3u"


def display_values(outputs, name, reference, peak):
    output = next((item for item in outputs if item["name"] == name), {})
    measured = [float(output.get(key) or 0) for key in ("reference_nits", "peak_nits")]
    if not all(math.isfinite(v) and v > 0 for v in measured):
        raise ValueError(f"The desktop reports no brightness for {name}.")
    peak = min(float(peak or 0) or measured[1], measured[1])
    reference = min(float(reference or 0) or measured[0], peak)
    return {"output": name, "reference_nits": reference, "peak_nits": peak}


def export_list(path, display, current, entries):
    lines = ["#EXTM3U", "#BEAMPLAY-DISPLAY " + json.dumps(dict(display, current=current))]
    for filename, metadata in entries:
        if "\n" in filename or "\r" in filename:
            raise ValueError(f"An M3U path cannot contain a line break: {filename!r}")
        lines.extend(("#BEAMPLAY-ENTRY " + json.dumps(metadata, allow_nan=False),
                      os.path.abspath(filename)))
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False, mode="w",
                                     encoding="utf-8") as temp:
        try:
            temp.write("\n".join(lines) + "\n")
            temp.flush()
            os.fsync(temp.fileno())
            os.replace(temp.name, path)
        finally:
            Path(temp.name).unlink(missing_ok=True)


def save_library_list(dest, binary, output, lights, current, entries):
    from .playback_settings import probe_outputs
    from .probe import run_inspect
    from .track_memory import load_fields

    display = display_values(probe_outputs(binary), output, *lights)
    rows = []
    for path, previous, row, memory, look in entries:
        duration = (row and row.duration) or previous.get("duration", 0)
        tracks = row.tracks if row and row.probe_fresh else None
        if not duration or (tracks is None and memory and (memory.get("audio") or memory.get("sub"))):
            inspected = run_inspect(binary, path, timeout=5)
            if inspected.ok:
                duration, tracks = inspected.duration, inspected.tracks
        fields = load_fields(memory, tracks)
        sub = fields["sub_track"]
        updated = (row.last_played or 0) if row else 0
        if row and updated >= previous.get("updated", 0):
            watched, position = row.watched, row.last_position
        else:
            updated = previous.get("updated", 0)
            watched, position = previous.get("watched", False), previous.get("position", 0)
        rows.append((path, dict(look=look, audio_track=fields.get("audio_track"),
                                subtitle="off" if sub is None else str(sub),
                                duration=duration or 0, watched=watched,
                                position=0 if watched else position, updated=updated)))
    export_list(dest, display, current, rows)


def import_resume(db, record):
    """Merge each newer console observation once, in one SQLite transaction."""
    try:
        data = json.loads(record.read_text(encoding="utf-8"))
    except FileNotFoundError:
        return
    if not isinstance(data, dict) or data.get("version") != 1 or not isinstance(data.get("files"), dict):
        raise ValueError(f"Unrecognised console resume record in {record}")
    with db.conn:
        for path, p in data["files"].items():
            if not os.path.isabs(path) or not isinstance(p, dict):
                raise ValueError("Invalid file in console resume record")
            pos, duration, updated = (p.get(k) for k in ("position", "duration", "updated"))
            watched = p.get("watched")
            if not all(type(v) in (int, float) and math.isfinite(v) and v >= 0
                       for v in (pos, duration, updated)) or type(watched) is not bool or updated <= 0:
                raise ValueError(f"Invalid console position for {path!r}")
            db.conn.execute("""
                INSERT INTO files(path, duration, last_position, watched, last_played)
                VALUES (?, NULLIF(?, 0), ?, ?, ?)
                ON CONFLICT(path) DO UPDATE SET
                    duration=COALESCE(excluded.duration, files.duration),
                    last_position=excluded.last_position, watched=excluded.watched,
                    last_played=excluded.last_played
                WHERE excluded.last_played > COALESCE(files.last_played, 0)
            """, (path, duration, 0 if watched else pos, watched, updated))


def import_saved_lists(db):
    # Named lists outside the state folder register a link when played.
    state = P.state_dir()
    for record in (*state.glob("*.resume.json"), *(state / "console-lists").glob("*.resume.json")):
        try:
            import_resume(db, record)
        except (ValueError, OSError) as exc:
            yield f"Console resume: {record}: {exc}"
