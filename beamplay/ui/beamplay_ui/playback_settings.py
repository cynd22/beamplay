"""Settings for how playback moves and where it goes: key step sizes, per-device
audio offsets, the output.

* Steps (`StepsController`): how far the seek, volume and audio-offset keys
  (and the fullscreen menu's Audio timing items) move. Stored in library.db's
  settings like the shell's other options (`step_seek_small`, ...), in the
  units the code uses (seconds, volume fraction). `steps()` is read on every
  key press, so a change applies at once, also in a running player.
* Audio offsets (`AudioDevices`): the offset the player starts with is the
  **device's offset plus the folder's correction**. The device's offset is its
  `audio_device_offset."NAME"` in config.toml, else `audio_offset_seconds`;
  the folder's correction is what Remembered per folder keeps (the nudges made
  while playing there), passed as `play --audio-offset-extra`. A saved device
  offset therefore never hides a folder's correction, and a folder's
  correction follows you to another device. The devices listed are every
  `audio_device_offset` key in config.toml and every device the player
  reported (status `audio_device`), remembered in the db, newest first.
* Output (`OutputPicker`): the outputs `beamplay probe --json` reports
  (KScreen, read-only, no window or GPU). Picking one writes config.toml's
  `output` and the overlay's output (`overlay_output`) together, so the player
  and its overlays are on the same screen.
"""

import json
import math
import subprocess
import threading

from PySide6.QtCore import QObject, Property, Signal, Slot

from .overlay_text import offset_ms_text

# ---- steps -----------------------------------------------------------------
# id, label, unit, scale (stored value * scale = shown value), default
# (stored), min and max (shown), decimals shown, the (down, up) actions whose
# keys the row names.
from .ui_config_policy import STEP_SPECS
_SPEC = {s[0]: s for s in STEP_SPECS}
STEP_DEFAULTS = {s[0]: s[4] for s in STEP_SPECS}
SETTING_PREFIX = "step_"


def clamp_step(sid, value):
    """A stored step value inside its bounds (None/garbage -> the default)."""
    _id, _l, _u, scale, default, lo, hi, _d, _a = _SPEC[sid]
    try:
        v = float(value)
    except (TypeError, ValueError):
        return default
    if not math.isfinite(v) or v <= 0:
        return default
    return min(hi / scale, max(lo / scale, v))


def steps(db):
    """{id: stored value} for every step, from the db's settings (defaults
    where unset or invalid). db=None gives the defaults."""
    out = {}
    for sid in STEP_DEFAULTS:
        raw = db.setting(SETTING_PREFIX + sid, None) if db is not None else None
        out[sid] = clamp_step(sid, raw) if raw not in (None, "") else STEP_DEFAULTS[sid]
    return out


def step_text(sid, value):
    """A step for labels: 10 -> "10 s", 0.05 -> "5 %", 0.01 -> "10 ms"."""
    _id, _l, unit, scale, *_ = _SPEC[sid]
    shown = value * scale
    t = f"{shown:.3f}".rstrip("0").rstrip(".")
    return f"{t} {unit}"


def action_label(action, st):
    """The Hotkeys page's label for an action that moves by a step, else None."""
    if action in ("seek_back", "seek_forward", "seek_back_big", "seek_forward_big"):
        n = step_text("seek_big" if action.endswith("_big") else "seek_small",
                      st["seek_big" if action.endswith("_big") else "seek_small"])
        return ("Seek back " if action.startswith("seek_back") else "Seek forward ") + n
    if action in ("volume_up", "volume_down"):
        return ("Volume up " if action == "volume_up" else "Volume down ") + step_text("volume", st["volume"])
    if action in ("audio_offset_down", "audio_offset_up", "audio_offset_down_big", "audio_offset_up_big"):
        sid = "offset_big" if action.endswith("_big") else "offset"
        sign = "−" if "_down" in action else "+"
        return f"Audio offset {sign}{step_text(sid, st[sid])}"
    return None


def key_hint(actions, keys_for):
    """The keys of a step's (down, up) actions as the Steps row names them:
    "Left / Right", "[ / no key", or "" when keys_for is None."""
    if keys_for is None:
        return ""
    return " / ".join(", ".join(keys_for(a)) or "no key" for a in actions)


