"""Configurable key bindings for control mode.

In control mode the player forwards every key (PROTOCOL.md "Input in control
mode") and runs no bindings of its own except Esc, so the shell owns them all.
Bindings live in `$XDG_CONFIG_HOME/beamplay/keys.toml`:

    pause = ["Space"]
    seek_back = ["Left", "H"]

An action listed there replaces that action's defaults. A chord the file gives
to one action is taken away from whichever default action had it.

Two tables are consulted:
  * normal: everything except the tune knobs;
  * tune:   the tune knobs plus `tune_mode`, only while tune mode is on, and
            checked before the normal table (so A/S mean tune, not track cycling).
The same chord may appear in both tables; it may not appear twice in one.

Shader hotkeys: besides the fixed actions, `"shader:<ref>"` binds a key to
one shader (shaders.ShaderController.ref_of: "config", "custom/<rel>",
"base/<rel>", no .toml), written quoted in keys.toml:

    "shader:custom/anime/soft" = ["Ctrl+1"]

They have no default keys (unbound until bound) and live in the normal table.

Esc is pinned to `back`: `back` always has it, whatever keys.toml says,
and no other action can
take it; an entry that tries is reported in Keymap.errors and Esc is dropped
from it. Other keys can still be added to `back`.
"""

import json
import os
import tomllib
from dataclasses import dataclass, field
from pathlib import Path

DEFAULTS_FILE = Path(__file__).resolve().parent / "keys.default.toml"

# Tune codes: tune.go / native.c. Knob i has code 2i+1 (up) and 2i+2 (down);
# 19 = save, 20 = reset.
TUNE_KNOBS = ("beam_width", "beam_bloom", "h_softness", "grille_size",
              "grille_strength", "phosphor_decay", "black_lift", "white_nits",
              "flash_balance")
TUNE_SAVE, TUNE_RESET = 19, 20


def tune_code(action):
    """Tune action name -> tune code, or None."""
    if action == "tune_save":
        return TUNE_SAVE
    if action == "tune_reset":
        return TUNE_RESET
    for i, knob in enumerate(TUNE_KNOBS):
        if action == f"tune_{knob}_up":
            return 2 * i + 1
        if action == f"tune_{knob}_down":
            return 2 * i + 2
    return None


TUNE_ACTIONS = tuple([f"tune_{k}_{d}" for k in TUNE_KNOBS for d in ("up", "down")]
                     + ["tune_save", "tune_reset"])
# Present in both tables so T also leaves tune mode.
BOTH = ("tune_mode",)

_MODS = {"shift": "shift", "ctrl": "ctrl", "control": "ctrl", "alt": "alt",
         "meta": "meta", "super": "meta", "gui": "meta", "win": "meta", "cmd": "meta"}
_KEYS = {"return": "enter", "enter": "enter", "keypad enter": "enter",
         "escape": "esc", "esc": "esc", "pgup": "pageup", "page up": "pageup",
         "pageup": "pageup", "prior": "pageup", "pgdown": "pagedown",
         "page down": "pagedown", "pagedown": "pagedown", "next": "pagedown",
         "del": "delete", "delete": "delete", "backtab": "tab", " ": "space",
         "bracketleft": "[", "bracketright": "]", "backslash": "\\", "comma": ",", "period": ".",
         "application": "menu", "menu": "menu"}
# Keys that only come with Shift held: SDL3 and Qt name the shifted symbol
# ("{"), keys.toml says "Shift+[". Both mean the same chord.
_SHIFTED = {"{": "[", "}": "]", "braceleft": "[", "braceright": "]", "|": "\\"}


class BindingError(ValueError):
    pass


def canon_key(name):
    """Key name (SDL_GetKeyName, Qt QKeySequence text or keys.toml) -> canonical form."""
    s = str(name)
    if s == "+":
        return "+"
    s = s.lower().strip() or s.lower()
    return _KEYS.get(s, s)


def canon_mods(mods):
    out = set()
    for m in mods or ():
        m = _MODS.get(str(m).strip().lower())
        if m:
            out.add(m)
    return frozenset(out)


