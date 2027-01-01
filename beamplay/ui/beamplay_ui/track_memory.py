"""Per-series track memory. A "series" is the folder containing the file.

What's remembered per folder: the audio track, the subtitle track (or "off")
and the audio offset *correction*: the offset on top of the device's own
(`audio_device_offset."NAME"`, else `audio_offset_seconds`; status
`audio_offset` minus `audio_offset_base`). So a saved device offset never
hides a folder's sync fix, and the fix follows you to another device
(playback_settings.py). The column is still `audio_offset`; rows written
before the correction model hold the absolute offset, which equals the
correction while `audio_offset_seconds` is 0 and no device offset is saved. Tracks are stored with their language and title so a
later episode whose track order differs still gets the same track; the index
is only the fallback.

Sources of a change (SeriesTracker):
  * status fields that differ from the first status after `hello` / `loaded`:
    `audio_offset`, `audio_track` and `sub_track` (`null` = off). This is the
    main source: a track command's ok only means the request was valid.
  * commands the shell sends, when the player replies ok: `audio_offset to=`
    always; `audio_track` / `sub_track` only from a player whose status has
    no track fields (an old one).

On start, `start_args()` turns the memory into `play` flags:
`--audio-track N`, `--sub-track N` or `--no-subs`, `--audio-offset-extra S`
(the correction; a player without that flag gets `--audio-offset-seconds`
base + S, and one without either an `audio_offset` command after hello).
"""

import json
import os
import subprocess
import time

from PySide6.QtCore import QObject, Signal, Slot

_SCHEMA = """
CREATE TABLE IF NOT EXISTS series_memory (
    folder TEXT PRIMARY KEY,
    audio TEXT,            -- {"index","lang","title"} json
    sub TEXT,              -- {"index","lang","title"} | {"off":true} json
    audio_offset REAL,
    updated REAL
);
"""


def folder_of(path):
    return os.path.dirname(os.path.abspath(path))


class SeriesMemory:
    """sqlite rows on the library's connection (GUI thread only)."""

    def __init__(self, library):
        self.conn = library.conn
        self.conn.executescript(_SCHEMA)
        self.conn.commit()

    def get(self, folder):
        r = self.conn.execute("SELECT audio, sub, audio_offset FROM series_memory WHERE folder=?",
                              (folder,)).fetchone()
        if not r:
            return None
        return {"audio": json.loads(r[0]) if r[0] else None,
                "sub": json.loads(r[1]) if r[1] else None,
                "audio_offset": r[2]}

    def _upsert(self, folder, col, value):
        with self.conn:
            self.conn.execute(
                f"INSERT INTO series_memory(folder, {col}, updated) VALUES (?,?,?) "
                f"ON CONFLICT(folder) DO UPDATE SET {col}=excluded.{col}, updated=excluded.updated",
                (folder, value, time.time()))

    def set_audio(self, folder, track):
        self._upsert(folder, "audio", json.dumps(track))

    def set_sub(self, folder, track):
        """track dict, or None for subtitles off."""
        self._upsert(folder, "sub", json.dumps(track if track is not None else {"off": True}))

    def set_offset(self, folder, seconds):
        self._upsert(folder, "audio_offset", float(seconds))

    def forget(self, folder):
        with self.conn:
            self.conn.execute("DELETE FROM series_memory WHERE folder=?", (folder,))

    def folders(self):
        return [r[0] for r in self.conn.execute("SELECT folder FROM series_memory ORDER BY folder")]


def describe(track):
    """Short text for the UI."""
    if track is None:
        return ""
    if track.get("off"):
        return "off"
    if track.get("index") == "sidecar":
        return "sidecar"
    bits = [b for b in (track.get("lang"), track.get("title")) if b]
    return f"#{track.get('index')}" + (f" ({', '.join(bits)})" if bits else "")


def track_info(tracks_obj, kind, index):
    """{index, lang, title} for track `index` of kind 'audio'|'sub' from inspect JSON."""
    if kind == "sub" and index == "sidecar":
        return {"index": "sidecar"}
    info = {"index": int(index)}
    for t in _tracks(tracks_obj, kind):
        if t.get("index") == index:
            info["lang"] = str(t.get("lang") or "")
            info["title"] = str(t.get("title") or "")
            break
    return info


def _tracks(tracks_obj, kind):
    if not isinstance(tracks_obj, dict):
        return []
    lst = tracks_obj.get("audio_tracks" if kind == "audio" else "subtitle_tracks") or []
    out = [t for t in lst if isinstance(t, dict) and isinstance(t.get("index"), int)]
    if kind == "sub" and tracks_obj.get("sidecar_subtitle"):
        out.append({"index": "sidecar"})
    return out


