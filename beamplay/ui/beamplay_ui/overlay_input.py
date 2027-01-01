"""Input: keys forwarded by the player (routed to the name field, the open
menu, the tune knobs, then the keymap), keys from the library window, the
actions themselves (`run`), and forwarded mouse events."""

import math
import time

from PySide6.QtCore import QEvent, Qt, Slot
from PySide6.QtGui import QGuiApplication, QKeySequence

from . import keymap as keymap_mod

from .playback_settings import STEP_DEFAULTS, steps as read_steps

# The default steps; Settings → Hotkeys → Steps changes them (db settings,
# playback_settings.py), read on every key press.
SEEK_SMALL, SEEK_BIG = STEP_DEFAULTS["seek_small"], STEP_DEFAULTS["seek_big"]
VOLUME_STEP = STEP_DEFAULTS["volume"]
OFFSET_STEP = STEP_DEFAULTS["offset"]
OFFSET_BIG_STEP = STEP_DEFAULTS["offset_big"]

# Rest within this radius (window logical pixels) before mapping a hidden bar.
POINTER_DWELL_MS = 300
POINTER_DWELL_RADIUS = 8

# Previous (Shift+N, the bar's button, the menu): this far into an item it
# restarts the item; closer to the start it goes to the previous item. A
# restart counts as "at the start" for this long too, so a quick second press
# goes back even before status reports the seek.
PREV_RESTART_S = 3.0


# Actions that don't show (poke) the bar when used; every other action does.
_QUIET = {"back", "next_item", "context_menu", "details", "show_library"} | set(keymap_mod.WINDOW_ACTIONS)
SHADER_ACTIONS = ("shader_next", "shader_prev", "shader_default") + tuple(f"shader_{n}" for n in range(1, 10))


def qt_key_name(key, text=""):
    """Qt key code -> a name keymap.canon_key understands."""
    if key == Qt.Key.Key_Backtab.value:
        return "Tab"
    if key in (Qt.Key.Key_Return.value, Qt.Key.Key_Enter.value):
        return "Enter"
    s = QKeySequence(key).toString()
    return s or text


def qt_mods(modifiers):
    m = int(modifiers)
    out = []
    for flag, name in ((Qt.KeyboardModifier.ShiftModifier, "shift"),
                       (Qt.KeyboardModifier.ControlModifier, "ctrl"),
                       (Qt.KeyboardModifier.AltModifier, "alt"),
                       (Qt.KeyboardModifier.MetaModifier, "meta")):
        if m & flag.value:
            out.append(name)
    return out


