"""Shaders: the picture looks as the UI offers them (PROTOCOL.md section 4).

A shader is a preset .toml applied over the user's config.toml with
`play --look PATH` / the `look` command; the player keeps the user keys
(output, audio, display) from config.toml. Base shaders live in
`beamplay/presets/` and are never written; custom ones in
`$XDG_CONFIG_HOME/beamplay/shaders/` (custom_shaders.py). "My config" ("")
means no `--look`: config.toml's own look (live: `look` with config.toml).

  * Catalog: Custom (the user's, by name; the top of the shaders dir inline,
    each subfolder as its own group) first, then `presets/suggested.toml`
    (format: presets/SUGGESTED.md; `$XDG_CONFIG_HOME/beamplay/suggested.toml`
    replaces it while it exists, a temporary test set), ranked best first. Every
    suggestion is in every Shaders menu with its `why`: the first SUGGESTED_KEYS
    inline with their 1-9 keys, the rest under "More suggested" (the fullscreen
    menu can't scroll and is full at 1080 lines). "All" is every base preset
    grouped by folder (look/, beam/, grille/, surprise/, then the top level),
    each with its `# why:` line (custom_shaders.read_why) as a description.
  * Choice: remembered per folder (db table `folder_shader`, the folder is the
    "series" as in track_memory; "" = My config) and globally (the Settings →
    Picture shader, ConfigController). A fresh user (no config.toml, nothing
    chosen) gets the first suggestion (ConfigController.active_preset). `play`
    gets `--look <chosen>` (nothing for My config).
  * A tuned look saved on the way out of a player but not named yet
    (saver.py, `pending`) is what the next start in its folder uses.
  * Live switch: `look` {path} (PROTOCOL.md). ok → the new look; ok=false
    "needs restart: k1, k2" → the item shows "(restart)", and only choosing it
    again (an explicit click / digit key) restarts the player at the current
    position with `--look`, after the toast "this shader changes k1, k2; the
    screen will blink". Nothing restarts the player by itself.

Which picks are remembered where:
  * a Shaders menu (fullscreen, library View menu, Settings): the folder and
    the global default;
  * a key (`,` `.` cycle Custom then every Suggested, 1-9 jump to suggested
    #1-9, a "Shader: <name>" hotkey jumps to that shader): the folder only;
  * `0` (shader_default): back to the folder's remembered shader if another
    one is showing, else to the global default (forgetting the folder's);
  * a `load` of a file whose folder remembers another shader tries `look`
    with it (not remembered again; on "needs restart" only a toast).

Hotkeys for one shader (Settings → Hotkeys, keymap.SHADER_PREFIX) name it by
ref_of(): "config", "custom/<path in the shaders dir>" or "base/<path in
presets/>", without .toml. A rename only rewrites `# name:` (the file stays),
so a renamed shader keeps its keys; a deleted or moved one shows "(not found)"
on the Hotkeys page and its key only toasts.

Every db access here runs on the GUI thread.
"""

import os
import re
import sys
import time
import tomllib
from pathlib import Path

from PySide6.QtCore import QObject, QTimer, Property, Signal, Slot

from . import custom_shaders as C
from . import paths as P
from .natsort import path_key

SUGGESTED_FILE = "suggested.toml"
SUGGESTED_KEYS = 9               # suggested #1-9: number keys, inline in the menus
MORE_GROUP = "more"              # menu group: suggested #10 on
CUSTOM_GROUP = "custom/"         # menu groups: "custom/<subfolder>"
RESTART_DELAY_MS = 1500          # the toast shows this long before the restart
GROUP_ORDER = ("look", "beam", "grille", "surprise")
TOP_GROUP = "top"
_RESTART = re.compile(r"^\s*needs restart:\s*(.*)$", re.I)


def presets_root(root=None) -> Path:
    return Path(root) if root else P.MODULE_DIR / "presets"


def find_presets(root=None):
    """[{name, path}] for presets/**.toml (not suggested.toml), natural order;
    name = path relative to the root, without .toml."""
    root = presets_root(root)
    out = []
    if root.is_dir():
        for p in root.rglob("*.toml"):
            if p.parent == root and p.name == SUGGESTED_FILE:
                continue
            rel = p.relative_to(root).with_suffix("")
            out.append({"name": str(rel), "path": str(p)})
    out.sort(key=lambda e: path_key(e["name"]))
    return out