def match_track(stored, tracks):
    """Index in `tracks` (inspect list) for a stored track, or None.

    1. same language and title (if several, the one at the stored index, else the first);
    2. the only track with that language;
    3. the stored index if this file has that many tracks;
    4. without track info (not probed): the stored index.
    """
    if not stored or stored.get("off"):
        return None
    idx = stored.get("index")
    if idx == "sidecar":
        return "sidecar" if not tracks or any(t["index"] == "sidecar" for t in tracks) else None
    if not tracks:
        return idx if isinstance(idx, int) else None
    lang = (stored.get("lang") or "").lower()
    title = stored.get("title") or ""
    if lang or title:
        same = [t["index"] for t in tracks
                if (t.get("lang") or "").lower() == lang and (t.get("title") or "") == title]
        if same:
            return idx if idx in same else same[0]
        if lang:
            same_lang = [t["index"] for t in tracks if (t.get("lang") or "").lower() == lang]
            if len(same_lang) == 1:
                return same_lang[0]
    if isinstance(idx, int) and any(t["index"] == idx for t in tracks):
        return idx
    return None


def start_args(memory, tracks_obj, offset_flag=True, base=0.0):
    """(play flags, absolute offset to send after hello or None).

    offset_flag: True / "extra" = the player has --audio-offset-extra (the
    folder's correction goes on top of the device's offset); "seconds" = only
    --audio-offset-seconds (base + correction, base = audio_offset_seconds);
    False = neither (sent after hello)."""
    if not memory:
        return [], None
    args = []
    a = match_track(memory.get("audio"), _tracks(tracks_obj, "audio"))
    if a is not None:
        args += ["--audio-track", str(a)]
    sub = memory.get("sub")
    if sub and sub.get("off"):
        args.append("--no-subs")
    else:
        s = match_track(sub, _tracks(tracks_obj, "sub"))
        if s is not None:
            args += ["--sub-track", str(s)]
    late = None
    off = memory.get("audio_offset")
    if off is not None:
        if offset_flag is True or offset_flag == "extra":
            args += ["--audio-offset-extra", f"{float(off):g}"]
        elif offset_flag == "seconds":
            args += ["--audio-offset-seconds", f"{round(float(base) + float(off), 4):g}"]
        else:
            late = round(float(base) + float(off), 4)
    return args, late


def load_fields(memory, tracks_obj, base=0.0):
    """The memory as `load` fields: audio_track, sub_track (None = off, "auto" = no folder override),
    audio_offset (absolute: the open device's base + the folder's correction)."""
    out = {"sub_track": "auto"}
    if not memory:
        return out
    a = match_track(memory.get("audio"), _tracks(tracks_obj, "audio"))
    if a is not None:
        out["audio_track"] = a
    sub = memory.get("sub")
    if sub and sub.get("off"):
        out["sub_track"] = None
    else:
        s = match_track(sub, _tracks(tracks_obj, "sub"))
        if s is not None:
            out["sub_track"] = s
    if memory.get("audio_offset") is not None:
        out["audio_offset"] = round(float(base) + float(memory["audio_offset"]), 4)
    return out


_flag_cache = {}


def play_has_flag(binary, flag, timeout=5):
    """Does `binary play --help` list `flag`? Cached per (binary, flag)."""
    key = (tuple(binary) if isinstance(binary, (list, tuple)) else binary, flag)
    if key in _flag_cache:
        return _flag_cache[key]
    prog = list(binary) if isinstance(binary, (list, tuple)) else [binary]
    try:
        p = subprocess.run([str(a) for a in prog] + ["play", "--help"], capture_output=True,
                           text=True, timeout=timeout, stdin=subprocess.DEVNULL)
        text = (p.stdout or "") + (p.stderr or "")
        ok = ("-" + flag.lstrip("-") + " ") in text or ("-" + flag.lstrip("-") + "\n") in text
    except (OSError, subprocess.TimeoutExpired):
        ok = False
    _flag_cache[key] = ok
    return ok


