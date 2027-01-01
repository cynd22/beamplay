"""`beamplay config get --json` / `config set k=v` (PROTOCOL.md section 3).

The shell checks for a look or a saved output at startup. Settings and writes go
through the player's own parser, and its validation errors (stderr lines
`key: message`, exit 1, nothing written) are shown next to the field.

Values arrive exactly as the file spells them, quotes included
(`"audio_lang": "\"jpn,ja\""`). The UI edits the unquoted text; `spell()`
puts the quotes back for string keys before `set`. `set` edits the file in
place (only the touched keys' lines; comments stay); `unset` removes a key's
lines, so it falls back to the layer under the file.

`ConfigClient` is plain Python (runs in a worker); `ConfigController` is the
QML-facing object. The worker gets a ready-made client and plain values: it
never calls back into the controller, the backend or the db (sqlite objects
belong to the GUI thread).

Layering (PROTOCOL.md section 4): Settings reads and writes only
the user's config.toml (`--config $XDG_CONFIG_HOME/beamplay/config.toml`),
never a shader: base shaders in `beamplay/presets/` are never written. The
pages show the *user keys* (`config get --json` `user_keys`, else USER_KEYS);
look keys belong to the shaders and tune mode and aren't edited here. "Save as
my config" copies the active shader's look keys into config.toml.

The shader editor (shader_editor.py) is a ConfigController with another
target: a custom shader, or config.toml's look keys. `_refused` is the guard
both share: what a page may write to its target, checked before anything runs
(`config set` itself refuses neither user keys in a shader nor base presets).
"""

import json
import os
import re
import subprocess
import tomllib
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, field
from pathlib import Path
from typing import Optional

from PySide6.QtCore import QObject, Property, Signal, Slot

from . import paths as P
from .custom_shaders import read_why
from .shaders import SUGGESTED_KEYS, default_preset, find_presets, load_suggested, presets_root

from .config_metadata import MetadataCache, FALLBACK, matches_key
from .ui_config_policy import SECTIONS, NEVER_COPIED

TIMEOUT = 15
USER_KEYS = FALLBACK.class_keys("user")


def _startup_config(path):
    """Missing means empty. On a read error leave the file to the player."""
    try:
        with open(path, "rb") as f:
            return tomllib.load(f)
    except FileNotFoundError:
        return {}
    except (OSError, UnicodeDecodeError, tomllib.TOMLDecodeError):
        return None


def describes_look(path):
    """Avoid overriding a saved look or a config we cannot read."""
    keys = _startup_config(path)
    return keys is None or any(not is_user_key(k) for k in keys)


def is_user_key(key, user_keys=USER_KEYS):
    return any(matches_key(key, u) for u in user_keys)


def shader_keys(path):
    """The keys a shader file sets (top-level, dotted tables flattened). Only the
    names: the values come from `config get --config PATH` (the player's own
    parser); this tells which of its every-key-present `values` the file sets."""
    with open(path, "rb") as f:
        data = tomllib.load(f)
    out = []

    def walk(prefix, d):
        for k, v in d.items():
            name = f"{prefix}{k}" if not prefix else f'{prefix}"{k}"'
            if isinstance(v, dict) and not prefix:
                walk(k + ".", v)
            else:
                out.append(name)
    walk("", data)
    return out


# ---- page layout -------------------------------------------------------------
# (key, label, kind, extra). kind: bool | int | float | text | enum. Only user
# keys are shown (look keys belong to shaders and tune mode); keys the binary
# doesn't report are skipped, so a key added later shows up as soon as the
# player knows it. User keys not placed here are in Advanced.
# User keys a page of their own shows, so they're not in Advanced:
# OutputPage (output), AudioOffsetsPage (every audio_device_offset."NAME").
PLACED_ELSEWHERE = ("output",)
PLACED_PREFIXES = ("audio_device_offset.",)
SUBTITLE_PREFIXES = ("sub_", "subtitle", "subs_")