class InputMixin:
    """OverlayController's key, action and mouse handling.

    `run` is the one path for every action, keys and buttons alike (it shows
    the bar, and a held key repeats only some actions), so the tune panel's
    buttons and the menu's items come back here, and `run` dispatches the
    tune actions to overlay_tune.py (_run_tune).

    Uses: overlay.py (ask_quit, back_to_library, the signals), overlay_bar.py
    (poke, _set_toast, _set_cursor), overlay_menu.py (_menu_nav, closeMenu,
    open_menu_at_pointer), overlay_tune.py (_name_key, _tune_nav, _run_tune,
    set_tune), overlay_tracks.py (chapter, cycle_audio, cycle_sub)."""

    # ---- playlist items: Backend.go_to (`load` while a player runs, no
    # window flash; quit + restart only if the player refuses it) ----
    def _player_playlist_step(self, direction):
        if self._direct():
            (self.next_item if direction > 0 else self.prev_item)()

    def step_item(self, delta):
        """The next / previous playlist item, now (N and the bar's next; MPRIS
        goes through extras.step; previous is prev_item)."""
        pl = self.backend.playlist
        i = pl.current + delta
        if not 0 <= i < pl.count:
            self._set_toast("End of the playlist" if delta > 0 else "Start of the playlist")
            return False
        self.backend.go_to(i)
        return True

    def _near_start(self):
        """Within PREV_RESTART_S of the start, or of a restart by previous.
        A move still on its way (the playlist is on another item than the
        player: `loaded` hasn't come yet) counts as at the start: position
        and path are still the old item's, and previous right after N means
        back to it."""
        target = self.backend.playlist.current_path()
        if target and self.session.connected and target != self.session.path:
            return True
        try:
            pos = float(self.session.position or 0.0)
        except (TypeError, ValueError):
            pos = 0.0
        if pos < PREV_RESTART_S:
            return True
        r = self._prev_restart
        return r is not None and r[0] == self.session.path and time.monotonic() - r[1] < PREV_RESTART_S

    def prev_restarts(self):
        """Would previous restart the current item (rather than go back one)?"""
        return self.backend.playlist.current <= 0 or not self._near_start()

    def prev_item(self):
        """Previous (Shift+N, the bar, the menu): more than PREV_RESTART_S into
        the item, back to its start; nearer the start, the previous item (from
        its remembered spot, like any move); with no previous item, the start."""
        pl = self.backend.playlist
        near = self._near_start()
        if near and pl.current > 0:
            self._prev_restart = None
            self.backend.go_to(pl.current - 1)
            return True
        if near:
            self._set_toast("Start of the playlist")
        self.session.seekTo(0.0)
        # After the seek: any other seek (the strip, arrows, a chapter, a
        # load) drops the marker again (_on_command_sent).
        self._prev_restart = (self.session.path, time.monotonic())
        return True

    def _on_command_sent(self, cmd, _fields):
        """A seek, chapter step or load moves away from previous's restart:
        its "at the start" marker no longer holds."""
        if cmd in ("seek", "chapter", "load"):
            self._prev_restart = None

    def play_pause(self):
        """Space, the bar's play/pause button, the menu's Play/Pause: a
        toggle, except at the end of the file, where the bar shows play and
        unpausing would show nothing: play it again from the start."""
        self.session.playPause()

    def next_item(self):
        if not self.session.eof:
            return False
        pl = self.backend.playlist
        if pl.current + 1 >= pl.count:
            self._set_toast("End of the playlist")
            return True
        self.backend.go_to(pl.current + 1)
        return True

    def skip_opening(self):
        pos = self.session.position
        for n, chapter in enumerate(self._get_chapters()):
            start = chapter["start"]
            if math.isfinite(start) and start > pos + 1e-6:
                if start - pos <= 180:
                    self.session.seekTo(start)
                    self._set_toast(f"skipped to chapter {n + 1}")
                    return
                break
        self.session.seekBy(90.0)
        self._set_toast("+90 s")

    # ---- keys ----
    def handle_player_key(self, ev):
        """A `key` event forwarded by the player: the only way keys reach us
        while it plays (no surface takes the keyboard)."""
        return self.route_key(str(ev.get("key", "")), ev.get("mods") or [], bool(ev.get("repeat")))

    def route_key(self, key, mods, repeat=False):
        """The tune panel's name field (while typing), the open menu, the tune
        knobs in tune mode, then the keymap (bar actions). Nothing while leaving."""
        if self._leaving:
            return True
        if self._name_edit is not None:
            return self._name_key(key, mods)
        if self._nav_key(key, mods, repeat):
            return True
        return self.run_key(key, mods, repeat)

    @Slot(int, int, str, bool, result=bool)
    def qtKey(self, key, modifiers, text, repeat):
        """A key in Qt codes (tests, previews); routed like a forwarded key."""
        return self.route_key(qt_key_name(key, text), qt_mods(modifiers), repeat)

    @Slot(int, int, str, bool, result=bool)
    def libraryKey(self, key, modifiers, text, repeat):
        """Library window: only keys the window's own controls didn't take;
        `back` asks "Quit beamplay?", the rest only while a player is
        connected; never quit from here."""
        action = self.keymap.lookup(qt_key_name(key, text), qt_mods(modifiers), self._tune)
        if action == "back":
            if not repeat:
                self.ask_quit()           # asks; never quits by itself
            return True
        if not self.session.connected:
            if action == "pause" and not self.session.running and self.backend.playlist.count:
                if not repeat:
                    self.backend.playCurrent()   # Play: resumes at the remembered spot
                return True
            return False
        if action in (None, "show_bar", "next_item", "context_menu", "show_library") \
                or action in keymap_mod.WINDOW_ACTIONS:
            return False                  # the window's own menus/shortcuts have these
        if action == "pause":
            if not repeat:
                self.playPause()
            return True
        return self.run(action, repeat)

    @Slot(str)
    def runAction(self, action):
        """A bar / tune panel button: same path as its key."""
        self.run(action)

    def run_key(self, key, mods, repeat=False):
        action = self.keymap.lookup(key, mods, self._tune)
        if action is None:
            return False
        return self.run(action, repeat)

    def run(self, action, repeat=False):
        """One keymap action (a key, a bar / tune panel / menu button). False
        if it isn't one of ours. A held key repeats only the actions that make
        sense held (seek, volume, audio offset, tune knobs, chapters)."""
        if action not in _QUIET:
            self.poke()
        once = not repeat
        code = keymap_mod.tune_code(action)
        if code is not None:
            self._run_tune(code, once)
            return True
        if action == "next_item":
            return once and self.next_item()
        if action in SHADER_ACTIONS or keymap_mod.is_shader_action(action):
            if once and self.shaders is not None:
                self._run_shader(action)
            return True
        return self._run_playback(action, once) or self._run_ui(action, once)

    def _direct(self):
        """The player runs in direct display mode (kms-send; no overlay)."""
        return bool(getattr(self.session, "direct", False))

    def _steps(self):
        """The step sizes (Settings → Hotkeys → Steps; defaults without a db)."""
        b = getattr(self, "backend", None)
        return read_steps(getattr(b, "db", None))

    def _offset_base(self):
        """The open device's own offset (status audio_offset_base): what Reset
        goes back to, so it drops only the folder's correction."""
        b = getattr(self, "backend", None)
        if b is not None and hasattr(b, "offset_base"):
            return b.offset_base()
        try:
            return float(self.session.status.audio_offset_base_or(0.0))
        except (AttributeError, TypeError, ValueError):
            return 0.0

    def _run_playback(self, action, once):
        """The player's own controls: pause, seek, volume, audio offset, beam,
        tracks and chapters. False if action isn't one of them."""
        s = self.session
        if action == "pause":
            once and self.play_pause()
        elif action in ("seek_back", "seek_forward", "seek_back_big", "seek_forward_big"):
            st = self._steps()
            step = st["seek_big"] if action.endswith("_big") else st["seek_small"]
            s.seekBy(-step if action.startswith("seek_back") else step)
        elif action == "skip_opening":
            once and self.skip_opening()
        elif action == "screenshot":
            if once:
                self._screenshot.save(s.path, s.position)
        elif action == "volume_up":
            s.adjustVolume(self._steps()["volume"])
        elif action == "volume_down":
            s.adjustVolume(-self._steps()["volume"])
        elif action == "mute":
            once and s.toggleMute()
        elif action in ("audio_offset_up", "audio_offset_down", "audio_offset_up_big", "audio_offset_down_big"):
            step = self._steps()["offset_big" if action.endswith("_big") else "offset"]
            s.client.audio_offset(by=round(-step if "_down" in action else step, 6))
        elif action == "audio_offset_reset":
            once and s.client.audio_offset(to=self._offset_base())
        elif action == "audio_track_next":
            once and self.cycle_audio()
        elif action == "sub_track_next":
            once and self.cycle_sub()
        elif action == "beam":
            once and s.client.beam(callback=self._beam_reply)
        elif action == "beam_on":
            # The bar's "beam off" control: B's command and gate, but asking
            # for on (a toggle racing a restore could turn it off instead).
            once and s.client.beam(callback=self._beam_reply, on=True)
        elif action in ("chapter_prev", "chapter_next"):
            self.chapter(-1 if action == "chapter_prev" else 1)
        else:
            return False
        return True

    def _run_ui(self, action, once):
        """The shell's own actions: playlist items, the menu, tune mode, back
        to the library, the window actions. False if action isn't one of them."""
        if action == "playlist_next":
            once and self.step_item(1)
        elif action == "playlist_prev":
            once and self.prev_item()
        elif action in ("context_menu", "tune_mode", "details") and self._direct():
            # Direct display (session.direct): the menu, tune panel and details
            # are desktop windows that cannot be seen there, and an unseen
            # open menu would take the arrows and Enter.
            note = getattr(self.session, "note", None)
            if once and note is not None:
                note(f"direct display: {action} needs the overlay, ignored")
        elif action == "context_menu":
            if once:
                if self._menu:
                    self.closeMenu()
                else:
                    self.open_menu_at_pointer()
        elif action == "show_library":
            once and self.back_to_library()
        elif action in keymap_mod.WINDOW_ACTIONS:
            if once:
                if action == "quit" and self._direct():
                    # A "Save your shader changes?" question in the library
                    # window could not be seen from the text VT: back to the
                    # library first, then quit there.
                    self.back_to_library(self.quitApp.emit)
                elif action == "quit":
                    self.closeMenu()
                    self.quitApp.emit()
                else:
                    # Never a file dialog over the fullscreen player: back to
                    # the library (the player quits), which then opens it.
                    self.back_to_library(lambda a=action: self.fileDialogRequested.emit(a))
        elif action == "show_bar":
            pass
        elif action == "back":
            if not once:
                return True
            if self._menu:
                self.closeMenu()          # only that
            elif self._details:
                self.set_details(False)
            else:
                self.back_to_library()
        elif action == "details":
            if once:
                self.set_details(not self._details)
        elif action == "tune_mode":
            if once:
                self.set_tune(not self._tune)
        else:
            return False
        return True

    def _run_shader(self, action):
        if action == "shader_next":
            self.shaders.cycle(1)
        elif action == "shader_prev":
            self.shaders.cycle(-1)
        elif action == "shader_default":
            self.shaders.back_to_default()
        elif keymap_mod.is_shader_action(action):
            self.shaders.pick_ref(keymap_mod.shader_ref(action))    # "Shader: <name>"
        else:
            self.shaders.pick_number(int(action.rsplit("_", 1)[1]))

    def _beam_reply(self, ok, err, _msg):
        if not ok:
            self._set_toast(f"Beam: {err or 'refused'}")

    @Slot()
    def playPause(self):
        """Play/pause from the library window (now-playing bar, Space there);
        with no player: Play (resumes at the remembered spot)."""
        if self.session.connected:
            self.play_pause()
        elif not self.session.running:
            self.backend.playCurrent()

    # ---- keyboard navigation (forwarded keys; no surface has focus) ----
    def _nav_key(self, key, mods, repeat):
        m, k = keymap_mod.canon_chord(mods, key)
        if self._menu:
            return self._menu_nav(m, k, repeat)
        if self._tune:
            return self._tune_nav(m, k)
        return False

    # ---- mouse (forwarded from the player window) ----
    def eventFilter(self, watched, event):
        """Watch bar / tune windows before Qt delivers presses to controls.
        A surface press cannot complete a picture double-click. Keep the
        event so buttons, seek drags and track slots work as usual."""
        if event.type() in (QEvent.Type.MouseButtonPress, QEvent.Type.MouseButtonDblClick):
            self._click_timer.stop()
        return False

    def _cancel_pointer_dwell(self):
        self._dwell_timer.stop()
        self._dwell_origin = None

    def _pointer_motion(self):
        if self._bar_shown:
            self.poke()
            self._set_cursor(True)
            return
        if self._pointer is None:
            return
        x, y = self._pointer
        origin = self._dwell_origin
        # Measure from the dwell's anchor, not the previous event: slow travel
        # must reset the timer too, while small hand jitter need not.
        if origin is None or (x - origin[0]) ** 2 + (y - origin[1]) ** 2 > POINTER_DWELL_RADIUS ** 2:
            self._dwell_origin = (x, y)
            self._dwell_timer.start()

    def _pointer_dwelled(self):
        self._dwell_origin = None
        if self.session.connected and not self._leaving:
            self.poke()
            self._set_cursor(True)

    def handle_mouse(self, ev):
        kind = ev.get("kind")
        if kind == "leave":
            self._cancel_pointer_dwell()
            return
        if "x" in ev and "y" in ev:
            try:
                self._pointer = (float(ev["x"]), float(ev["y"]))
            except (TypeError, ValueError):
                pass
        if self._leaving:
            return
        if kind == "down":
            self.poke()
            self._set_cursor(True)
            button = int(ev.get("button") or 1)
            if self._menu:
                # A click on the picture while the menu is open only closes it;
                # a right click reopens it where it happened.
                self.closeMenu()
                self._click_timer.stop()
                if button == 3:
                    self.open_menu_at_pointer()
                return
            if button == 3:
                self._click_timer.stop()
                self.open_menu_at_pointer()
                return
        if kind == "move":
            if self.session.connected:
                self._pointer_motion()
        elif kind == "wheel":
            dy = float(ev.get("dy") or 0.0)
            if dy:
                self.run("volume_up" if dy > 0 else "volume_down")
        elif kind == "down" and int(ev.get("button") or 1) == 1:
            # Socket batches can deliver separate presses in the same event
            # loop turn. Only SDL capture times can qualify a double-click;
            # old players without timestamps safely retain single clicks.
            timestamp = ev.get("timestamp_ns")
            if type(timestamp) is not int or timestamp <= 0:
                timestamp = None
            if self._click_timer.isActive():
                self._click_timer.stop()
                distance = QGuiApplication.styleHints().mouseDoubleClickDistance()
                previous = self._click_timestamp_ns
                timely = timestamp is not None and previous is not None and \
                    0 < timestamp - previous <= self._click_timer.interval() * 1_000_000
                if timely and self._pointer is not None and self._click_origin is not None and all(
                        abs(a - b) <= distance for a, b in zip(self._pointer, self._click_origin)):
                    self._double_click()
                    return
                self._single_click()     # two separate picture clicks
            self._click_origin = self._pointer
            self._click_timestamp_ns = timestamp
            self._click_timer.start()

    def _single_click(self):
        if self._leaving:
            return
        self.session.togglePause()

    def _double_click(self):
        if self._leaving:
            return
        self.run("show_library")
