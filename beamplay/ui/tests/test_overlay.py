"""overlay.OverlayController: bar / tune panel state machine, the Esc flow
(fullscreen -> quit -> the library window), forwarded-key routing (menu,
tune knobs, keymap), mouse, and forwarded keys -> commands through the fake
player."""

import json
import os
import shutil
import subprocess
import time
import unittest
from unittest.mock import Mock, patch

from helpers import FAKE_PLAYER, qapp, spin, tmpdir, touch

from PySide6.QtCore import Property, QObject, Qt, Signal, Slot
from PySide6.QtGui import QGuiApplication, QImage

from beamplay_ui import keymap as K
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.overlay import OverlayController, qt_key_name, qt_mods
from beamplay_ui.overlay_input import POINTER_DWELL_MS, POINTER_DWELL_RADIUS
from beamplay_ui.session import PlayerSession
from beamplay_ui.player_client import PlayerClient, Status

FAST = dict(hide_ms=80, click_ms=60, fade_ms=20, toast_ms=200)


class StubSession(QObject):
    """Just enough of PlayerSession for the controller, fully scripted."""
    runningChanged = Signal()
    connectedChanged = Signal()
    helloReceived = Signal("QVariantMap")
    statusChanged = Signal()
    replyReceived = Signal("QVariant", bool, str)
    keyEvent = Signal("QVariantMap")
    mouseEvent = Signal("QVariantMap")
    exitEvent = Signal(str, str)
    errorOccurred = Signal(str)
    savePosition = Signal(str, float, float)
    finished = Signal("QVariantMap")
    loaded = Signal("QVariantMap")
    chaptersChanged = Signal()
    commandDone = Signal(str, "QVariantMap", bool, str)
    commandSent = Signal(str, "QVariantMap")
    beamChosen = Signal(bool)

    def __init__(self):
        super().__init__()
        self.sent = []
        self._v = {"connected": False, "running": False, "paused": False, "eof": False,
                   "muted": False, "position": 30.0, "duration": 100.0, "volume": 1.0,
                   "path": "/v/a.mkv", "message": "", "beam": False, "lastError": ""}
        self.status, self.hello = Status(), {}
        self.client = PlayerClient(self)
        self.client._send = self.send
        self.replies = {}            # cmd -> (ok, err) for callbacks
        self.answers = {}            # cmd -> the reply's other fields
        self.held = {}               # cmd -> [(callback, fields)]: replies wait for release()
        self.binary = None
        self._volume_request = None

    # Qt properties so the QML smoke test can bind to the stub like the real session.
    def _prop(name, typ, sig):
        def get(self):
            return self._v[name]

        def set_(self, v):
            self._v[name] = v
        return Property(typ, get, set_, notify=sig)

    connected = _prop("connected", bool, statusChanged)
    running = _prop("running", bool, statusChanged)
    paused = _prop("paused", bool, statusChanged)
    eof = _prop("eof", bool, statusChanged)
    muted = _prop("muted", bool, statusChanged)
    beam = _prop("beam", bool, statusChanged)
    position = _prop("position", float, statusChanged)
    duration = _prop("duration", float, statusChanged)
    volume = _prop("volume", float, statusChanged)
    path = _prop("path", str, statusChanged)
    message = _prop("message", str, statusChanged)
    lastError = _prop("lastError", str, statusChanged)
    del _prop
    chapters = Property("QVariantList", lambda self: list(self.hello.get("chapters") or []),
                        notify=chaptersChanged)

    def load(self, path, start=0.0, callback=None, **fields):
        self.send("load", callback=callback, path=path, start=start, **fields)
        ok, _err = self.replies.get("load", (True, ""))
        if ok and self.connected:
            self.path = path
            self.eof = False
            self.status = self.status.merged({"eof": False})
            self.loaded.emit({"ev": "loaded", "file": path, "duration": 100.0, "position": start,
                              "chapters": []})
        return len(self.sent) if self.connected else None

    def send(self, cmd, callback=None, **fields):
        if not self.connected:
            return None
        self.sent.append(dict(cmd=cmd, **fields))
        self.commandSent.emit(cmd, dict(fields))
        ok, err = self.replies.get(cmd, (True, ""))
        if cmd in self.held:
            # Scripted later reply: release(cmd) answers it.
            self.held[cmd].append((callback, fields))
            return len(self.sent)
        if callback is not None:
            callback(ok, err, self.answers.get(cmd, {}))
        self.commandDone.emit(cmd, dict(fields), ok, err)
        return len(self.sent)

    def release(self, cmd):
        """Answer the held commands named cmd (replies[cmd], default ok)."""
        ok, err = self.replies.get(cmd, (True, ""))
        todo, self.held[cmd] = self.held.get(cmd, []), []
        for cb, fields in todo:
            if cb is not None:
                cb(ok, err, {})
            self.commandDone.emit(cmd, dict(fields), ok, err)

    def cmds(self, name=None):
        return [c for c in self.sent if name is None or c["cmd"] == name]

    play = PlayerSession.play
    playPause = PlayerSession.playPause

    def togglePause(self):
        self.send("pause")

    def setPaused(self, paused):
        self.send("pause", paused=bool(paused))
        self.set_status(paused=bool(paused))

    def seekBy(self, s):
        self.send("seek", by=s)

    @Slot(float)
    def seekTo(self, s):
        self.send("seek", to=s)

    setVolume = PlayerSession.setVolume
    adjustVolume = PlayerSession.adjustVolume

    def toggleMute(self):
        self.send("mute")

    def toggleBeam(self):
        self.send("beam")

    @Slot()
    def quit(self):
        self.send("quit")

    def save_now(self):
        self.saves = getattr(self, "saves", 0) + 1
        self.savePosition.emit(self.path, self.position, self.duration)

    def stop(self):
        # Like PlayerSession.stop: `quit` while connected (end() then finishes).
        if self.connected:
            self.send("quit")
        else:
            self.running = False

    def wait_finished(self, ms=0):
        return True

    def start(self, path, sock, start_at=0.0, extra_args=()):
        self.started = (path, start_at)
        self.running = True

    # scripting helpers
    def connect_(self, hello=None):
        self.running = self.connected = True
        self.hello = hello or {"presets": ["sd480", "crt"], "preset": 0}
        self.helloReceived.emit(self.hello)
        self.connectedChanged.emit()

    def set_status(self, **kw):
        if "volume" in kw and self._volume_request is not None and self._volume_request[1]:
            self._volume_request = None
        for k, v in kw.items():
            if k in self._v:
                self._v[k] = v
        self.status = self.status.merged(kw)
        self.statusChanged.emit()

    def end(self):
        self.connected = self.running = False
        self.connectedChanged.emit()
        self.finished.emit({"path": self.path, "eof": self.eof, "position": self.position,
                            "duration": self.duration, "exit_code": 0, "error": ""})


class Base(unittest.TestCase):
    def setUp(self):
        qapp()
        self.dir = tmpdir()
        self.lib = Library(os.path.join(self.dir, "library.db"))
        self.s = StubSession()
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: self.s)
        self.ov = OverlayController(self.b, keymap=K.build(), **FAST)

    def tearDown(self):
        self.b.shutdown()
        self.lib.close()

    def key(self, name, *mods, repeat=False):
        self.s.keyEvent.emit({"ev": "key", "key": name, "mods": list(mods), "repeat": repeat})