def unquote(spelled: str) -> str:
    """File spelling -> editable text (`"jpn,ja"` -> `jpn,ja`)."""
    s = spelled or ""
    if len(s) >= 2 and s[0] == '"' and s[-1] == '"':
        try:
            v = json.loads(s)   # Go strconv.Quote output is JSON-compatible for text
            return v if isinstance(v, str) else s
        except json.JSONDecodeError:
            return s[1:-1]
    return s


def is_quoted(spelled: str) -> bool:
    s = spelled or ""
    return len(s) >= 2 and s[0] == '"' and s[-1] == '"'


def spell(text: str, quoted: bool) -> str:
    """Editable text -> the spelling `set` takes."""
    text = "" if text is None else str(text)
    if quoted:
        return json.dumps(text, ensure_ascii=False)
    return text.strip()


_ERR_LINE = re.compile(r"^([A-Za-z0-9_.\"-]+):\s*(.+)$")


def parse_set_errors(stderr: str, keys):
    """stderr `key: message` lines -> ({key: message}, [other lines])."""
    keys = set(keys)
    per_key, other = {}, []
    for line in (stderr or "").splitlines():
        line = line.strip()
        if not line:
            continue
        m = _ERR_LINE.match(line)
        if m and m.group(1) in keys:
            per_key[m.group(1)] = m.group(2)
        elif line.startswith("beamplay: config set: nothing written"):
            continue
        else:
            other.append(line)
    return per_key, other


@dataclass
class Snapshot:
    path: str = ""
    exists: bool = False
    values: dict = field(default_factory=dict)
    defaults: dict = field(default_factory=dict)
    live_keys: list = field(default_factory=list)
    user_keys: tuple = USER_KEYS            # the player's list when it reports one

    @classmethod
    def from_json(cls, obj):
        if not isinstance(obj, dict) or not isinstance(obj.get("values"), dict):
            raise ConfigFailure("config get printed no values object")
        uk = obj.get("user_keys")
        return cls(path=str(obj.get("path") or ""), exists=bool(obj.get("exists")),
                   values={str(k): str(v) for k, v in obj["values"].items()},
                   defaults={str(k): str(v) for k, v in (obj.get("defaults") or {}).items()},
                   live_keys=[str(k) for k in (obj.get("live_keys") or [])],
                   user_keys=tuple(str(k) for k in uk) if isinstance(uk, list) and uk else USER_KEYS)

    def is_user(self, key):
        return is_user_key(key, self.user_keys)


class ConfigFailure(Exception):
    pass


@dataclass
class SetResult:
    ok: bool
    snapshot: Optional[Snapshot] = None
    errors: dict = field(default_factory=dict)     # key -> message
    other: list = field(default_factory=list)      # lines not tied to a key