class StepsController(QObject):
    """Settings → Hotkeys → Steps. The rows (`specs`) never change, so the
    page's spin boxes are never rebuilt (a rebuild would take the keyboard
    focus away mid-edit); `shown` and `keyHints` carry what changes."""
    changed = Signal()            # a step value
    keysChanged = Signal()        # a binding (the key hints)

    def __init__(self, db, parent=None, keys_for=None):
        super().__init__(parent)
        self._db = db
        self._keys_for = keys_for    # action -> [key text]; HotkeysController.keys_for

    def set_keys_for(self, fn):
        self._keys_for = fn
        self.keysChanged.emit()

    def values(self):
        return steps(self._db)

    def _specs(self):
        return [{"id": sid, "label": label, "unit": unit, "default": round(default * scale, 3),
                 "min": lo, "max": hi, "decimals": dec}
                for sid, label, unit, scale, default, lo, hi, dec, _a in STEP_SPECS]

    def _shown(self):
        st = self.values()
        return {sid: round(st[sid] * _SPEC[sid][3], 3) for sid in STEP_DEFAULTS}

    def _is_default(self):
        st = self.values()
        return {sid: abs(st[sid] - STEP_DEFAULTS[sid]) < 1e-9 for sid in STEP_DEFAULTS}

    def _hints(self):
        return {sid: key_hint(_SPEC[sid][8], self._keys_for) for sid in STEP_DEFAULTS}

    def _rows(self):
        """Specs with the current value, for tests and scripts."""
        shown, isdef, hints = self._shown(), self._is_default(), self._hints()
        return [dict(r, value=shown[r["id"]], isDefault=isdef[r["id"]], keys=hints[r["id"]])
                for r in self._specs()]

    specs = Property("QVariantList", _specs, constant=True)
    shown = Property("QVariantMap", _shown, notify=changed)
    isDefault = Property("QVariantMap", _is_default, notify=changed)
    keyHints = Property("QVariantMap", _hints, notify=keysChanged)
    rows = Property("QVariantList", _rows, notify=changed)

    @Slot(str, float)
    def setValue(self, sid, shown):
        """A step in the units the page shows (s, %, ms)."""
        if sid not in _SPEC:
            return
        v = clamp_step(sid, float(shown) / _SPEC[sid][3])
        before = self.values()[sid]
        if abs(v - STEP_DEFAULTS[sid]) < 1e-9:
            self._db.del_setting(SETTING_PREFIX + sid)
        else:
            self._db.set_setting(SETTING_PREFIX + sid, repr(round(v, 6)))
        if abs(before - v) > 1e-12:
            self.changed.emit()

    @Slot(str)
    def reset(self, sid):
        if sid in _SPEC:
            self._db.del_setting(SETTING_PREFIX + sid)
            self.changed.emit()

    @Slot()
    def resetAll(self):
        for sid in STEP_DEFAULTS:
            self._db.del_setting(SETTING_PREFIX + sid)
        self.changed.emit()


# ---- audio devices ---------------------------------------------------------
SEEN_SETTING = "audio_devices_seen"
MAX_SEEN = 12
DEVICE_PREFIX = "audio_device_offset."


_GO_ESC = {"\a": "\\a", "\b": "\\b", "\f": "\\f", "\n": "\\n", "\r": "\\r",
           "\t": "\\t", "\v": "\\v", '"': '\\"', "\\": "\\\\"}
_GO_UNESC = {"a": 7, "b": 8, "f": 12, "n": 10, "r": 13, "t": 9, "v": 11, "\\": 92, '"': 34}


def _hex(digits):
    return all(d in "0123456789abcdefABCDEF" for d in digits)


def go_quote(name):
    """Go's strconv.Quote, which the player spells device keys with
    (config/store.go): printable characters as they are, control characters
    as \\xNN, other unprintable ones as \\uNNNN / \\UNNNNNNNN. A byte that
    wasn't UTF-8 (surrogateescape, from go_unquote) goes back as \\xNN."""
    out = ['"']
    for ch in str(name):
        c = ord(ch)
        if ch in _GO_ESC:
            out.append(_GO_ESC[ch])
        elif 0xDC80 <= c <= 0xDCFF:
            out.append(f"\\x{c - 0xDC00:02x}")
        elif ch.isprintable():
            out.append(ch)
        elif c < 0x20 or c == 0x7F:
            out.append(f"\\x{c:02x}")
        elif c < 0x10000:
            out.append(f"\\u{c:04x}")
        else:
            out.append(f"\\U{c:08x}")
    return "".join(out) + '"'