class Bar(Base):
    def test_bar_shows_on_connect_and_autohides_while_playing(self):
        self.s.connect_()
        self.assertTrue(self.ov.barShown and self.ov.bar.mapped)
        self.assertTrue(spin(lambda: not self.ov.barShown, timeout=15))
        self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=15), "hidden bar must be unmapped")
        self.assertEqual(self.s.cmds("cursor")[-1], {"cmd": "cursor", "visible": False})

    def test_disconnect_clears_pointer_hold_before_next_player(self):
        self.s.connect_()
        self.ov.holdBar(True)
        self.assertTrue(self.ov._hold)
        self.s.end()                 # no QML hover/drag release arrives
        self.assertFalse(self.ov._hold)
        self.s.connect_()
        self.assertTrue(self.ov.barShown)
        self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=2))

    def test_hello_clears_stale_pointer_hold(self):
        self.s.connect_()
        self.ov.holdBar(True)
        self.s.connect_()            # a new hello is also a session boundary
        self.assertFalse(self.ov._hold)
        self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=2))

    def test_resting_pointer_shows_bar_and_cursor_after_dwell(self):
        self.s.connect_()
        self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=2))
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "move", "x": 5, "y": 5})
        self.assertFalse(self.ov.barShown or self.ov.bar.mapped)
        self.assertEqual(self.s.cmds("cursor")[-1]["visible"], False)
        self.assertFalse(spin(lambda: self.ov.bar.mapped, timeout=POINTER_DWELL_MS / 2000))
        self.assertTrue(spin(lambda: self.ov.bar.mapped, timeout=1))
        self.assertTrue(self.ov.barShown)
        self.assertEqual(self.s.cmds("cursor")[-1], {"cmd": "cursor", "visible": True})
        n = len(self.s.cmds("cursor"))
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "move", "x": 6, "y": 5})
        self.assertEqual(len(self.s.cmds("cursor")), n, "cursor sent only on change")
        self.assertTrue(spin(lambda: not self.ov.barShown, timeout=15))
        self.assertEqual(self.s.cmds("cursor")[-1]["visible"], False)

    def test_small_jitter_does_not_restart_dwell(self):
        self.s.connect_()
        self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=2))
        self.s.mouseEvent.emit({"kind": "move", "x": 100, "y": 100})
        spin(lambda: False, timeout=0.2)
        self.s.mouseEvent.emit({"kind": "move", "x": 100 + POINTER_DWELL_RADIUS, "y": 100})
        self.assertTrue(spin(lambda: self.ov.bar.mapped, timeout=0.2), "jitter keeps the original deadline")

    def test_crossing_motion_does_not_map_bar(self):
        self.s.connect_()
        self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=2))
        self.s.sent.clear()
        with patch.object(self.ov.bar, "show", wraps=self.ov.bar.show) as show:
            # Each step is below the radius; total travel exceeds it. Keep
            # moving for longer than a dwell to catch per-event anchors.
            for i in range(12):
                self.s.mouseEvent.emit({"kind": "move", "x": 100 + i * 6, "y": 100})
                spin(lambda: False, timeout=0.04)
            self.s.mouseEvent.emit({"kind": "leave"})
            spin(lambda: False, timeout=POINTER_DWELL_MS / 1000 + 0.05)
            show.assert_not_called()
        self.assertFalse(self.ov.barShown or self.ov.bar.mapped)
        self.assertEqual(self.s.cmds("cursor"), [])

    def test_leave_before_dwell_cancels_show(self):
        self.s.connect_()
        self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=2))
        with patch.object(self.ov.bar, "show", wraps=self.ov.bar.show) as show:
            self.s.mouseEvent.emit({"kind": "move", "x": 5, "y": 5})
            spin(lambda: False, timeout=0.1)
            self.s.mouseEvent.emit({"kind": "leave", "x": 0, "y": 0})
            spin(lambda: False, timeout=POINTER_DWELL_MS / 1000 + 0.05)
            show.assert_not_called()
        self.assertFalse(self.ov.bar.mapped)
        # Re-entering starts a fresh dwell even at the same position.
        self.s.mouseEvent.emit({"kind": "move", "x": 5, "y": 5})
        self.assertFalse(self.ov.bar.mapped)
        self.assertTrue(spin(lambda: self.ov.bar.mapped, timeout=1))

    def test_immediate_inputs_cancel_pending_dwell(self):
        for ev in ({"ev": "key", "key": "Right"}, {"ev": "key", "key": "F"},
                   {"ev": "key", "key": "Tab"}, {"ev": "key", "key": "C"},
                   {"ev": "key", "key": "T"}, {"kind": "down", "button": 1},
                   {"kind": "down", "button": 3}, {"kind": "wheel", "dy": 1}):
            with self.subTest(ev=ev):
                self.s.end()
                self.s.connect_()
                self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=2))
                self.s.mouseEvent.emit({"kind": "move", "x": 5, "y": 5})
                if ev.get("ev") == "key":
                    self.s.keyEvent.emit(ev)
                else:
                    self.s.mouseEvent.emit(ev)
                self.assertTrue(self.ov.barShown and self.ov.bar.mapped)
                self.assertFalse(self.ov._dwell_timer.isActive())

    def test_session_end_and_library_exit_cancel_pending_dwell(self):
        for finish in (self.s.end, self.ov.back_to_library):
            with self.subTest(finish=finish):
                self.s.connect_()
                self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=2))
                self.s.mouseEvent.emit({"kind": "move", "x": 5, "y": 5})
                finish()
                with patch.object(self.ov.bar, "show", wraps=self.ov.bar.show) as show:
                    spin(lambda: False, timeout=POINTER_DWELL_MS / 1000 + 0.05)
                    show.assert_not_called()
                self.assertFalse(self.ov._dwell_timer.isActive())

    def test_bar_key_shows_bar(self):
        self.s.connect_()
        spin(lambda: not self.ov.bar.mapped, timeout=15)
        self.key("Right")
        self.assertTrue(self.ov.barShown)
        self.assertEqual(self.s.cmds("seek")[-1], {"cmd": "seek", "by": 10.0})

    def test_pause_only_shows_the_bar(self):
        """No pause panel. Pausing shows the bar (kept while
        paused) and nothing else; resume lets it hide again."""
        self.s.connect_()
        self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=15))
        self.s.set_status(paused=True)
        self.assertTrue(self.ov.barShown and self.ov.bar.mapped)
        self.assertFalse(self.ov.tune_panel.mapped or self.ov.menu.mapped, "nothing else appears")
        for gone in ("panelKind", "panelShown", "folder", "folderIndex", "closePanel", "panel"):
            self.assertFalse(hasattr(self.ov, gone), gone)
        spin(lambda: False, timeout=0.2)
        self.assertTrue(self.ov.barShown, "bar stays while paused")
        self.s.set_status(paused=False)
        self.assertTrue(spin(lambda: not self.ov.barShown, timeout=15))

    def test_paused_keys_do_their_normal_actions(self):
        """The keys the pause panel used to take: Up/Down volume, Enter the
        next item (only at EOF), Shift+Enter / Backspace nothing; Left/Right
        seek."""
        self.s.connect_()
        self.s.set_status(paused=True, volume=0.5)
        self.key("Up")
        self.key("Down")
        self.assertEqual([c["level"] for c in self.s.cmds("volume")], [0.55, 0.5])
        self.key("Right")
        self.assertEqual(self.s.cmds("seek")[-1], {"cmd": "seek", "by": 10.0})
        n = len(self.s.sent)
        for k, mods in (("Return", []), ("Return", ["shift"]), ("Backspace", []), ("Up", ["alt"])):
            self.key(k, *mods)
        self.assertEqual([c["cmd"] for c in self.s.sent[n:]], [], "not at EOF: Enter does nothing")
        self.assertTrue(self.s.paused)

    def test_hover_holds_bar(self):
        self.s.connect_()
        self.ov.holdBar(True)
        spin(lambda: False, timeout=0.25)
        self.assertTrue(self.ov.barShown)
        self.ov.holdBar(False)
        self.assertTrue(spin(lambda: not self.ov.barShown, timeout=15))

    def test_esc_while_paused_quits_back_to_the_library(self):
        """Esc goes back to the library without a windowed player."""
        raised = []
        self.ov.raiseLibrary.connect(lambda: raised.append(1))
        self.s.connect_()
        self.s.set_status(paused=True)
        self.key("Escape")
        self.assertEqual(self.s.cmds("quit"), [{"cmd": "quit"}], "one Esc quits the player")
        self.assertEqual(self.s.cmds("fullscreen"), [], "the fullscreen command is never sent")
        self.assertGreaterEqual(getattr(self.s, "saves", 0), 1, "position saved now")
        self.assertTrue(self.ov.leaving)
        self.assertEqual(raised, [], "nothing raised while the player is still up")
        self.assertTrue(spin(lambda: not self.ov.bar.mapped, timeout=15))
        self.s.end()
        self.assertEqual(raised, [1], "raised once the player has exited")
        self.assertFalse(self.ov.leaving)

    def test_esc_during_playback_pauses_saves_and_quits(self):
        self.s.connect_()
        self.key("Escape")
        self.assertEqual(self.s.cmds("pause")[-1], {"cmd": "pause", "paused": True})
        self.assertEqual(self.s.cmds("quit"), [{"cmd": "quit"}])
        self.assertFalse(self.ov.barShown)
        # While it quits, keys and clicks do nothing (no second quit, no bar).
        n = len(self.s.sent)
        self.key("Escape")
        self.key("Space")
        self.key("F")
        for _ in range(2):
            self.s.mouseEvent.emit({"ev": "mouse", "kind": "down", "button": 1, "x": 1, "y": 1})
        spin(lambda: False, timeout=0.15)
        self.assertEqual(self.s.sent[n:], [])
        self.s.set_status(paused=True)
        self.assertFalse(self.ov.barShown or self.ov.tune_panel.mapped)

    def test_no_windowed_flow_is_left(self):
        """F, a double-click and Play never send `fullscreen` (kept, unused)."""
        self.s.connect_()
        self.key("F")
        for _ in range(2):
            self.s.mouseEvent.emit({"ev": "mouse", "kind": "down", "button": 1, "x": 1, "y": 1})
        self.ov.playPause()
        self.assertEqual(self.s.cmds("fullscreen"), [])
        self.assertFalse(hasattr(self.ov, "go_windowed") or hasattr(self.ov, "windowed"))

    def test_show_library_and_file_actions_quit_first(self):
        raised, dialogs = [], []
        self.ov.raiseLibrary.connect(lambda: raised.append(1))
        self.ov.fileDialogRequested.connect(dialogs.append)
        self.s.connect_()
        self.key("L")
        self.assertEqual(self.s.cmds("quit"), [{"cmd": "quit"}])
        self.s.end()
        self.assertEqual(raised, [1])
        self.s.connect_()
        self.key("O", "ctrl")
        self.assertEqual(dialogs, [], "never a dialog over the fullscreen player")
        self.s.end()
        self.assertEqual(dialogs, ["open_file"])

    def test_resume_after_esc_starts_at_the_spot(self):
        root = os.path.join(self.dir, "show")
        for n in ("e1.mkv", "e2.mkv"):
            touch(os.path.join(root, n))
        self.b.queue_autoload(os.path.join(root, "e1.mkv"))
        self.s.path = os.path.join(root, "e1.mkv")
        self.s.connect_()
        self.s.set_status(position=754.0, duration=1440.0)
        self.key("Escape")
        self.s.end()
        self.assertAlmostEqual(self.lib.file(self.s.path).last_position, 754.0)
        self.ov.playPause()                   # Play in the library window
        self.assertEqual(self.s.started, (os.path.join(root, "e1.mkv"), 754.0))

    def test_library_space_plays_without_a_player(self):
        root = os.path.join(self.dir, "show")
        touch(os.path.join(root, "e1.mkv"))
        self.b.queue_autoload(os.path.join(root, "e1.mkv"))
        self.assertTrue(self.ov.libraryKey(Qt.Key.Key_Space.value, 0, " ", False))
        self.assertEqual(getattr(self.s, "started", None), (os.path.join(root, "e1.mkv"), 0.0))

    def test_library_esc_asks_with_or_without_a_session(self):
        """Esc (back) in the library window asks "Quit beamplay?" and never
        quits by itself."""
        asked = []
        self.ov.quitRequested.connect(lambda: asked.append(1))
        esc = Qt.Key.Key_Escape.value
        self.assertTrue(self.ov.libraryKey(esc, 0, "", False), "no session: asks")
        self.assertEqual(asked, [1])
        self.s.connect_()
        self.assertTrue(self.ov.libraryKey(esc, 0, "", False), "with a session: asks")
        self.assertTrue(self.ov.libraryKey(esc, 0, "", True))      # auto-repeat: no second prompt
        self.assertEqual(asked, [1, 1])
        self.assertFalse(self.ov.leaving, "Esc in the library window doesn't touch the player")
        self.assertEqual(self.s.cmds("quit"), [])

    def test_no_fullscreen_playlist(self):
        """No playlist in fullscreen. P opens nothing; the
        window's playlist (next item, auto-advance) is untouched."""
        self.s.connect_()
        self.key("P")
        self.assertFalse(self.ov.tune_panel.mapped)
        self.assertFalse(hasattr(self.ov, "togglePlaylist"))
        self.assertNotIn("playlist", [i["id"] for i in self.ov.menuItems])
        self.s.set_status(paused=True)
        self.key("P")
        self.assertFalse(self.ov.tune_panel.mapped or self.ov.menu.mapped, "paused: P opens nothing either")

    DETAILS = {"details": [{"section": "Timing", "name": "Beam", "value": "On"},
                           {"section": "Timing", "name": "Missed refreshes", "value": "None"},
                           {"section": "File", "name": "File", "value": "/v/A.mkv"}]}

    def test_slash_opens_the_details_page_and_closes_it(self):
        self.s.answers["details"] = self.DETAILS
        self.s.connect_()
        for key in ("/", "F1"):
            self.key(key)
            self.assertTrue(self.ov.detailsShown and self.ov.details_panel.mapped)
            self.assertEqual([(s["title"], len(s["rows"])) for s in self.ov.detailSections],
                             [("Timing", 2), ("File", 1)])
            self.assertTrue(self.ov._details_timer.isActive())
            self.key(key)
            self.assertFalse(self.ov.detailsShown or self.ov._details_timer.isActive())
        n = len(self.s.cmds("details"))
        self.ov._details_reply(True, "", self.DETAILS)     # a late answer
        self.assertFalse(self.ov.detailsShown)
        self.assertEqual(len(self.s.cmds("details")), n, "nothing is asked while it is closed")

    def test_esc_closes_the_details_page_before_leaving(self):
        self.s.answers["details"] = self.DETAILS
        self.s.connect_()
        self.key("/")
        self.key("Escape")
        self.assertFalse(self.ov.detailsShown or self.ov.leaving)
        self.key("Escape")
        self.assertTrue(self.ov.leaving)

    def test_details_from_a_player_without_them_says_so(self):
        self.s.replies["details"] = (False, "unknown cmd details")
        self.s.connect_()
        self.key("/")
        self.assertFalse(self.ov.detailsShown or self.ov.details_panel.mapped)
        self.assertIn("unknown cmd", self.ov.toast)

    def test_details_close_with_the_player(self):
        self.s.answers["details"] = self.DETAILS
        self.s.connect_()
        self.key("/")
        self.s.end()
        self.assertFalse(self.ov.detailsShown or self.ov.details_panel.mapped or self.ov._details_timer.isActive())

    def test_disconnect_unmaps_everything(self):
        self.s.connect_()
        self.s.set_status(paused=True)
        self.key("T")
        self.assertTrue(self.ov.tune_panel.mapped)
        self.s.end()
        self.assertFalse(self.ov.bar.mapped or self.ov.tune_panel.mapped)
        self.assertFalse(self.ov.tuneMode)