class ConfigClient:
    def __init__(self, binary, timeout=TIMEOUT, metadata=None):
        self.binary = binary
        self.timeout = timeout
        self.metadata = metadata or MetadataCache()

    def _cmd(self, *args):
        prog = self.binary if isinstance(self.binary, (list, tuple)) else [self.binary]
        return [str(a) for a in prog] + ["config", *args]

    def _run(self, args):
        try:
            return subprocess.run(args, capture_output=True, text=True, timeout=self.timeout,
                                  stdin=subprocess.DEVNULL)
        except FileNotFoundError:
            raise ConfigFailure(f"player binary not found: {self.binary}")
        except subprocess.TimeoutExpired:
            raise ConfigFailure("beamplay config timed out")
        except OSError as e:
            raise ConfigFailure(str(e))

    @staticmethod
    def _config_args(config):
        return ["--config", str(config)] if config else []

    def _snapshot(self, obj):
        self.metadata.load(self.binary, self.timeout)
        snap = Snapshot.from_json(obj)
        if self.metadata.remote:
            snap.user_keys = self.metadata.class_keys("user")
            snap.live_keys = list(self.metadata.class_keys("live"))
            snap.defaults.update(self.metadata.defaults(snap.values))
        return snap

    def get(self, config=None) -> Snapshot:
        self.metadata.load(self.binary, self.timeout)
        p = self._run(self._cmd("get", *self._config_args(config), "--json"))
        if p.returncode != 0:
            lines = (p.stderr or p.stdout or "").strip().splitlines()
            raise ConfigFailure(lines[-1] if lines else f"config get exited {p.returncode}")
        try:
            return self._snapshot(json.loads(p.stdout))
        except json.JSONDecodeError:
            raise ConfigFailure("config get printed no JSON (is the player binary older than the UI?)")

    def unset(self, keys, config=None) -> SetResult:
        """`config unset`: the keys' lines go (the key falls back to the layer
        under the file). Errors as for set."""
        keys = [k for k in keys if k]
        if not keys:
            return SetResult(ok=True, snapshot=self.get(config))
        p = self._run(self._cmd("unset", *self._config_args(config), *keys))
        if p.returncode != 0:
            per_key, other = parse_set_errors(p.stderr, keys)
            other = [l for l in other if not l.startswith("beamplay: config unset: nothing written")]
            if not per_key and not other:
                other = [f"config unset exited {p.returncode}"]
            return SetResult(ok=False, errors=per_key, other=other)
        try:
            snap = self._snapshot(json.loads(p.stdout))
        except (json.JSONDecodeError, ConfigFailure):
            snap = self.get(config)
        return SetResult(ok=True, snapshot=snap)

    def set(self, pairs: dict, config=None) -> SetResult:
        if not pairs:
            return SetResult(ok=True, snapshot=self.get(config))
        args = [f"{k}={v}" for k, v in pairs.items()]
        p = self._run(self._cmd("set", *self._config_args(config), *args))
        if p.returncode != 0:
            per_key, other = parse_set_errors(p.stderr, pairs.keys())
            if not per_key and not other:
                other = [f"config set exited {p.returncode}"]
            return SetResult(ok=False, errors=per_key, other=other)
        try:
            snap = self._snapshot(json.loads(p.stdout))
        except (json.JSONDecodeError, ConfigFailure):
            snap = self.get(config)
        return SetResult(ok=True, snapshot=snap)

    def unset(self, keys, config=None) -> SetResult:
        """`config unset KEY...`: the keys' lines go, back to the defaults (a
        per-device offset is gone). Errors like set's."""
        if not keys:
            return SetResult(ok=True, snapshot=self.get(config))
        p = self._run(self._cmd("unset", *self._config_args(config), *keys))
        if p.returncode != 0:
            per_key, other = parse_set_errors(p.stderr, keys)
            if not per_key and not other:
                other = [f"config unset exited {p.returncode}"]
            return SetResult(ok=False, errors=per_key, other=other)
        try:
            snap = self._snapshot(json.loads(p.stdout))
        except (json.JSONDecodeError, ConfigFailure):
            snap = self.get(config)
        return SetResult(ok=True, snapshot=snap)


def field_kind_for_default(spelled: str) -> str:
    if spelled in ("true", "false"):
        return "bool"
    if is_quoted(spelled):
        return "text"
    try:
        float(spelled)
        return "number"
    except ValueError:
        return "text"


# ---- QML controller ----------------------------------------------------------

class _Bridge(QObject):
    done = Signal(int, object)          # request id, result | Exception