def go_unquote(text):
    """Go's strconv.Unquote for a double-quoted string (\\xNN, \\NNN octal,
    \\uNNNN, \\UNNNNNNNN and the one-letter escapes), or a `raw` one. None if
    it isn't one. Bytes that aren't UTF-8 come back surrogate-escaped."""
    if len(text) >= 2 and text[0] == text[-1] == "`" and "`" not in text[1:-1]:
        return text[1:-1]
    if len(text) < 2 or text[0] != '"' or text[-1] != '"':
        return None
    body, buf, i = text[1:-1], bytearray(), 0
    try:
        while i < len(body):
            ch = body[i]
            if ch == '"' or ch == "\n":
                return None
            if ch != "\\":
                buf += ch.encode("utf-8", "surrogateescape")
                i += 1
                continue
            e = body[i + 1]
            if e in _GO_UNESC:
                buf.append(_GO_UNESC[e])
                i += 2
            elif e == "x":
                digits = body[i + 2:i + 4]
                if len(digits) != 2 or not _hex(digits):
                    return None
                buf.append(int(digits, 16))
                i += 4
            elif e in "01234567":
                digits = body[i + 1:i + 4]
                if len(digits) != 3 or any(d not in "01234567" for d in digits) or int(digits, 8) > 255:
                    return None
                v = int(digits, 8)
                buf.append(v)
                i += 4
            elif e in "uU":
                n = 4 if e == "u" else 8
                digits = body[i + 2:i + 2 + n]
                if len(digits) != n or not _hex(digits):
                    return None
                c = int(digits, 16)
                if 0xD800 <= c <= 0xDFFF or c > 0x10FFFF:
                    return None       # not a valid rune, as in Go
                buf += chr(c).encode("utf-8")
                i += 2 + n
            else:
                return None
    except (IndexError, ValueError, OverflowError):
        return None
    return buf.decode("utf-8", "surrogateescape")


def device_key(name):
    """config.toml key for a device's offset, spelled like the player spells
    it (`config get`, strconv.Quote), so lookups by key match."""
    return DEVICE_PREFIX + go_quote(name)


def device_of_key(key):
    if not key.startswith(DEVICE_PREFIX):
        return None
    return go_unquote(key[len(DEVICE_PREFIX):])


def correction_of(status, default_base=0.0):
    """The folder correction in a status: audio_offset minus the device's
    base (audio_offset_base; an older player has none: default_base)."""
    if not status.has_audio_offset:
        return None
    try:
        off = float(status.audio_offset)
    except (KeyError, TypeError, ValueError):
        return None
    try:
        base = float(status.audio_offset_base_or(default_base))
    except (TypeError, ValueError):
        base = default_base
    return round(off - base, 4)


def _float(text, default=0.0):
    try:
        v = float(text)
        return v if math.isfinite(v) else default
    except (TypeError, ValueError):
        return default


