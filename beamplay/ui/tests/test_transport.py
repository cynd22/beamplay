"""Previous / next / play-pause and the beam control: the semantics shared by
Shift+N / N, the bar's transport buttons and the menu (overlay_input.py), and
the bar's beam control state (overlay_bar.py). The QML side (buttons, icon,
clicks, tips) is in test_bar.py. Stub session, offscreen."""

import os
import unittest
from unittest.mock import patch

from helpers import qapp, spin, tmpdir, touch

from beamplay_ui import keymap as K
from beamplay_ui import overlay_input
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.overlay import OverlayController
from beamplay_ui.overlay_input import PREV_RESTART_S
from test_overlay import FAST, StubSession


class TransportBase(unittest.TestCase):
    def setUp(self):
        qapp()
        self.dir = tmpdir()
        self.lib = Library(os.path.join(self.dir, "library.db"))
        self.s = StubSession()
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: self.s)
        self.ov = OverlayController(self.b, keymap=K.build(), **FAST)
        folder = os.path.join(self.dir, "Show")
        self.eps = [touch(os.path.join(folder, f"ep{i}.mkv")) for i in (1, 2, 3)]
        self.b.queue_autoload(self.eps[0])
        self.s.path = self.eps[0]
        self.s.connect_()

    def tearDown(self):
        self.b.shutdown()
        spin(lambda: False, timeout=0.02)
        self.lib.close()

    def at(self, i, position):
        """Item i is playing, `position` seconds in."""
        if self.b.playlist.current != i:
            self.b.go_to(i)
        self.s.set_status(position=float(position))
        self.s.sent.clear()

    def shift_n(self):
        self.s.keyEvent.emit({"ev": "key", "key": "N", "mods": ["shift"], "repeat": False})

    def loads(self):
        return [c["path"] for c in self.s.cmds("load")]

    def seeks(self):
        return self.s.cmds("seek")


class Previous(TransportBase):
    def test_well_into_the_item_restarts_it_first(self):
        self.at(1, 45.0)
        self.assertTrue(self.ov.prevRestarts)
        self.shift_n()
        self.assertEqual(self.seeks(), [{"cmd": "seek", "to": 0.0}], "back to the start")
        self.assertEqual(self.loads(), [], "no other item")
        self.assertEqual(self.b.playlist.current, 1)
        # Status hasn't caught up with the seek yet (still 45 s): a second
        # press right after still counts as at the start, so it goes back.
        self.assertFalse(self.ov.prevRestarts)
        self.shift_n()
        self.assertEqual(self.loads(), [self.eps[0]], "second press: the previous item")
        self.assertEqual(self.b.playlist.current, 0)

    def test_near_the_start_goes_to_the_previous_item(self):
        self.at(1, PREV_RESTART_S - 1.0)
        self.assertFalse(self.ov.prevRestarts)
        self.shift_n()
        self.assertEqual(self.seeks(), [], "no restart")
        self.assertEqual(self.loads(), [self.eps[0]])
        self.assertEqual(self.s.cmds("load")[-1]["start"], 0.0, "from its remembered spot (none here)")

    def test_previous_item_resumes_at_its_remembered_spot(self):
        st = os.stat(self.eps[0])
        self.lib.set_probe(self.eps[0], st.st_size, st.st_mtime, 1400.0, {})
        self.lib.set_position(self.eps[0], 300.0)
        self.at(1, 1.0)
        self.ov.runAction("playlist_prev")           # the bar's button: same path
        self.assertEqual(self.s.cmds("load")[-1]["path"], self.eps[0])
        self.assertEqual(self.s.cmds("load")[-1]["start"], 300.0)

    def test_no_previous_item_restarts(self):
        self.at(0, 50.0)
        self.assertTrue(self.ov.prevRestarts)
        self.shift_n()
        self.assertEqual(self.seeks(), [{"cmd": "seek", "to": 0.0}])
        self.assertEqual(self.ov.toast, "", "a plain restart says nothing")
        self.s.set_status(position=0.5)
        self.assertTrue(self.ov.prevRestarts, "still nothing before it")
        self.shift_n()
        self.assertEqual(len(self.seeks()), 2, "at the start: the start again")
        self.assertEqual(self.loads(), [])
        self.assertEqual(self.ov.toast, "Start of the playlist")

    def test_restart_counts_as_the_start_only_briefly(self):
        t = [1000.0]
        with patch.object(overlay_input.time, "monotonic", lambda: t[0]):
            self.at(1, 45.0)
            self.shift_n()
            self.assertEqual(len(self.seeks()), 1)
            t[0] += PREV_RESTART_S + 0.5
            self.s.set_status(position=45.0)      # e.g. sought forward again
            self.assertTrue(self.ov.prevRestarts)
            self.shift_n()
            self.assertEqual(len(self.seeks()), 2, "restarts again, no jump back")
            self.assertEqual(self.loads(), [])

    def test_another_seek_drops_the_restart_marker(self):
        # Restart, then seek forward within 3 s (the strip, an arrow key, a
        # chapter): previous restarts again, it doesn't jump back an item.
        for move in (lambda: self.s.seekTo(600.0), lambda: self.s.seekBy(10.0),
                     lambda: self.ov.chapter(1)):
            self.s.seekTo(45.0)                   # (drops the last round's marker)
            self.at(1, 45.0)
            self.shift_n()
            self.assertFalse(self.ov.prevRestarts, "just restarted: at the start")
            move()
            self.assertTrue(self.ov.prevRestarts, "sought away: no longer at the start")
            self.s.sent.clear()
            self.shift_n()
            self.assertEqual(self.seeks(), [{"cmd": "seek", "to": 0.0}])
            self.assertEqual(self.loads(), [])
            self.assertEqual(self.b.playlist.current, 1)

    def test_previous_while_a_move_is_on_its_way_goes_back(self):
        # 40 min into ep2, N, then Shift+N before ep3's `loaded`: position and
        # path are still ep2's; previous must go back to ep2, not seek ep3 to 0.
        pending = []
        self.at(1, 2400.0)
        self.b.before_switch = pending.append     # the load waits (e.g. a still)
        self.ov.runAction("playlist_next")
        self.assertEqual(self.b.playlist.current, 2)
        self.assertEqual(self.s.path, self.eps[1], "still ep2 as far as the player says")
        self.assertFalse(self.ov.prevRestarts, "previous would go back")
        self.shift_n()
        self.assertEqual(self.seeks(), [], "no seek (it would land on ep3)")
        self.assertEqual(self.b.playlist.current, 1)
        self.assertIsNone(self.ov._prev_restart, "no marker under the old path")

    def test_restart_marker_is_per_file(self):
        self.at(1, 45.0)
        self.shift_n()                            # restart marker on ep2
        # Something else is playing now, not through a `load` (which drops
        # the marker anyway): e.g. the player restarted on another item.
        self.b.playlist.current = 2
        self.s.path = self.eps[2]
        self.s.set_status(position=45.0)
        self.assertTrue(self.ov.prevRestarts)

    def test_menu_says_which(self):
        self.at(1, 45.0)
        self.ov.open_menu_at_pointer()
        item = next(i for i in self.ov.menuItems if i["id"] == "playlist_prev")
        self.assertEqual((item["text"], item["enabled"], item["key"]), ("Back to the start", True, "Shift+N"))
        self.s.set_status(position=1.0)
        item = next(i for i in self.ov.menuItems if i["id"] == "playlist_prev")
        self.assertEqual(item["text"], "Previous item")
        self.ov.menuActivate("playlist_prev")
        self.assertEqual(self.loads(), [self.eps[0]])


