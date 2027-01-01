"""File actions, the fullscreen right-click menu, playlist insertion and the
audio offset carried through the playlist.

  * keymap additions: defaults without conflicts, shifted symbols, tune gating;
  * the overlay's menu state machine (stub session) and menu actions ->
    commands / signals;
  * the same through the fake player's forwarded mouse events;
  * playlist insert positions, Play Next, watched, containing folder, recent;
  * the offset carry-forward rules against the fake player.
"""

import json
import os
import unittest

from helpers import FAKE_PLAYER, qapp, spin, tmpdir, touch

from PySide6.QtCore import QUrl

from beamplay_ui import keymap as K
from beamplay_ui.backend import CARRY_SETTING, Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.models import PlaylistModel
from beamplay_ui.overlay import OverlayController, menu_layout, offset_ms_text
from beamplay_ui.probe import ProbeResult
from beamplay_ui.session import PlayerSession
from test_overlay import FAST, StubSession

AUD = [{"index": 0, "lang": "jpn", "title": ""}, {"index": 1, "lang": "eng", "title": "Dub"}]
SUBS = [{"index": 0, "lang": "eng", "title": "Full", "bitmap": False},
        {"index": 1, "lang": "eng", "title": "PGS", "bitmap": True}]


class KeymapAdditions(unittest.TestCase):
    def test_new_defaults_and_no_conflicts(self):
        km = K.build()
        self.assertEqual(K.conflicts(km), [])
        self.assertEqual(km.errors, [])
        want = {"audio_offset_down": "[", "audio_offset_up": "]", "audio_offset_down_big": "Shift+[",
                "audio_offset_up_big": "Shift+]", "audio_offset_reset": "\\", "context_menu": "Menu",
                "playlist_next": "N", "playlist_prev": "Shift+N", "show_library": "L",
                "open_file": "Ctrl+O", "open_files": "Ctrl+Shift+F", "open_folder": "Ctrl+D",
                "add_to_playlist": "Ctrl+Shift+A",
                "settings": "Ctrl+,", "quit": "Ctrl+Q"}
        texts = km.key_texts()
        for action, key in want.items():
            self.assertEqual(texts[action], key, action)
            self.assertIn(action, K.LABELS)
        self.assertEqual(km.keys_for("context_menu"), ["Menu", "C"])

    def test_shifted_symbols_and_names(self):
        km = K.build()
        # SDL3 and Qt name the shifted symbol; keys.toml says Shift+[.
        self.assertEqual(km.lookup("{", ["shift"]), "audio_offset_down_big")
        self.assertEqual(km.lookup("[", ["shift"]), "audio_offset_down_big")
        self.assertEqual(km.lookup("}", ["shift"]), "audio_offset_up_big")
        self.assertEqual(km.lookup("braceright", []), "audio_offset_up_big")
        self.assertEqual(km.lookup("[", []), "audio_offset_down")
        self.assertEqual(km.lookup("\\", []), "audio_offset_reset")
        self.assertEqual(km.lookup("Menu", []), "context_menu")
        self.assertEqual(km.lookup("O", ["ctrl"]), "open_file")
        self.assertEqual(km.lookup(",", ["ctrl"]), "settings")
        self.assertEqual(K.parse_chord("Shift+{"), K.parse_chord("Shift+["))

    def test_tune_gating_unchanged(self):
        km = K.build()
        self.assertEqual(km.lookup("L", [], tune_mode=False), "show_library")
        self.assertEqual(km.lookup("L", [], tune_mode=True), "tune_white_nits_down")
        self.assertEqual(km.lookup("C", [], tune_mode=True), "context_menu", "not a tune key")
        self.assertEqual(km.lookup("N", [], tune_mode=True), "playlist_next")
        self.assertEqual(km.lookup("P", [], tune_mode=True), "tune_save")

    def test_user_rebind_moves_and_updates_texts(self):
        km = K.build({"context_menu": ["X"], "open_folder": ["Ctrl+O"]})
        self.assertEqual(km.errors, [])
        self.assertEqual(km.key_text("context_menu"), "X")
        self.assertEqual(km.key_text("open_folder"), "Ctrl+O")
        self.assertEqual(km.key_text("open_file"), "", "Ctrl+O was moved away")
        self.assertEqual(K.conflicts(km), [])