class AudioDevices(QObject):
    """Settings → Audio → offsets per device. `changed` rebuilds the rows;
    `nowChanged` (cheap, on every offset change while playing) only the
    "Playing on" line."""
    changed = Signal()
    nowChanged = Signal()

    def __init__(self, backend, config, parent=None, memory=None):
        super().__init__(parent)
        self._memory = memory
        self._saving = False
        self._backend = backend
        self._db = backend.db
        self._config = config
        self._device = ""
        self._base = None
        self._offset = None
        config.changed.connect(self.changed)
        config.changed.connect(self.nowChanged)
        backend.session.statusChanged.connect(self._on_status)
        backend.session.runningChanged.connect(self._on_running)

    def default_offset(self):
        """audio_offset_seconds from config.toml (0 before it loads)."""
        return _float(self._config.text("audio_offset_seconds"))

    def seen(self):
        try:
            v = json.loads(self._db.setting(SEEN_SETTING, "") or "[]")
        except json.JSONDecodeError:
            return []
        return [str(n) for n in v if isinstance(n, str) and n] if isinstance(v, list) else []

    def remember(self, name):
        seen = self.seen()
        if seen[:1] == [name]:
            return
        seen = [name] + [n for n in seen if n != name]
        self._db.set_setting(SEEN_SETTING, json.dumps(seen[:MAX_SEEN], ensure_ascii=False))
        self.changed.emit()

    def _on_status(self):
        st = self._backend.session.status
        name = str(st.audio_device or "")
        base, off = st.audio_offset_base, st.audio_offset if st.has_audio_offset else None
        if name and name != self._device:
            self._device = name
            self.remember(name)
            self.changed.emit()
            self.nowChanged.emit()
        if base != self._base or off != self._offset:
            self._base, self._offset = base, off
            self.nowChanged.emit()

    def _on_running(self):
        if not self._backend.session.running and self._device:
            self._device, self._base, self._offset = "", None, None
            self.changed.emit()
            self.nowChanged.emit()

    def saved(self):
        """{device name: offset} from config.toml."""
        out = {}
        for k, v in self._config.snapshot.values.items():
            name = device_of_key(k)
            if name is not None:
                out[name] = _float(v)
        return out

    def _rows(self):
        saved = self.saved()
        names = list(saved)
        for n in self.seen():
            if n not in saved:
                names.append(n)
        if self._device and self._device not in names:
            names.insert(0, self._device)
        names.sort(key=lambda n: (n != self._device, n not in saved, n.casefold()))
        d = self.default_offset()
        out = []
        for n in names:
            has = n in saved
            key = device_key(n)
            out.append({"name": n, "key": key, "saved": has, "current": n == self._device,
                        "ms": round((saved[n] if has else d) * 1000, 1),
                        "text": offset_ms_text(saved[n]) if has else "default (" + offset_ms_text(d) + ")",
                        "error": self._config.errorFor(key)})
        return out

    def _summary(self):
        st = self._backend.session.status
        if not self._device:
            return ""
        text = f"Playing on {self._device}"
        corr = correction_of(st, self.default_offset())
        base = st.audio_offset_base
        if base is None or corr is None:
            return text
        return (f"{text}: device {offset_ms_text(base)} + folder {offset_ms_text(corr)}"
                f" = {offset_ms_text(st.audio_offset)}")

    rows = Property("QVariantList", _rows, notify=changed)
    currentDevice = Property(str, lambda self: self._device, notify=nowChanged)
    summary = Property(str, _summary, notify=nowChanged)
    def _default_text(self):
        """The default in both units: it's entered in seconds, the devices in ms."""
        d = self.default_offset()
        return f"{d:g} s = {offset_ms_text(d)}" if d else "0 s"

    defaultText = Property(str, _default_text, notify=changed)

    @Slot(str, float)
    def setOffsetMs(self, name, ms):
        """Save name's offset (ms) in config.toml (checked by the player)."""
        if not name:
            return
        v = round(float(ms) / 1000.0, 4)
        self._config.set_spelled({device_key(name): f"{v:g}"})

    @Slot()
    def saveCurrent(self):
        """Make the current total this device's base; clear the folder part."""
        session = self._backend.session
        st = session.status
        name, path = st.audio_device, session.path
        if self._saving or not session.connected or not name or not st.has_audio_offset:
            return
        value = _float(st.audio_offset, None)
        limits = self._config.metadata.key(device_key(name))
        if value is None or not limits.minimum <= value <= limits.maximum:
            return
        self._saving = True

        def written(ok):
            self._saving = False
            if not ok:
                self._backend.notice.emit("Could not save the device offset: "
                                          + (self._config.errorFor(device_key(name)) or self._config.error))
                return
            # Save the folder rule even if playback ended during the write.
            if self._memory is not None and path:
                from .track_memory import folder_of
                self._memory.set_offset(folder_of(path), 0.0)
            if session.path == path:
                self._backend.set_carried_offset(0.0)

            def rebased(ok, err, _reply):
                text = f"Saved {offset_ms_text(value)} as offset for {name}; folder correction reset"
                self._backend.notice.emit(text if ok else text + "; " + err)

            if session.client.rebase_audio_offset(name, value, callback=rebased) is None:
                rebased(False, "applies next time this device plays", {})

        self._config.set_spelled({device_key(name): f"{value:.10g}"}, on_done=written)

    @Slot(str)
    def removeOffset(self, name):
        """Drop name's saved offset: it uses the default again."""
        if name and name in self.saved():
            self._config.unsetKeys([device_key(name)])

    @Slot(str)
    def forget(self, name):
        """Drop a device from the remembered list (its saved offset stays)."""
        seen = [n for n in self.seen() if n != name]
        self._db.set_setting(SEEN_SETTING, json.dumps(seen, ensure_ascii=False))
        self.changed.emit()


