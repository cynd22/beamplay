"""Hotkeys page controller, and the "Overhead" rules: nice levels, the library
window's throttled now-playing bar."""

import json
import os
import subprocess
import sys
import tomllib
import unittest

from helpers import FAKE_PLAYER, HERE, UI_DIR, qapp, spin, tmpdir, touch

from PySide6.QtCore import QObject, Qt, QUrl

from beamplay_ui import keymap as K
from beamplay_ui.hotkeys import HotkeysController


class Hotkeys(unittest.TestCase):
    def setUp(self):
        qapp()
        self.path = os.path.join(tmpdir(), "beamplay", "keys.toml")
        self.hk = HotkeysController(self.path)

    def written(self):
        with open(self.path, "rb") as f:
            return tomllib.load(f)

    def row(self, action):
        return next(r for r in self.hk.rows if r["action"] == action)

    def test_lists_every_action_with_defaults(self):
        self.assertEqual({r["action"] for r in self.hk.rows}, set(K.ACTIONS))
        self.assertEqual(self.row("pause")["keys"], ["Space"])
        self.assertTrue(self.row("pause")["isDefault"])

    def test_rebind_writes_keys_toml_that_round_trips(self):
        self.assertTrue(self.hk.capture("pause", Qt.Key.Key_K.value, 0, "k", True))
        self.assertEqual(self.written(), {"pause": ["K"]})
        self.assertTrue(self.hk.capture("seek_back", Qt.Key.Key_J.value,
                                        Qt.KeyboardModifier.ShiftModifier.value, "J", False))
        km = K.load(self.path)
        self.assertEqual(km.errors, [])
        self.assertEqual(km.lookup("K"), "pause")
        self.assertIsNone(km.lookup("Space"))
        self.assertEqual(km.lookup("J", ["shift"]), "seek_back")
        self.assertEqual(km.lookup("Left"), "seek_back", "added, not replaced")
        self.assertEqual(K.conflicts(km), [])

    def test_conflict_asks_then_moves(self):
        self.assertFalse(self.hk.bind("pause", "M"))           # M is mute's
        self.assertIn("Mute", self.hk.pending)
        self.assertFalse(os.path.exists(self.path), "nothing written before the answer")
        self.hk.cancel()
        self.assertEqual(self.hk.pending, "")
        self.assertFalse(self.hk.bind("pause", "M"))
        self.assertTrue(self.hk.confirm())
        km = K.load(self.path)
        self.assertEqual(km.errors, [])
        self.assertEqual(km.lookup("M"), "pause")
        self.assertEqual(km.keys_for("mute"), [])
        self.assertEqual(self.hk.conflicts(), [])

    def test_tables_are_separate(self):
        # A is audio_track_next (normal) and beam width down (tune): no conflict
        # when tune keys use a chord only the normal table has.
        self.assertTrue(self.hk.bind("tune_beam_width_up", "B"))
        self.assertEqual(K.load(self.path).lookup("B", (), tune_mode=True), "tune_beam_width_up")
        self.assertEqual(K.load(self.path).lookup("B"), "beam")
        self.assertFalse(self.hk.bind("tune_mode", "B"), "tune_mode lives in both tables")

    def test_esc_is_fixed_to_back(self):
        """Esc can't be unbound from back or given to another action."""
        self.assertEqual(self.row("back")["fixed"], ["Esc"])
        self.assertEqual(self.row("pause")["fixed"], [])
        self.assertTrue(self.hk.capture("pause", Qt.Key.Key_Escape.value, 0, "", True))
        self.assertIn("always means", self.hk.message)
        self.assertEqual(self.hk.pending, "")
        self.assertFalse(os.path.exists(self.path), "nothing written")
        self.hk.unbind("back", "Esc")
        self.assertEqual(self.row("back")["keys"], ["Esc"])
        self.assertTrue(self.hk.bind("back", "Q"))                 # replace: Esc stays
        self.assertEqual(self.row("back")["keys"], ["Esc", "Q"])
        km = K.load(self.path)
        self.assertEqual((km.lookup("Esc"), km.lookup("Q"), km.errors), ("back", "back", []))
        self.hk.unbind("back", "Q")
        self.assertEqual(self.written(), {})

    def test_reset_action_and_all(self):
        self.hk.bind("pause", "K")
        self.hk.resetAction("pause")
        self.assertTrue(self.row("pause")["isDefault"])
        self.assertEqual(self.written(), {})
        self.hk.bind("mute", "Space")
        self.hk.confirm()
        self.hk.resetAction("pause")                 # Space is mute's now: stays there
        self.assertEqual(self.row("pause")["keys"], [])
        self.hk.resetAll()
        self.assertEqual(self.written(), {})
        self.assertEqual(self.row("pause")["keys"], ["Space"])