class Layout(unittest.TestCase):
    def test_oversized_columns_fit_without_overlap(self):
        for screen in ((1920, 1080), (640, 480)):
            for main, sub in (((3000, 400), (0, 0)),
                              ((300, 400), (3000, 150)),
                              ((3000, 400), (3000, 150)),
                              ((900, 400), (900, 150))):
                for x in (0, 100, screen[0]):
                    with self.subTest(screen=screen, main=main, sub=sub, x=x):
                        g = menu_layout(x, 100, main, sub, 60, screen)
                        self.assertGreaterEqual(g["left"], 0)
                        self.assertLessEqual(g["left"] + g["width"], screen[0])
                        if sub[0]:
                            mw = min(main[0], screen[0] // 2)
                            bw = min(sub[0], screen[0] - mw)
                            self.assertTrue(g["mainX"] + mw <= g["subX"]
                                            or g["subX"] + bw <= g["mainX"])

    def test_menu_layout_right_left_and_clamp(self):
        g = menu_layout(100, 100, (300, 400), (0, 0), 0, (1920, 1080))
        self.assertEqual((g["left"], g["top"], g["width"], g["height"]), (100, 100, 300, 400))
        g = menu_layout(100, 100, (300, 400), (200, 150), 60, (1920, 1080))
        self.assertTrue(g["subRight"])
        self.assertEqual((g["subX"], g["subY"], g["width"]), (300, 60, 500))
        # Near the right edge: the submenu opens to the left, main stays put.
        g = menu_layout(1700, 100, (200, 400), (250, 150), 60, (1920, 1080))
        self.assertFalse(g["subRight"])
        self.assertEqual(g["left"] + g["mainX"], 1700)
        self.assertEqual(g["left"] + g["subX"], 1450)
        # Near the bottom-right corner: clamped onto the screen.
        g = menu_layout(1900, 1000, (300, 400), (0, 0), 0, (1920, 1080))
        self.assertEqual((g["left"], g["top"]), (1620, 680))
        g = menu_layout(10, 900, (300, 150), (200, 300), 120, (1920, 1080))
        self.assertLessEqual(g["top"] + g["subY"] + 300, 1080)
        self.assertEqual(offset_ms_text(0.04), "+40 ms")
        self.assertEqual(offset_ms_text(-0.1), "−100 ms")
        self.assertEqual(offset_ms_text(0), "0 ms")


class MenuBase(unittest.TestCase):
    def setUp(self):
        qapp()
        self.dir = tmpdir()
        self.lib = Library(os.path.join(self.dir, "library.db"))
        self.s = StubSession()
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: self.s)
        self.x = Extras(self.b, system=False, offset_flag=True)
        self.ov = OverlayController(self.b, keymap=K.build(), **FAST)
        self.folder = os.path.join(self.dir, "Show")
        self.eps = [touch(os.path.join(self.folder, f"ep{i}.mkv")) for i in (1, 2, 3)]
        self.b.queue_autoload(self.eps[0])
        self.s.path = self.eps[0]

    def tearDown(self):
        self.x.shutdown()
        self.b.shutdown()
        spin(lambda: False, timeout=0.02)
        self.lib.close()

    def right_click(self, x=640, y=360):
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "down", "button": 3, "x": x, "y": y})

    def left_click(self, x=10, y=10):
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "down", "button": 1, "x": x, "y": y})

    def ids(self, items):
        return [i["id"] for i in items if not i["separator"]]

    def item(self, items, id_):
        return next(i for i in items if i["id"] == id_)