class SeriesTracker(QObject):
    """Watches a PlayerSession and records track/offset changes per folder."""
    memoryChanged = Signal(str)         # folder

    def __init__(self, session, memory, tracks_for, parent=None, base_fn=None):
        super().__init__(parent)
        self.session = session
        self.memory = memory
        self._tracks_for = tracks_for    # path -> inspect dict | None
        # The base an older player's status (no audio_offset_base) is taken
        # to have: audio_offset_seconds.
        self._base_fn = base_fn or (lambda: 0.0)
        self._baseline = None
        self._late_offset = None
        session.helloReceived.connect(self._on_hello)
        session.statusChanged.connect(self._on_status)
        if hasattr(session, "loaded"):
            # New file in the same player: its tracks came from memory, so the
            # first status after it is the new baseline.
            session.loaded.connect(lambda _m: setattr(self, "_baseline", None))
        if hasattr(session, "commandDone"):
            session.commandDone.connect(self._on_command)

    def arm_late_offset(self, seconds):
        """Send `audio_offset to=seconds` after the next hello (binary without the flag)."""
        self._late_offset = seconds

    def _folder(self):
        p = self.session.path
        return folder_of(p) if p else ""

    def _on_hello(self, _msg):
        self._baseline = None
        if self._late_offset is not None:
            self.session.client.audio_offset(to=float(self._late_offset))
            self._late_offset = None

    def _on_status(self):
        st = self.session.status
        if not st:
            return
        cur = {}
        if st.has_audio_track:
            cur["audio_track"] = st.audio_track
        if st.has_sub_track:
            cur["sub_track"] = st.sub_track
        corr = self._correction(st)
        if corr is not None:
            cur["audio_offset"] = corr       # the folder's part; a device change moves only the base
        if self._baseline is None:
            self._baseline = cur
            return
        folder = self._folder()
        if not folder:
            return
        changed = False
        for k, v in cur.items():
            if k in self._baseline and self._baseline[k] == v:
                continue
            if k not in self._baseline:
                self._baseline[k] = v
                continue
            self._baseline[k] = v
            self._record(folder, k, v)
            changed = True
        if changed:
            self.memoryChanged.emit(folder)

    def _base(self, st=None):
        st = self.session.status if st is None else st
        try:
            return float(st.audio_offset_base)
        except (KeyError, TypeError, ValueError):
            return float(self._base_fn() or 0.0)

    def _correction(self, st):
        if not st.has_audio_offset:
            return None
        try:
            return round(float(st.audio_offset) - self._base(st), 4)
        except (KeyError, TypeError, ValueError):
            return None

    def _record(self, folder, key, value):
        tracks = self._tracks_for(self.session.path)
        if key == "audio_offset":
            try:
                self.memory.set_offset(folder, round(float(value), 4))
            except (TypeError, ValueError):
                pass
        elif key == "audio_track" and isinstance(value, int):
            self.memory.set_audio(folder, track_info(tracks, "audio", value))
        elif key == "sub_track":
            if value == "sidecar":
                self.memory.set_sub(folder, {"index": "sidecar"})
            elif value is None or (isinstance(value, int) and value < 0):
                self.memory.set_sub(folder, None)
            elif isinstance(value, int):
                self.memory.set_sub(folder, track_info(tracks, "sub", value))

    def _on_command(self, cmd, fields, ok, _err):
        if not ok:
            return
        folder = self._folder()
        if not folder:
            return
        fields = dict(fields or {})
        st = self.session.status
        if ((cmd == "audio_track" and st.has_audio_track)
                or (cmd == "sub_track" and st.has_sub_track)):
            # The player reports tracks in status: ok only means the request was
            # valid, the switch lands later (or fails and keeps the old track),
            # so the status edge records it.
            return
        if cmd == "audio_track" and isinstance(fields.get("index"), (int, float)):
            self._record(folder, "audio_track", int(fields["index"]))
        elif cmd == "sub_track" and "index" in fields:
            v = fields["index"]
            self._record(folder, "sub_track", v if v == "sidecar" else int(v) if isinstance(v, (int, float)) else None)
        elif cmd == "audio_offset" and "to" in fields:
            try:
                corr = round(max(-10.0, min(10.0, float(fields["to"]))) - self._base(), 4)
            except (TypeError, ValueError):
                return
            self._record(folder, "audio_offset", corr)
            if self._baseline is not None:
                self._baseline["audio_offset"] = corr
        else:
            return   # `audio_offset by=` is recorded from the next status
        if self._baseline is not None:
            key = {"audio_track": "audio_track", "sub_track": "sub_track"}.get(cmd)
            if key and key in self._baseline:
                self._baseline.pop(key, None)
        self.memoryChanged.emit(folder)

    @Slot(str)
    def forget(self, folder):
        self.memory.forget(folder)
        self.memoryChanged.emit(folder)