class NiceLevels(unittest.TestCase):
    def test_shell_at_nice_5_player_at_nice_0(self):
        """In a child Python (never renice the test process): the launcher thread
        forks the player at the original nice although the shell renices itself."""
        script = (
            "import os, sys, time\n"
            f"sys.path.insert(0, {str(UI_DIR)!r})\n"
            "os.environ['QT_QPA_PLATFORM'] = 'offscreen'\n"
            "from PySide6.QtCore import QCoreApplication\n"
            "from beamplay_ui import spawn, app\n"
            "base = os.nice(0)\n"
            "spawn.start_launcher()\n"
            "shell = app.lower_own_priority()\n"
            "qa = QCoreApplication([])\n"
            "p = spawn.Process()\n"
            "codes = []\n"
            "p.finished.connect(lambda c, _x: codes.append(c))\n"
            "p.start(sys.executable, ['-c', 'import os,sys; sys.stderr.write(str(os.nice(0)))'])\n"
            "end = time.monotonic() + 20\n"
            "while not codes and time.monotonic() < end:\n"
            "    qa.processEvents(); time.sleep(0.01)\n"
            "child = int(p.readAllStandardError() or b'-99')\n"
            "print(base, shell, child, codes)\n")
        out = subprocess.run([sys.executable, "-I", "-c", script], capture_output=True, text=True, timeout=60)
        self.assertEqual(out.returncode, 0, out.stderr)
        base, shell, child, codes = out.stdout.split(" ", 3)
        self.assertEqual(int(shell), max(int(base), 5))
        self.assertEqual(int(child), int(base), "the player must not inherit the shell's nice")
        self.assertEqual(codes.strip(), "[0]")


class LibraryBarThrottle(unittest.TestCase):
    """Main.qml's now-playing bar follows status at most once a second while
    the library window isn't active."""

    def test_inactive_window_updates_once_a_second(self):
        from PySide6.QtCore import QtMsgType, qInstallMessageHandler
        from beamplay_ui.app import MAIN_QML, AsyncLoader, make_engine
        from beamplay_ui.backend import Backend
        from beamplay_ui.db import Library
        from beamplay_ui.session import PlayerSession
        qapp()
        d = tmpdir()
        env = dict(os.environ)
        os.environ.update({"FAKE_MODE": "normal", "FAKE_DURATION": "1000",
                           "FAKE_CHAPTERS": json.dumps([{"start": 0, "title": "Intro"},
                                                        {"start": 500, "title": "Part B"}])})
        lib = Library(os.path.join(d, "library.db"))
        backend = Backend(lib, binary=os.path.join(d, "nobin"), session_factory=lambda _b: PlayerSession(FAKE_PLAYER, connect_timeout=20, retry_ms=20))
        engine = make_engine(backend)
        res = {}
        loader = AsyncLoader(engine, QUrl.fromLocalFile(str(MAIN_QML)), lambda o, e: res.update(obj=o, errs=e))
        try:
            self.assertTrue(spin(lambda: "obj" in res, timeout=30))
            self.assertEqual(res["errs"], [])
            win = res["obj"]
            backend.open(touch(os.path.join(d, "v", "ep1.mkv")))
            s = backend.session
            self.assertTrue(spin(lambda: s.connected, timeout=30))
            bar = win.findChild(QObject, "librarySeek").parent()
            while bar is not None and bar.property("syncs") is None:
                bar = bar.parent()
            self.assertIsNotNone(bar)
            self.assertEqual([c["title"] for c in bar.property("chapters")], ["Intro", "Part B"])
            statuses = []
            s.statusChanged.connect(lambda: statuses.append(1))
            # Offscreen windows count as active; force each state.
            bar.setProperty("windowActive", False)
            n0, s0 = bar.property("syncs"), len(statuses)
            spin(lambda: False, timeout=2.5)
            syncs = bar.property("syncs") - n0
            self.assertGreater(len(statuses) - s0, 12, "the fake sends ~10 status/s")
            self.assertLessEqual(syncs, 4, f"{syncs} updates in 2.5 s while inactive")
            self.assertGreaterEqual(syncs, 1)
            bar.setProperty("windowActive", True)
            n0, s0 = bar.property("syncs"), len(statuses)
            spin(lambda: False, timeout=1.0)
            self.assertGreaterEqual(bar.property("syncs") - n0, (len(statuses) - s0) // 2,
                                    "active: follows status")
        finally:
            engine._extras.shutdown()
            backend.shutdown()
            if res.get("obj") is not None:
                res["obj"].setProperty("visible", False)
            _KEEP.append((engine, res.get("obj"), loader))
            spin(lambda: False, timeout=0.1)
            lib.close()
            os.environ.clear()
            os.environ.update(env)


_KEEP = []

if __name__ == "__main__":
    unittest.main()