# ---- output ----------------------------------------------------------------
PROBE_TIMEOUT = 10


# A first start waits for this one, so it is short.
FIRST_PROBE_TIMEOUT = 3


def probe_outputs(binary, timeout=PROBE_TIMEOUT):
    """[{name, width, height, nominal_hz, hdr, ...}] from `beamplay probe --json`.
    Raises RuntimeError with a one-line reason."""
    prog = list(binary) if isinstance(binary, (list, tuple)) else [binary]
    try:
        p = subprocess.run([str(a) for a in prog] + ["probe", "--json"], capture_output=True,
                           text=True, timeout=timeout, stdin=subprocess.DEVNULL)
    except FileNotFoundError:
        raise RuntimeError(f"player binary not found: {binary}")
    except subprocess.TimeoutExpired:
        raise RuntimeError("beamplay probe timed out")
    except OSError as e:
        raise RuntimeError(str(e))
    if p.returncode != 0:
        lines = (p.stderr or p.stdout or "").strip().splitlines()
        raise RuntimeError(lines[-1] if lines else f"probe exited {p.returncode}")
    try:
        obj = json.loads(p.stdout)
    except json.JSONDecodeError:
        raise RuntimeError("probe printed no JSON (is the player binary older than the UI?)")
    outs = obj.get("outputs") if isinstance(obj, dict) else None
    if not isinstance(outs, list):
        raise RuntimeError("probe printed no outputs")
    return [o for o in outs if isinstance(o, dict) and o.get("name")]


def output_label(o):
    hz = _float(o.get("nominal_hz"))
    hdr = str(o.get("hdr") or "")
    mode = f"{o.get('width', 0)}×{o.get('height', 0)} @ {hz:g} Hz" if o.get("width") else ""
    return " · ".join(b for b in (str(o["name"]), mode, "HDR on" if hdr == "enabled" else "HDR " + (hdr or "unknown")) if b)


class _Bridge(QObject):
    done = Signal(object)


