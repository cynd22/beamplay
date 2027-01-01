"""Fullscreen overlay: layer-shell windows over the player, and input handling.

Three layer-shell surfaces (qml/overlay/Overlay.qml), each unmapped (hide()) when
not needed so they cost the compositor nothing while you watch: the bar
(bottom edge, centred, half wide), the tune panel and the right-click menu.

Pausing only pauses: the bar shows (and stays while paused) and nothing else
appears. There is no pause panel and no fullscreen playlist or folder list:
the library window has those; next/previous item and auto-advance still use
the playlist.

The tune panel is open only while tune mode is on (T). It sits on the right
edge: anchored right + top + bottom, 28% of the output wide (TuneWindow.qml), with
layer-shell margins set by the controller (_place_tune: a gap from the edges
and the floating bar at the bottom, since QML can't build a QMargins). It
fades in and out (opacity only, FADE_MS), then unmaps.

Shaders (shaders.ShaderController, optional): the menu's "Shaders" submenu
(the cycle/default keys, Suggested with the why as a second line and keys
1-9, then All as one row per preset folder, which drills into that folder in
the same column: "shaders:<group>", Left or "‹" goes back), the shader_*
actions (`,` `.` 1-9 0) and the bar's "3 · Comfort SD" readout. A shader item
keeps the menu open so its check mark or "(restart)" shows; choosing a
"(restart)" item again closes it and the controller restarts the player.

Keyboard focus never leaves the player. Every surface has keyboard
interactivity None, always, and nothing in the overlay calls requestActivate()
or raises a window while the player is fullscreen: a layer surface that takes
the keyboard moves focus off the fullscreen player, and KWin then stops keeping
it above Plasma's panels (taking focus can expose desktop panels while paused).
Mouse input reaches the surfaces without focus (hover, clicks, drag).

Keys: the player forwards every key (`key` events). handle_player_key routes
them, in priority order, to the tune panel's name field while typing, the
open menu (Up/Down, Left/Right, Enter, Esc), the tune knobs in tune mode
(Up/Down pick, Left/Right step), then the keymap (bar actions; paused or not,
Up/Down are volume, Enter the next item at EOF). The current rows live here
(tuneIndex, menuIndex, menuSubIndex, menuInSub, notify navChanged) and QML
only draws them.

The controller is a small state machine:
  bar:   shown on pointer dwell / click / any bar key / state edges; hidden after HIDE_MS
         of no input while playing; kept while paused, at EOF, in tune mode
         or while the pointer is on the bar.
  tune:  the tune panel is mapped while tune mode is on.
  menu:  the right-click context menu: opened by a forwarded right click at the
         pointer, or the context_menu key at the last pointer position. Closed
         by Esc, an item, or any click on the player picture (which does
         nothing else); a right click there reopens it at the new spot.
  Esc (fullscreen): with the menu open (or the tune panel's name field) it
         only closes that. Otherwise back_to_library: every surface hidden,
         paused, position saved, a tuned look saved (saver.py), then `quit`.
         Once the player has exited the library window comes up (raiseLibrary,
         or the saver's raise) with the still of that spot; Play resumes there
         (`play --start`). There is no windowed player any more: the
         `fullscreen` command is never sent.
  L and the File actions do the same, then the library window opens the
  dialog (fileDialogRequested). Esc never quits by itself: in the library
  window, once its own menus, dialogs and fields have had it, `back` asks "Quit beamplay?" (quitRequested; the prompt offers
  Stop playback too while a session runs). Quit (Ctrl+Q, Alt+F4, the menu)
  goes through extras.requestQuit (quitApp) without that prompt.

Modules: this file has the controller's Qt interface (signals and properties
for QML and Python), its state
(__init__), _player_status (the session values every part reads), the session and
shader-controller edges and the way back to the library. Its parts are
mixins on the same object, sharing that state: overlay_bar.py (the bar's
figures, showing / hiding it, toasts), overlay_tune.py (tune knobs,
TuneState, the tune panel, its knob steps and name field), overlay_menu.py
(the context menu: placement, navigation, items' actions),
overlay_menu_items.py (its item lists), overlay_tracks.py (audio / subtitle
tracks, chapters), overlay_input.py (key routing, `run`, mouse) and
overlay_surfaces.py (the layer-shell windows and every surface's margins);
overlay_text.py has the pure text helpers. Each mixin's docstring lists what
it uses from the others. The names the old single module had are
re-exported here for importers, but they are aliases: the code reads the
globals of the module that defines a name, so a test that patches one
(find_screen, SEEK_SMALL, _toml_key ...) must patch it there.

Overlay rules: no flashing, no blinking, no continuous animation. The
only animation is a <=150 ms opacity fade on show/hide (FADE_MS), done in QML;
the window is unmapped once the fade has finished.
"""