class Mouse(Base):
    def click(self, button=1, x=1, y=1):
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "down", "button": button, "x": x, "y": y,
                                "timestamp_ns": time.monotonic_ns()})

    def test_batched_clicks_use_capture_time(self):
        # The real session parser emits a whole readyRead batch without a Qt
        # timer turn between messages. Capture times must distinguish separate
        # clicks from a double-click, even when their delivery is simultaneous.
        interval = QGuiApplication.styleHints().mouseDoubleClickInterval()
        self.ov._click_timer.setInterval(interval)
        for label, gap_ns, double in (("double", interval * 500_000, True),
                                      ("separate", (interval + 250) * 1_000_000, False),
                                      ("missing timestamp", None, False),
                                      ("backwards timestamp", -1_000_000, False)):
            with self.subTest(case=label):
                self.s.connect_()
                self.s.set_status(paused=False)
                self.s.sent.clear()
                messages = []
                for timestamp in (1_000_000_000, 1_000_000_000 + (gap_ns or 0)):
                    for kind in ("down", "up"):
                        ev = dict(ev="mouse", kind=kind, button=1, x=100, y=100)
                        if gap_ns is not None:
                            ev["timestamp_ns"] = timestamp + (1_000 if kind == "up" else 0)
                        messages.append(json.dumps(ev).encode() + b"\n")
                reader = PlayerSession("/nonexistent")
                reader._got_hello = True
                reader.mouseEvent.connect(self.ov.handle_mouse)
                reader._sock = Mock()
                reader._sock.readAll.return_value = b"".join(messages)
                reader._on_ready_read_from(reader._sock)
                if double:
                    self.assertEqual(self.s.cmds("quit"), [{"cmd": "quit"}])
                    self.assertEqual(self.s.cmds("pause"), [{"cmd": "pause", "paused": True}])
                else:
                    self.assertEqual(self.s.cmds("quit"), [], "separate presses must never leave")
                    self.assertTrue(spin(lambda: len(self.s.cmds("pause")) == 2, timeout=15))
                    self.assertEqual(self.s.cmds("pause"), [{"cmd": "pause"}, {"cmd": "pause"}])
                self.assertEqual(self.ov.leaving, double)
                reader.deleteLater()
                self.s.end()

    def test_default_click_interval_comes_from_platform(self):
        ov = OverlayController(self.b, keymap=K.build())
        self.assertEqual(ov._click_timer.interval(),
                         QGuiApplication.styleHints().mouseDoubleClickInterval())
        self.assertEqual(ov._click_timer.timerType(), Qt.TimerType.PreciseTimer)
        ov.deleteLater()

    def test_single_click_pauses_after_delay(self):
        self.s.connect_()
        self.click()
        spin(lambda: False, timeout=0.02)
        self.assertEqual(self.s.cmds("pause"), [], "not before the double-click window")
        self.assertTrue(spin(lambda: self.s.cmds("pause"), timeout=15))
        self.assertEqual(self.s.cmds("pause"), [{"cmd": "pause"}])
        self.assertFalse(self.ov.leaving)

    def test_double_click_uses_the_same_back_path_as_esc_and_l(self):
        for gesture in ("Escape", "L", "double-click"):
            for paused in (False, True):
                with self.subTest(gesture=gesture, paused=paused):
                    self.s.connect_()
                    self.s.set_status(paused=paused)
                    self.s.sent.clear()
                    raised = []

                    def on_raise():
                        raised.append(1)

                    self.ov.raiseLibrary.connect(on_raise)
                    saves = getattr(self.s, "saves", 0)
                    with patch.object(self.ov, "back_to_library", wraps=self.ov.back_to_library) as back:
                        if gesture == "double-click":
                            self.click()
                            self.click()
                        else:
                            self.key(gesture)
                        back.assert_called_once_with()
                    spin(lambda: False, timeout=0.15)
                    self.assertEqual(self.s.cmds("pause"), [] if paused else
                                     [{"cmd": "pause", "paused": True}], "no pause toggle")
                    self.assertEqual(self.s.cmds("quit"), [{"cmd": "quit"}])
                    self.assertEqual(self.s.saves, saves + 1)
                    self.assertEqual(self.s.cmds("fullscreen"), [])
                    self.assertTrue(self.ov.leaving)
                    self.assertFalse(self.ov.barShown or self.ov.menu.mapped or self.ov.tune_panel.mapped)
                    self.assertEqual(raised, [], "wait for the player to exit")
                    self.s.end()
                    self.assertEqual(raised, [1])
                    self.ov.raiseLibrary.disconnect(on_raise)

    def test_far_apart_clicks_are_two_single_clicks(self):
        self.s.connect_()
        self.click()
        self.click(x=QGuiApplication.styleHints().mouseDoubleClickDistance() + 10)
        self.assertTrue(spin(lambda: len(self.s.cmds("pause")) == 2, timeout=15))
        self.assertEqual(self.s.cmds("quit"), [])

    def test_right_click_cancels_picture_click_and_keeps_menu_behaviour(self):
        self.s.connect_()
        self.click()
        self.click(button=3, x=50, y=50)
        self.assertTrue(self.ov.menuShown)
        self.assertEqual(self.ov._menu_at, (50, 50))
        self.click(button=3, x=80, y=80)
        self.assertTrue(self.ov.menuShown)
        self.assertEqual(self.ov._menu_at, (80, 80))
        self.click()                           # dismiss only, no pending picture click
        self.assertFalse(self.ov.menuShown)
        self.assertFalse(self.ov._click_timer.isActive())
        self.click()                           # first new picture click
        self.assertTrue(spin(lambda: self.s.cmds("pause"), timeout=15))
        self.assertEqual(self.s.cmds("pause"), [{"cmd": "pause"}])
        self.assertEqual(self.s.cmds("quit"), [])

    def test_wheel_volume(self):
        self.s.connect_()
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "wheel", "dx": 0, "dy": 1})
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "wheel", "dx": 0, "dy": -1})
        self.assertEqual([c["level"] for c in self.s.cmds("volume")], [1.0, 0.95], "never past 100 %")

    def test_volume_up_stops_at_100(self):
        """Volume is capped at 1.0 (keys, wheel, session)."""
        self.s.connect_()
        for start in (0.9, 0.95, 1.0):
            self.s.set_status(volume=start)
            self.key("Up")
            self.s.mouseEvent.emit({"ev": "mouse", "kind": "wheel", "dx": 0, "dy": 1})
        self.assertEqual([c["level"] for c in self.s.cmds("volume")], [0.95, 1.0, 1.0, 1.0, 1.0, 1.0])
        # The real session clamps too, and a status of 1.5 (an old player) reads as 1.0.
        real = PlayerSession(FAKE_PLAYER)
        sent = []
        real.client._send = lambda cmd, callback=None, **kw: sent.append((cmd, kw))
        real.setVolume(1.5)
        real.setVolume(-1)
        self.assertEqual(sent, [("volume", {"level": 1.0}), ("volume", {"level": 0.0})])
        real._status = Status.from_wire({"volume": 1.5})
        self.assertEqual(real.volume, 1.0)


