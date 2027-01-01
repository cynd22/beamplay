"""The shader editor: the look keys of a custom shader or of My config.

  * Targets: My config (config.toml's look keys; unset ones are the
    defaults), a custom shader in `$XDG_CONFIG_HOME/beamplay/shaders/` or a
    subfolder of it (unset keys come from My config when it plays, PROTOCOL.md
    section 4), or a base / suggested shader, shown read-only with
    "Duplicate as custom…" (custom_shaders.duplicate: a new file with a
    `# name:` line; base presets are never written, DESIGN.md).
  * Values come from `config get --config TARGET --json` (the player's
    parser), but that fills every key the file doesn't set with a default, so
    which keys the file sets comes from config_client.shader_keys() and an
    unset key shows the layer under it (config.toml's value for a shader).
  * Writes go through `config set --config TARGET` (ConfigController with
    another target); "Use My config's value" / "Reset to default" is
    `config unset`. The guard (`_refused`) takes only look keys, never `beam`,
    never the read-only keys, and only a custom shader or config.toml.
  * The form: one group per feature file (beamplay/shaders), editable groups
    first in feature order, then wholly read-only groups, collapsed, in feature
    order. Each has the feature's name and its Idea and Settings lines.
    The player says which feature owns each key (`config keys --json`
    "feature", PROTOCOL.md section 3), so a new feature file's keys appear
    here with no UI change; ui_config_policy.FIELDS only adds labels, units,
    steps and help for the keys it knows. A look key without a feature (a
    player too old to say) shows read-only under "Other look keys".
  * Read-only here: the cadence keys (crt_hz, pulldown, fph_slew, min_flash,
    seam_soften) set how the picture flashes and are flicker-sensitive, and
    the tube line keys (tube_lines, tube_samples, scanline_fit) are chosen per
    shader on purpose (DESIGN.md). They show with a note
    (ui_config_policy.READONLY and KEY_NOTES, the one place that lists them).
  * Applying: the edited file is what the next start uses. When it is the
    shader on screen, the editor offers "Apply to the player" (`look` with
    the same path, ShaderController.reapply). A look switch restarts the
    player's tuning (internal/player/look.go applyLook), so unsaved tune
    changes are dropped: the editor says so, louder while status `tuned`.
    Keys outside `live_keys` (color_profile, pq_mapping, gamut) need a
    restart, marked "(restart)"; the restart itself is a separate click.
    Applying re-reads config.toml, including removed keys and hand edits.
    Invalid config or restart-only changes leave the current look intact.
  * The pending tuned look (`.unsaved.toml`, hidden) opens read-only: the
    save prompt names or deletes it.

Every db and session access runs on the GUI thread; the worker gets a ready
ConfigClient and plain values.
"""

import os
from pathlib import Path

from PySide6.QtCore import Property, Signal, Slot

from .player_client import Status

from . import custom_shaders as CS
from .config_client import ConfigController, Snapshot, is_user_key, shader_keys, unquote
from .shaders import SUGGESTED_KEYS

from .ui_config_policy import (FIELDS, READONLY, SPEC_KEYS, NEVER, KEY_NOTES, COLLAPSED_KEYS,
                               SOURCE_NOTE, RESTART_NOTE)

_FIELDS = {k: (label, kind, extra) for k, label, kind, extra in FIELDS}
# The player's key kinds as the editor's widget kinds.
_WIDGET = {"bool": "bool", "int": "int", "float": "float", "enum": "enum", "string": "text"}

# Compatibility name for readers/tests; running editors use their metadata.
from .config_metadata import FALLBACK
SOURCE_KEYS = frozenset(FALLBACK.class_keys("source"))

MINE = "mine"
CUSTOM = "custom"
BASE = "base"
UNSAVED = "unsaved"     # a hidden file in the custom dir: the pending tuned look (.unsaved.toml)


def _kind_of(spelled):
    if spelled in ("true", "false"):
        return "bool"
    if len(spelled) >= 2 and spelled[0] == '"':
        return "text"
    return "float"