class MenuStateMachine(MenuBase):
    def test_right_click_opens_at_pointer_and_takes_keyboard(self):
        self.s.connect_()
        self.s.set_status(paused=False)
        self.right_click(300, 200)
        self.assertTrue(self.ov.menuShown and self.ov.menu.mapped)
        self.ov.menuResized(200, 300, 0, 0, 0)
        g = self.ov.menuGeometry
        self.assertEqual((g["left"], g["top"]), (300, 200))
        self.assertEqual(self.s.cmds("cursor")[-1], {"cmd": "cursor", "visible": True})
        spin(lambda: False, timeout=0.15)
        self.assertEqual(self.s.cmds("pause"), [], "a right click never pauses")

    def test_click_on_picture_only_closes(self):
        self.s.connect_()
        self.right_click()
        self.left_click()
        self.assertFalse(self.ov.menuShown)
        spin(lambda: False, timeout=0.2)
        self.assertEqual(self.s.cmds("pause"), [], "the closing click doesn't pause")
        self.assertTrue(spin(lambda: not self.ov.menu.mapped, timeout=15), "closed menu is unmapped")
        # The next click is an ordinary one again.
        self.left_click()
        self.assertTrue(spin(lambda: self.s.cmds("pause"), timeout=15))

    def test_right_click_while_open_reopens_there(self):
        self.s.connect_()
        self.right_click(100, 100)
        self.ov.openSubmenu("timing")
        self.right_click(500, 400)
        self.assertTrue(self.ov.menuShown)
        self.assertEqual(self.ov.menuSub, "", "reopened fresh")
        self.ov.menuResized(200, 300, 0, 0, 0)
        self.assertEqual((self.ov.menuGeometry["left"], self.ov.menuGeometry["top"]), (500, 400))

    def test_esc_closes_menu_first(self):
        raised = []
        self.ov.raiseLibrary.connect(lambda: raised.append(1))
        self.s.connect_()
        self.s.set_status(paused=True)
        self.right_click()
        self.s.keyEvent.emit({"ev": "key", "key": "Escape", "mods": [], "repeat": False})
        self.assertFalse(self.ov.menuShown)
        self.assertTrue(self.ov.barShown, "the bar stays")
        self.assertEqual(self.s.cmds("fullscreen"), [], "Esc only closed the menu")
        self.assertEqual(raised, [])

    def test_context_menu_key_toggles_at_last_pointer(self):
        self.s.connect_()
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "move", "x": 333, "y": 222})
        self.s.keyEvent.emit({"ev": "key", "key": "C", "mods": [], "repeat": False})
        self.assertTrue(self.ov.menuShown)
        self.ov.menuResized(200, 200, 0, 0, 0)
        self.assertEqual((self.ov.menuGeometry["left"], self.ov.menuGeometry["top"]), (333, 222))
        self.s.keyEvent.emit({"ev": "key", "key": "Menu", "mods": [], "repeat": False})
        self.assertFalse(self.ov.menuShown)

    def test_disconnect_closes_menu(self):
        self.s.connect_()
        self.right_click()
        self.s.end()
        self.assertFalse(self.ov.menuShown or self.ov.menu.mapped)

    def test_items_show_live_keys(self):
        self.s.connect_()
        self.right_click()
        main = self.ov.menuItems
        self.assertEqual(self.ids(main), ["pause", "audio", "subs", "timing", "skip_opening", "screenshot", "playlist_next",
                                          "playlist_prev", "open_file", "open_folder", "add_to_playlist",
                                          "details", "tune_mode", "show_library", "quit"])
        keys = {i["id"]: i["key"] for i in main}
        self.assertEqual((keys["pause"], keys["open_file"], keys["quit"], keys["tune_mode"]),
                         ("Space", "Ctrl+O", "Ctrl+Q", "T"))
        self.assertEqual(self.item(main, "pause")["text"], "Pause")
        self.s.set_status(paused=True)
        self.assertEqual(self.item(self.ov.menuItems, "pause")["text"], "Play")
        # Rebinding (keys.toml reload) changes what the menu shows.
        changed = []
        self.ov.menuItemsChanged.connect(lambda: changed.append(1))
        self.ov.keymap = K.build({"pause": ["K"]})
        self.ov.keymapChanged.emit()
        self.assertTrue(changed)
        self.assertEqual(self.item(self.ov.menuItems, "pause")["key"], "K")
        self.assertEqual(self.ov.keyTexts["pause"], "K")

    def test_timing_submenu_sends_offsets_and_stays_open(self):
        self.s.connect_()
        self.s.set_status(audio_offset=0.04)
        self.right_click()
        self.assertEqual(self.item(self.ov.menuItems, "timing")["detail"], "+40 ms")
        self.ov.menuActivate("timing")
        self.assertEqual(self.ov.menuSub, "timing")
        sub = self.ov.menuSubItems
        self.assertEqual(sub[0]["text"], "Current: +40 ms")
        self.assertFalse(sub[0]["enabled"])
        self.assertEqual({i["id"]: i["key"] for i in sub if i["id"]},
                         {"audio_offset_down": "[", "audio_offset_up": "]", "audio_offset_down_big": "Shift+[",
                          "audio_offset_up_big": "Shift+]", "audio_offset_reset": "\\",
                          "audio_offset_save_device": ""})
        for id_ in ("audio_offset_down", "audio_offset_up", "audio_offset_down_big",
                    "audio_offset_up_big", "audio_offset_reset"):
            self.ov.menuActivate(id_)
        self.assertEqual([{k: v for k, v in c.items() if k != "cmd"} for c in self.s.cmds("audio_offset")],
                         [{"by": -0.01}, {"by": 0.01}, {"by": -0.1}, {"by": 0.1}, {"to": 0.0}])
        self.assertTrue(self.ov.menuShown, "nudging keeps the menu open")
        self.s.set_status(audio_offset=-0.06)
        self.assertEqual(self.ov.menuSubItems[0]["text"], "Current: −60 ms")
        self.assertEqual(self.ov._get_offset_text(), "AV −60 ms")
        self.s.set_status(audio_offset=0.0)
        self.assertEqual(self.ov._get_offset_text(), "", "no readout at 0")

    def _check_uncached_sidecar_key(self, key, command, index):
        self.s.connect_({})
        self.ov._tracks = {}
        self.s.set_status(audio_track=0, sub_track="sidecar", sidecar_subtitle="/show/ep1.ass")
        probes = []
        self.ov._probe_tracks = lambda: probes.append(self.s.path)
        press = lambda: self.s.keyEvent.emit({"ev": "key", "key": key, "mods": [], "repeat": False})
        press()
        self.assertEqual(probes, [self.s.path], "sidecar status must not hide unprobed embedded tracks")
        self.assertEqual(self.s.cmds(command), [], "read the track list before switching")
        self.ov._on_tracks_probed(self.s.path, ProbeResult(
            tracks={"audio_tracks": AUD, "subtitle_tracks": SUBS}, cacheable=False))
        press()
        self.assertEqual(self.s.cmds(command)[-1], {"cmd": command, "index": index})
        self.assertEqual(len(probes), 1, "the completed probe should be reused")
        if key == "S":
            press()  # off -> embedded text track
            self.assertEqual(self.s.cmds(command)[-1]["index"], 0)
            press()  # skip bitmap -> sidecar
            self.assertEqual(self.s.cmds(command)[-1]["index"], "sidecar")

    def test_audio_key_probes_uncached_sidecar(self):
        self._check_uncached_sidecar_key("A", "audio_track", 1)

    def test_sub_key_probes_uncached_sidecar(self):
        self._check_uncached_sidecar_key("S", "sub_track", None)

    def test_known_empty_embedded_tracks_keep_sidecar_cycling(self):
        self.s.connect_({})
        self.ov._tracks = {"audio_tracks": [], "subtitle_tracks": []}
        self.s.set_status(sub_track="sidecar", sidecar_subtitle="/show/ep1.ass")
        probes = []
        self.ov._probe_tracks = lambda: probes.append(self.s.path)
        self.ov.cycle_audio()
        self.assertEqual(self.s.cmds("audio_track"), [])
        self.ov.cycle_sub()
        self.assertEqual(self.s.cmds("sub_track")[-1]["index"], None)
        self.ov.cycle_sub()
        self.assertEqual(self.s.cmds("sub_track")[-1]["index"], "sidecar")
        self.assertEqual(probes, [], "known empty lists should not trigger another probe")

    def test_sidecar_menu_cycle_and_status(self):
        self.s.connect_({})
        self.ov._tracks = {"subtitle_tracks": SUBS, "sidecar_subtitle": "/show/ep1.ass"}
        self.s.set_status(sub_track="sidecar")
        self.assertEqual(self.ov._sub_idx, "sidecar")
        self.assertIn("Sidecar", self.ov._track_text("sub"))
        self.assertEqual(self.ov._track_slot("sub")["index"], "3/3")
        self.ov.cycle_sub()
        self.assertEqual(self.s.cmds("sub_track")[-1]["index"], None)
        self.ov.cycle_sub()
        self.assertEqual(self.s.cmds("sub_track")[-1]["index"], 0)
        self.ov.cycle_sub()
        self.assertEqual(self.s.cmds("sub_track")[-1]["index"], "sidecar")
        self.ov._sub_idx = 0
        self.right_click()
        self.ov.openSubmenu("subs")
        self.ov.menuActivate("sub:sidecar")
        self.assertEqual(self.s.cmds("sub_track")[-1]["index"], "sidecar")
        self.assertTrue(self.item(self.ov._subs_items(), "sub:sidecar")["checked"])
        self.s.set_status(sidecar_subtitle="/elsewhere/custom.ass", sub_track="sidecar")
        self.assertEqual(self.ov._track_list("sub")[-1]["title"], "Sidecar · custom.ass")
        self.s.set_status(sidecar_subtitle="", sub_track=0)
        self.assertNotIn("sidecar", [t["index"] for t in self.ov._track_list("sub")])

    def test_track_and_chapter_submenus(self):
        st = os.stat(self.eps[0])
        self.lib.ensure_file(self.eps[0], st.st_size, st.st_mtime)
        self.lib.set_probe(self.eps[0], st.st_size, st.st_mtime, 100.0,
                           {"audio_tracks": AUD, "subtitle_tracks": SUBS,
                            "chosen": {"audio_track": 0, "subtitle_track": 0}})
        self.s.connect_({"presets": [], "chapters": [{"start": 0, "title": "Intro"}, {"start": 50, "title": ""}]})
        self.s.set_status(audio_track=0, sub_track=0, position=60.0)
        self.right_click()
        self.assertIn("chapters", self.ids(self.ov.menuItems))
        self.ov.openSubmenu("audio")
        audio = self.ov.menuSubItems
        self.assertEqual([(i["id"], i["checked"]) for i in audio if i["id"].startswith("audio:")],
                         [("audio:0", True), ("audio:1", False)])
        self.assertEqual(self.item(audio, "audio_track_next")["key"], "A")
        self.ov.menuActivate("audio:1")
        self.assertEqual(self.s.cmds("audio_track")[-1], {"cmd": "audio_track", "index": 1})
        self.assertFalse(self.ov.menuShown, "picking a track closes the menu")
        self.right_click()
        self.ov.openSubmenu("subs")
        subs = self.ov.menuSubItems
        self.assertEqual([i["id"] for i in subs if i["id"].startswith("sub:")], ["sub:off", "sub:0", "sub:1"])
        self.assertTrue(self.item(subs, "sub:0")["checked"])
        self.assertFalse(self.item(subs, "sub:1")["enabled"], "bitmap tracks are disabled")
        self.ov.menuActivate("sub:off")
        self.assertEqual(self.s.cmds("sub_track")[-1], {"cmd": "sub_track", "index": None})
        self.right_click()
        self.ov.openSubmenu("chapters")
        ch = self.ov.menuSubItems
        self.assertEqual([(i["text"], i["checked"], i["detail"]) for i in ch if i["id"].startswith("chapter:")],
                         [("Intro", False, "0:00"), ("Chapter 2", True, "0:50")])
        self.assertEqual(self.item(ch, "chapter_next")["key"], "PageDown")
        self.ov.menuActivate("chapter:0")
        self.assertEqual(self.s.cmds("seek")[-1], {"cmd": "seek", "to": 0.0})

    def test_file_actions_pause_and_hand_over(self):
        raised, dialogs, quits = [], [], []
        self.ov.raiseLibrary.connect(lambda: raised.append(1))
        self.ov.fileDialogRequested.connect(dialogs.append)
        self.ov.quitApp.connect(lambda: quits.append(1))
        for id_ in ("open_file", "open_folder", "add_to_playlist"):
            self.s.connect_()
            self.right_click()
            self.ov.menuActivate(id_)
            self.assertFalse(self.ov.menuShown)
            self.assertEqual(self.s.cmds("pause")[-1], {"cmd": "pause", "paused": True})
            self.assertEqual(self.s.cmds("quit")[-1], {"cmd": "quit"}, "back to the library first")
            self.assertFalse(self.ov.barShown or self.ov.tune_panel.mapped, "overlay hidden")
            n = len(dialogs)
            self.assertEqual(n, ("open_file", "open_folder", "add_to_playlist").index(id_),
                             "no dialog over the fullscreen player")
            # The dialog waits until the player has exited.
            self.s.end()
            self.assertEqual(len(dialogs), n + 1)
            self.assertEqual(dialogs[-1], id_)
        self.assertEqual(dialogs, ["open_file", "open_folder", "add_to_playlist"])
        self.assertEqual(len(raised), 3, "the library comes up once the player is gone")
        # The same from keys (Ctrl+O forwarded by the player).
        self.s.connect_()
        self.s.keyEvent.emit({"ev": "key", "key": "O", "mods": ["ctrl"], "repeat": False})
        self.s.end()
        self.assertEqual(dialogs[-1], "open_file")
        self.s.connect_()
        self.right_click()
        self.ov.menuActivate("show_library")
        self.assertEqual(len(raised), 4, "raised only once the player has exited")
        self.s.end()
        self.assertEqual(len(raised), 5)
        self.s.connect_()
        self.right_click()
        self.ov.menuActivate("quit")
        self.assertEqual(quits, [1])
        self.assertEqual(self.s.cmds("fullscreen"), [])

    def test_playlist_items_tune_and_pause(self):
        self.s.connect_()
        self.right_click()
        # No previous item: previous restarts this one (test_transport.py).
        self.assertEqual(self.item(self.ov.menuItems, "playlist_prev")["text"], "Back to the start")
        self.ov.menuActivate("playlist_next")
        self.assertEqual(self.s.cmds("load")[-1]["path"], self.eps[1])
        self.assertEqual(self.b.playlist.current, 1)
        self.s.set_status(position=1.0)           # just started: Shift+N goes back
        self.s.keyEvent.emit({"ev": "key", "key": "N", "mods": ["shift"], "repeat": False})
        self.assertEqual(self.s.cmds("load")[-1]["path"], self.eps[0])
        self.right_click()
        self.ov.menuActivate("playlist")          # gone (no fullscreen playlist): does nothing
        self.assertFalse(self.ov.tune_panel.mapped)
        self.right_click()
        self.ov.menuActivate("tune_mode")
        self.assertTrue(self.ov.tuneMode)
        self.right_click()
        self.assertTrue(self.item(self.ov.menuItems, "tune_mode")["checked"])
        self.ov.menuActivate("pause")
        self.assertEqual(self.s.cmds("pause")[-1], {"cmd": "pause"})

    def test_library_window_leaves_window_actions_to_its_menus(self):
        from PySide6.QtCore import Qt
        self.s.connect_()
        ctrl = Qt.KeyboardModifier.ControlModifier.value
        self.assertFalse(self.ov.libraryKey(Qt.Key.Key_O.value, ctrl, "o", False))
        self.assertFalse(self.ov.libraryKey(Qt.Key.Key_C.value, 0, "c", False))
        self.assertFalse(self.ov.menuShown)
        self.assertTrue(self.ov.libraryKey(Qt.Key.Key_Backslash.value, 0, "\\", False))
        self.assertEqual(self.s.cmds("audio_offset")[-1], {"cmd": "audio_offset", "to": 0.0})
        shift = Qt.KeyboardModifier.ShiftModifier.value
        self.assertTrue(self.ov.libraryKey(Qt.Key.Key_BraceRight.value, shift, "}", False))
        self.assertEqual(self.s.cmds("audio_offset")[-1], {"cmd": "audio_offset", "by": 0.1})