class Keys(Base):
    def test_tune_mode_gates_tune_keys(self):
        self.s.connect_()
        self.key("Q")
        self.assertEqual(self.s.cmds("tune"), [])
        self.key("A")
        self.assertEqual(self.s.cmds("audio_track"), [], "no track list: nothing sent")
        self.key("T")
        self.assertTrue(self.ov.tuneMode)
        self.key("Q")
        self.key("A")
        self.key("P")
        self.key("Backspace")
        self.assertEqual(self.s.cmds("tune"), [{"cmd": "tune", "code": 1}, {"cmd": "tune", "code": 2},
                                               {"cmd": "tune", "action": "save"},
                                               {"cmd": "tune", "action": "reset"}])
        self.assertTrue(self.ov.tune_panel.mapped, "P saves in tune mode, no playlist")
        self.key("T")
        self.assertFalse(self.ov.tuneMode)
        self.assertTrue(spin(lambda: not self.ov.tune_panel.mapped, timeout=15))

    def test_skip_opening_uses_nearby_next_chapter_once(self):
        self.s.connect_({"chapters": [{"start": 0}, {"start": 100}, {"start": 400}]})
        self.key("K", "ctrl")
        self.assertEqual(self.s.cmds("seek"), [{"cmd": "seek", "to": 100.0}])
        self.assertEqual(self.ov.toast, "skipped to chapter 2")
        self.key("K", "ctrl", repeat=True)
        self.assertEqual(len(self.s.cmds("seek")), 1)
        self.s.position = 100
        self.key("K", "ctrl")
        self.assertEqual(self.s.cmds("seek")[-1], {"cmd": "seek", "by": 90.0})
        self.assertEqual(self.ov.toast, "+90 s")

    def test_skip_opening_fallback_and_three_minute_boundary(self):
        for chapters, pos, target in (([], 30, None), ([{"start": 0}], 30, None),
                                       ([{"start": 210}], 30, 210),
                                       ([{"start": 210.01}], 30, None)):
            with self.subTest(chapters=chapters):
                self.s.connect_({"chapters": chapters})
                self.s.position = pos
                self.key("K", "ctrl")
                expected = {"cmd": "seek", "by": 90.0} if target is None else {"cmd": "seek", "to": target}
                self.assertEqual(self.s.cmds("seek")[-1], expected)
        self.ov.open_menu_at_pointer()
        self.ov.menuActivate("skip_opening")
        self.assertFalse(self.ov.menuShown)
        self.assertEqual(self.s.cmds("seek")[-1], {"cmd": "seek", "by": 90.0})

    @unittest.skipUnless(shutil.which("ffmpeg") and shutil.which("ffprobe"), "needs ffmpeg/ffprobe")
    def test_screenshot_action_after_long_hold_at_eof(self):
        clip = os.path.join(self.dir, "held final.mkv")
        raw = b"".join(bytes([v]) * 192 + bytes([128]) * 384 for v in (32, 80, 160, 220))
        subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "rawvideo", "-pixel_format", "yuv444p",
                        "-video_size", "16x12", "-framerate", "4", "-i", "pipe:0", "-c:v", "ffv1", clip],
                       input=raw, capture_output=True, check=True)
        self.s.connect_()
        self.s.path = clip
        self.s.set_status(eof=True, position=3600.0, duration=1.0)
        with patch.dict(os.environ, {"XDG_PICTURES_DIR": self.dir}):
            self.key("S", "ctrl")
            self.assertTrue(spin(lambda: not self.ov._screenshot.busy, timeout=15))
        name = "held final 01-00-00.000.png"
        self.assertEqual(self.ov.toast, "saved " + name)
        image = QImage(os.path.join(self.dir, "beamplay", name))
        self.assertEqual((image.width(), image.height()), (16, 12))
        self.assertEqual(image.pixelColor(8, 6).getRgb()[:3], (240, 240, 240))
        self.assertTrue(self.s.eof)
        self.assertEqual(self.s.position, 3600.0)
        self.assertEqual(self.s.cmds("seek"), [])

    def test_screenshot_keys_menu_and_hotkey_settings(self):
        from beamplay_ui.hotkeys import HotkeysController
        self.s.connect_()
        self.ov._screenshot.finished.emit("saved test.png")
        self.assertEqual(self.ov.toast, "saved test.png")
        with patch.object(self.ov._screenshot, "save") as save:
            self.key("S", "ctrl")
            self.key("S", "ctrl", repeat=True)
            save.assert_called_once_with("/v/a.mkv", 30.0)
            self.ov.open_menu_at_pointer()
            rows = {r["id"]: r for r in self.ov._menu_main()}
            self.assertEqual(rows["screenshot"]["key"], "Ctrl+S")
            self.assertEqual(rows["skip_opening"]["key"], "Ctrl+K")
            self.ov.menuActivate("screenshot")
            self.assertEqual(save.call_count, 2)
            self.key("T")
            self.key("S", "ctrl")
            self.key("K", "ctrl")
            self.assertEqual(save.call_count, 3)
            self.assertEqual(self.s.cmds("seek")[-1], {"cmd": "seek", "by": 90.0})
            settings = HotkeysController(os.path.join(self.dir, "keys.toml"))
            actions = {r["action"] for r in settings.rows}
            self.assertTrue({"screenshot", "skip_opening"} <= actions)
            for action, key in (("screenshot", Qt.Key.Key_F7), ("skip_opening", Qt.Key.Key_F8)):
                self.assertTrue(settings.capture(action, key.value, 0, "", True))
            self.ov.keymap = K.load(settings.path)
            self.key("F7")
            self.key("F8")
            self.assertEqual(save.call_count, 4)
            self.assertEqual(self.s.cmds("seek")[-1], {"cmd": "seek", "by": 90.0})

    def test_chapters_use_the_player_command(self):
        self.s.connect_({"presets": [], "chapters": [{"start": 50, "title": "B"},
                                                      {"start": 0, "title": "A"}, {"start": 80}]})
        self.assertEqual([c["start"] for c in self.ov.chapters], [0.0, 50.0, 80.0])
        self.key("PageDown")
        self.key("PageUp")
        self.assertEqual(self.s.cmds("chapter"), [{"cmd": "chapter", "by": 1}, {"cmd": "chapter", "by": -1}])
        self.assertEqual(self.s.cmds("seek"), [], "no local seek when the player does it")
        self.s.replies["chapter"] = (False, "no next chapter")
        self.key("PageDown")
        self.assertEqual(self.s.cmds("seek"), [], "a refusal stands")
        self.assertEqual((self.ov.chapterAt(10.0), self.ov.chapterAt(55.0), self.ov.chapterAt(90.0)),
                         ("A", "B", "Chapter 3"))

    def test_chapters_local_fallback_on_old_player(self):
        self.s.connect_({"presets": [], "chapters": [{"start": 50, "title": "B"},
                                                      {"start": 0, "title": "A"}, {"start": 80}]})
        self.s.replies["chapter"] = (False, "unknown cmd 'chapter'")
        self.s.position = 60.0
        self.key("PageDown")
        self.key("PageUp")
        self.s.position = 51.0                    # just into chapter B: back goes to A
        self.key("PageUp")
        self.assertEqual([c["to"] for c in self.s.cmds("seek")], [80.0, 50.0, 0.0])

    def test_no_chapters_is_noop(self):
        self.s.connect_()
        self.s.replies["chapter"] = (False, "no chapters")
        self.key("PageDown")
        self.assertEqual(self.s.cmds("seek"), [])
        self.assertEqual(self.ov.chapters, [])

    def test_tune_panel_values_and_steps(self):
        cfg = {"beam_sigma": "0.32", "beam_bloom": "0.1", "mask_size": "2", "white_nits": "120"}
        self.ov._config_text = lambda k: cfg.get(k, "")
        self.s.connect_()
        self.s.set_status(white_nits=110.0)
        self.key("T")
        self.assertEqual((self.ov.tuneMode, self.ov.tune_panel.mapped), (True, True))
        rows = {r["key"]: r for r in self.ov.tuneRows}
        self.assertEqual(rows["beam_sigma"]["text"], "≈ 0.32")
        self.assertEqual(rows["white_nits"]["text"], "110", "status white_nits is exact")
        self.assertEqual(rows["phosphor_decay"]["text"], "start", "no config value: steps")
        self.assertTrue(self.ov.tuneNote)
        # Keys typed into the panel (Qt codes) still run the tune keymap.
        self.assertTrue(self.ov.qtKey(Qt.Key.Key_Q.value, 0, "q", False))
        self.assertEqual(self.s.cmds("tune")[-1], {"cmd": "tune", "code": 1})
        self.assertEqual({r["key"]: r for r in self.ov.tuneRows}["beam_sigma"]["text"], "≈ 0.34")
        self.s.set_status(message="BEAM WIDTH 0.34")
        self.assertEqual({r["key"]: r for r in self.ov.tuneRows}["beam_sigma"]["text"], "0.34")
        self.ov.tuneStep(5, -1)              # phosphor decay down
        self.assertEqual(self.s.cmds("tune")[-1], {"cmd": "tune", "code": 12})
        self.assertEqual({r["key"]: r for r in self.ov.tuneRows}["phosphor_decay"]["text"], "-1 step")
        # Slider: repeated steps to the target (grille size 2 -> 5 = 3 x code 7).
        n = len(self.s.cmds("tune"))
        self.ov.tuneTo(3, 5.0)
        self.assertEqual(self.s.cmds("tune")[n:], [{"cmd": "tune", "action": "step", "code": 7}] * 3)
        self.ov.tuneTo(5, 0.3)               # unknown value: sliders can't, steppers can
        self.assertEqual(len(self.s.cmds("tune")), n + 3)
        self.ov.tuneReset()
        self.assertEqual(self.s.cmds("tune")[-1], {"cmd": "tune", "action": "reset"})
        self.assertEqual({r["key"]: r for r in self.ov.tuneRows}["mask_size"]["text"], "≈ 2")
        self.ov.tuneSave()
        self.assertEqual(self.s.cmds("tune")[-1], {"cmd": "tune", "action": "save"})
        # Forwarded arrows drive the knobs: Down picks bloom, Right steps it up.
        self.key("Down")
        self.assertEqual(self.ov.tuneIndex, 1)
        self.key("Right")
        self.assertEqual(self.s.cmds("tune")[-1], {"cmd": "tune", "code": 3})
        self.assertEqual(self.s.cmds("volume"), [], "arrows went to the knobs")
        # Pausing keeps the tune panel; T closes it and leaves tune mode, and
        # nothing replaces it (no pause panel): the arrows are volume again.
        self.s.set_status(paused=True)
        self.assertTrue(self.ov.tune_panel.mapped)
        self.key("T")
        self.assertFalse(self.ov.tuneMode)
        self.assertTrue(spin(lambda: not self.ov.tune_panel.mapped, timeout=15))
        self.key("Down")
        self.assertEqual(len(self.s.cmds("volume")), 1, "out of tune mode, Down is volume")
        # Esc from the tune panel closes it and goes back to the library.
        self.key("T")
        self.key("Escape")
        self.assertFalse(self.ov.tuneMode)
        self.assertTrue(spin(lambda: not self.ov.tune_panel.mapped, timeout=15))
        self.assertTrue(self.ov.leaving)
        self.assertEqual(self.s.cmds("quit"), [{"cmd": "quit"}])

    def test_status_ticks_coalesced(self):
        self.s.connect_()
        n = []
        self.ov.changed.connect(lambda: n.append(1))
        for i in range(10):
            self.s.set_status(position=30.0 + i * 0.1, fph="5/2", crt_hz=96.0)
        self.assertLessEqual(len(n), 1, "unchanged readouts don't re-notify QML 10x/s")

    def test_keymap_reloads_live(self):
        path = os.path.join(self.dir, "cfg", "beamplay", "keys.toml")
        ov = OverlayController(self.b, keys_path=path, watch_keys=True, **FAST)
        self.s.connect_()
        self.assertEqual(ov.keymap.lookup("H"), None)
        K.save_user({"seek_back": ["H"]}, path)
        self.assertTrue(spin(lambda: ov.keymap.lookup("H") == "seek_back", timeout=10))
        self.assertIsNone(ov.keymap.lookup("Left"), "the action's defaults are replaced")

    def test_track_cycle_and_unsupported(self):
        p = touch(os.path.join(self.dir, "v", "a.mkv"))
        st = os.stat(p)
        self.lib.ensure_file(p, st.st_size, st.st_mtime)
        self.lib.set_probe(p, st.st_size, st.st_mtime, 100.0, {
            "audio_tracks": [{"index": 0, "lang": "jpn"}, {"index": 1, "lang": "eng"}],
            "subtitle_tracks": [{"index": 0, "lang": "eng"}],
            "chosen": {"audio_track": 0, "subtitle_track": 0}})
        self.s.path = p
        self.s.connect_()
        self.assertEqual((self.ov._track_text("audio"), self.ov._track_text("sub")), ("jpn 1/2", "eng 1/1"))
        self.key("A")
        self.key("S")
        self.key("S")
        self.assertEqual(self.s.cmds("audio_track"), [{"cmd": "audio_track", "index": 1}])
        self.assertEqual(self.s.cmds("sub_track"), [{"cmd": "sub_track", "index": None},
                                                   {"cmd": "sub_track", "index": 0}])
        self.assertEqual(self.ov._track_text("audio"), "eng 2/2")
        self.s.replies.pop("audio_track", None)
        self.s.replies["audio_track"] = (False, "unsupported")
        self.key("A")
        self.assertIn("isn't supported", self.ov.toast)
        self.assertEqual(self.ov._track_text("audio"), "eng 2/2")
        self.assertTrue(spin(lambda: self.ov.toast == "", timeout=15))

    def test_track_text_titles_status_and_bitmap_skip(self):
        p = touch(os.path.join(self.dir, "v", "b.mkv"))
        st = os.stat(p)
        subs = [{"index": i, "lang": "eng", "title": t, "bitmap": b} for i, (t, b) in enumerate([
            ("Full", False), ("PGS", True), ("Signs", False), ("", False), ("Stylized Subtitles", False),
            ("VobSub", True), ("Commentary", False), ("Karaoke", False)])]
        self.lib.ensure_file(p, st.st_size, st.st_mtime)
        self.lib.set_probe(p, st.st_size, st.st_mtime, 100.0, {
            "audio_tracks": [{"index": 0, "lang": "jpn", "title": "Stereo"}],
            "subtitle_tracks": subs, "chosen": {"audio_track": 0, "subtitle_track": 0}})
        self.s.path = p
        self.s.connect_()
        self.assertEqual(self.ov._track_text("audio"), "jpn · Stereo 1/1")
        self.s.set_status(sub_track=4)                 # status is authoritative
        self.assertEqual(self.ov._track_text("sub"), "eng · Stylized Subtitles 5/8")
        self.s.set_status(sub_track=None)
        self.assertEqual(self.ov._track_text("sub"), "off")
        self.s.set_status(sub_track=0)
        order = []
        for _ in range(7):
            self.key("S")
            order.append(self.s.cmds("sub_track")[-1]["index"])
        self.assertEqual(order, [2, 3, 4, 6, 7, None, 0], "bitmap tracks skipped, off included")
        # A switch that hasn't landed yet isn't undone by an older status.
        self.s.set_status(sub_track=6)
        self.assertEqual(self.ov._track_text("sub"), "eng · Full 1/8")

    def test_next_item_only_at_eof_loads(self):
        root = os.path.join(self.dir, "show")
        for n in ("e1.mkv", "e2.mkv"):
            touch(os.path.join(root, n))
        self.b.queue_autoload(os.path.join(root, "e1.mkv"))
        self.s.path = os.path.join(root, "e1.mkv")
        self.s.connect_()
        self.key("Return")
        self.assertEqual(self.s.cmds("load"), [])
        self.s.set_status(eof=True)
        self.key("Return")
        self.assertEqual([c["path"] for c in self.s.cmds("load")], [os.path.join(root, "e2.mkv")])
        self.assertEqual(self.s.cmds("quit"), [], "no restart: the window stays")
        self.assertEqual(self.b.playlist.current, 1)
        self.assertEqual(self.s.path, os.path.join(root, "e2.mkv"))

    def test_next_item_falls_back_to_restart_when_load_refused(self):
        root = os.path.join(self.dir, "show")
        for n in ("e1.mkv", "e2.mkv"):
            touch(os.path.join(root, n))
        self.b.queue_autoload(os.path.join(root, "e1.mkv"))
        self.s.connect_()
        self.s.replies["load"] = (False, "unsupported")
        self.s.set_status(eof=True)
        self.key("Return")
        self.assertEqual(len(self.s.cmds("quit")), 1)
        self.assertEqual(self.b.playlist.current, 1)
        self.s.end()
        self.assertTrue(spin(lambda: getattr(self.s, "started", None), timeout=15))
        self.assertEqual(self.s.started[0], os.path.join(root, "e2.mkv"))

    def test_library_window_keys(self):
        self.assertFalse(self.ov.libraryKey(Qt.Key.Key_Space.value, 0, " ", False), "no player: ignored")
        self.s.connect_()
        self.assertTrue(self.ov.libraryKey(Qt.Key.Key_Space.value, 0, " ", False))
        self.assertEqual(self.s.cmds("pause"), [{"cmd": "pause"}])
        self.ov.libraryKey(Qt.Key.Key_Escape.value, 0, "", False)
        self.assertEqual(self.s.cmds("quit"), [], "never quits from the library")

    def test_repeat_does_not_retoggle(self):
        self.s.connect_()
        self.key("Space", repeat=True)
        self.key("Left", repeat=True)
        self.assertEqual(self.s.cmds("pause"), [])
        self.assertEqual(len(self.s.cmds("seek")), 1)

    def test_qt_key_names(self):
        self.assertEqual(K.canon_key(qt_key_name(Qt.Key.Key_PageUp.value)), "pageup")
        self.assertEqual(K.canon_key(qt_key_name(Qt.Key.Key_Return.value)), "enter")
        self.assertEqual(K.canon_key(qt_key_name(Qt.Key.Key_Escape.value)), "esc")
        self.assertEqual(K.canon_key(qt_key_name(Qt.Key.Key_BracketLeft.value)), "[")
        self.assertEqual(K.canon_key(qt_key_name(Qt.Key.Key_Backtab.value)), "tab")
        mods = (Qt.KeyboardModifier.ShiftModifier | Qt.KeyboardModifier.KeypadModifier).value
        self.assertEqual(qt_mods(mods), ["shift"])