import sys
from pathlib import Path

from PySide6.QtCore import QFileSystemWatcher, QObject, QTimer, Qt, Property, Signal, Slot
from PySide6.QtGui import QGuiApplication

from . import keymap as keymap_mod
from .overlay_bar import _PLAN_MSG, BarMixin  # noqa: F401
from .overlay_details import DETAILS_MS, DetailsMixin
from .overlay_input import (OFFSET_BIG_STEP, OFFSET_STEP, SEEK_BIG, SEEK_SMALL,  # noqa: F401
                            POINTER_DWELL_MS, SHADER_ACTIONS, VOLUME_STEP, _QUIET,
                            InputMixin, qt_key_name, qt_mods)
from .overlay_menu import _MENU_STAYS, SUBMENUS, MenuMixin, menu_layout  # noqa: F401
from .overlay_menu_items import MenuItemsMixin
from .overlay_surfaces import _Surface, SurfacesMixin, find_screen  # noqa: F401
from .overlay_text import _TOML_CACHE, _toml_key, clock, fps_text, offset_ms_text  # noqa: F401
from .overlay_tracks import TRACK_PENDING_S, TracksMixin  # noqa: F401
from .overlay_tune import (_TUNE_MSG, H_AUTO, H_AUTO_KEY, TUNE_MAX_STEPS, TUNE_SPECS,  # noqa: F401
                           TuneMixin, TuneState, tune_step, tune_steps_to)
from .screenshot import ScreenshotSaver
from .session import MAX_VOLUME  # noqa: F401

OVERLAY_QML = Path(__file__).resolve().parent / "qml" / "overlay" / "Overlay.qml"

HIDE_MS = 2500
FADE_MS = 130
TOAST_MS = 3000
EVENT_MS = 2000              # a transient event in the bar's title slot
DEFAULT_OUTPUT = "DP-1"
OUTPUT_SETTING = "overlay_output"


