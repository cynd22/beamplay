"""Source fixes: deband and deflicker as a source layer, like a normal
player's. They fix the file rather than the tube, so they are not part of
a shader.

  * The player keeps them as a layer over the look (PROTOCOL.md `source`,
    `play --source`): config.toml < shader < source layer. A shader that
    still sets them keeps working where the layer sets nothing.
  * Here they are remembered per folder (table folder_source, on the
    library's connection) over a global default (db setting
    source_default). A setting is per field: deband on/off, its strength,
    deflicker on/off, its strength. The folder's field wins over the
    default's; a field neither sets is not sent (null), so the shader's
    value plays. "Use default for this folder" forgets the folder's fields.
  * Strengths: Light / Normal / Strong map to the player's numbers
    (DEBAND_PRESETS, DEFLICKER_PRESETS); Custom uses the numbers in Settings →
    Source (db setting source_custom). Picking a strength turns that fix on.
  * Applying: a start passes `--source k=v,...`; a running player gets the
    `source` command (every key, null for the ones not set) when what this
    folder wants differs from what the player has: after a change here, a
    `load` into another folder, or a hello from a player without the flag.
    A refusal because a load or look is in flight is retried shortly.

GUI thread only.
"""

import json
import os
import time

from PySide6.QtCore import QObject, QTimer, Property, Signal, Slot

from .config_metadata import FALLBACK
from .ui_config_policy import STRENGTHS, STRENGTH_LABELS, SOURCE_FIELDS, SOURCE_STRENGTH_HELP

KEYS = ("deband", "deband_iterations", "deband_threshold", "deband_radius", "deband_grain",
        "deflicker", "deflicker_window")
DEBAND_NUMBERS = ("deband_iterations", "deband_threshold", "deband_radius", "deband_grain")
DEFLICKER_NUMBERS = ("deflicker", "deflicker_window")

# Compatibility views; controllers use the shared startup metadata instead.
CUSTOM_RANGES = FALLBACK.source_ranges()
DEBAND_PRESETS = {s: FALLBACK.source_numbers("deband", s) for s in STRENGTHS if s != "custom"}
DEFLICKER_PRESETS = {s: FALLBACK.source_numbers("deflicker", s) for s in STRENGTHS if s != "custom"}
DEFAULT_SETTING = "source_default"
CUSTOM_SETTING = "source_custom"
USER_FIELDS = ("deband", "deband_strength", "deflicker", "deflicker_strength")
RETRY_MS = 150
RETRY_MAX = 40          # ~6 s: a load or look in flight, a player not started yet
_RETRYABLE = ("being prepared", "load is in progress", "not started yet")

_SCHEMA = """
CREATE TABLE IF NOT EXISTS folder_source (
    folder TEXT PRIMARY KEY,
    settings TEXT NOT NULL,      -- {"deband": bool, "deband_strength": str, "deflicker": bool, ...} json
    updated REAL
);
"""


def _folder(path):
    return os.path.dirname(os.path.abspath(path)) if path else ""


def _clean(d):
    """Only known fields with valid values."""
    out = {}
    if not isinstance(d, dict):
        return out
    for k in ("deband", "deflicker"):
        if isinstance(d.get(k), bool):
            out[k] = d[k]
    for k in ("deband_strength", "deflicker_strength"):
        if d.get(k) in STRENGTHS:
            out[k] = d[k]
    return out


class FolderSource:
    """sqlite rows on the library's connection (GUI thread only)."""

    def __init__(self, library):
        self.conn = library.conn
        self.conn.executescript(_SCHEMA)
        self.conn.commit()

    def get(self, folder):
        r = self.conn.execute("SELECT settings FROM folder_source WHERE folder=?", (folder,)).fetchone()
        if not r:
            return {}
        try:
            return _clean(json.loads(r[0]))
        except ValueError:
            return {}

    def set(self, folder, settings):
        settings = _clean(settings)
        if not settings:
            self.forget(folder)
            return
        with self.conn:
            self.conn.execute("INSERT INTO folder_source(folder, settings, updated) VALUES (?,?,?) "
                              "ON CONFLICT(folder) DO UPDATE SET settings=excluded.settings, "
                              "updated=excluded.updated", (folder, json.dumps(settings, sort_keys=True), time.time()))

    def forget(self, folder):
        with self.conn:
            self.conn.execute("DELETE FROM folder_source WHERE folder=?", (folder,))

    def folders(self):
        return [r[0] for r in self.conn.execute("SELECT folder FROM folder_source ORDER BY folder")]