class Navigation(Base):
    """Forwarded keys drive whatever is open: the menu, else the tune knobs in
    tune mode, else the bar actions. Nothing has keyboard focus."""

    def setUp(self):
        super().setUp()
        self.root = root = os.path.join(self.dir, "lib")
        self.eps = [touch(os.path.join(root, "show", f"e{i}.mkv")) for i in (1, 2, 3)]
        self.other = touch(os.path.join(root, "zz", "x.mkv"))
        self.b.queue_autoload(self.eps[0])
        self.s.path = self.eps[0]

    def test_priority_menu_then_bar(self):
        self.s.connect_()
        self.key("Down")
        self.assertEqual(self.s.cmds("volume")[-1]["level"], 0.95, "nothing open: the bar action")
        self.s.set_status(paused=True)
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "down", "button": 3, "x": 50, "y": 50})
        self.assertTrue(self.ov.menuShown)
        first = self.ov.menuIndex
        self.assertEqual(self.ov.menuItems[first]["id"], "pause")
        self.key("Down")
        self.assertEqual(self.ov.menuItems[self.ov.menuIndex]["id"], "audio", "separators skipped")
        self.assertEqual(len(self.s.cmds("volume")), 1, "the menu has the keys")
        # Right enters the submenu, Left leaves it, Enter runs an item.
        self.key("Down")
        self.key("Down")                                  # timing
        self.key("Right")
        self.assertEqual((self.ov.menuSub, self.ov.menuInSub), ("timing", True))
        sub = self.ov.menuSubItems
        self.assertEqual(sub[self.ov.menuSubIndex]["id"], "audio_offset_down")
        self.key("Return")
        self.assertEqual(self.s.cmds("audio_offset")[-1], {"cmd": "audio_offset", "by": -0.01})
        self.assertTrue(self.ov.menuShown, "nudging keeps the menu open")
        self.key("Left")
        self.assertEqual((self.ov.menuSub, self.ov.menuInSub), ("", False))
        # Esc with the menu open closes the menu, and that's all.
        self.key("Escape")
        self.assertFalse(self.ov.menuShown)
        self.assertEqual(self.s.cmds("fullscreen"), [])
        self.assertEqual(self.s.cmds("quit"), [], "that Esc only closed the menu")
        # Menu closed, still paused: the arrows are the bar actions again.
        self.key("Down")
        self.assertEqual(len(self.s.cmds("volume")), 2)
        self.key("Return", "shift")
        self.assertEqual(self.s.cmds("load"), [], "Shift+Enter is nothing while paused")

    def test_menu_hover_and_click(self):
        self.s.connect_()
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "down", "button": 3, "x": 50, "y": 50})
        ids = [i["id"] for i in self.ov.menuItems]
        self.ov.menuHover(False, ids.index("timing"))
        self.assertEqual((self.ov.menuSub, self.ov.menuInSub), ("timing", False))
        self.ov.menuHover(True, 2)
        self.assertTrue(self.ov.menuInSub)
        self.ov.menuClick(True, 3)
        self.assertEqual(self.s.cmds("audio_offset")[-1], {"cmd": "audio_offset", "by": 0.01})
        self.assertNotIn("playlist", ids, "no fullscreen playlist item")
        self.ov.menuClick(False, ids.index("playlist_next"))
        self.assertFalse(self.ov.menuShown)
        self.assertFalse(self.ov.tune_panel.mapped)