class NextAndPause(TransportBase):
    def test_next_is_n(self):
        self.at(0, 45.0)
        self.ov.runAction("playlist_next")
        self.assertEqual(self.loads(), [self.eps[1]])
        self.s.keyEvent.emit({"ev": "key", "key": "N", "mods": [], "repeat": False})
        self.assertEqual(self.loads(), [self.eps[1], self.eps[2]])
        self.ov.runAction("playlist_next")
        self.assertEqual(len(self.loads()), 2, "nothing after the last")
        self.assertEqual(self.ov.toast, "End of the playlist")

    def test_play_pause_button_is_space(self):
        self.ov.runAction("pause")
        self.assertEqual(self.s.cmds("pause"), [{"cmd": "pause"}])
        self.assertTrue(self.ov.barShown, "a button shows the bar like its key")

    def test_play_at_the_end_plays_from_the_start(self):
        # At EOF the player isn't paused: a toggle would only set a hidden
        # pause flag (nothing visible; a later restart would come up paused).
        self.at(1, 99.0)
        self.s.set_status(eof=True)
        self.s.keyEvent.emit({"ev": "key", "key": "Space", "mods": [], "repeat": False})
        self.assertEqual(self.s.sent, [{"cmd": "pause", "paused": False}, {"cmd": "seek", "to": 0.0}])
        self.ov.open_menu_at_pointer()
        item = next(i for i in self.ov.menuItems if i["id"] == "pause")
        self.assertEqual(item["text"], "Play from the start", "the menu agrees with the bar")
        self.ov.closeMenu()
        self.s.set_status(eof=False, paused=True)
        self.s.sent.clear()
        self.ov.runAction("pause")
        self.assertEqual(self.s.sent, [{"cmd": "pause"}], "otherwise Space's toggle")


class BeamControl(TransportBase):
    def test_shown_only_while_the_player_reports_the_beam_off(self):
        self.assertFalse(self.ov.beamControl, "no status yet: miss N as before")
        self.s.set_status(beam=True)
        self.assertFalse(self.ov.beamControl)
        changed = []
        self.ov.changed.connect(lambda: changed.append(1))
        self.s.set_status(beam=False, beam_reason="")
        self.assertTrue(self.ov.beamControl)
        self.assertTrue(changed, "QML hears about it")
        self.s.end()
        self.assertFalse(self.ov.beamControl, "no player, no control")

    def test_click_asks_for_beam_on_through_the_gate(self):
        self.s.set_status(beam=False)
        self.ov.runAction("beam_on")
        self.assertEqual(self.s.cmds("beam"), [{"cmd": "beam", "on": True}],
                         "B's command, asking for on (never a toggle)")
        self.s.replies["beam"] = (False, "timing not qualified")
        self.ov.runAction("beam_on")
        self.assertEqual(self.ov.toast, "Beam: timing not qualified", "the player still decides")
        self.s.set_status(beam=False)
        self.assertTrue(self.ov.beamControl, "refused: still off, still offered")


if __name__ == "__main__":
    unittest.main()
