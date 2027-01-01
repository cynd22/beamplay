"""Settings → Hotkeys: list actions and their keys, rebind, reset, save keys.toml.

Editing keeps an effective, conflict-free binding table (action -> [chord]) and
writes the smallest keys.toml that keymap.build() turns back into it
(keymap.user_overrides). The overlay watches the file and reloads it live.

Rebinding: QML captures the next key press and calls `capture(action, key,
modifiers, text)`. If that chord already belongs to another action in the same
table (normal / tune mode), nothing changes yet: `pending` describes the
conflict and `confirm()` moves the key (the other action loses it) or
`cancel()` drops it. Esc is pinned to `back` (keymap.PINNED): it can't be
removed from it or given to another action; the row lists it in `fixed`.

Shader hotkeys ("Shader: <name>", keymap.SHADER_PREFIX): unbound by default;
`shaderRows` lists every bound one (the page's "Keys for one shader", after
the fixed sections) and `shaderChoices` feeds its picker that binds a new one
(capture with the action from `shaderAction(i)`). Labels come from the ShaderController, so
a renamed custom shader shows its new name and a deleted one "(not found)".
`unbind(action, key)` removes one key (the × on its button).

Stale entries: keys.toml lines for actions that no longer exist (retired, like
`playlist`, or unknown) are listed in `stale`; `cleanUp()` rewrites the file
with only the effective bindings. Labels of the seek, volume and offset
actions show the configured steps (playback_settings.py).
"""
import tomllib

from PySide6.QtCore import QObject, Property, Signal, Slot

from . import keymap as K
from .overlay import qt_key_name, qt_mods

_SECTIONS = (
    ("Playback", ("pause", "seek_back", "seek_forward", "seek_back_big", "seek_forward_big",
                  "chapter_prev", "chapter_next", "skip_opening", "screenshot",
                  "next_item", "playlist_next", "playlist_prev")),
    ("Sound", ("volume_up", "volume_down", "mute", "audio_offset_down", "audio_offset_up",
               "audio_offset_down_big", "audio_offset_up_big", "audio_offset_reset",
               "audio_track_next", "sub_track_next")),
    ("Overlay and beam", ("context_menu", "show_bar", "back", "show_library",
                          "beam", "details", "tune_mode")),
    ("Shaders (previous / next go through custom, then suggested)", ("shader_prev", "shader_next", "shader_default") + tuple(f"shader_{n}" for n in range(1, 10))),
    ("Files and window", K.WINDOW_ACTIONS),
    ("Tune mode", K.TUNE_ACTIONS),
)


SHADER_SECTION = "Keys for one shader"