def canon_chord(mods, key):
    """(mods, key) in canonical form, with shifted symbols folded: Shift+{ = Shift+[."""
    m = canon_mods(mods)
    k = str(key)
    base = _SHIFTED.get(k) or _SHIFTED.get(k.lower())
    if base is not None:
        return m | {"shift"}, base
    return m, canon_key(k)


def parse_chord(text):
    """'Shift+Left' -> (frozenset({'shift'}), 'left'). '+' and 'Shift++' work."""
    t = str(text)
    if not t.strip():
        raise BindingError("empty key")
    parts = t.split("+")
    key = parts[-1]
    mods_part = parts[:-1]
    if key == "" and len(parts) >= 2:          # 'Shift++' or '+'
        key = "+"
        mods_part = parts[:-2]
    mods = []
    for m in mods_part:
        if m.strip().lower() not in _MODS:
            raise BindingError(f"unknown modifier {m!r} in {text!r}")
        mods.append(m)
    return canon_chord(mods, key)


def chord_text(chord):
    mods, key = chord
    order = [m for m in ("ctrl", "alt", "meta", "shift") if m in mods]
    k = key.upper() if len(key) == 1 else {"pageup": "PageUp", "pagedown": "PageDown"}.get(key, key.title())
    # Display casing must round-trip to the same key (ß -> SS and ς -> Σ
    # would change identity when these labels are saved in keys.toml).
    if canon_key(k) != key:
        k = key
    return "+".join([m.title() for m in order] + [k])


def load_defaults():
    with open(DEFAULTS_FILE, "rb") as f:
        return {k: list(v) if isinstance(v, list) else [v] for k, v in tomllib.load(f).items()}


DEFAULTS = load_defaults()
ACTIONS = tuple(DEFAULTS)

SHADER_PREFIX = "shader:"
_SHADER_KINDS = ("custom", "base")


def is_shader_action(action):
    """A "shader:<ref>" action: shader:config, shader:custom/<rel> or
    shader:base/<rel> (no "..", no leading "/", no .toml)."""
    a = str(action)
    if not a.startswith(SHADER_PREFIX):
        return False
    ref = a[len(SHADER_PREFIX):]
    if ref == "config":
        return True
    kind, _sep, rel = ref.partition("/")
    parts = rel.split("/")
    return (kind in _SHADER_KINDS and bool(rel) and all(parts) and ".." not in parts
            and not rel.endswith(".toml"))


def shader_ref(action):
    """"shader:base/sd480" -> "base/sd480" (None for any other action)."""
    return action[len(SHADER_PREFIX):] if is_shader_action(action) else None


def known_action(action):
    return action in DEFAULTS or is_shader_action(action)


def default_chords(action):
    """An action's default chords (a shader hotkey has none)."""
    return [parse_chord(k) for k in DEFAULTS.get(action, [])]

# Chords fixed to one action: never unbound from it, never given to another.
PINNED = {parse_chord("Esc"): "back"}


def pinned_keys(action):
    """Chords pinned to action, in keys.toml order."""
    return [ch for ch, a in PINNED.items() if a == action]


@dataclass
class Keymap:
    bindings: dict                      # action -> [chord]
    errors: list = field(default_factory=list)

    def __post_init__(self):
        self._normal, self._tune = {}, {}
        for action, chords in self.bindings.items():
            for ch in chords:
                if action in TUNE_ACTIONS or action in BOTH:
                    self._tune.setdefault(ch, action)
                if action not in TUNE_ACTIONS:
                    self._normal.setdefault(ch, action)

    def lookup(self, key, mods=(), tune_mode=False):
        """Forwarded key -> action name or None. Exact modifier match."""
        ch = canon_chord(mods, key)
        if tune_mode and ch in self._tune:
            return self._tune[ch]
        return self._normal.get(ch)

    def keys_for(self, action):
        return [chord_text(c) for c in self.bindings.get(action, [])]

    def key_text(self, action):
        """The first key of an action as menus show it ("" if unbound)."""
        ks = self.keys_for(action)
        return ks[0] if ks else ""

    def key_texts(self):
        return {a: self.key_text(a) for a in ACTIONS}