class Playlist(MenuBase):
    def test_insert_positions_keep_current(self):
        pl = PlaylistModel()
        pl.set_items(["a", "b", "c"], 1)
        self.assertEqual(pl.insert(0, ["x"]), 0)
        self.assertEqual((pl.paths(), pl.current_path()), (["x", "a", "b", "c"], "b"))
        pl.insert(2, ["y", "z"])
        self.assertEqual((pl.paths(), pl.current_path()), (["x", "a", "y", "z", "b", "c"], "b"))
        pl.insert(3, ["w"])                       # after current: current stays put
        self.assertEqual(pl.current, 5)
        pl.insert(99, ["end"])
        self.assertEqual(pl.paths()[-1], "end")
        empty = PlaylistModel()
        empty.insert(0, ["only"])
        self.assertEqual(empty.current, 0)

    def test_drop_urls_folders_and_paths(self):
        other = os.path.join(self.dir, "Other")
        o = [touch(os.path.join(other, n)) for n in ("o10.mkv", "o2.mkv")]
        touch(os.path.join(other, "notes.txt"))
        self.b.playlist.current = 1
        n = self.x.insertAt(1, [QUrl.fromLocalFile(other).toString(), QUrl.fromLocalFile(self.eps[2])])
        self.assertEqual(n, 3)
        self.assertEqual(self.b.playlist.paths(), [self.eps[0], self.eps[2], o[1], o[0], self.eps[1], self.eps[2]],
                         "what's dropped goes in natural order (ep3 < Other), a folder expands"
                         " in natural order, inserted at the drop row")
        self.assertEqual(self.b.playlist.current_path(), self.eps[1])
        self.assertIsNotNone(self.lib.file(o[0]), "dropped files get a db row")
        self.assertEqual(self.lib.playlist(), self.b.playlist.paths(), "saved")

    def test_play_next_and_move_to_next(self):
        extra = touch(os.path.join(self.dir, "X", "x.mkv"))
        self.b.playlist.current = 0
        self.x.playNext([extra])
        self.assertEqual(self.b.playlist.paths()[1], extra)
        self.b.moveToNext(3)                       # ep3 -> right after the current
        self.assertEqual(self.b.playlist.paths(), [self.eps[0], self.eps[2], extra, self.eps[1]])
        self.b.playlist.current = 3
        self.b.moveToNext(0)
        self.assertEqual(self.b.playlist.current_path(), self.eps[1])
        self.assertEqual(self.b.playlist.paths()[self.b.playlist.current + 1], self.eps[0])
        self.x.enqueuePaths([extra, self.eps[0]])
        self.assertEqual(self.b.playlist.paths()[-2:], [self.eps[0], extra], "natural order")

    def test_watched_folder_recent(self):
        for p in self.eps:
            self.x._ensure_row(p)
        self.x.setWatched(self.eps[:2], True)
        self.assertTrue(self.x.allWatched(self.eps[:2]))
        self.assertFalse(self.x.allWatched(self.eps))
        self.x.setWatched([self.eps[0]], False)
        self.assertFalse(self.lib.file(self.eps[0]).watched)
        opened = []
        self.x.open_folder_fn = lambda d: opened.append(d) or True
        self.assertTrue(self.x.openContainingFolder(self.eps[1]))
        self.assertEqual(opened, [self.folder])
        for t, p in enumerate(self.eps):
            self.lib.set_position(p, 1.0, played_at=1000.0 + t)
        self.x._rebuild_continue()
        self.assertEqual([r["path"] for r in self.x.recentItems], list(reversed(self.eps)))

    def test_open_folder_plays_it_in_order(self):
        d = os.path.join(self.dir, "Season")
        files = [touch(os.path.join(d, n)) for n in ("e10.mkv", "e2.mkv", "e1.mkv")]
        self.x.openFolder(QUrl.fromLocalFile(d))
        self.assertEqual(self.b.playlist.paths(), [files[2], files[1], files[0]])
        self.assertEqual(self.s.started, (files[2], 0.0))
        # While a player runs, Open loads into it instead of refusing.
        self.s.connect_()
        self.x.openUrls([QUrl.fromLocalFile(self.eps[1])])
        self.assertEqual(self.s.cmds("load")[-1]["path"], self.eps[1])
        self.assertEqual(self.b.playlist.paths(), self.eps[1:], "one file: it and the rest of its folder")