class ThroughFakePlayer(unittest.TestCase):
    """Forwarded `key` events -> commands the fake player actually receives."""

    def test_forwarded_keys_reach_the_player(self):
        qapp()
        d = tmpdir()
        env = dict(os.environ)
        log = os.path.join(d, "cmds.jsonl")
        os.environ.update({"FAKE_MODE": "normal", "FAKE_DURATION": "100", "FAKE_LOG": log,
                           "FAKE_CHAPTERS": json.dumps([{"start": 0, "title": "A"},
                                                        {"start": 40, "title": "B"}])})
        lib = Library(os.path.join(d, "library.db"))
        b = Backend(lib, binary="/nonexistent", session_factory=lambda _b: PlayerSession(FAKE_PLAYER, connect_timeout=30, retry_ms=20))
        ov = OverlayController(b, keymap=K.build(), **FAST)
        try:
            video = touch(os.path.join(d, "v", "ep1.mkv"))
            b.open(video)
            s = b.session
            self.assertTrue(spin(lambda: s.connected, timeout=15))
            for key, mods in (("Space", []), ("Right", ["shift"]), ("]", []), ("M", []),
                              ("T", []), ("W", []), ("T", []), ("W", []), ("PageDown", [])):
                s.keyEvent.emit({"ev": "key", "key": key, "mods": mods, "repeat": False})
            self.assertTrue(spin(lambda: s.paused and s.muted, timeout=15))
            self.assertTrue(spin(lambda: s.status.audio_offset > 0.009, timeout=15))
            s.mouseEvent.emit({"ev": "mouse", "kind": "move", "x": 3, "y": 3})
            spin(lambda: False, timeout=0.3)

            with open(log) as f:
                cmds = [{k: v for k, v in json.loads(l).items() if k != "id"} for l in f]
            for want in ({"cmd": "pause"}, {"cmd": "seek", "by": 60.0},
                         {"cmd": "audio_offset", "by": 0.01}, {"cmd": "mute"},
                         {"cmd": "tune", "code": 3}, {"cmd": "chapter", "by": 1},
                         {"cmd": "cursor", "visible": True}):
                self.assertIn(want, cmds)
            self.assertEqual(sum(1 for c in cmds if c["cmd"] == "tune"), 1, "W outside tune mode sends nothing")
            self.assertFalse(ov.tune_panel.mapped, "paused: only the bar")

            # Esc arrives as an ordinary key (control mode) while paused:
            # position saved, `quit`, then the library window once the player
            # has exited.
            raised = []
            ov.raiseLibrary.connect(lambda: raised.append(1))
            s.setPaused(False)
            self.assertTrue(spin(lambda: not s.paused, timeout=15))
            spin(lambda: False, timeout=0.5)
            s.setPaused(True)
            self.assertTrue(spin(lambda: s.paused, timeout=15))
            pos = s.position
            s.keyEvent.emit({"ev": "key", "key": "Escape", "mods": [], "repeat": False})
            self.assertTrue(spin(lambda: not s.running, timeout=15), "Esc quits the player")
            self.assertEqual(raised, [1])
            self.assertTrue(spin(lambda: not (ov.bar.mapped or ov.tune_panel.mapped or ov.menu.mapped), timeout=15))
            row = lib.file(video)
            self.assertGreater(row.last_position, 0.0, "remembers the spot")
            self.assertAlmostEqual(row.last_position, pos, delta=0.5)
            with open(log) as f:
                sent = [json.loads(l)["cmd"] for l in f]
            self.assertNotIn("fullscreen", sent)
            self.assertEqual(sent[-1], "quit")
            # Play resumes there with --start.
            b.playCurrent()
            self.assertTrue(spin(lambda: s.connected, timeout=15))
            self.assertAlmostEqual(s.position, pos, delta=1.0)
            self.assertFalse(ov.leaving)

            # Window close / Alt+F4 on the library -> aboutToQuit -> shutdown:
            # the player stops and the position is saved.
            pos = s.position
            b.shutdown()
            self.assertFalse(s.running)
            row = lib.file(video)
            self.assertIsNotNone(row)
            self.assertGreater(row.last_position, 0.0)
            self.assertAlmostEqual(row.last_position, pos, delta=1.0)
        finally:
            b.shutdown()
            lib.close()
            os.environ.clear()
            os.environ.update(env)