class HotkeysController(QObject):
    changed = Signal()
    shaderListChanged = Signal()    # shaderRows / shaderChoices (also on every `changed`)

    def __init__(self, path=None, parent=None, steps_fn=None, shaders=None):
        super().__init__(parent)
        self._path = path
        self._steps_fn = steps_fn            # () -> {step id: value}; None = default labels
        self._shaders = shaders
        self._pending = None            # (action, chord, [(table, other action)])
        self._message = ""
        self._shader_seen = None
        self.changed.connect(self._list_changed)
        if shaders is not None:
            # Renames, new or deleted custom shaders. ShaderController.changed
            # also fires on every look switch: only a real difference rebuilds
            # the shader rows (the fixed rows never depend on it).
            shaders.changed.connect(self._shaders_changed)
        self.reload()

    @property
    def path(self):
        return self._path or K.config_path()

    @Slot()
    def reload(self):
        km = K.load(self.path)
        self._bindings = {a: list(km.bindings.get(a, [])) for a in K.ACTIONS}
        self._bindings.update({a: list(c) for a, c in km.bindings.items()
                               if K.is_shader_action(a) and c})
        self._errors = list(km.errors)
        self._stale = self._read_stale()
        self._pending = None
        self.changed.emit()

    def _seen(self):
        return (tuple((c["ref"], c["label"]) for c in self._choices()),
                tuple((r["label"], r["keys"], r["missing"]) for r in self._shader_rows()))

    def _list_changed(self):
        self._shader_seen = self._seen()
        self.shaderListChanged.emit()

    def _shaders_changed(self):
        if self._seen() != self._shader_seen:
            self._list_changed()

    # ---- names ----
    def label(self, action):
        """"Play / pause"; "Shader: Comfort SD" for a shader hotkey."""
        ref = K.shader_ref(action)
        if ref is None:
            if self._steps_fn is not None:
                from .playback_settings import action_label
                label = action_label(action, self._steps_fn())
                if label:
                    return label
            return K.LABELS.get(action, action)
        name = self._shaders.hotkey_label(ref) if self._shaders is not None else ref
        return "Shader: " + name

    def _missing(self, action):
        ref = K.shader_ref(action)
        return ref is not None and self._shaders is not None and self._shaders.path_of_ref(ref) is None

    def _shader_actions(self):
        """Bound shader hotkeys, in the picker's order (unknown refs last)."""
        bound = [a for a, c in self._bindings.items() if K.is_shader_action(a) and c]
        order = {K.SHADER_PREFIX + c["ref"]: i for i, c in enumerate(self._choices())}
        return sorted(bound, key=lambda a: (order.get(a, len(order)), a))

    def _choices(self):
        return self._shaders.hotkey_choices() if self._shaders is not None else []

    def _read_stale(self):
        """Actions keys.toml lists that don't exist any more (retired or unknown)."""
        try:
            with open(self.path, "rb") as f:
                user = tomllib.load(f)
        except (OSError, tomllib.TOMLDecodeError):
            return []
        return sorted(a for a in user if not K.known_action(a))

    def keys_for(self, action):
        """The keys bound to action now, as the page shows them."""
        return [K.chord_text(c) for c in self._bindings.get(action, [])]


    # ---- reads ----
    def _row(self, title, a, first):
        defaults = K.default_chords(a)
        return {"section": title, "action": a, "label": self.label(a), "first": first,
                "keys": [K.chord_text(c) for c in self._bindings.get(a, [])],
                "fixed": [K.chord_text(c) for c in K.pinned_keys(a)],
                "isDefault": self._bindings.get(a, []) == defaults,
                "defaults": [K.chord_text(c) for c in defaults],
                "shader": K.is_shader_action(a), "missing": self._missing(a)}

    def _rows(self):
        return [self._row(title, a, i == 0) for title, actions in _SECTIONS
                for i, a in enumerate(actions)]

    def _shader_rows(self):
        """The bound "Shader: <name>" hotkeys (the page lists them above its picker)."""
        return [self._row(SHADER_SECTION, a, False) for a in self._shader_actions()]

    rows = Property("QVariantList", _rows, notify=changed)
    shaderRows = Property("QVariantList", _shader_rows, notify=shaderListChanged)
    shaderChoices = Property("QStringList", lambda self: [c["label"] for c in self._choices()],
                             notify=shaderListChanged)

    @Slot(int, result=str)
    def shaderAction(self, i):
        """The "shader:<ref>" action for the picker's row i ("" if out of range)."""
        ch = self._choices()
        return K.SHADER_PREFIX + ch[i]["ref"] if 0 <= i < len(ch) else ""

    errors = Property("QStringList", lambda self: self._errors, notify=changed)
    stale = Property("QStringList", lambda self: self._stale, notify=changed)
    message = Property(str, lambda self: self._message, notify=changed)

    def _pending_text(self):
        if not self._pending:
            return ""
        action, chord, others, _replace = self._pending
        names = ", ".join(self.label(o) for o in sorted({o for _t, o in others}))
        return (f"{K.chord_text(chord)} is bound to {names}. Move it to "
                f"{self.label(action)}?")

    pending = Property(str, _pending_text, notify=changed)
    pathText = Property(str, lambda self: str(self.path), notify=changed)

    def _owners(self, action, chord):
        tables = set(K.table_of(action))
        return [(t, a) for a, chords in self._bindings.items() if a != action and chord in chords
                for t in K.table_of(a) if t in tables]

    # ---- edits ----
    @Slot(str, int, int, str, bool, result=bool)
    def capture(self, action, key, modifiers, text, replace):
        """The key pressed while rebinding `action` (Qt codes): replaces its keys
        (replace) or adds one. True if applied, False if a conflict is pending."""
        return self.bind(action, qt_key_name(key, text), qt_mods(modifiers), replace)

    def bind(self, action, key, mods=(), replace=True):
        if not K.known_action(action):
            return False
        self._bindings.setdefault(action, [])
        chord = K.canon_chord(mods, key)
        owner = K.PINNED.get(chord)
        if owner is not None and owner != action:
            self._message = (f"{K.chord_text(chord)} always means "
                             f"{self.label(owner)}; it can't be moved.")
            self.changed.emit()
            return True
        if chord in self._bindings[action] and not replace:
            self._message = f"{K.chord_text(chord)} is already bound to that."
            self.changed.emit()
            return True
        others = self._owners(action, chord)
        if others:
            self._pending = (action, chord, others, replace)
            self._message = ""
            self.changed.emit()
            return False
        return self._apply(action, chord, replace, f"{K.chord_text(chord)} → {self.label(action)}")

    def _apply(self, action, chord, replace, msg):
        if replace:
            self._bindings[action] = K.pinned_keys(action) + ([chord] if chord not in K.PINNED else [])
        elif chord not in self._bindings[action]:
            self._bindings[action].append(chord)
        return self._save(msg)

    @Slot(result=bool)
    def confirm(self):
        if not self._pending:
            return False
        action, chord, others, replace = self._pending
        self._pending = None
        for _t, other in others:
            if chord in self._bindings[other]:
                self._bindings[other].remove(chord)
        return self._apply(action, chord, replace, f"{K.chord_text(chord)} moved to {self.label(action)}")

    @Slot()
    def cancel(self):
        self._pending = None
        self._message = ""
        self.changed.emit()

    @Slot(result=bool)
    def cleanUp(self):
        """Rewrite keys.toml with only the effective bindings: drops stale
        actions and the entries the errors list (bad keys, clashes)."""
        n = len(self._stale)
        return self._save("Removed " + (f"{n} stale entr{'y' if n == 1 else 'ies'}" if n else "the ignored entries")
                          + " from keys.toml")

    @Slot(str, str)
    def unbind(self, action, text):
        try:
            chord = K.parse_chord(text)
        except K.BindingError:
            return
        if K.PINNED.get(chord) == action:
            self._message = f"{text} always means {self.label(action)}."
            self.changed.emit()
            return
        if chord in self._bindings.get(action, []):
            self._bindings[action].remove(chord)
            self._save(f"Removed {text} from {self.label(action)}")

    @Slot(str)
    def resetAction(self, action):
        """Back to the defaults; a default key that another action took now
        stays with that action (no conflict is created)."""
        if not K.known_action(action):
            return
        keep = []
        for ch in K.default_chords(action):
            if not self._owners(action, ch):
                keep.append(ch)
        self._bindings[action] = keep
        self._save(f"{self.label(action)}: " + ("no key" if K.is_shader_action(action) else "defaults"))

    @Slot()
    def resetAll(self):
        self._bindings = {a: [K.parse_chord(k) for k in ks] for a, ks in K.DEFAULTS.items()}
        self._save("All keys back to the defaults")

    def conflicts(self):
        return K.conflicts(K.Keymap(self._bindings))

    def _save(self, msg):
        try:
            K.save_user(K.user_overrides(self._bindings), self.path)
            self._message = msg
            self._errors = []
            self._stale = []                 # the file now has only effective bindings
            ok = True
        except OSError as e:
            self._message = f"Could not write {self.path}: {e}"
            ok = False
        self.changed.emit()
        return ok