class ThroughFakePlayer(unittest.TestCase):
    """The player's forwarded mouse events drive the menu; commands reach it."""

    def setUp(self):
        qapp()
        self.dir = tmpdir()
        self._env = dict(os.environ)
        self.log = os.path.join(self.dir, "cmds.jsonl")
        self.argv_log = os.path.join(self.dir, "argv.jsonl")
        os.environ.update({"FAKE_MODE": "normal", "FAKE_DURATION": "100", "FAKE_LOG": self.log,
                           "FAKE_ARGV_LOG": self.argv_log})
        os.environ.pop("FAKE_OLD", None)
        os.environ.pop("FAKE_LOAD_REFUSE", None)
        self.lib = Library(os.path.join(self.dir, "library.db"))
        self.make_backend()
        self.show = os.path.join(self.dir, "Show")
        self.other = os.path.join(self.dir, "Other")
        self.eps = [touch(os.path.join(self.show, f"ep{i}.mkv")) for i in (1, 2, 3)]
        self.others = [touch(os.path.join(self.other, n)) for n in ("a.mkv", "b.mkv")]

    def make_backend(self):
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: PlayerSession(FAKE_PLAYER, connect_timeout=30, retry_ms=20))
        self.x = Extras(self.b, system=False, offset_flag=True)
        self.ov = OverlayController(self.b, keymap=K.build(), **FAST)

    def close_backend(self):
        self.x.shutdown()
        self.b.shutdown()
        spin(lambda: False, timeout=0.02)

    def tearDown(self):
        self.close_backend()
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)

    def cmds(self, name=None):
        if not os.path.exists(self.log):
            return []
        with open(self.log) as f:
            out = [{k: v for k, v in json.loads(l).items() if k != "id"} for l in f]
        return [c for c in out if name is None or c["cmd"] == name]

    def argvs(self):
        with open(self.argv_log) as f:
            return [json.loads(l) for l in f]

    def flag(self, argv):
        return float(argv[argv.index("--audio-offset-extra") + 1]) if "--audio-offset-extra" in argv else None

    def fake_mouse(self, **ev):
        self.b.session.client._send("fake_input", event={"ev": "mouse", **ev})

    def wait_offset(self, v):
        s = self.b.session
        self.assertTrue(spin(lambda: abs(float(s.status.audio_offset) - v) < 1e-6, timeout=15),
                        f"offset never became {v}: {s.status.audio_offset}")

    def start(self, path):
        self.b.open(path)
        self.assertTrue(spin(lambda: self.b.session.connected, timeout=15))
        spin(lambda: self.b.session.status.has_audio_offset, timeout=15)

    def stop(self):
        s = self.b.session
        s.quit()
        self.assertTrue(spin(lambda: not s.running, timeout=15))

    def test_right_click_menu_through_the_player(self):
        self.start(self.eps[0])
        s = self.b.session
        self.fake_mouse(kind="down", button=3, x=640, y=360)
        self.assertTrue(spin(lambda: self.ov.menuShown, timeout=15), "forwarded right click opens the menu")
        self.assertTrue(self.ov.menu.mapped)
        self.ov.menuActivate("timing")
        self.ov.menuActivate("audio_offset_up_big")
        self.wait_offset(0.1)
        self.assertEqual(self.ov.menuSubItems[0]["text"], "Current: +100 ms")
        self.fake_mouse(kind="down", button=1, x=10, y=10)
        self.assertTrue(spin(lambda: not self.ov.menuShown, timeout=15), "a click on the picture closes it")
        spin(lambda: False, timeout=0.3)
        self.assertNotIn({"cmd": "pause"}, self.cmds(), "...and doesn't pause")
        self.assertIn({"cmd": "audio_offset", "by": 0.1}, self.cmds())
        self.assertIn({"cmd": "cursor", "visible": True}, self.cmds())
        self.assertFalse(s.paused)

    def test_offset_carries_through_the_playlist(self):
        self.x.memory.set_offset(self.show, 0.25)
        self.x.memory.set_offset(self.other, -0.05)
        # Fresh start from the library: the folder memory applies.
        self.start(self.eps[0])
        self.assertEqual(self.flag(self.argvs()[-1]), 0.25)
        self.wait_offset(0.25)
        self.assertEqual(self.b.carried_offset(), 0.25)
        # Set during playback: carried to the next item (load) ...
        self.b.session.client.audio_offset(to=0.3)
        self.assertTrue(spin(lambda: self.b.carried_offset() == 0.3, timeout=15))
        self.assertEqual(self.lib.setting(CARRY_SETTING), "0.3", "saved with the playlist")
        self.ov.run("playlist_next")
        self.assertTrue(spin(lambda: self.b.session.path == self.eps[1], timeout=15))
        self.assertEqual(self.cmds("load")[-1]["audio_offset"], 0.3)
        self.wait_offset(0.3)
        # ... and to a restart from the playlist (not a library start).
        self.stop()
        self.b.playIndex(2)
        self.assertTrue(spin(lambda: self.b.session.connected, timeout=15))
        self.assertEqual(self.flag(self.argvs()[-1]), 0.3)
        self.stop()
        # It survives a restart of the app (db).
        self.close_backend()
        self.make_backend()
        self.assertEqual(self.b.carried_offset(), 0.3)
        self.b.playIndex(0)
        self.assertTrue(spin(lambda: self.b.session.connected, timeout=15))
        self.assertEqual(self.flag(self.argvs()[-1]), 0.3)
        # Opening another folder from the library while playing: a fresh start,
        # its folder memory, even though the old file's status still says 0.3.
        self.b.open(self.others[0])
        self.assertTrue(spin(lambda: self.b.session.path == self.others[0], timeout=15))
        self.assertEqual(self.cmds("load")[-1]["audio_offset"], -0.05)
        self.wait_offset(-0.05)
        self.assertTrue(spin(lambda: self.b.carried_offset() == -0.05, timeout=15))
        # A folder without memory starts at the player's own 0.
        self.stop()
        self.x.memory.forget(self.other)
        self.b.open(self.others[1])
        self.assertTrue(spin(lambda: self.b.session.connected, timeout=15))
        self.assertIsNone(self.flag(self.argvs()[-1]))
        self.stop()


if __name__ == "__main__":
    unittest.main()