def _table_of(action):
    if action in BOTH:
        return ("normal", "tune")
    return ("tune",) if action in TUNE_ACTIONS else ("normal",)


def build(user=None):
    """Defaults overlaid with a user dict {action: [str]}; returns a Keymap.
    Problems (unknown actions, bad keys, duplicates) go to Keymap.errors and the
    offending entry is skipped, so a typo never leaves you without bindings."""
    errors = []
    parsed = {a: [parse_chord(k) for k in ks] for a, ks in DEFAULTS.items()}
    user = user or {}
    taken = {}                                           # (table, chord) -> user action
    overrides = {}
    for action, keys in user.items():
        if action in RETIRED:
            continue
        if not known_action(action):
            errors.append(f"unknown action {action!r}")
            continue
        if isinstance(keys, str):
            keys = [keys]
        if not isinstance(keys, list) or not all(isinstance(k, str) for k in keys):
            errors.append(f"{action}: expected a list of key names")
            continue
        chords = []
        for k in keys:
            try:
                ch = parse_chord(k)
            except BindingError as e:
                errors.append(f"{action}: {e}")
                continue
            if PINNED.get(ch, action) != action:
                errors.append(f"{action}: {k} always means {PINNED[ch]}; ignored")
                continue
            if ch in PINNED:
                continue                      # added back below
            clash = [taken[(t, ch)] for t in _table_of(action) if (t, ch) in taken]
            if clash:
                errors.append(f"{action}: {k} is already bound to {clash[0]}; ignored")
                continue
            for t in _table_of(action):
                taken[(t, ch)] = action
            chords.append(ch)
        if chords or not keys:             # [] deliberately unbinds; rejected keys don't
            overrides[action] = chords
    parsed.update(overrides)
    # Defaults lose chords that user bindings took in the same table.
    for action in list(parsed):
        if action in overrides:
            continue
        keep = []
        for ch in parsed[action]:
            if any((t, ch) in taken for t in _table_of(action)):
                continue
            keep.append(ch)
        parsed[action] = keep
    for ch, action in PINNED.items():
        parsed[action] = [ch] + [c for c in parsed[action] if c != ch]
    return Keymap(parsed, errors)


def config_path():
    v = os.environ.get("XDG_CONFIG_HOME", "")
    base = Path(v) if v and os.path.isabs(v) else Path.home() / ".config"
    return base / "beamplay" / "keys.toml"


def load(path=None):
    """Read keys.toml (missing = defaults). Returns a Keymap; parse errors are in .errors."""
    path = Path(path) if path else config_path()
    try:
        with open(path, "rb") as f:
            user = tomllib.load(f)
    except FileNotFoundError:
        return build()
    except (OSError, tomllib.TOMLDecodeError) as e:
        km = build()
        km.errors.insert(0, f"{path}: {e}")
        return km
    return build(user)


def table_of(action):
    """The keymap tables an action's chords live in ("normal", "tune")."""
    return _table_of(action)


def user_overrides(bindings):
    """{action: [chord]} (effective, conflict-free) -> the smallest keys.toml
    dict that build() turns back into exactly these bindings: every action
    whose chords differ from its defaults."""
    defaults = {a: [parse_chord(k) for k in ks] for a, ks in DEFAULTS.items()}
    out = {}
    for action in ACTIONS:
        chords = bindings.get(action, [])
        if chords != defaults[action]:
            out[action] = [chord_text(c) for c in chords]
    for action in sorted(a for a in bindings if is_shader_action(a)):
        if bindings[action]:
            out[action] = [chord_text(c) for c in bindings[action]]
    return out


def _toml_string(value):
    """Quote a Unicode scalar string for TOML keys or values."""
    # TOML forbids JSON's surrogate-pair escapes for supplementary Unicode.
    # Keep those scalars literal, but escape DEL (also forbidden literally).
    return json.dumps(value, ensure_ascii=False).replace("\x7f", "\\u007f")