def numbers(kind, strength, custom, metadata=FALLBACK):
    """The player keys of strength ("light" … "custom") for kind deband / deflicker."""
    keys = [k for k in metadata.source_ranges() if k.startswith("deband") == (kind == "deband")]
    if strength == "custom":
        base = metadata.source_numbers(kind, "normal")
        return {k: custom.get(k, base[k]) for k in keys}
    return metadata.source_numbers(kind, strength)


def player_fields(settings, custom, metadata=FALLBACK):
    """User settings (default + folder, per field) -> the `source` command's
    fields: every player key, None where nothing is set (the shader decides)."""
    out = dict.fromkeys(metadata.class_keys("source"))
    deband, dstr = settings.get("deband"), settings.get("deband_strength")
    if deband is not None and metadata.is_class("deband", "source"):
        out["deband"] = bool(deband)
    if dstr is not None or deband is True:
        out.update(numbers("deband", dstr or "normal", custom, metadata))
    flick, fstr = settings.get("deflicker"), settings.get("deflicker_strength")
    if flick is True:
        out.update(numbers("deflicker", fstr or "normal", custom, metadata))
    elif flick is False and metadata.is_class("deflicker", "source"):
        out["deflicker"] = 0.0
    return out


def flag_text(fields):
    """`play --source` text for the fields that are set ("" = none)."""
    def spell(v):
        if isinstance(v, bool):
            return "true" if v else "false"
        return f"{float(v):g}"
    return ",".join(f"{k}={spell(v)}" for k, v in fields.items() if v is not None)


def strength_of(kind, values, custom, metadata=FALLBACK):
    """The strength whose numbers values (status `source`) has, else ""."""
    keys = [k for k in metadata.source_ranges() if k.startswith("deband") == (kind == "deband")]

    def same(nums):
        try:
            return all(abs(float(values[k]) - float(nums[k])) < 1e-6 for k in keys)
        except (KeyError, TypeError, ValueError):
            return False
    for s in ("light", "normal", "strong"):
        if same(numbers(kind, s, custom, metadata)):
            return s
    return "custom" if same(numbers(kind, "custom", custom, metadata)) else ""