def suggested_override():
    """$XDG_CONFIG_HOME/beamplay/suggested.toml: a temporary test set that, while
    it exists, replaces presets/suggested.toml for the Suggested list and the
    1-9 keys (paths absolute or relative to it). Delete it to go back."""
    return P.config_dir() / SUGGESTED_FILE


def load_suggested(root=None, override=True):
    """[{path (absolute), rel, title, why}] from suggested.toml, best first
    (suggested_override() instead when it exists and override is set).
    Entries whose preset file is missing are skipped; a broken file gives []."""
    root = presets_root(root)
    f = root / SUGGESTED_FILE
    base = root
    if override and suggested_override().is_file():
        f = suggested_override()
        base = f.parent
    try:
        with open(f, "rb") as fh:
            data = tomllib.load(fh)
    except FileNotFoundError:
        return []
    except (OSError, tomllib.TOMLDecodeError) as e:
        print(f"beamplay-ui: {f}: {e}", file=sys.stderr)
        return []
    entries = data.get("suggested", [])
    if not isinstance(entries, list):
        print(f"beamplay-ui: {f}: suggested must be a list", file=sys.stderr)
        return []
    out, seen = [], set()
    for e in entries:
        if not isinstance(e, dict) or not isinstance(e.get("path"), str):
            continue
        p = (base / os.path.expanduser(e["path"])).resolve()
        if not p.is_file() or str(p) in seen:
            continue
        seen.add(str(p))
        rel = str(p.relative_to(root.resolve()).with_suffix("")) if p.is_relative_to(root.resolve()) else p.stem
        out.append({"path": str(p), "rel": rel,
                    "title": str(e.get("title") or rel), "why": str(e.get("why") or "")})
    return out


def group_presets(presets):
    """find_presets() -> [{id, label, items: [{path, title, name, why}]}]: look/,
    beam/, grille/, surprise/, other folders, then the top level; why is the
    file's `# why:` line ("" if none)."""
    groups = {}
    for e in presets:
        parts = e["name"].split("/")
        g = parts[0] if len(parts) > 1 else TOP_GROUP
        groups.setdefault(g, []).append({"path": e["path"], "name": e["name"],
                                         "why": C.read_why(e["path"]),
                                         "title": e["name"].split("/")[-1]
                                         if g != TOP_GROUP else e["name"]})
    order = [g for g in GROUP_ORDER if g in groups]
    order += sorted(g for g in groups if g not in GROUP_ORDER and g != TOP_GROUP)
    if TOP_GROUP in groups:
        order.append(TOP_GROUP)
    return [{"id": g, "label": "top level" if g == TOP_GROUP else g + "/", "items": groups[g]}
            for g in order]


def default_preset(root=None, config_file=None):
    """What someone who never chose a look starts with: the first suggestion,
    unless config.toml describes a look itself, then "" (config.toml). Settings
    creates that file for a monitor or a volume; that alone must not change
    the picture."""
    cfg = Path(config_file) if config_file else P.user_config_path()
    from .config_client import describes_look
    if describes_look(cfg):
        return ""
    sug = load_suggested(root)
    return sug[0]["path"] if sug else ""


_SCHEMA = """
CREATE TABLE IF NOT EXISTS folder_shader (
    folder TEXT PRIMARY KEY,
    path TEXT NOT NULL,
    updated REAL
);
"""


class FolderShaders:
    """sqlite rows on the library's connection (GUI thread only)."""

    def __init__(self, library):
        self.conn = library.conn
        self.conn.executescript(_SCHEMA)
        self.conn.commit()

    def get(self, folder):
        r = self.conn.execute("SELECT path FROM folder_shader WHERE folder=?", (folder,)).fetchone()
        return r[0] if r else None

    def set(self, folder, path):
        with self.conn:
            self.conn.execute("INSERT INTO folder_shader(folder, path, updated) VALUES (?,?,?) "
                              "ON CONFLICT(folder) DO UPDATE SET path=excluded.path, updated=excluded.updated",
                              (folder, path, time.time()))

    def forget(self, folder):
        with self.conn:
            self.conn.execute("DELETE FROM folder_shader WHERE folder=?", (folder,))

    def folders(self):
        return [r[0] for r in self.conn.execute("SELECT folder FROM folder_shader ORDER BY folder")]

    def forget_path(self, path):
        """A deleted shader: every folder that remembered it forgets it."""
        with self.conn:
            self.conn.execute("DELETE FROM folder_shader WHERE path=?", (path,))