if __name__ == "__main__":
    unittest.main()


class StatusView(Base):
    def test_fallback_tracks_nulls_and_replaced_status(self):
        self.s.hello = {"fph": "5/2", "beam": True, "audio_track": 2,
                        "sub_track": 1, "source": {"set": {"deband": True}}}
        self.s.status = Status.from_wire({"beam": False, "sub_track": None})
        view = self.ov._player_status
        self.assertEqual(view.fph, "5/2")
        self.assertFalse(view.beam)
        self.assertIsNone(view.sub_track)
        self.assertEqual(view.audio_track, 2)
        # A hello dictionary may be changed in place by an older adapter.
        self.s.hello["fph"] = "2/1"
        self.assertEqual(self.ov._player_status.fph, "2/1")
        self.s.hello["source"]["set"]["deband"] = False
        self.assertFalse(self.ov._player_status.source["set"]["deband"])
        self.s.hello["source"] = {"set": {"deflicker": 1}}
        self.assertEqual(self.ov._player_status.source, {"set": {"deflicker": 1}})
        self.s.status = self.s.status.merged({"audio_track": 0, "fph": "3/1"})
        self.assertEqual(self.ov._player_status.audio_track, 0)
        self.assertEqual(self.ov._player_status.fph, "3/1")
        self.s.status, self.s.hello = Status(), {}
        self.assertFalse(self.ov._player_status)