class SourceController(QObject):
    """The Source menu (overlay), Settings → Source and the player's source layer."""
    changed = Signal()
    toast = Signal(str)
    memoryChanged = Signal()

    def __init__(self, backend, parent=None, has_flag=None, retry_ms=RETRY_MS, metadata=None):
        super().__init__(parent)
        self.metadata = metadata or FALLBACK
        self.backend = backend
        self.session = backend.session
        self.db = backend.db
        self.memory = FolderSource(backend.db)
        self._has_flag = has_flag            # None: ask `play --help` (cached)
        self._applied = None                 # the fields the running player has from us
        self._start_fields = None            # what the last start passed with --source
        self._flag_used = False
        self._verify = False                 # check _applied against the player's status once
        self._inflight = False
        self._dirty = False
        self._unsupported = False
        self._tries = 0
        self._last_error = ""
        self._retry = QTimer(self, singleShot=True, interval=retry_ms)
        self._retry.timeout.connect(self.apply)
        s = self.session
        s.helloReceived.connect(self._on_hello)
        s.connectedChanged.connect(self._on_connected)
        s.statusChanged.connect(self._on_status)
        if hasattr(s, "loaded"):
            s.loaded.connect(lambda _m: self.apply())
        self._last_status = None

    # ---- stored settings ----
    def _json_setting(self, key):
        try:
            v = json.loads(self.db.setting(key, "") or "{}")
        except ValueError:
            return {}
        return v if isinstance(v, dict) else {}

    def defaults(self):
        return _clean(self._json_setting(DEFAULT_SETTING))

    def custom(self):
        out = {}
        for k, v in self._json_setting(CUSTOM_SETTING).items():
            if k in self.metadata.source_ranges() and _valid_number(k, v, self.metadata):
                out[k] = v
        return out

    def _current_file(self):
        s = self.session
        if s.running and s.path:
            return s.path
        return self.backend.playlist.current_path() or ""

    def current_folder(self):
        return _folder(self._current_file())

    def settings_for(self, folder):
        """Default + folder, per field (the folder wins)."""
        out = self.defaults()
        if folder:
            out.update(self.memory.get(folder))
        return out

    def fields_for(self, path):
        return player_fields(self.settings_for(_folder(path)), self.custom(), self.metadata)

    # ---- starting a player ----
    def start_args(self, path):
        """`play` flags for path's folder: --source when anything is set."""
        fields = self.fields_for(path)
        self._start_fields = fields
        text = flag_text(fields)
        has = self._has_flag
        if has is None and text:
            from .track_memory import play_has_flag
            has = play_has_flag(self.backend.binary, "source")
        self._flag_used = bool(text and has)
        return ["--source", text] if self._flag_used else []

    def _on_hello(self, _msg):
        """A started player has what its --source passed (or no layer). A
        hello without a start of ours is a reconnect to the same player,
        whose layer is whatever we last sent: assume none, and check that
        against status `source.set` when it comes (_on_status)."""
        self._tries = 0
        self._unsupported = False
        if self._flag_used and self._start_fields is not None:
            self._applied = dict(self._start_fields)
        else:
            self._applied = dict.fromkeys(KEYS)
        self._verify = not self._flag_used
        self._flag_used = False
        self.apply()

    def _check_applied(self, status):
        """Once after a hello: if the keys the player's layer sets (status
        `source.set`) are not the ones we think it has, the player keeps a
        layer from before a reconnect; mark what it has unknown so apply()
        sends this folder's fields (all null drops the stale layer). A send
        in flight already does that; an old player has no `source`."""
        if not self._verify or not status:
            return
        self._verify = False
        st = status.source
        if self._inflight or self._applied is None or not isinstance(st, dict):
            return
        have = sorted(k for k, v in self._applied.items() if v is not None)
        player = sorted(str(k) for k in (st.get("set") or []))
        if player != have:
            self._applied = {"set": player}      # unknown values: never equal to what we want
            self.apply()

    def _on_connected(self):
        if not self.session.connected:
            self._applied = None
            self._inflight = self._dirty = self._verify = False
            self._retry.stop()
            self._last_status = None
            self.changed.emit()

    def _on_status(self):
        if self._verify and self.session.connected:
            self._check_applied(self.session.status)
        st = self.session.status.source
        if st == self._last_status:
            return
        self._last_status = st
        err = str((st or {}).get("deband_error") or "")
        if err and err != self._last_error:
            self.toast.emit(f"Deband failed ({err}): the picture is shown without it")
        self._last_error = err
        self.changed.emit()

    # ---- the running player ----
    @Slot()
    def apply(self):
        """Send `source` when this folder's fields differ from the player's."""
        s = self.session
        if not s.connected or self._applied is None or self._unsupported:
            return False
        want = self.fields_for(self._current_file())
        if self._inflight:
            # Even a return to _applied must follow the request already sent.
            self._dirty = True
            return False
        if want == self._applied:
            return False

        def done(ok, err, _msg, want=want):
            self._inflight = False
            if ok:
                self._tries = 0
                self._applied = want
            else:
                e = str(err or "")
                if any(r in e for r in _RETRYABLE) and self._tries < RETRY_MAX:
                    self._tries += 1
                    self._retry.start()
                elif e.lower().startswith("unknown") or e.lower() == "unsupported":
                    self._unsupported = True
                    self.toast.emit("This player has no Source fixes: rebuild beamplay")
                else:
                    self._tries = 0
                    self.toast.emit("Source: " + (e or "refused"))
            if self._dirty:
                self._dirty = False
                self.apply()
            self.changed.emit()
        self._inflight = True
        return s.client.source(callback=done, **want) is not None

    # ---- what the menu and the bar show ----
    def _player(self):
        st = self.session.status.source if self.session.connected else None
        return st if isinstance(st, dict) else None

    def state(self):
        """{deband, deband_strength, deflicker, deflicker_strength, own, error}:
        what plays (status `source` while a player runs, else this folder's
        settings over the default)."""
        folder = self.current_folder()
        mine = self.settings_for(folder)
        custom = self.custom()
        st = self._player()
        if st is not None:
            deband = bool(st.get("deband"))
            flick = _float(st.get("deflicker")) > 0
            dstr = strength_of("deband", st, custom, self.metadata)
            fstr = strength_of("deflicker", st, custom, self.metadata)
            err = str(st.get("deband_error") or "") if deband else ""
        else:
            fields = player_fields(mine, custom, self.metadata)
            deband = bool(fields["deband"])
            flick = _float(fields["deflicker"]) > 0
            dstr = mine.get("deband_strength") or ("normal" if deband else "")
            fstr = mine.get("deflicker_strength") or ("normal" if flick else "")
            err = ""
        return {"deband": deband, "deband_strength": dstr, "deflicker": flick,
                "deflicker_strength": fstr, "own": bool(folder and self.memory.get(folder)),
                "error": err}

    def marks(self):
        """The bar's marks: "db" / "df" for a fix that is on ("db!" for a
        deband that failed); "" when both are off."""
        st = self._player()
        if st is None:
            return ""
        bits = []
        if st.get("deband"):
            bits.append("db!" if st.get("deband_error") else "db")
        if _float(st.get("deflicker")) > 0:
            bits.append("df")
        return " ".join(bits)

    def describe(self, settings):
        """Short text for Remembered per folder."""
        bits = []
        for kind, label in (("deband", "deband"), ("deflicker", "deflicker")):
            on, strength = settings.get(kind), settings.get(kind + "_strength")
            if on is None and strength is None:
                continue
            text = label + (" on" if on else " off" if on is False else "")
            if strength and on is not False:
                text += " (" + STRENGTH_LABELS[strength].lower() + ")"
            bits.append(text)
        return ", ".join(bits)

    # ---- changing it (the menu: this folder) ----
    def _set_folder(self, **changes):
        folder = self.current_folder()
        if not folder:
            self.toast.emit("Source: no file to remember it for")
            return False
        mine = self.memory.get(folder)
        mine.update(changes)
        self.memory.set(folder, mine)
        self.memoryChanged.emit()
        self.apply()
        self.changed.emit()
        return True

    def _say(self, kind):
        st = self.settings_for(self.current_folder())
        label = "Deband" if kind == "deband" else "Deflicker"
        if not st.get(kind):
            self.toast.emit(f"{label} off")
        else:
            self.toast.emit(f"{label} on · {STRENGTH_LABELS[st.get(kind + '_strength') or 'normal'].lower()}")

    @Slot(bool)
    def setDeband(self, on):
        if self._set_folder(deband=bool(on)):
            self._say("deband")

    @Slot(str)
    def setDebandStrength(self, strength):
        if strength in STRENGTHS and self._set_folder(deband=True, deband_strength=strength):
            self._say("deband")

    @Slot(bool)
    def setDeflicker(self, on):
        if self._set_folder(deflicker=bool(on)):
            self._say("deflicker")

    @Slot(str)
    def setDeflickerStrength(self, strength):
        if strength in STRENGTHS and self._set_folder(deflicker=True, deflicker_strength=strength):
            self._say("deflicker")

    @Slot()
    def useDefault(self):
        """Forget this folder's source fixes: the default applies."""
        folder = self.current_folder()
        if not folder:
            return
        self.memory.forget(folder)
        self.memoryChanged.emit()
        self.apply()
        self.changed.emit()
        self.toast.emit("Source fixes: the default for this folder")

    def forget(self, folder):
        """Remembered per folder → Forget."""
        if self.memory.get(folder):
            self.memory.forget(folder)
            self.memoryChanged.emit()
            self.apply()
            self.changed.emit()

    # ---- Settings → Source (the default and the Custom numbers) ----
    def _get_defaults(self):
        d = self.defaults()

        def state(kind):     # unset (the shader decides) is not off: off overrides a shader's on
            return "unset" if d.get(kind) is None else "on" if d[kind] else "off"
        return {"deband": bool(d.get("deband", False)), "deband_state": state("deband"),
                "deband_strength": d.get("deband_strength") or "normal",
                "deflicker": bool(d.get("deflicker", False)), "deflicker_state": state("deflicker"),
                "deflicker_strength": d.get("deflicker_strength") or "normal",
                "set": sorted(d)}

    @Slot(str, "QVariant")
    def setDefault(self, field, value):
        if field not in USER_FIELDS:
            return
        d = self.defaults()
        d[field] = value if field.endswith("_strength") else bool(value)
        self.db.set_setting(DEFAULT_SETTING, json.dumps(_clean(d), sort_keys=True))
        self.apply()
        self.changed.emit()

    @Slot(str, str)
    def setDefaultState(self, kind, state):
        """Settings → Source's per-fix choice: "on", "off" or "unset" (no
        default for that fix: where a folder sets nothing, the shader decides)."""
        if kind not in ("deband", "deflicker") or state not in ("on", "off", "unset"):
            return
        if state != "unset":
            self.setDefault(kind, state == "on")
            return
        d = self.defaults()
        if d.pop(kind, None) is None:
            return
        if d:
            self.db.set_setting(DEFAULT_SETTING, json.dumps(d, sort_keys=True))
        else:
            self.db.del_setting(DEFAULT_SETTING)
        self.apply()
        self.changed.emit()

    @Slot()
    def clearDefault(self):
        """No default: where a folder sets nothing, the shader decides."""
        self.db.del_setting(DEFAULT_SETTING)
        self.apply()
        self.changed.emit()

    def _get_custom(self):
        c = self.custom()
        out = {}
        for k in self.metadata.source_ranges():
            kind = "deband" if k.startswith("deband") else "deflicker"
            v = c.get(k, numbers(kind, "normal", {}, self.metadata)[k])
            out[k] = f"{v:g}"
        return out

    @Slot(str, str, result=str)
    def setCustom(self, key, text):
        """A Custom number from Settings; returns "" or why it is refused."""
        if key not in self.metadata.source_ranges():
            return "unknown key"
        lo, hi, whole = self.metadata.source_ranges()[key]
        try:
            v = float(str(text).strip())
        except ValueError:
            return "a number, please"
        # Bounds also reject NaN and infinities before integer conversion.
        if not lo <= v <= hi:
            return f"{lo:g} to {hi:g}"
        if whole and v != int(v):
            return "a whole number"
        c = self.custom()
        c[key] = int(v) if whole else v
        self.db.set_setting(CUSTOM_SETTING, json.dumps(c, sort_keys=True))
        self.apply()
        self.changed.emit()
        return ""

    def _folder_name(self):
        f = self.current_folder()
        return os.path.basename(f) or f

    def _custom_fields(self):
        ranges = self.metadata.source_ranges()
        return [dict(key=k, label=label,
                     unit=f"{ranges[k][0]:g}-{ranges[k][1]:g}" + (" " + unit if unit else ""))
                for k, label, unit in SOURCE_FIELDS if k in ranges]

    strengthHelp = Property(str, lambda self: SOURCE_STRENGTH_HELP, constant=True)
    customFields = Property("QVariantList", _custom_fields, notify=changed)

    # QML
    defaultSettings = Property("QVariantMap", _get_defaults, notify=changed)
    customNumbers = Property("QVariantMap", _get_custom, notify=changed)
    current = Property("QVariantMap", state, notify=changed)
    folderName = Property(str, _folder_name, notify=changed)
    folderOwn = Property(bool, lambda self: bool(self.current_folder() and self.memory.get(self.current_folder())),
                         notify=changed)
    strengths = Property("QVariantList", lambda self: [{"id": s, "label": STRENGTH_LABELS[s]} for s in STRENGTHS],
                         constant=True)


def _float(v):
    try:
        return float(v or 0)
    except (TypeError, ValueError):
        return 0.0


def _valid_number(key, v, metadata=FALLBACK):
    lo, hi, whole = metadata.source_ranges()[key]
    if isinstance(v, bool) or not isinstance(v, (int, float)):
        return False
    return lo <= v <= hi and (not whole or v == int(v))