def _folder(path):
    return os.path.dirname(os.path.abspath(path)) if path else ""


class ShaderController(QObject):
    """The Shaders menus' model and the live switch (`look`), shared by the
    fullscreen menu (overlay_menu.py), the library View menu and Settings → Picture."""
    changed = Signal()
    toast = Signal(str)            # short text for the bar (overlay) / notice
    applied = Signal(str, bool, str)   # reapply(): path, ok, "" | the restart keys | an error

    def __init__(self, backend, config, presets_root_=None, parent=None,
                 restart_delay_ms=RESTART_DELAY_MS, custom_root=None):
        super().__init__(parent)
        self.backend = backend
        self.session = backend.session
        self.config = config
        self.root = presets_root(presets_root_)
        self.custom_root = custom_root          # None = $XDG_CONFIG_HOME/beamplay/shaders
        self.custom = []
        self._custom_titles = {}
        self._custom_whys = {}
        # A tuned look saved on the way out but not named yet (saver.py):
        # (folder, path); starting a file in that folder uses it.
        self.pending = None
        self.suggested = load_suggested(self.root)     # all of them, best first
        self.groups = group_presets(find_presets(self.root))
        self._titles = {e["path"]: e["title"] for g in self.groups for e in g["items"]}
        self._titles.update({e["path"]: e["title"] for e in self.suggested})
        self._base_whys = {e["path"]: e["why"] for g in self.groups for e in g["items"] if e["why"]}
        self.memory = FolderShaders(backend.db)
        self._restart = {}          # path -> "k1, k2" ("" = this player has no `look`)
        self._live = None           # the look the player switched to (ok reply)
        self._launched = ""         # --look of the running player ("" = My config)
        self._cycle = None          # last cycle position (a refused step keeps walking from it)
        self._cycle_active = None   # the active shader when that step was taken
        self._pending_restart = None
        self._restart_timer = QTimer(self, singleShot=True, interval=restart_delay_ms)
        self._restart_timer.timeout.connect(self._do_restart)
        s = self.session
        s.connectedChanged.connect(self._on_connected)
        s.statusChanged.connect(self._on_status)
        if hasattr(s, "loaded"):
            s.loaded.connect(self._on_loaded)
        self._last_look = None
        self.refresh_custom(emit=False)

    # ---- custom shaders ----
    def refresh_custom(self, emit=True):
        """Re-read the custom shaders dir (after a save, rename or delete)."""
        cur = C.list_custom(self.custom_root)
        if cur != self.custom:
            self._cycle = None             # positions changed in the combined cycle
            self.custom = cur
            self._custom_titles = {e["path"]: e["title"] for e in cur}
            self._custom_whys = {e["path"]: e.get("why") or "" for e in cur}
            if emit:
                self.changed.emit()
                self.config.presetChanged.emit()    # Settings → Picture lists them too
        return self.custom

    def is_custom(self, path):
        return C.is_custom(path, self.custom_root)

    def user_config(self):
        return str(self.config.user_config_path())

    def _norm(self, path):
        """config.toml as a look path means My config ("")."""
        return "" if path and path == self.user_config() else (path or "")

    def cycle_list(self):
        """`,` / `.`: Custom (top level, then each subfolder, as the menus show
        them), then every Suggested one (#10 on too: the cycle walks what the
        menus list above My config); a shader in both lists comes once."""
        out = []
        for p in [e["path"] for e in self.custom] + [e["path"] for e in self.suggested]:
            if p not in out:
                out.append(p)
        return out

    # ---- names ----
    def number_of(self, path):
        """Its 1-9 key in the suggested list, or 0 (#10 on have no number)."""
        for i, e in enumerate(self.suggested[:SUGGESTED_KEYS]):
            if e["path"] == path:
                return i + 1
        return 0

    def title_of(self, path):
        if not path:
            return "My config (config.toml)"
        if self.pending and path == self.pending[1]:
            return "Unsaved tuned shader"
        return self._custom_titles.get(path) or self._titles.get(path) or Path(path).stem

    def label_of(self, path):
        """"3 · Comfort SD" for a suggested one, "config.toml", else the title."""
        n = self.number_of(path)
        if not path:
            return "My config"
        return f"{n} · {self.title_of(path)}" if n else self.title_of(path)

    def why_of(self, path):
        """The suggested list's why, else the file's `# why:` line."""
        why = next((e["why"] for e in self.suggested if e["path"] == path and e["why"]), "")
        return why or self._custom_whys.get(path) or self._base_whys.get(path) or ""

    # ---- hotkeys for one shader (keymap.SHADER_PREFIX + ref) ----
    def _custom_dir(self):
        return C.shaders_dir(self.custom_root)

    def ref_of(self, path):
        """The stable name a hotkey uses for a shader: "config" (My config),
        "custom/<rel>" or "base/<rel>" (no .toml), None for anything else."""
        if not path:
            return "config"
        p = Path(path)
        if p.suffix != ".toml":
            return None
        for kind, root in (("custom", self._custom_dir()), ("base", self.root)):
            try:
                rel = p.resolve().relative_to(Path(root).resolve())
            except (OSError, ValueError):
                continue
            return f"{kind}/{rel.with_suffix('').as_posix()}"
        return None

    def path_of_ref(self, ref):
        """ref_of() backwards: the shader's path ("" = My config), None if gone."""
        ref = str(ref or "")
        if ref == "config":
            return ""
        kind, _sep, rel = ref.partition("/")
        root = {"custom": self._custom_dir(), "base": self.root}.get(kind)
        if root is None or not rel or rel.startswith("/") or ".." in rel.split("/"):
            return None
        want = Path(root) / (rel + ".toml")
        if not want.is_file():
            return None
        for e in list(self.custom) + [i for g in self.groups for i in g["items"]] + self.suggested:
            if e["path"] == str(want) or os.path.realpath(e["path"]) == os.path.realpath(want):
                return e["path"]            # the catalog's spelling, so the check mark matches
        return str(want)

    def hotkey_label(self, ref):
        """"Comfort SD", "anime/ My look", "look/mask-dot", "My config" for a
        ref; "<ref> (not found)" when its file is gone."""
        p = self.path_of_ref(ref)
        if p is None:
            return f"{ref} (not found)"
        if not p:
            return "My config"
        folder = next((e.get("folder") or "" for e in self.custom if e["path"] == p), None)
        if folder is not None:
            return f"{folder}/ {self.title_of(p)}" if folder else self.title_of(p)
        if any(e["path"] == p for e in self.suggested):
            return self.title_of(p)
        name = next((i["name"] for g in self.groups for i in g["items"] if i["path"] == p), None)
        return name or self.title_of(p)

    def hotkey_choices(self):
        """[{ref, label}] for Settings → Hotkeys' shader picker, each shader
        once: My config, Custom (✎), Suggested (★), then the other base presets."""
        out, seen = [{"ref": "config", "label": "My config (config.toml)"}], {"config"}

        def add(path, label):
            ref = self.ref_of(path)
            if ref and ref not in seen:
                seen.add(ref)
                out.append({"ref": ref, "label": label})
        for e in self.custom:
            add(e["path"], "✎ " + (f"{e['folder']}/ {e['title']}" if e.get("folder") else e["title"]))
        for e in self.suggested:
            add(e["path"], "★ " + e["title"])
        for g in self.groups:
            for i in g["items"]:
                add(i["path"], i["name"])
        return out

    @Slot(str, result=bool)
    def pick_ref(self, ref):
        """A "Shader: <name>" hotkey: that shader, like a 1-9 key (remembered
        for the folder only); a toast if its file is gone."""
        self.refresh_custom()              # edits made outside the UI count too
        p = self.path_of_ref(ref)
        if p is None:
            self.toast.emit(f"Shader not found: {ref}")
            return False
        self._cycle = None                  # `,` / `.` walk on from this one
        return self.select(p, "key")

    # ---- what is chosen / active ----
    def _current_file(self):
        s = self.session
        if s.running and s.path:
            return s.path
        return self.backend.playlist.current_path() or ""

    def chosen_for(self, file):
        """The shader a file starts with: its folder's, else the global default
        (a fresh user's is the first suggestion), "" = config.toml."""
        if file:
            f = _folder(file)
            if self.pending and self.pending[0] == f and os.path.isfile(self.pending[1]):
                return self.pending[1]
            p = self.memory.get(f)
            if p == "":
                return ""                   # this folder uses My config
            if p and os.path.isfile(p):
                return p
        p = self.config.active_preset()
        return p if not p or os.path.isfile(p) else ""

    def start_look(self, file):
        """The --look for starting file (None = My config, no flag);
        remembered as what the running player was launched with."""
        p = self.chosen_for(file)
        p = p if p and os.path.isfile(p) else ""
        self._launched = p
        self._live = None
        self._restart = {}
        self.changed.emit()
        return p or None

    def active_path(self):
        s = self.session
        if s.connected:
            look = s.status.look
            if isinstance(look, str) and look:
                return self._norm(look)
            if self._live is not None:
                return self._live
            return self._launched
        return self.chosen_for(self._current_file())

    def remember(self, path, global_=True):
        f = _folder(self._current_file())
        if f:
            self.memory.set(f, path)
        if global_:
            self.config.set_preset_path(path)
        self.changed.emit()

    # ---- choosing ----
    @Slot(str)
    def choose(self, path):
        """A Shaders menu item (any of the three menus)."""
        self.select(path, "menu")

    def select(self, path, source="menu"):
        """source: menu | key (1-9) | cycle (, .) | default (0) | auto (a load).
        path "" = My config: live through `look` with config.toml itself."""
        if path is None:
            return False
        s = self.session
        keep = source in ("menu", "key", "cycle")     # remembered (see the docstring)
        if not s.connected:
            if keep:
                self.remember(path, global_=source == "menu")
            if source != "menu":
                self.toast.emit(self.label_of(path))
            return True
        if path in self._restart:
            if source in ("menu", "key", "default"):
                self._ask_restart(path, source)
            else:
                self.toast.emit(self._restart_hint(path))
            return False
        if path == self.active_path():
            if keep:
                self.remember(path, global_=source == "menu")
            if source != "auto":
                self.toast.emit(self.label_of(path))
            return True

        def done(ok, err, _msg):
            self._look_reply(path, source, ok, err)
        target = path or self.user_config()
        if not path and not os.path.isfile(target):
            self._restart[path] = ""        # no config.toml to `look` at: restart only
            self.changed.emit()
            self.toast.emit(self._restart_hint(path))
            return False
        return s.client.look(callback=done, path=target) is not None

    def _restart_hint(self, path):
        keys = self._restart.get(path, "")
        why = f" ({keys})" if keys else " (this player can't switch live)"
        return f"{self.label_of(path)} needs a restart{why}; choose it again to switch"

    # ---- the shader editor: show an edited file ----
    @Slot(str, result=bool)
    def reapply(self, path):
        """The shader editor saved the active shader's file (path "" = config.toml):
        `look` it again, even though it is the active one. Not remembered
        anywhere. The player resets tuning on every look switch (look.go), so
        the editor warns first. On "needs restart" the path is marked like a
        menu pick, and only restartWith() restarts the player."""
        s = self.session
        if path is None or not s.connected:
            return False
        self._restart.pop(path, None)       # the file changed: ask the player again
        target = path or self.user_config()
        if not os.path.isfile(target):
            return False

        def done(ok, err, _msg):
            self._look_reply(path, "edit", ok, err)
        return s.client.look(callback=done, path=target) is not None

    @Slot(str, result=bool)
    def restartWith(self, path):
        """The editor's "Restart the player" after a needs-restart reply: the
        same toast and delay as choosing a (restart) shader again."""
        if path not in self._restart or not self.session.connected:
            return False
        self._ask_restart(path, "edit")
        return True

    def _look_reply(self, path, source, ok, err):
        if source == "edit":
            self._edit_reply(path, ok, err)
            return
        if ok:
            self._live = path
            if source not in ("cycle", "key"):
                self._cycle = None          # walk from the new active one next time
            if source in ("menu", "key", "cycle"):
                self.remember(path, global_=source == "menu")
            self.changed.emit()
            self.toast.emit(self.label_of(path))
            return
        err = str(err or "")
        m = _RESTART.match(err)
        if m:
            keys = m.group(1).strip()
        elif err.lower() in ("unsupported",) or err.lower().startswith("unknown"):
            keys = ""                       # an old player: no `look` at all
        else:
            self.toast.emit(f"Shader: {err or 'refused'}")
            return
        self._restart[path] = keys
        self.changed.emit()
        if source == "auto":
            self.toast.emit(f"This folder's shader {self.label_of(path)} needs a restart; "
                            "choose it in Shaders to switch")
        else:
            self.toast.emit(self._restart_hint(path))

    def _edit_reply(self, path, ok, err):
        if ok:
            self._live = path
            self.changed.emit()
            self.toast.emit(f"{self.label_of(path)}: edits applied")
            self.applied.emit(path, True, "")
            return
        err = str(err or "")
        m = _RESTART.match(err)
        if m or err.lower() == "unsupported" or err.lower().startswith("unknown"):
            keys = m.group(1).strip() if m else ""
            self._restart[path] = keys
            self.changed.emit()
            self.applied.emit(path, False, f"needs restart: {keys}" if keys else "needs restart")
            return
        self.toast.emit(f"Shader: {err or 'refused'}")
        self.applied.emit(path, False, err or "refused")

    def _ask_restart(self, path, source):
        keys = self._restart.get(path, "")
        self.toast.emit(f"this shader changes {keys}; the screen will blink" if keys
                        else "this player can't switch shaders live; the screen will blink")
        if source in ("menu", "key"):
            self.remember(path, global_=source == "menu")
        self._pending_restart = path
        self._restart_timer.start()

    def _do_restart(self):
        path, self._pending_restart = self._pending_restart, None
        if path is None or not self.session.connected:
            return
        self.backend.restart_here()

    @Slot(int)
    def cycle(self, direction):
        """`,` / `.`: previous / next shader of Custom + Suggested, wrapping around."""
        lst = self.cycle_list()
        if not lst:
            self.toast.emit("No suggested shaders")
            return
        act = self.active_path()
        if self._cycle is not None and act == self._cycle_active:
            cur = self._cycle               # the last step was refused: keep walking from it
        else:
            cur = lst.index(act) if act in lst else -1
        if cur < 0:
            i = 0 if direction > 0 else len(lst) - 1
        else:
            i = (cur + (1 if direction > 0 else -1)) % len(lst)
        self._cycle, self._cycle_active = i, act
        self.select(lst[i], "cycle")

    @Slot(int)
    def pick_number(self, n):
        """1-9: suggested #n."""
        if 1 <= n <= min(SUGGESTED_KEYS, len(self.suggested)):
            path = self.suggested[n - 1]["path"]
            self._cycle, self._cycle_active = self.cycle_list().index(path), self.active_path()
            self.select(path, "key")
        else:
            self.toast.emit(f"No suggested shader {n}")

    @Slot()
    def back_to_default(self):
        """0: the folder's remembered shader if another one shows, else the
        global default (and the folder forgets its own)."""
        f = _folder(self._current_file())
        mine = self.memory.get(f) if f else None
        act = self.active_path()
        glob = self.config.active_preset()
        if mine and mine != act and os.path.isfile(mine):
            target = mine
        else:
            if f and mine:
                self.memory.forget(f)
            target = glob
        if target == act:
            self.toast.emit("Default: " + self.label_of(target))
            return
        self.select(target, "default")

    # ---- session edges ----
    def _on_connected(self):
        self.refresh_custom()
        if not self.session.connected:
            self._live = None
            self._restart = {}
            self._restart_timer.stop()
            self._pending_restart = None
            self._last_look = None
            self.changed.emit()

    def _on_status(self):
        st = self.session.status
        look = st.look
        if look != self._last_look:
            self._last_look = look
            self.changed.emit()

    def _on_loaded(self, msg):
        f = str((msg or {}).get("file") or self.session.path or "")
        target = self.chosen_for(f)
        if (not target or os.path.isfile(target)) and target != self.active_path():
            self.select(target, "auto")

    # ---- menu groups (the fullscreen menu's "shaders:<id>" submenus) ----
    def custom_folders(self):
        """[{id: "custom/<folder>", label: "<folder>/", items}] for the custom
        shaders in subfolders, in list order (top-level ones are inline)."""
        out = {}
        for e in self.custom:
            f = e.get("folder") or ""
            if f:
                out.setdefault(f, []).append(e)
        return [{"id": CUSTOM_GROUP + f, "label": f + "/", "items": items} for f, items in out.items()]

    def more_suggested(self):
        return self.suggested[SUGGESTED_KEYS:]

    def menu_group(self, gid):
        """A submenu's {label, items: [{path, title, why}]}: a base folder,
        "custom/<folder>" or "more" (suggested #10 on); None if unknown."""
        if gid == MORE_GROUP:
            items = self.more_suggested()
            return {"label": "More suggested", "items": items} if items else None
        if gid.startswith(CUSTOM_GROUP):
            return next(({"label": g["label"], "items": g["items"]} for g in self.custom_folders()
                         if g["id"] == gid), None)
        return next((g for g in self.groups if g["id"] == gid), None)

    # ---- QML ----
    def _row(self, e, act, **kw):
        d = {"path": e["path"], "title": e["title"], "why": self.why_of(e["path"]),
             "checked": e["path"] == act, "restart": e["path"] in self._restart}
        d.update(kw)
        return d

    def _suggested_rows(self):
        act = self.active_path()
        return [self._row(e, act, number=i + 1, label=f"{i + 1} · {e['title']}")
                for i, e in enumerate(self.suggested[:SUGGESTED_KEYS])]

    def _more_rows(self):
        act = self.active_path()
        return [self._row(e, act, number=0, label=e["title"]) for e in self.more_suggested()]

    def _group_rows(self):
        act = self.active_path()
        return [{"id": g["id"], "label": g["label"],
                 "items": [self._row(e, act) for e in g["items"]]}
                for g in self.groups]

    def _custom_rows(self):
        act = self.active_path()
        return [self._row(e, act, folder=e.get("folder") or "",
                          label=f"{e['folder']}/ {e['title']}" if e.get("folder") else e["title"])
                for e in self.custom]

    def _custom_folder_rows(self):
        act = self.active_path()
        return [{"id": g["id"], "label": g["label"],
                 "items": [self._row(e, act, label=e["title"]) for e in g["items"]]}
                for g in self.custom_folders()]

    customItems = Property("QVariantList", _custom_rows, notify=changed)
    customTopItems = Property("QVariantList", lambda self: [r for r in self._custom_rows() if not r["folder"]],
                              notify=changed)
    customFolderItems = Property("QVariantList", _custom_folder_rows, notify=changed)
    moreSuggestedItems = Property("QVariantList", _more_rows, notify=changed)
    myConfigChecked = Property(bool, lambda self: self.active_path() == "", notify=changed)
    myConfigRestart = Property(bool, lambda self: "" in self._restart, notify=changed)
    suggestedItems = Property("QVariantList", _suggested_rows, notify=changed)
    groupItems = Property("QVariantList", _group_rows, notify=changed)
    activePath = Property(str, active_path, notify=changed)
    activeLabel = Property(str, lambda self: self.label_of(self.active_path()), notify=changed)
    activeWhy = Property(str, lambda self: self.why_of(self.active_path()), notify=changed)

    @Slot(str, result=bool)
    def needsRestart(self, path):
        return path in self._restart

    # ---- custom shaders: rename / delete (View ▸ Shaders, Settings → Picture) ----
    @Slot(str, str, result=bool)
    def renameCustom(self, path, name):
        if not self.is_custom(path) or not str(name).strip():
            return False
        try:
            C.rename(path, name)
        except OSError as e:
            self.toast.emit(f"Shader not renamed: {e}")
            return False
        self.refresh_custom()
        return True

    @Slot(str, result=bool)
    def deleteCustom(self, path):
        """Delete a custom shader (QML asks first). Folders that used it and the
        global default fall back to the default."""
        if not self.is_custom(path):
            return False
        try:
            C.delete(path, self.custom_root)
        except OSError as e:
            self.toast.emit(f"Shader not deleted: {e}")
            return False
        self.memory.forget_path(path)
        if self.config.chosen_preset() == path:
            self.config.clear_preset()
        self.refresh_custom()
        self.changed.emit()
        return True