def _toml_key(action):
    """A bare TOML key, or a quoted one ("shader:base/sd480")."""
    if action and all(ch.isalnum() or ch in "_-" for ch in action) and action.isascii():
        return action
    return _toml_string(action)


def save_user(user, path=None):
    """Write keys.toml atomically ({action: [key text]}); returns the path."""
    path = Path(path) if path else config_path()
    path.parent.mkdir(parents=True, exist_ok=True)
    lines = ["# beamplay key bindings (written by the Hotkeys settings page).",
             "# An action listed here replaces its defaults; see keys.default.toml.", ""]
    order = list(ACTIONS) + sorted(a for a in user if a not in DEFAULTS)
    for action in order:
        if action in user:
            keys = ", ".join(_toml_string(k) for k in user[action])
            lines.append(f"{_toml_key(action)} = [{keys}]")
    tmp = path.with_name(path.name + ".tmp")
    with open(tmp, "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")
    os.replace(tmp, path)
    return path


# Short names for the settings page.
LABELS = {
    "pause": "Play / pause", "seek_back": "Seek back 10 s", "seek_forward": "Seek forward 10 s",
    "seek_back_big": "Seek back 60 s", "seek_forward_big": "Seek forward 60 s",
    "volume_up": "Volume up", "volume_down": "Volume down", "mute": "Mute",
    "audio_offset_down": "Audio offset −10 ms", "audio_offset_up": "Audio offset +10 ms",
    "audio_offset_down_big": "Audio offset −100 ms", "audio_offset_up_big": "Audio offset +100 ms",
    "audio_offset_reset": "Reset audio offset",   # to the device's own (drops the folder's correction)
    "audio_track_next": "Next audio track", "sub_track_next": "Next subtitle track (incl. off)",
    "beam": "Beam on/off", "show_bar": "Show the bar",
    "screenshot": "Save source screenshot", "skip_opening": "Skip opening",
    "chapter_prev": "Previous chapter", "chapter_next": "Next chapter",
    "next_item": "Next item (at the end of a file)", "back": "Back to the library (the player quits at the spot)",
    "details": "Timing and file details",
    "tune_mode": "Tune mode on/off", "tune_save": "Tune: save preset", "tune_reset": "Tune: reset",
    "playlist_next": "Next playlist item", "playlist_prev": "Previous playlist item (after 3 s: the start)",
    "context_menu": "Context menu", "show_library": "Show the library window",
    "open_file": "Open file…", "open_files": "Open files…", "open_folder": "Open folder…",
    "add_to_playlist": "Add to playlist…",
    "settings": "Settings", "quit": "Quit",
    "shader_next": "Next shader", "shader_prev": "Previous shader",   # custom, then suggested (_SECTIONS)
    "shader_default": "Back to the default shader",
}
for _n in range(1, 10):
    LABELS[f"shader_{_n}"] = f"Suggested shader {_n}"

# Actions the library window runs itself (its File menu); from fullscreen they
# go through the overlay, which hands over to the library window first.
WINDOW_ACTIONS = ("open_file", "open_files", "open_folder", "add_to_playlist",
                  "settings", "quit")
# Actions that existed once; a keys.toml that still binds them is fine (the
# Hotkeys page offers to remove the entries). `playlist` (P) went with the
# fullscreen playlist.
RETIRED = frozenset({"add_library_folder", "playlist"})
for _i, _k in enumerate(TUNE_KNOBS):
    _name = ("beam width", "bloom", "horizontal softness", "grille size", "grille strength",
             "phosphor decay", "black lift", "white nits", "flash balance")[_i]
    LABELS[f"tune_{_k}_up"] = f"Tune: {_name} up"
    LABELS[f"tune_{_k}_down"] = f"Tune: {_name} down"


def conflicts(km):
    """Chords bound to more than one action within one table (should be empty)."""
    seen, out = {}, []
    for action, chords in km.bindings.items():
        for ch in chords:
            for t in _table_of(action):
                other = seen.setdefault((t, ch), action)
                if other != action:
                    out.append((t, chord_text(ch), other, action))
    return out