class OverlayController(InputMixin, MenuMixin, MenuItemsMixin, TuneMixin, TracksMixin, BarMixin,
                        DetailsMixin, SurfacesMixin, QObject):
    """The overlay's state machine (the module docstring). Its parts live in
    the overlay_* mixins; every Qt signal and property is declared here,
    the slots with their code."""

    changed = Signal()
    chaptersChanged = Signal()
    tuneChanged = Signal()
    detailsChanged = Signal()
    tracksChanged = Signal()
    keymapChanged = Signal()
    navChanged = Signal()          # current rows of the menu / tune knobs
    raiseLibrary = Signal()        # the player has exited (Esc / L): the library window takes over
    quitRequested = Signal()       # Esc (back) in the library window: "Quit beamplay?"
    fileDialogRequested = Signal(str)   # a File action from fullscreen: the library opens it
    quitApp = Signal()             # Quit (Ctrl+Q / the menu): extras.requestQuit
    menuChanged = Signal()         # shown / submenu / geometry
    menuItemsChanged = Signal()
    _tracksProbed = Signal(str, object)   # worker -> GUI thread: path, inspect dict | None

    @Slot(str)
    def _screenshot_done(self, message):
        self._set_toast(message)

    def __init__(self, backend, keymap=None, parent=None, hide_ms=HIDE_MS, click_ms=None,
                 fade_ms=FADE_MS, toast_ms=TOAST_MS, event_ms=EVENT_MS, config_text=None, keys_path=None,
                 watch_keys=None, shaders=None, saver=None, autobeam=None, fixes=None, audio_devices=None):
        super().__init__(parent)
        self.audio_devices = audio_devices
        self.backend = backend
        self.session = backend.session
        self._screenshot = ScreenshotSaver(self)
        self._screenshot.finished.connect(self._screenshot_done)
        # keys.toml: given keymap = fixed (tests); otherwise loaded and watched.
        self._keys_path = Path(keys_path) if keys_path else keymap_mod.config_path()
        self.keymap = keymap or keymap_mod.load(self._keys_path)
        self._watcher = None
        if watch_keys if watch_keys is not None else keymap is None:
            self._watch_keys()
        self._config_text = config_text        # key -> config value text (tune start values)
        self._tune_state = TuneState()
        self._tracks_inflight = set()
        self._track_pending = {}               # kind -> (index, deadline)
        self._tracksProbed.connect(self._on_tracks_probed)
        self._snapshot = None
        self._bar_shown = False
        # Back to the library (Esc): the player is quitting; nothing shows.
        self._leaving = False
        self._after_exit = []          # callbacks once the player has exited
        self._library_active = False   # the library window is the active window (Main.qml)
        self.saver = saver             # saver.ShaderSaver (optional): tuned looks, quitting
        self._name_edit = None         # the tune panel's "Save as shader…" name, while typing
        # Keyboard navigation state (keys arrive forwarded; QML only draws it).
        self._tune_idx = 0
        self._menu_idx = -1
        self._menu_sub_idx = -1
        self._menu_in_sub = False
        self._tune = False
        self._hold = False             # pointer on the bar / dragging the seek slider
        self._cursor = None            # last cursor visibility sent (None = unknown)
        self._toast = ""
        self._event = ""               # the bar's title-slot event (EVENT_MS), see _set_event
        self._last_msg = ""            # status message last seen (events fire on a change)
        self._decode = ""              # old-player plan-message fallback (_PLAN_MSG)
        self._source = ""
        self._audio_idx = None
        self._sub_idx = None
        self._tracks = {}
        self._was_paused = False
        self._was_eof = False
        self._menu = False
        self._menu_sub = ""
        self._menu_at = (0, 0)
        self._menu_sizes = ((0, 0), (0, 0), 0)    # main, sub, sub row offset (QML reports)
        self._menu_geom = menu_layout(0, 0, (0, 0), (0, 0), 0, (1920, 1080))
        self._menu_snapshot = None
        self._pointer = None                      # last forwarded pointer position
        self._click_origin = None                 # first picture press in a possible double-click
        self._click_timestamp_ns = None           # SDL capture time of that press
        self._dwell_origin = None                 # anchor for pending pointer dwell
        self._prev_restart = None                 # (path, monotonic) of previous's last restart

        def output():
            return (backend.setting(OUTPUT_SETTING)
                    or (config_text and config_text("output"))
                    or DEFAULT_OUTPUT)

        self._output = output
        self.bar = _Surface(self, output, fade_ms, input_filter=self)
        self.tune_panel = _Surface(self, output, fade_ms, input_filter=self)
        self.menu = _Surface(self, output, fade_ms)
        self.details_panel = _Surface(self, output, fade_ms, input_filter=self)
        self._details = False
        self._details_rows = []
        self._details_timer = QTimer(self, interval=DETAILS_MS)
        self._details_timer.timeout.connect(self._poll_details)
        self.keymapChanged.connect(self._menu_items_maybe_changed)
        self.tracksChanged.connect(self._menu_items_maybe_changed)
        self.chaptersChanged.connect(self._menu_items_maybe_changed)
        self._hide_timer = QTimer(self, singleShot=True, interval=hide_ms)
        self._hide_timer.timeout.connect(self._auto_hide)
        self._click_timer = QTimer(self, singleShot=True,
                                   interval=click_ms if click_ms is not None else
                                   QGuiApplication.styleHints().mouseDoubleClickInterval(),
                                   timerType=Qt.TimerType.PreciseTimer)
        self._click_timer.timeout.connect(self._single_click)
        self._dwell_timer = QTimer(self, singleShot=True, interval=POINTER_DWELL_MS,
                                   timerType=Qt.TimerType.PreciseTimer)
        self._dwell_timer.timeout.connect(self._pointer_dwelled)
        self._toast_timer = QTimer(self, singleShot=True, interval=toast_ms)
        self._toast_timer.timeout.connect(lambda: self._set_toast(""))
        self._event_timer = QTimer(self, singleShot=True, interval=event_ms)
        self._event_timer.timeout.connect(lambda: self._set_event(""))

        s = self.session
        s.helloReceived.connect(self._on_hello)
        s.statusChanged.connect(self._on_status)
        s.connectedChanged.connect(self._on_connected)
        s.mouseEvent.connect(self.handle_mouse)
        if hasattr(s, "playlistStep"):
            s.playlistStep.connect(self._player_playlist_step)
        s.finished.connect(self._on_finished)
        if hasattr(s, "loaded"):
            s.loaded.connect(self._on_loaded)
        if hasattr(s, "chaptersChanged"):
            s.chaptersChanged.connect(self.chaptersChanged)
        if hasattr(s, "commandSent"):
            s.commandSent.connect(self._on_command_sent)
        backend.set_key_handler(self.handle_player_key)
        # autobeam.AutoBeam (optional): why the beam is off (the bar's title slot).
        self.autobeam = autobeam
        if autobeam is not None:
            autobeam.offTextChanged.connect(self.changed)
        self.shaders = shaders
        if shaders is not None:
            shaders.toast.connect(self._shader_toast)
            shaders.changed.connect(self._on_shaders_changed)
        # source_fixes.SourceController (optional): the Source submenu and
        # the bar's db / df marks.
        self.fixes = fixes
        if fixes is not None:
            fixes.toast.connect(self._source_toast)
            fixes.changed.connect(self._on_shaders_changed)
        for e in self.keymap.errors:
            print(f"beamplay-ui: keys.toml: {e}", file=sys.stderr)

    # ---- keys.toml, live ----
    def _watch_keys(self):
        self._watcher = QFileSystemWatcher(self)
        d = self._keys_path.parent
        try:
            d.mkdir(parents=True, exist_ok=True)
        except OSError:
            pass
        self._watcher.addPath(str(d))
        if self._keys_path.exists():
            self._watcher.addPath(str(self._keys_path))
        self._reload_timer = QTimer(self, singleShot=True, interval=150)
        self._reload_timer.timeout.connect(self.reload_keymap)
        self._watcher.directoryChanged.connect(lambda _p: self._reload_timer.start())
        self._watcher.fileChanged.connect(lambda _p: self._reload_timer.start())

    @Slot()
    def reload_keymap(self):
        """Re-read keys.toml (the Hotkeys page writes it; editors replace it)."""
        km = keymap_mod.load(self._keys_path)
        if self._watcher is not None and self._keys_path.exists() \
                and str(self._keys_path) not in self._watcher.files():
            self._watcher.addPath(str(self._keys_path))
        if km.bindings != self.keymap.bindings or km.errors != self.keymap.errors:
            self.keymap = km
            for e in km.errors:
                print(f"beamplay-ui: keys.toml: {e}", file=sys.stderr)
            self.keymapChanged.emit()
        return km

    def loaded(self, root, errors):
        """AsyncLoader callback for Overlay.qml."""
        if root is None:
            for e in errors:
                print(f"beamplay-ui: overlay: {e}", file=sys.stderr)
            return
        self._root = root
        self.attach(root)

    def attach(self, root):
        """root: the object Overlay.qml creates (barWindow, tuneWindow, menuWindow)."""
        self.bar.attach(root.property("barWindow"))
        self.tune_panel.attach(root.property("tuneWindow"))
        self.details_panel.attach(root.property("detailsWindow"))
        self._place_bar()
        self._place_tune()
        mw = root.property("menuWindow")
        if mw is not None:
            self.menu.attach(mw)

    @property
    def _player_status(self):
        """Overlay values fall back to hello only when absent from status."""
        status, hello = self.session.status, self.session.hello
        cached = getattr(self, "_status_view_cache", None)
        if cached is None or cached[0] is not status or cached[1] != hello:
            # All readouts in one status update share this immutable view.
            # Copy hello's outer mapping so in-place scalar changes (including
            # old-player/test sessions) still invalidate the fallback values.
            cached = (status, dict(hello), status.with_hello(hello))
            self._status_view_cache = cached
        return cached[2]

    # ---- QML properties ----
    barShown = Property(bool, lambda self: self._bar_shown, notify=changed)
    # Fullscreen with a player: nothing may raise or activate a window.
    fullscreenActive = Property(bool, lambda self: bool(self.session.connected), notify=changed)
    leaving = Property(bool, lambda self: self._leaving, notify=changed)
    # Navigation (forwarded keys move these; QML binds to them).
    tuneIndex = Property(int, lambda self: self._tune_idx, notify=navChanged)
    menuIndex = Property(int, lambda self: self._menu_idx, notify=navChanged)
    menuSubIndex = Property(int, lambda self: self._menu_sub_idx, notify=navChanged)
    menuInSub = Property(bool, lambda self: self._menu_in_sub, notify=navChanged)
    detailsShown = Property(bool, lambda self: self._details, notify=detailsChanged)
    detailSections = Property("QVariantList", lambda self: self._details_rows, notify=detailsChanged)
    tuneMode = Property(bool, lambda self: self._tune, notify=changed)
    toast = Property(str, lambda self: self._toast, notify=changed)
    fadeMs = Property(int, lambda self: self.bar._timer.interval(), constant=True)
    # action -> its first key, live from keys.toml (menus show these).
    keyTexts = Property("QVariantMap", lambda self: self.keymap.key_texts(), notify=keymapChanged)

    # ---- the bar's figures (overlay_bar.py) ----
    misses = Property(int, lambda self: int(self._player_status.misses or 0), notify=changed)
    timing = Property("QVariantMap", BarMixin._get_timing, notify=changed)
    beamOff = Property(bool, lambda self: self._beam_off_parts()[0], notify=changed)
    beamOffReason = Property(str, lambda self: self._beam_off_parts()[1], notify=changed)
    titleEvent = Property(str, lambda self: self._event, notify=changed)
    shaderSlot = Property("QVariantMap", BarMixin._get_shader_slot, notify=changed)
    # "db" / "df" (deband / deflicker on, "db!" a deband that failed), "" = off.
    sourceMarks = Property(str, lambda self: self._source_marks(), notify=changed)
    # The bar's "beam off" control replaces "miss N" while the player reports the beam off.
    beamControl = Property(bool, lambda self: self._beam_control(), notify=changed)
    # Previous would restart the item (the bar's tip, the menu's label).
    prevRestarts = Property(bool, lambda self: self.prev_restarts(), notify=changed)

    # ---- tracks and chapters (overlay_tracks.py) ----
    chapters = Property("QVariantList", TracksMixin._get_chapters, notify=chaptersChanged)
    audioSlot = Property("QVariantMap", lambda self: self._track_slot("audio"), notify=tracksChanged)
    subSlot = Property("QVariantMap", lambda self: self._track_slot("sub"), notify=tracksChanged)

    # ---- tune panel (overlay_tune.py) ----
    tuneRows = Property("QVariantList", lambda self: self._tune_state.rows(), notify=tuneChanged)
    tuneNote = Property(str, lambda self: (
        "" if all(self._tune_state.confirmed) else
        "≈ = from the config at start; exact once the player reports status \"tune\" "
        "or its message after a step."),
        notify=tuneChanged)
    tuned = Property(bool, lambda self: self.session.status.tuned is True, notify=changed)
    nameEditing = Property(bool, lambda self: self._name_edit is not None, notify=tuneChanged)
    nameText = Property(str, lambda self: self._name_edit or "", notify=tuneChanged)

    # ---- context menu (overlay_menu.py, overlay_menu_items.py) ----
    menuShown = Property(bool, lambda self: self._menu, notify=menuChanged)
    menuSub = Property(str, lambda self: self._menu_sub, notify=menuChanged)
    menuGeometry = Property("QVariantMap", lambda self: dict(self._menu_geom), notify=menuChanged)
    menuItems = Property("QVariantList", lambda self: self._menu_main(), notify=menuItemsChanged)
    menuSubItems = Property("QVariantList", lambda self: self._menu_subitems(), notify=menuItemsChanged)

    # ---- session edges ----
    def _on_hello(self, hello):
        self._cancel_pointer_dwell()
        self._hold = False             # an unmapped bar may never report a hover/drag release
        self._tune = False
        self.tune_panel.hide(immediate=True)
        self._tune_state = TuneState()     # a new player starts from its config
        self._leaving = False
        self._name_edit = None
        self._cursor = None
        self._decode = self._source = self._last_msg = ""
        self._load_tracks()
        self._snapshot = None
        self.changed.emit()
        self.chaptersChanged.emit()

    def _on_loaded(self, _msg):
        """New file in the running player (`load`)."""
        self._was_eof = False
        self._decode = self._source = ""
        self._load_tracks()
        self._snapshot = None
        self.chaptersChanged.emit()
        self.changed.emit()
        self.poke()

    def _on_connected(self):
        if self.session.connected:
            self._was_paused = self.session.paused
            self._was_eof = self.session.eof
            self.poke()
        else:
            self._cancel_pointer_dwell()
            self._hide_timer.stop()
            self._click_timer.stop()
            self._bar_shown = False
            self._hold = False
            self._tune = False
            self._name_edit = None
            self._menu = False
            self._menu_sub = ""
            self.menu.hide(immediate=True)
            self.tune_panel.hide(immediate=True)
            self._close_details(immediate=True)
            self.detailsChanged.emit()
            self.bar.hide(immediate=True)
            self.changed.emit()
            self.menuChanged.emit()

    def _on_status(self):
        paused, eof = self.session.paused, self.session.eof
        if paused != self._was_paused:
            self._was_paused = paused
            self.poke()                   # pausing only shows the bar (no pause panel)
        if eof != self._was_eof:
            self._was_eof = eof
            self.poke()
        self._refresh_tracks_from_status()
        st = self.session.status
        msg = str(st.message or "")
        if self._tune_state.from_message(msg) | \
                self._tune_state.from_status(st):
            self.tuneChanged.emit()
        if msg != self._last_msg:
            self._last_msg = msg
            self._on_message(msg)
        # Coalesce: status arrives ~10 Hz; only tell QML when something it
        # shows from `changed` is different (README "Overhead").
        snap = (paused, eof, self._get_readout(), self.misses, self._get_preset(),
                self._get_offset_text(), st.tuned is True,
                tuple(sorted(self._get_timing().items())), self._beam_control(),
                self.prev_restarts(), self._source_marks())
        if snap != self._snapshot:
            self._snapshot = snap
            self.changed.emit()
        if self._menu:
            self._menu_items_maybe_changed()

    def _on_shaders_changed(self):
        """The shader controller's active / suggested set changed (or the
        source controller's state)."""
        self._snapshot = None
        self.changed.emit()
        self._menu_items_maybe_changed()

    # ---- back to the library (Esc, L, the File actions) ----
    def back_to_library(self, then=None):
        """Esc in fullscreen (back to the library): close
        every surface, pause, save the position, then `quit` the player (a
        tuned look is saved first, saver.py). Once the player has exited the
        library window comes up with the still of that spot (stills.py grabs
        it on exit) and "Remembered spot m:ss"; Play resumes there with
        `play --start`. Nothing is raised while the player is still up."""
        s = self.session
        if not s.running:
            if then is not None:
                then()
            return
        if self._leaving:
            if then is not None:
                self._after_exit.append(then)
            return
        self._leaving = True
        self._name_edit = None
        self._hide_surfaces()
        self.changed.emit()
        if s.connected and not s.paused:
            s.setPaused(True)
        self._save_now()
        if self.saver is not None:
            self.saver.leave_player(then)     # stash if tuned, `quit`, raise once gone
            return
        self._after_exit.append(self.raiseLibrary.emit)
        if then is not None:
            self._after_exit.append(then)
        s.stop()

    def _on_finished(self, _summary):
        self._leaving = False
        todo, self._after_exit = self._after_exit, []
        for fn in todo:
            fn()
        self.changed.emit()

    def _save_now(self):
        save = getattr(self.session, "save_now", None)
        if save is not None:
            save()

    def _hide_surfaces(self):
        self._cancel_pointer_dwell()
        self._hide_timer.stop()
        self._click_timer.stop()
        self.closeMenu()
        if self._tune:
            self._tune = False
            self.tuneChanged.emit()
        self.tune_panel.hide()
        self.set_details(False)
        if self._bar_shown:
            self._bar_shown = False
            self.bar.hide()

    # ---- "Quit beamplay?" ----
    def ask_quit(self):
        """Esc (back) in the library window: its prompt (Main.qml shows Stop
        playback too while a session runs)."""
        self.quitRequested.emit()

    @Slot(bool)
    def setLibraryActive(self, active):
        self._library_active = bool(active)
