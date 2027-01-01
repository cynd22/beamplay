"""Main.qml's File menu / toolbar / context menus / drag and drop, and the
overlay's menu window, loaded async offscreen (app.py's rule) with the overlay
controller. Mouse input is synthesized on the offscreen window."""

import os
from pathlib import Path
import unittest
from unittest.mock import patch

from helpers import qapp, spin, tmpdir, touch

from PySide6.QtCore import QObject, QPoint, QPointF, Qt, QUrl
from PySide6.QtGui import QMouseEvent
from PySide6.QtQuick import QQuickItem
from PySide6.QtTest import QTest

from beamplay_ui import keymap as K
from beamplay_ui.app import MAIN_QML
from overlay_harness import Harness
from test_overlay import StubSession


def js(v):
    return v.toVariant() if hasattr(v, "toVariant") else v


def center(item):
    p = item.mapToScene(QPointF(item.width() / 2, item.height() / 2))
    return QPoint(round(p.x()), round(p.y()))


class MainWindow(unittest.TestCase):
    def setUp(self):
        qapp()
        self.s = StubSession()
        self.h = Harness(self.s, tmpdir())
        self.root = self.h.populate()
        self.harbour = os.path.join(self.root, "Harbour Lights")
        self.browser = self.h.engine._extras.browser.model
        self.browser.setFolder(self.harbour)
        self.assertTrue(spin(lambda: self.browser.count == 6 and not self.browser.loading, timeout=10))
        self.win, errs = self.h.load(QUrl.fromLocalFile(str(MAIN_QML)))
        self.assertEqual(errs, [])
        self.win.setProperty("nativeDialogs", False)     # never open a portal dialog
        self.win.setProperty("currentTab", 0)
        self.win.requestActivate()
        spin(lambda: False, timeout=0.4)

    def tearDown(self):
        bad = [m for m in self.h.messages if ".qml" in m and "beamplay_ui" in m]
        self.win.deleteLater()
        self.h.close()
        self.assertEqual(bad, [], "\n".join(bad))

    def find(self, name, typ=QQuickItem):
        # QObject tree only: walking childItems() from Python makes shiboken
        # wrap private Qt types and abort.
        return self.win.findChild(typ, name)

    def row(self, i):
        """Window position of a browser row's centre (QML helper)."""
        fv = self.find("folderView")
        pt = {}

        def ready():
            p = js(self._call(fv, "rowScenePos", i))
            pt["p"] = p
            return p is not None and p.x() >= 0
        self.assertTrue(spin(ready, timeout=10), f"row {i} not laid out")
        return QPoint(round(pt["p"].x()), round(pt["p"].y()))

    def place(self, name):
        p = js(self._call(self.find("folderView"), "placeScenePos", name))
        self.assertTrue(p is not None and p.x() >= 0, f"{name} not in Places")
        return QPoint(round(p.x()), round(p.y()))

    def mouse(self, kind, pos, button=Qt.MouseButton.LeftButton, buttons=None, mods=Qt.KeyboardModifier.NoModifier):
        t = {"press": QMouseEvent.Type.MouseButtonPress, "release": QMouseEvent.Type.MouseButtonRelease,
             "move": QMouseEvent.Type.MouseMove}[kind]
        if buttons is None:
            buttons = Qt.MouseButton.NoButton if kind == "release" else button
        ev = QMouseEvent(t, QPointF(pos), QPointF(pos), QPointF(pos),
                         Qt.MouseButton.NoButton if kind == "move" else button, buttons, mods)
        qapp().sendEvent(self.win, ev)
        spin(lambda: False, timeout=0.03)

    def drag(self, start, points, end_wait=0.0):
        self.mouse("press", start)
        p0 = start
        for p in points:
            for k in range(1, 6):
                self.mouse("move", QPoint(p0.x() + (p.x() - p0.x()) * k // 5, p0.y() + (p.y() - p0.y()) * k // 5),
                           buttons=Qt.MouseButton.LeftButton)
            p0 = p
            if end_wait:
                spin(lambda: False, timeout=end_wait)
        self.mouse("release", p0)

    def test_file_menu_actions_show_live_keys(self):
        acts = {n: self.find(n, QObject) for n in ("actOpenFile", "actOpenFiles", "actOpenFolder",
                                                    "actAddToPlaylist", "actSettings",
                                                    "actQuit")}
        self.assertTrue(all(acts.values()))
        self.assertEqual({n: a.property("shortcut") for n, a in acts.items()},
                         {"actOpenFile": "Ctrl+O", "actOpenFiles": "Ctrl+Shift+F", "actOpenFolder": "Ctrl+D",
                          "actAddToPlaylist": "Ctrl+Shift+A",
                          "actSettings": "Ctrl+,", "actQuit": "Ctrl+Q"})
        self.assertIsNotNone(self.find("fileMenu", QObject))
        for name in ("toolOpen", "toolOpenFolder", "toolAdd"):
            b = self.find(name)
            self.assertTrue(b.isVisible() and b.property("text"), name)
        # Keys open the dialogs (in the window, never over the player).
        for key, mods, want in ((Qt.Key.Key_O, Qt.KeyboardModifier.ControlModifier, "open_file"),
                                (Qt.Key.Key_F, Qt.KeyboardModifier.ControlModifier | Qt.KeyboardModifier.ShiftModifier, "open_files"),
                                (Qt.Key.Key_D, Qt.KeyboardModifier.ControlModifier, "open_folder"),
                                (Qt.Key.Key_A, Qt.KeyboardModifier.ControlModifier | Qt.KeyboardModifier.ShiftModifier, "add_to_playlist")):
            self.win.setProperty("lastDialog", "")
            QTest.keyClick(self.win, key, mods)
            self.assertTrue(spin(lambda: self.win.property("lastDialog") == want, timeout=5), want)
        QTest.keyClick(self.win, Qt.Key.Key_Comma, Qt.KeyboardModifier.ControlModifier)
        self.assertTrue(spin(lambda: self.win.property("currentTab") == self.win.property("settingsIndex"), timeout=5), "Ctrl+, = Settings")
        # Rebinding in keys.toml updates the menu's shortcut (the overlay reloads it).
        ov = self.h.overlay
        ov.keymap = K.build({"open_file": ["Ctrl+K"]})
        ov.keymapChanged.emit()
        self.assertEqual(acts["actOpenFile"].property("shortcut"), "Ctrl+K")
        self.win.setProperty("lastDialog", "")
        QTest.keyClick(self.win, Qt.Key.Key_K, Qt.KeyboardModifier.ControlModifier)
        self.assertTrue(spin(lambda: self.win.property("lastDialog") == "open_file", timeout=5))

    def test_drag_from_folder_to_direct_tab_appends_and_switches(self):
        from beamplay_ui.paths import MODULE_DIR
        player = MODULE_DIR / "beamplay"
        if not player.is_file():
            self.skipTest("build beamplay for the console list reader")
        self.h.backend._binary_override = str(player)
        queue = self.h.engine._extras.directList
        queue.path = Path(self.h.dir) / "list.m3u"
        first = self.browser.pathAt(1)
        output = [{"name": "DP-1", "reference_nits": 250, "peak_nits": 360}]
        with patch("beamplay_ui.playback_settings.probe_outputs", return_value=output):
            self.drag(self.row(1), [center(self.find("directPlaylistTab"))])
            self.assertTrue(spin(lambda: not queue.busy and bool(queue.summary.get("rows"))), queue.error)
        self.assertTrue(self.win.property("onDirectTab"))
        self.assertEqual([r["path"] for r in queue.summary["rows"]], [first])

    def test_toolbar_switch_and_menu_share_the_direct_setting(self):
        switch = self.find("directSwitch")
        self.assertTrue(switch.isVisible())
        self.assertFalse(switch.property("checked"))
        QTest.mouseClick(self.win, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.NoModifier, center(switch))
        self.assertTrue(self.h.backend.directDisplay)
        self.h.backend.setDirectDisplay(False)          # changed elsewhere (Settings)
        self.assertFalse(switch.property("checked"))
        QTest.mouseClick(self.win, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.NoModifier, center(switch))
        self.assertTrue(self.h.backend.directDisplay)

    def test_direct_tab_offers_window_and_console_setup(self):
        self.h.backend.kms_host_alive = lambda: False
        tab = self.find("directPlaylistTab")
        QTest.mouseClick(self.win, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.NoModifier, center(tab))
        self.assertTrue(spin(lambda: self.find("directHelperHint") is not None))
        hint = self.find("directHelperHint")
        self.assertTrue(spin(hint.isVisible))
        self.assertIn("Ctrl+Alt+F3, log in and run beamplay/scripts/kms-host.sh", hint.property("text"))
        button = self.find("directPlay")
        self.assertEqual(button.property("text"), "Play in a window")
        self.h.backend.kms_host_alive = lambda: True
        self.h.engine._extras.directList.checkHelper()
        self.assertFalse(hint.isVisible())
        self.assertEqual(button.property("text"), "Play on console")

    def test_fullscreen_file_action_opens_dialog_here(self):
        self.s.connect_()
        self.h.overlay.openMenu(10, 10)
        self.h.overlay.menuActivate("add_to_playlist")
        self.assertEqual(self.s.cmds("pause")[-1], {"cmd": "pause", "paused": True})
        self.assertEqual(self.win.property("lastDialog"), "", "not over the fullscreen player")
        self.s.end()                                   # the player has quit
        self.assertEqual(self.win.property("lastDialog"), "add_to_playlist")
        self.assertTrue(self.win.isVisible())

    def test_dialog_results(self):
        d = os.path.join(self.h.dir, "Season")
        files = [touch(os.path.join(d, n)) for n in ("s10.mkv", "s2.mkv", "s1.mkv")]
        self._call(self.win, "dialogAccepted", "open_folder", [QUrl.fromLocalFile(d).toString()])
        self.assertEqual(self.h.backend.playlist.paths(), [files[2], files[1], files[0]])
        self.assertEqual(self.s.started[0], files[2])

    def test_double_click_row_plays_with_the_rest_of_the_folder(self):
        c = self.row(2)
        path = self.browser.pathAt(2)
        QTest.mouseDClick(self.win, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.NoModifier, c)
        self.assertTrue(spin(lambda: getattr(self.s, "started", None) is not None, timeout=5),
                        "double-click didn't start the player")
        self.assertEqual(self.s.started[0], path)
        self.assertEqual(self.h.backend.playlist.current_path(), path)
        self.assertEqual(self.h.backend.playlist.paths(), [self.browser.pathAt(i) for i in range(2, 6)],
                         "the later files of the folder are queued after it")

    def test_browser_keys(self):
        """Backspace / Alt+Up go up and re-select the folder; Enter opens a
        folder and plays a video; Alt+Left goes back."""
        lst = self.find("browserList")
        lst.forceActiveFocus()
        spin(lambda: False, timeout=0.1)
        key = lambda k, m=Qt.KeyboardModifier.NoModifier: QTest.keyClick(self.win, k, m)  # noqa: E731
        key(Qt.Key.Key_Backspace)
        self.assertTrue(spin(lambda: self.browser.folder == self.root and self.browser.count == 2, timeout=5))
        self.assertTrue(spin(lambda: lst.property("currentIndex") == 0, timeout=5),
                        "the folder we came from (Harbour Lights) is selected")
        key(Qt.Key.Key_Down)
        self.assertEqual(lst.property("currentIndex"), 1)
        key(Qt.Key.Key_Return)                                      # into Mira
        self.assertTrue(spin(lambda: self.browser.folder == os.path.join(self.root, "Mira")
                             and self.browser.count == 2, timeout=5))
        key(Qt.Key.Key_Up, Qt.KeyboardModifier.AltModifier)
        self.assertTrue(spin(lambda: self.browser.folder == self.root, timeout=5))
        self.assertTrue(spin(lambda: lst.property("currentIndex") == 1, timeout=5), "Mira re-selected")
        key(Qt.Key.Key_Left, Qt.KeyboardModifier.AltModifier)       # back: into Mira again
        self.assertTrue(spin(lambda: self.browser.folder == os.path.join(self.root, "Mira")
                             and not self.browser.loading, timeout=5))
        key(Qt.Key.Key_End)
        key(Qt.Key.Key_Return)
        self.assertTrue(spin(lambda: getattr(self.s, "started", None) is not None, timeout=5))
        self.assertEqual(self.s.started[0], os.path.join(self.root, "Mira", "Signals Across the Bay - 02.mkv"))
        self.assertEqual(self.h.lib.setting("browser_folder"), os.path.join(self.root, "Mira"),
                         "the last folder is remembered")

    def test_path_bar_and_places(self):
        field = self.find("browserPath")
        self.assertEqual(field.property("text"), self.harbour)
        field.forceActiveFocus()
        field.setProperty("text", os.path.join(self.root, "Mira"))
        QTest.keyClick(self.win, Qt.Key.Key_Return)
        self.assertTrue(spin(lambda: self.browser.folder == os.path.join(self.root, "Mira"), timeout=5))
        field.forceActiveFocus()
        field.setProperty("text", os.path.join(self.root, "nope"))
        QTest.keyClick(self.win, Qt.Key.Key_Return)
        spin(lambda: False, timeout=0.1)
        self.assertEqual(self.browser.folder, os.path.join(self.root, "Mira"), "not a folder: stays")
        self.assertEqual(field.property("text"), os.path.join(self.root, "Mira"))
        # Continue watching (episode 2 has a spot): a click shows it in its folder.
        x = self.h.engine._extras
        ep2 = self.h.backend.playlist.paths()[1]
        self.h.lib.set_position(ep2, 610.0, played_at=1000.0)
        x._rebuild_continue()
        spin(lambda: False, timeout=0.2)
        QTest.mouseClick(self.win, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.NoModifier,
                         self.place("continue:" + ep2))
        self.assertTrue(spin(lambda: self.browser.folder == self.harbour and not self.browser.loading, timeout=5))
        lst = self.find("browserList")
        self.assertTrue(spin(lambda: lst.property("currentIndex") == 1, timeout=5), "episode 2 selected")
        QTest.mouseClick(self.win, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.NoModifier,
                         self.place("place:" + x.browser.places[0]["path"]))
        self.assertTrue(spin(lambda: self.browser.folder == x.browser.places[0]["path"], timeout=5))

    def test_multi_select_and_drag_onto_the_playlist(self):
        """Browser rows dragged straight onto the playlist below."""
        lv = self.find("folderView")
        for i, mods in ((0, Qt.KeyboardModifier.NoModifier), (2, Qt.KeyboardModifier.ControlModifier),
                        (3, Qt.KeyboardModifier.ControlModifier)):
            QTest.mouseClick(self.win, Qt.MouseButton.LeftButton, mods, (self.row(i)))
        spin(lambda: False, timeout=0.05)
        self.assertEqual(sorted(js(lv.property("selection"))), [0, 2, 3])
        QTest.mouseClick(self.win, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.ShiftModifier,
                         (self.row(5)))
        self.assertEqual(sorted(js(lv.property("selection"))), [3, 4, 5], "Shift = range from the last click")
        for i, mods in ((2, Qt.KeyboardModifier.NoModifier), (0, Qt.KeyboardModifier.ControlModifier)):
            QTest.mouseClick(self.win, Qt.MouseButton.LeftButton, mods, (self.row(i)))
        sel = [self.browser.pathAt(0), self.browser.pathAt(2)]
        pl = self.h.backend.playlist
        before = pl.paths()
        lst = self.find("playlistList")
        self.assertTrue(spin(lambda: lst.isVisible() and lst.property("count") == len(before), timeout=5),
                        "the playlist shows below the browser")
        spin(lambda: False, timeout=0.2)
        start = self.row(2)
        self.mouse("press", start)
        target = js(self._call(self.find("playlistView"), "rowScenePos", 1, 0.25))
        q1 = QPoint(round(target.x()), round(target.y()))
        for k in range(1, 13):
            self.mouse("move", QPoint(start.x() + (q1.x() - start.x()) * k // 12,
                                      start.y() + (q1.y() - start.y()) * k // 12),
                       buttons=Qt.MouseButton.LeftButton)
        proxy = self.find("dragProxy")
        self.assertTrue(proxy.isVisible(), "the drag cue follows the pointer")
        ind = self.find("dropIndicator")
        self.assertTrue(ind.isVisible(), "the insertion line shows")
        self.mouse("release", q1)
        self.assertTrue(spin(lambda: pl.count == len(before) + 2, timeout=5), pl.paths())
        self.assertEqual(pl.paths(), before[:1] + sel + before[1:], "inserted at the drop row, in natural order")
        self.assertFalse(proxy.isVisible())

    def test_drop_insertion_rows(self):
        self.win.resize(1400, 1300)                 # every row fits: below the last = the end
        spin(lambda: False, timeout=0.3)
        pv = self.find("playlistView")
        lst = self.find("playlistList")
        self.assertTrue(spin(lambda: lst.isVisible() and lst.property("count") > 0, timeout=5))
        spin(lambda: False, timeout=0.2)
        h = js(self._call(pv, "rowHeight"))
        self.assertGreater(h, 0)
        self.assertEqual(self._call(pv, "insertionRow", h * 0.2), 0)
        self.assertEqual(self._call(pv, "insertionRow", h * 0.8), 1)
        self.assertEqual(self._call(pv, "insertionRow", h * 1.3), 1)
        self.assertEqual(self._call(pv, "insertionRow", lst.height() - 2), lst.property("count"))
        extra = touch(os.path.join(self.h.dir, "Drop", "dropped.mkv"))
        n = self._call(pv, "dropAt", h * 1.6, [QUrl.fromLocalFile(extra).toString()])
        self.assertEqual(n, 1)
        self.assertEqual(self.h.backend.playlist.paths()[2], extra)

    def _call(self, obj, name, *args):
        """Call a QML function through the engine (returns its JS value)."""
        engine = self.h.engine
        ctx_obj = engine.newQObject(obj)
        fn = ctx_obj.property(name)
        res = fn.call([engine.toScriptValue(a) for a in args])
        return res.toVariant()

    def test_item_menu_actions(self):
        b = self.h.backend
        menu = self.find("itemMenu", QObject)
        self.assertIsNotNone(menu)
        b.playlist.current = 0
        p = os.path.join(self.root, "Mira", "Signals Across the Bay - 01.mkv")
        self._call(menu, "popupFor", [p], -1)
        self.assertTrue(spin(lambda: menu.property("opened"), timeout=5))
        self._call(menu, "run", "playNext")
        self.assertEqual(b.playlist.paths()[1], p)
        opened = []
        self.h.engine._extras.open_folder_fn = lambda d: opened.append(d) or True
        self._call(menu, "run", "folder")
        self.assertEqual(opened, [os.path.dirname(p)])
        self._call(menu, "run", "watched")
        self.assertTrue(self.h.lib.file(p).watched)
        menu.setProperty("watched", True)
        self._call(menu, "run", "watched")
        self.assertFalse(self.h.lib.file(p).watched)
        self._call(menu, "close")
        # On a playlist row: Remove; Play loads it (stub: starts it).
        n = b.playlist.count
        self._call(menu, "popupFor", [b.playlist.paths()[2]], 2)
        self._call(menu, "run", "remove")
        self.assertEqual(b.playlist.count, n - 1)
        self._call(menu, "close")


class OverlayMenuWindow(unittest.TestCase):
    def test_menu_surface_maps_without_keyboard_and_unmaps(self):
        qapp()
        s = StubSession()
        h = Harness(s, tmpdir())
        try:
            h.populate()
            root, errs = h.load_overlay()
            self.assertEqual(errs, [])
            h.overlay.attach(root)
            menu = root.property("menuWindow")
            self.assertIsNotNone(menu)
            self.assertFalse(menu.isVisible(), "starts unmapped")
            s.connect_()
            s.mouseEvent.emit({"ev": "mouse", "kind": "down", "button": 3, "x": 120, "y": 80})
            self.assertTrue(menu.isVisible())
            self.assertEqual(menu.property("keyboardMode"), 0, "interactivity None: the player keeps the keyboard")
            # Forwarded keys move the row QML draws.
            col = menu.findChild(QQuickItem, "menuMain")
            self.assertEqual(col.property("current"), h.overlay.menuIndex)
            s.keyEvent.emit({"ev": "key", "key": "Down", "mods": [], "repeat": False})
            self.assertEqual(col.property("current"), h.overlay.menuIndex)
            self.assertEqual(h.overlay.menuItems[h.overlay.menuIndex]["id"], "audio")
            spin(lambda: h.overlay.menuGeometry["width"] > 100, timeout=5)
            g = h.overlay.menuGeometry
            self.assertEqual((menu.width(), menu.height()), (g["width"], g["height"]),
                             "the surface is the menu's size, not the screen's")
            self.assertGreater(g["height"], 200)
            h.overlay.openSubmenu("timing")
            self.assertTrue(spin(lambda: h.overlay.menuGeometry["width"] > g["width"], timeout=5),
                            "the open submenu widens the surface")
            s.mouseEvent.emit({"ev": "mouse", "kind": "down", "button": 1, "x": 900, "y": 500})
            self.assertEqual(menu.property("keyboardMode"), 0)
            self.assertTrue(spin(lambda: not menu.isVisible(), timeout=15), "closed menu is unmapped")
            self.assertEqual(h.ours(), [], "\n".join(h.ours()))
            root.deleteLater()
        finally:
            h.close()


if __name__ == "__main__":
    unittest.main()