class ConfigController(QObject):
    """Settings pages' model: snapshot of config.toml, sections, inline errors,
    the global default shader.

    Pages edit only config.toml (`--config` its path), and only user keys; a
    look key is refused before anything runs. The shader choice is stored in
    the db (`picture_preset`, "" = My config) and passed to `play` as
    `--look` (shaders.py).
    """
    changed = Signal()          # snapshot or errors
    loadingChanged = Signal()
    presetChanged = Signal()
    saved = Signal(str)         # key(s) just written
    notice = Signal(str)        # one-line result ("Save as my config")

    PRESET_SETTING = "picture_preset"

    def __init__(self, binary_fn, db=None, presets_root=None, parent=None, sync=False,
                 user_config=None, custom_fn=None, metadata=None):
        super().__init__(parent)
        self.metadata = metadata or MetadataCache()
        self._binary_fn = binary_fn          # () -> binary (follows the Player setting; reads the db)
        self._db = db
        self._presets_root = presets_root
        self._user_config = user_config      # tests: config.toml stand-in
        self._custom_fn = custom_fn or (lambda: [])   # () -> [{path, title}] custom shaders
        self._presets = [dict(e, why=read_why(e["path"])) for e in find_presets(presets_root)]
        self._suggested = load_suggested(presets_root)      # all of them (#10 on without a number)
        self._snap = Snapshot()
        self._error = ""
        self._errors = {}
        self._loading = 0
        self._loaded = False
        self._req = 0
        self._sync = sync                    # tests: run inline
        self._pool = None if sync else ThreadPoolExecutor(1, thread_name_prefix="config")
        self._bridge = _Bridge()
        self._bridge.done.connect(self._on_done)
        self._handlers = {}

    def shutdown(self):
        if self._pool is not None:
            self._pool.shutdown(wait=False, cancel_futures=True)

    # ---- active file ----
    def user_config_path(self):
        """config.toml: the only file Settings writes."""
        return Path(self._user_config or P.user_config_path())

    def user_config_exists(self):
        return self.user_config_path().is_file()

    def chosen_preset(self):
        """The stored choice: a preset path, "" = config.toml, None = never chosen."""
        return self._db.setting(self.PRESET_SETTING, None) if self._db else None

    def active_preset(self) -> str:
        """The global default shader: the stored choice, else for a fresh user
        the first suggestion unless config.toml defines a look."""
        p = self.chosen_preset()
        if p is None:
            return default_preset(self._presets_root, self._user_config)
        return p

    def config_path(self):
        """The --config for `config get/set`: always config.toml."""
        return str(self.user_config_path())

    def needs_output_for_start(self):
        """Opening a film can beat the first asynchronous config get. A flag
        would override the player's own reading of the saved monitor."""
        if self._loaded:
            return not self.text("output")
        cfg = _startup_config(self.user_config_path())
        return cfg is not None and not cfg.get("output")

    def _options(self):
        """Settings → Picture choices: [{path, label, why}]: My config (no
        --look), the custom shaders ("folder/ name" for a subfolder's), every
        suggested one (★, #1-9 with their key number), then every base preset
        (why = its `# why:` line)."""
        out = [{"path": "", "label": "My config (config.toml)"
                + ("" if self.user_config_exists() else ", not created yet"), "why": ""}]
        for e in self._custom_fn():
            f = e.get("folder") or ""
            out.append({"path": e["path"], "label": "✎ " + (f"{f}/ {e['title']}" if f else e["title"]),
                        "why": e.get("why") or ""})
        for i, e in enumerate(self._suggested):
            n = f"{i + 1} · " if i < SUGGESTED_KEYS else ""
            out.append({"path": e["path"], "label": f"★ {n}{e['title']}", "why": e["why"]})
        for e in self._presets:
            out.append({"path": e["path"], "label": e["name"], "why": e["why"]})
        return out

    def _get_preset_index(self):
        p = self.active_preset()
        for i, e in enumerate(self._options()):
            if e["path"] == p:
                return i
        return -1

    @Slot(int)
    def setPresetIndex(self, i):
        opts = self._options()
        if 0 <= i < len(opts):
            self.set_preset_path(opts[i]["path"])

    def set_preset_path(self, path):
        """The global default shader ("" = config.toml)."""
        if self._db is not None and self.chosen_preset() == path:
            return
        if self._db is not None:
            self._db.set_setting(self.PRESET_SETTING, path)
        self.presetChanged.emit()

    def clear_preset(self):
        """Back to "never chosen" (a deleted custom shader was the default)."""
        if self._db is not None:
            self._db.del_setting(self.PRESET_SETTING)
        self.presetChanged.emit()

    presetNames = Property("QStringList", lambda self: [e["label"] for e in self._options()],
                           notify=presetChanged)
    presetIndex = Property(int, _get_preset_index, notify=presetChanged)
    presetWhy = Property(str, lambda self: next((e["why"] for e in self._options()
                                                 if e["path"] == self.active_preset() and e["why"]), ""),
                         notify=presetChanged)
    usingUserConfig = Property(bool, lambda self: self.active_preset() == "", notify=presetChanged)

    # ---- async plumbing ----
    def _submit(self, fn, handler):
        self._req += 1
        rid = self._req
        self._handlers[rid] = handler
        self._loading += 1
        self.loadingChanged.emit()

        def job():
            try:
                res = fn()
            except Exception as e:  # noqa: BLE001 - shown in the UI
                res = e
            self._bridge.done.emit(rid, res)
        if self._sync:
            job()
        else:
            self._pool.submit(job)

    def _on_done(self, rid, res):
        self._loading -= 1
        self.loadingChanged.emit()
        h = self._handlers.pop(rid, None)
        if h is not None:
            h(res)

    def _client(self):
        """Built on the GUI thread: _binary_fn reads the db."""
        return ConfigClient(self._binary_fn(), metadata=self.metadata)

    # ---- actions ----
    @Slot()
    def reload(self):
        cfg = self.config_path()

        def handle(res):
            if isinstance(res, Exception):
                self._error = str(res)
            else:
                self._snap, self._error, self._errors = res, "", {}
                self._loaded = True
            self.changed.emit()
        client = self._client()
        self._submit(lambda: client.get(cfg), handle)

    @Slot(str, str)
    def setValue(self, key, text):
        """One field edited (unquoted text); quotes added back for string keys."""
        self.setValues({key: text})

    @Slot("QVariantMap")
    def setValues(self, texts):
        pairs = {}
        for k, t in texts.items():
            k = str(k).strip()
            if not k:
                continue
            if isinstance(t, bool):
                t = "true" if t else "false"
            cur = self._snap.values.get(k, self._snap.defaults.get(k, ""))
            pairs[k] = spell(str(t), is_quoted(cur))
        self.set_spelled(pairs)

    @Slot(str, str)
    def setRaw(self, key, spelled):
        """Advanced editor: the value exactly as the file would spell it."""
        key = key.strip()
        if key:
            self.set_spelled({key: spelled.strip()})

    def look_key_error(self, key):
        return "a look key: it belongs to the shader (tune mode, Shaders); Save as my config copies one in"

    def is_base_preset(self, path):
        """A file under beamplay/presets/: never written by anything."""
        try:
            p, root = Path(path).resolve(), presets_root(self._presets_root).resolve()
            return p.is_relative_to(root)
        except (OSError, ValueError):
            return False

    def _refused(self, keys, allow_look=False):
        """{key: why} for the keys this page may not write to config_path().
        Settings: only user keys (look keys belong to the shaders), unless
        allow_look; never a base preset (also guards a subclass's target)."""
        if self.is_base_preset(self.config_path()):
            return {k: "a base shader is never written: duplicate it as a custom shader" for k in keys}
        if allow_look:
            return {}
        return {k: self.look_key_error(k) for k in keys if not self._snap.is_user(k)}

    def _guard(self, keys, allow_look=False):
        """The keys that may be written; the others get their inline error."""
        bad = self._refused(keys, allow_look)
        if bad:
            self._errors.update(bad)
            self.changed.emit()
        return [k for k in keys if k not in bad]

    def set_spelled(self, pairs, allow_look=False, on_done=None):
        """Write pairs (spelled) to config_path(): config.toml for Settings, the
        editor's target for a ShaderEditor. _refused() decides what may go."""
        cfg = self.config_path()
        ok = self._guard(list(pairs), allow_look)
        pairs = {k: v for k, v in pairs.items() if k in ok}
        if not pairs:
            if on_done is not None:
                on_done(False)
            return
        try:
            os.makedirs(os.path.dirname(cfg), exist_ok=True)     # a first save
        except OSError:
            pass
        keys = list(pairs)
        client = self._client()
        self._submit(lambda: client.set(pairs, cfg), self._write_handler(keys, cfg, "set", on_done))

    def unset_keys(self, keys, allow_look=False):
        """Remove keys from config_path() (`config unset`), same guard."""
        cfg = self.config_path()
        keys = self._guard([str(k) for k in keys if k], allow_look)
        if not keys:
            return
        client = self._client()
        self._submit(lambda: client.unset(keys, cfg), self._write_handler(keys, cfg, "unset"))

    def _written(self, cfg, keys, op):
        """A set/unset of keys in cfg succeeded (also when the page has moved
        on to another file since): a subclass's bookkeeping hook."""

    def _write_handler(self, keys, cfg, op, on_done=None):
        """The GUI-thread end of a set/unset to cfg: adopt the new snapshot or
        show the errors inline. A result for a file the page no longer shows
        (the editor switched target while it ran) is not adopted: its
        snapshot and errors belong to the other file."""

        def handle(res):
            ok = not isinstance(res, Exception) and res.ok
            if ok:
                self._written(cfg, keys, op)
            if cfg != self.config_path():
                if on_done is not None:
                    on_done(ok)
                return
            for k in keys:
                self._errors.pop(k, None)
            if isinstance(res, Exception):
                self._error = str(res)
            elif ok:
                self._snap, self._error = res.snapshot, ""
                self._loaded = True
                self.saved.emit(",".join(keys))
            else:
                self._errors.update(res.errors)
                self._error = "; ".join(res.other)
                if res.other and len(keys) == 1:
                    # A general error for a single-key edit belongs to that field.
                    self._errors.setdefault(keys[0], self._error)
                    self._error = ""
            self.changed.emit()
            if on_done is not None:
                on_done(ok)
        return handle

    @Slot(str, str)
    def saveAsMyConfig(self, shader, title=""):
        """Copy the look keys shader sets into config.toml (Settings → Picture).
        The values are the player's spelling (`config get --config shader`);
        user keys and `beam` are never copied. The shader file is only read."""
        if not shader or not os.path.isfile(shader):
            self._error = "No shader to copy: My config is already in use"
            self.changed.emit()
            return
        cfg = self.config_path()
        client = self._client()
        current = dict(self._snap.values)
        user = self._snap.user_keys

        try:
            os.makedirs(os.path.dirname(cfg), exist_ok=True)
        except OSError:
            pass

        def job():
            keys = shader_keys(shader)
            snap = client.get(shader)
            pairs = {k: snap.values[k] for k in keys
                     if k in snap.values and k not in NEVER_COPIED and not is_user_key(k, user)
                     and (not self.metadata.remote or self.metadata.is_class(k, "look"))
                     and current.get(k) != snap.values[k]}
            return pairs, client.set(pairs, cfg)

        def handle(res):
            if isinstance(res, Exception):
                self._error = str(res)
            else:
                pairs, r = res
                if r.ok:
                    self._snap, self._error = r.snapshot, ""
                    self._loaded = True
                    self.saved.emit(",".join(pairs))
                    self.notice.emit(f"Copied {len(pairs)} look keys of {title or Path(shader).stem} "
                                     "into config.toml" if pairs else "config.toml already has that look")
                else:
                    self._error = "; ".join([f"{k}: {m}" for k, m in r.errors.items()] + r.other)
            self.changed.emit()
        self._submit(job, handle)

    @Slot("QStringList")
    def unsetKeys(self, keys):
        """Remove user keys from config.toml (`config unset`), e.g. a device's
        offset. Look keys are refused like in set_spelled."""
        keys = [str(k).strip() for k in keys if str(k).strip()]
        bad = [k for k in keys if not self._snap.is_user(k)]
        for k in bad:
            self._errors[k] = self.look_key_error(k)
        keys = [k for k in keys if k not in bad]
        if bad:
            self.changed.emit()
        if not keys:
            return
        cfg = self.config_path()

        def handle(res):
            for k in keys:
                self._errors.pop(k, None)
            if isinstance(res, Exception):
                self._error = str(res)
            elif res.ok:
                self._snap, self._error = res.snapshot, ""
                self._loaded = True
                self.saved.emit(",".join(keys))
            else:
                self._errors.update(res.errors)
                self._error = "; ".join(res.other)
            self.changed.emit()
        client = self._client()
        self._submit(lambda: client.unset(keys, cfg), handle)

    @Slot(str)
    def resetKey(self, key):
        d = self._snap.defaults.get(key)
        if d is not None:
            self.set_spelled({key: d})

    @Slot(str)
    def clearError(self, key):
        if self._errors.pop(key, None) is not None:
            self.changed.emit()

    # ---- reads for QML ----
    @Slot(str, result=str)
    def text(self, key):
        return unquote(self._snap.values.get(key, ""))

    @Slot(str, result=str)
    def raw(self, key):
        return self._snap.values.get(key, "")

    @Slot(str, result=str)
    def defaultText(self, key):
        return unquote(self._snap.defaults.get(key, ""))

    @Slot(str, result=str)
    def defaultRaw(self, key):
        return self._snap.defaults.get(key, "")

    @Slot(str, result=bool)
    def flag(self, key):
        return self._snap.values.get(key, "") == "true"

    @Slot(str, result=str)
    def errorFor(self, key):
        return self._errors.get(key, "")

    @Slot(str, result=bool)
    def isLive(self, key):
        return key in self._snap.live_keys

    @Slot(str, result=bool)
    def isDefault(self, key):
        return self._snap.values.get(key) == self._snap.defaults.get(key)

    def section_fields(self, sid):
        have = self._snap.values
        user = self._snap.is_user
        for s_id, _title, fields in SECTIONS:
            if s_id != sid:
                continue
            out = []
            for key, label, kind, extra in fields:
                if key in have and user(key):
                    out.append(dict(self.metadata.field(key, kind, extra), key=key, label=label, kind=kind))
            if sid == "subtitles":
                for key in sorted(have):
                    if key.startswith(SUBTITLE_PREFIXES) and key not in _SECTION_KEYS and user(key):
                        out.append({"key": key, "label": key, "kind": _generic_kind(have[key])})
            return out
        return []

    def advanced_keys(self):
        """User keys no page places (e.g. a key a newer player adds)."""
        return sorted(k for k in self._snap.values
                      if self._snap.is_user(k) and k not in _SECTION_KEYS
                      and k not in PLACED_ELSEWHERE and not k.startswith(PLACED_PREFIXES)
                      and not k.startswith(SUBTITLE_PREFIXES))

    @Slot(str, result=bool)
    def isUserKey(self, key):
        return self._snap.is_user(key)

    @Slot(str, result="QVariantList")
    def fields(self, sid):
        return self.section_fields(sid)

    loaded = Property(bool, lambda self: self._loaded, notify=changed)
    loading = Property(bool, lambda self: self._loading > 0, notify=loadingChanged)
    error = Property(str, lambda self: self._error, notify=changed)
    path = Property(str, lambda self: self._snap.path, notify=changed)
    exists = Property(bool, lambda self: self._snap.exists, notify=changed)
    advancedKeys = Property("QStringList", advanced_keys, notify=changed)
    errorKeys = Property("QStringList", lambda self: sorted(self._errors), notify=changed)
    revision = Property(int, lambda self: self._req, notify=changed)

    @property
    def snapshot(self):
        return self._snap


_SECTION_KEYS = frozenset(k for _s, _t, fs in SECTIONS for k, *_ in fs)


def _generic_kind(spelled):
    k = field_kind_for_default(spelled)
    return {"number": "float"}.get(k, k)