class OutputPicker(QObject):
    """Settings → Display → Output."""
    changed = Signal()

    def __init__(self, backend, config, parent=None, probe_fn=None, sync=False):
        super().__init__(parent)
        self._backend = backend
        self._config = config
        self._probe_fn = probe_fn
        self._sync = sync
        self._outputs = []
        self._error = ""
        self._loading = False
        self._loaded = False
        self._bridge = _Bridge()
        self._bridge.done.connect(self._on_done)
        config.changed.connect(self.changed)

    @Slot()
    def refresh(self):
        if self._loading:
            return
        self._loading = True
        self.changed.emit()
        fn = self._probe_fn
        if fn is None:
            # The saved binary comes from SQLite, owned by the GUI thread.
            binary = self._backend.binary
            fn = lambda: probe_outputs(binary)

        def job():
            try:
                res = fn()
            except Exception as e:  # noqa: BLE001 - shown in the UI
                res = e
            self._bridge.done.emit(res)
        if self._sync:
            job()
        else:
            threading.Thread(target=job, name="probe-outputs", daemon=True).start()

    def _on_done(self, res):
        self._loading = False
        self._loaded = True
        if isinstance(res, Exception):
            self._error = str(res)
        else:
            self._outputs, self._error = list(res), ""
        self.changed.emit()

    def _defaults(self):
        from .overlay import DEFAULT_OUTPUT, OUTPUT_SETTING
        return DEFAULT_OUTPUT, OUTPUT_SETTING

    def current(self):
        """(name, where it comes from)."""
        default, setting = self._defaults()
        cfg = self._config.text("output")
        if cfg:
            return cfg, "config"
        ov = self._backend.setting(setting)
        if ov:
            return ov, "overlay"
        return default, "default"

    def for_start(self):
        """The output for a start when config.toml names none: the one chosen
        before, else the only one with HDR on. That answer is remembered, so the
        desktop is asked once, and the overlay then uses the same screen."""
        name, where = self.current()
        if where != "default":
            return name
        try:
            fn = self._probe_fn or (lambda: probe_outputs(self._backend.binary, timeout=FIRST_PROBE_TIMEOUT))
            outputs = list(fn())
        except Exception as e:  # noqa: BLE001 - the player then says what is wrong
            self._backend.notice.emit(f"Could not look for your HDR monitor: {e}")
            return name
        hdr = [str(o["name"]) for o in outputs if str(o.get("hdr") or "") == "enabled"]
        if not hdr:    # no Plasma to say what is switched on: what the monitors can do
            hdr = [str(o["name"]) for o in outputs if str(o.get("hdr") or "") == "capable"]
        if len(hdr) != 1:
            why = "More than one monitor has HDR on" if hdr else "No monitor has HDR on"
            self._backend.notice.emit(f"{why}. Choose one in Settings → Display → Output")
            return name
        _d, setting = self._defaults()
        self._backend.setSetting(setting, hdr[0])
        if hdr[0] != name:
            self._backend.notice.emit(f"Playing on {hdr[0]}, the monitor with HDR on. Settings → Display changes it")
        self.changed.emit()
        return hdr[0]

    def _names(self):
        names = [str(o["name"]) for o in self._outputs]
        cur, _ = self.current()
        default, _s = self._defaults()
        for extra in (cur, default):
            if extra and extra not in names:
                names.append(extra)
        return names

    def _labels(self):
        by = {str(o["name"]): o for o in self._outputs}
        default, _s = self._defaults()
        out = []
        for n in self._names():
            o = by.get(n)
            # "not connected" only on a probe that worked: after a failed
            # one, whether it's connected is unknown.
            known = self._loaded and not self._error
            label = output_label(o) if o else n + (" · not connected" if known else "")
            if n == default:
                label += " (default)"
            out.append(label)
        return out

    def _index(self):
        cur, _ = self.current()
        names = self._names()
        return names.index(cur) if cur in names else -1

    def _warning(self):
        cur, _ = self.current()
        if not self._loaded or self._error:
            return ""
        o = next((o for o in self._outputs if str(o["name"]) == cur), None)
        if o is None:
            return f"{cur} isn't connected now: the player can't start until it is, or you pick another output."
        hdr = str(o.get("hdr") or "")
        if hdr == "enabled":
            return ""
        on = [str(x["name"]) for x in self._outputs if str(x.get("hdr") or "") == "enabled"]
        alt = f" {', '.join(on)} has it on." if on else ""
        if hdr == "capable":
            return (f"This desktop does not say whether HDR is on for {cur}. Direct display needs no "
                    "desktop and can use it. A window needs KDE Plasma with HDR switched on.")
        if hdr == "incapable":
            return f"{cur} can't do HDR, and the player needs HDR on its output.{alt}"
        return (f"HDR is {hdr or 'not reported'} on {cur}, and the player needs it on. "
                f"Turn HDR on for that screen in System Settings → Display.{alt}")

    def _note(self):
        cur, where = self.current()
        _d, setting = self._defaults()
        ov = self._backend.setting(setting)
        if where == "config" and ov and ov != cur:
            return f"config.toml says {cur} but the overlay is set to {ov}: pick an output to put both on one screen."
        return {"config": "From config.toml; the overlay uses the same screen.",
                "overlay": "config.toml names no output: the library starts the player on the overlay's output.",
                "default": "Nothing chosen yet: the first film goes to the only monitor with HDR on, and that is remembered."}[where]

    @Slot(int)
    def choose(self, index):
        names = self._names()
        if 0 <= index < len(names):
            self.choose_name(names[index])

    def choose_name(self, name):
        _d, setting = self._defaults()
        self._backend.setSetting(setting, name)
        if self._config.text("output") != name:
            self._config.setValue("output", name)
        self.changed.emit()

    names = Property("QStringList", _names, notify=changed)
    labels = Property("QStringList", _labels, notify=changed)
    currentIndex = Property(int, _index, notify=changed)
    currentName = Property(str, lambda self: self.current()[0], notify=changed)
    warning = Property(str, _warning, notify=changed)
    note = Property(str, _note, notify=changed)
    error = Property(str, lambda self: self._error, notify=changed)
    loading = Property(bool, lambda self: self._loading, notify=changed)
    loaded = Property(bool, lambda self: self._loaded, notify=changed)