class ShaderEditor(ConfigController):
    """The editor's model: one target file at a time (QML: ShaderEditor.qml)."""
    structureChanged = Signal()     # target or its group list
    applyChanged = Signal()

    def __init__(self, binary_fn, db=None, presets_root=None, parent=None, sync=False,
                 user_config=None, custom_root=None, shaders=None, settings=None, metadata=None):
        super().__init__(binary_fn, db, presets_root, parent=parent, sync=sync,
                         user_config=user_config,
                         custom_fn=(lambda: shaders.custom) if shaders is not None else None, metadata=metadata)
        self._custom_root = custom_root
        self._shaders = shaders            # ShaderController (live apply), optional
        self._settings = settings          # Settings' ConfigController: reload after My config edits
        self._target = None                # None = nothing open, "" = config.toml, else a path
        self._base = Snapshot()            # the layer under the target
        self._set = set()                  # keys the target file sets
        self._dirty = False                # written since the last apply, while on screen
        self._revision = 0                 # changes on writes and target switches
        self._applying = None              # (path, revision) of the one pending apply
        self._apply_state = ""             # "" | applying | applied | restart | error
        self._apply_msg = ""
        self._tuned = False
        self._base_set = set()             # keys config.toml sets (under a shader)
        self.saved.connect(self._after_write)
        if shaders is not None:
            shaders.applied.connect(self._on_applied)
            shaders.changed.connect(self.applyChanged)
            s = shaders.session
            s.connectedChanged.connect(self._on_connected)
            s.statusChanged.connect(self._on_status)

    # ---- target ----
    def target_kind(self, path=None):
        p = self._target if path is None else path
        if p is None:
            return ""
        if p == "" or self._is_config_toml(p):
            return MINE
        if CS.is_custom(p, self._custom_root):
            return UNSAVED if self._hidden(p) else CUSTOM
        return BASE

    def _is_config_toml(self, p):
        return os.path.abspath(p) == os.path.abspath(str(self.user_config_path()))

    def _hidden(self, p):
        """A hidden file or folder inside the custom dir (never listed): the
        pending tuned look the save prompt names or deletes."""
        try:
            rel = Path(os.path.abspath(p)).relative_to(os.path.abspath(str(CS.shaders_dir(self._custom_root))))
        except ValueError:
            return False
        return any(part.startswith(".") for part in rel.parts)

    def config_path(self):
        if self._target is None or self._target == "":
            return str(self.user_config_path())
        return self._target

    def _refused(self, keys, allow_look=False):
        bad = super()._refused(keys, allow_look=True)      # never a base preset
        kind = self.target_kind()
        for k in keys:
            if k in bad:
                continue
            if kind == UNSAVED:
                bad[k] = "the unsaved tuned shader: name it first (Save… in the library window), or duplicate it"
            elif kind not in (MINE, CUSTOM):
                bad[k] = "read-only: duplicate it as a custom shader to edit it"
            elif is_user_key(k, self._snap.user_keys):
                bad[k] = "a user key: Settings edits it in config.toml (a shader never sets it)"
            elif self.metadata.remote and not self.metadata.is_class(k, "look"):
                bad[k] = "not a look key"
            elif k in NEVER:
                bad[k] = "the beam always starts off; it is never saved on"
            elif self.metadata.is_class(k, "source"):
                bad[k] = "a source fix: set it from the Source menu or Settings → Source"
            elif k in READONLY or self._feature(k) is None:
                bad[k] = "read-only in the editor"
        return bad

    @Slot(str)
    def open(self, path):
        """Edit path ("" = My config); a base shader opens read-only."""
        path = "" if self.target_kind(path) == MINE else os.path.abspath(path)
        self._target = path
        self._revision += 1
        self._errors, self._error = {}, ""
        self._dirty = False
        self._set_apply("", "")
        self._snap, self._base, self._set, self._base_set = Snapshot(), Snapshot(), set(), set()
        self._loaded = False
        self.structureChanged.emit()
        self.changed.emit()
        self.reload()

    @Slot()
    def reload(self):
        if self._target is None:
            return
        target = self.config_path()
        mine = self.target_kind() == MINE
        user_cfg = str(self.user_config_path())
        client = self._client()

        def job():
            if not mine and not os.path.isfile(target):
                raise FileNotFoundError(f"{target}: no such shader")
            snap = client.get(target)
            base = Snapshot(values=dict(snap.defaults), defaults=dict(snap.defaults),
                            user_keys=snap.user_keys) if mine else client.get(user_cfg)
            keys = set(shader_keys(target)) if os.path.isfile(target) else set()
            base_keys = set(shader_keys(user_cfg)) if not mine and os.path.isfile(user_cfg) else set()
            return snap, base, keys, base_keys

        def handle(res):
            if target != self.config_path():
                return                      # the editor moved on to another file meanwhile
            if isinstance(res, Exception):
                self._error = str(res)
            else:
                self._snap, self._base, self._set, self._base_set = res
                self._error, self._errors = "", {}
                self._loaded = True
            self.structureChanged.emit()
            self.changed.emit()
        self._submit(job, handle)

    # ---- what a running player shows ----
    def _written(self, cfg, keys, op):
        if self._is_config_toml(cfg) and self._settings is not None:
            self._settings.reload()     # Settings shows config.toml too

    def _on_connected(self):
        if not self._shaders.session.connected:
            self._applying = None
            self._set_apply("", "")
        self.applyChanged.emit()

    def _after_write(self, _keys):
        self._revision += 1
        try:
            self._set = set(shader_keys(self.config_path())) if os.path.isfile(self.config_path()) else set()
        except (OSError, ValueError) as e:
            self._error = str(e)
        if self.is_active():
            self._dirty = True
            if self._applying is not None:
                self._set_apply("applying", "Applying earlier edits; newer edits still need Apply.")
            else:
                self._set_apply("", "")
        self.applyChanged.emit()

    # ---- values ----
    def _value(self, key):
        """The spelled value the target plays with: its own, else the layer under it."""
        if key in self._set or self.target_kind() == MINE:
            return self._snap.values.get(key, self._snap.defaults.get(key, ""))
        return self._base.values.get(key, self._snap.values.get(key, ""))

    @Slot(str, result=str)
    def text(self, key):
        return unquote(self._value(key))

    @Slot(str, result=str)
    def raw(self, key):
        return self._value(key)

    @Slot(str, result=bool)
    def flag(self, key):
        return self._value(key) == "true"

    @Slot(str, result=bool)
    def isSet(self, key):
        return key in self._set

    @Slot(str, result=str)
    def inheritedText(self, key):
        """What the key falls back to when the target doesn't set it."""
        return unquote(self._base.values.get(key, self._snap.defaults.get(key, "")))

    @Slot(str, result=str)
    def sourceText(self, key):
        """Where the shown value comes from, in words (never colour alone)."""
        if key in self._set:
            return "set in config.toml" if self.target_kind() == MINE else "set in this shader"
        if self.target_kind() == MINE or key not in self._base_set:
            return "default"
        return "from My config"

    @Slot(str)
    def resetKey(self, key):
        """Back to the layer under the file: `config unset`."""
        self.unset_keys([key])

    @Slot(str)
    def unsetKey(self, key):
        self.unset_keys([key])

    # ---- structure ----
    def _feature(self, key):
        """The group a look key belongs to: its feature file, as the player
        describes it (`config keys --json`), or None (a player too old to
        say, or a key it doesn't describe): then it shows read-only."""
        k = self.metadata.key(key)
        return k.feature if k is not None and k.look else None

    def _field(self, key):
        """One row's spec: the editor's presentation if it has one, else the
        key's name and the player's description; limits from the player."""
        meta = self.metadata.key(key)
        if key in _FIELDS:
            label, kind, extra = _FIELDS[key]
        else:
            label = key.replace("_", " ").capitalize()
            kind = _WIDGET.get(meta.kind, "text")
            extra = {"help": meta.description} if meta.description else {}
        ro = key in READONLY or self.metadata.is_class(key, "source")
        spec = self.metadata.field(key, kind, dict(extra, readonly=ro) if ro else extra)
        spec.pop("source", None)
        return dict(spec, key=key, label=label, kind=kind, readonly=ro,
                    # (restart) is about changing it: not on a read-only row
                    restart=not ro and self._loaded and key not in self._snap.live_keys)

    def _groups(self):
        """Feature groups in feature order within editable/read-only sections.
        Read-only is the field policy, independent of the open target's kind.
        """
        have = self._snap.values
        groups = {}             # feature name -> group, in the player's key order
        for meta in self.metadata.keys.values():
            key, feature = meta.name, self._feature(meta.name)
            if feature is None or key in NEVER or self._snap.is_user(key):
                continue
            if self._loaded and key not in have:
                continue                # an older player without this key
            g = groups.setdefault(feature.name, {"feature": feature, "keys": [], "fields": []})
            g["keys"].append(key)
            if meta.source and key not in self._set:
                continue                # the Source menu's: only a file that sets it shows it
            g["fields"].append(self._field(key))
        for g in groups.values():
            g["readonly"] = all(k in READONLY or self.metadata.is_class(k, "source")
                                for k in g["keys"])
        out = []
        for name, g in sorted(groups.items(), key=lambda item: (item[1]["readonly"],
                                                              item[1]["feature"].order)):
            f, keys, rows = g["feature"], g["keys"], g["fields"]
            source = all(self.metadata.is_class(k, "source") for k in keys)
            if not rows and not source:
                continue
            notes = [" ".join(t for t in (f.idea, f.settings) if t).replace("`", "")]
            notes += [KEY_NOTES[k] for k in keys if k in KEY_NOTES]
            if source:
                notes.append(SOURCE_NOTE)
            if any(r["restart"] for r in rows):
                notes.append(RESTART_NOTE)
            out.append({"id": "feature:" + name, "title": name,
                        "note": "\n".join(dict.fromkeys(n for n in notes if n)),
                        "collapsed": g["readonly"] or all(k in COLLAPSED_KEYS for k in keys),
                        "fields": rows})
        other = sorted(k for k in have if self._feature(k) is None and k not in NEVER
                       and not is_user_key(k, self._snap.user_keys)
                       and (not self.metadata.remote or self.metadata.is_class(k, "look")))
        if other:
            out.append({"id": "other", "title": "Other look keys",
                        "note": "Keys the player names no feature for (an older player): "
                                "shown read-only, edit the file by hand.",
                        "collapsed": True,
                        "fields": [{"key": k, "label": k, "kind": _kind_of(have[k]), "readonly": True,
                                    "restart": False} for k in other]})
        return out

    def _targets(self):
        """[{path, label, kind}]: My config, the custom shaders, the suggested
        ones (★), then every base preset."""
        out = [{"path": "", "label": "My config (config.toml)", "kind": MINE}]
        if self._target and self.target_kind() == UNSAVED:
            out.append({"path": self._target, "label": "Unsaved tuned shader (read-only until named)",
                        "kind": UNSAVED})
        for e in self._custom_fn():
            folder = e.get("folder") or ""
            out.append({"path": e["path"], "label": "✎ " + (f"{folder}/ " if folder else "") + e["title"],
                        "kind": CUSTOM})
        for i, e in enumerate(self._suggested):
            n = f"{i + 1} · " if i < SUGGESTED_KEYS else ""
            out.append({"path": e["path"], "label": f"★ {n}{e['title']} (base, read-only)", "kind": BASE})
        for e in self._presets:
            out.append({"path": e["path"], "label": f"{e['name']} (base, read-only)", "kind": BASE})
        return out

    def _target_index(self):
        if self._target is None:
            return -1
        for i, e in enumerate(self._targets()):
            if e["path"] == self._target:
                return i
        return -1

    @Slot(int)
    def openIndex(self, i):
        t = self._targets()
        if 0 <= i < len(t):
            self.open(t[i]["path"])

    def _title(self):
        if self._target is None:
            return ""
        if self._target == "":
            return "My config"
        if self.target_kind() == UNSAVED:
            return "Unsaved tuned shader"
        if self.target_kind() == CUSTOM:
            return CS.title_of(self._target)
        if self._shaders is not None:
            return self._shaders.title_of(self._target)
        return Path(self._target).stem

    # ---- duplicate ----
    @Slot(str, result=str)
    def duplicate(self, name):
        """Copy the open shader (any kind; only read) to a new custom shader
        named name and open the copy. Returns its path ("" on failure)."""
        name = " ".join(str(name or "").split())
        if self._target is None or not name:
            self._error = "The copy needs a name"
            self.changed.emit()
            return ""
        src = self.config_path()
        try:
            if not os.path.isfile(src):
                raise FileNotFoundError(f"{src}: nothing to copy yet")
            dst = CS.duplicate(src, name, self._custom_root, metadata=self.metadata)
        except (OSError, ValueError) as e:
            self._error = f"Not duplicated: {e}"
            self.changed.emit()
            return ""
        if self._shaders is not None:
            self._shaders.refresh_custom()
        self.notice.emit(f"Duplicated as “{name}” (Shaders ▸ Custom)")
        self.open(dst)
        return dst

    @Slot(result=str)
    def suggestedCopyName(self):
        t = self._title() or "Shader"
        return f"{t} (copy)" if self.target_kind() != MINE else "My look"

    # ---- applying to the running player ----
    def _look_path(self):
        return "" if self.target_kind() == MINE else (self._target or "")

    def is_active(self):
        sh = self._shaders
        return bool(sh is not None and self._target is not None and sh.session.connected
                    and sh.active_path() == self._look_path())

    def _on_status(self):
        st = self._shaders.session.status if self._shaders is not None else Status()
        tuned = st.tuned is True
        if tuned != self._tuned:
            self._tuned = tuned
            self.applyChanged.emit()

    def _set_apply(self, state, msg):
        self._apply_state, self._apply_msg = state, msg
        self.applyChanged.emit()

    @Slot(result=bool)
    def apply(self):
        """`look` the edited file on the running player (it is the active one)."""
        if not self.is_active() or self._applying is not None:
            return False
        self._applying = (self._look_path(), self._revision)
        self._set_apply("applying", "Applying…")     # before: a reply may come at once
        if self._shaders.reapply(self._look_path()):
            return True
        self._applying = None
        self._set_apply("error", "The player did not take the command")
        return False

    @Slot(result=bool)
    def restartPlayer(self):
        if self._shaders is None or not self._shaders.restartWith(self._look_path()):
            return False
        self._dirty = False
        self._set_apply("", "")
        return True

    def _on_applied(self, path, ok, msg):
        pending = self._applying
        if pending is None or pending[0] != path:
            return
        self._applying = None
        if self._target is None or path != self._look_path():
            return
        if pending[1] != self._revision:
            # This reply describes the file read before the latest write/open.
            self._set_apply("", "")
            return
        if ok:
            self._dirty = False
            self._set_apply("applied", "Applied: the player shows these edits.")
        elif msg.startswith("needs restart"):
            keys = msg.partition(":")[2].strip()
            self._set_apply("restart", "These edits need a player restart"
                            + (f" ({keys})" if keys else "") + ": the screen will blink once.")
        else:
            self._set_apply("error", f"The player refused: {msg}")

    targetPath = Property(str, lambda self: self._target or "", notify=structureChanged)
    targetKind = Property(str, lambda self: self.target_kind(), notify=structureChanged)
    targetTitle = Property(str, _title, notify=structureChanged)
    targetFile = Property(str, lambda self: self.config_path() if self._target is not None else "",
                          notify=structureChanged)
    editable = Property(bool, lambda self: self.target_kind() in (MINE, CUSTOM), notify=structureChanged)
    groups = Property("QVariantList", _groups, notify=structureChanged)
    targetLabels = Property("QStringList", lambda self: [e["label"] for e in self._targets()],
                            notify=structureChanged)
    targetIndex = Property(int, _target_index, notify=structureChanged)
    active = Property(bool, is_active, notify=applyChanged)
    dirty = Property(bool, lambda self: self._dirty, notify=applyChanged)
    tuned = Property(bool, lambda self: self._tuned, notify=applyChanged)
    applyState = Property(str, lambda self: self._apply_state, notify=applyChanged)
    applyMessage = Property(str, lambda self: self._apply_msg, notify=applyChanged)
