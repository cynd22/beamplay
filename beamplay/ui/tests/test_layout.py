"""The library window's layout (layout.py, Main.qml, VideoBox.qml): the 16:9
box and its letterbox math, the splitter's remembered position, and the
narrow-window stacking, checked on the real Main.qml offscreen."""

import os
import unittest

from helpers import qapp, spin, tmpdir

from PySide6.QtCore import QObject, QPoint, QPointF, Qt, QUrl
from PySide6.QtGui import QColor, QImage, QMouseEvent
from PySide6.QtQuick import QQuickItem

from beamplay_ui import layout as L
from beamplay_ui.app import MAIN_QML
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from overlay_harness import Harness
from test_overlay import StubSession


class LetterboxMath(unittest.TestCase):
    def test_fit_rect_bars_never_stretch(self):
        self.assertEqual(L.fit_rect(1600, 900, 960, 540), (0, 0, 1600, 900), "16:9 fills the box")
        self.assertEqual(L.fit_rect(1600, 900, 960, 720), (200, 0, 1200, 900), "4:3: pillarbox bars")
        x, y, w, h = L.fit_rect(1600, 900, 960, 400)                 # 2.40:1 scope
        self.assertEqual((x, w), (0, 1600))
        self.assertEqual((y, h), (116, 667), "letterbox bars top and bottom")
        self.assertEqual(L.fit_rect(1600, 900, 0, 0), (0, 0, 1600, 900), "unknown size")
        self.assertEqual(L.fit_rect(0, 900, 960, 540), (0, 0, 0, 0))
        for iw, ih in ((640, 480), (720, 480), (1920, 800), (1080, 1920)):
            x, y, w, h = L.fit_rect(800, 450, iw, ih)
            self.assertAlmostEqual(w / h, iw / ih, delta=0.02)
            self.assertTrue(x >= 0 and y >= 0 and x + w <= 800 and y + h <= 450)

    def test_box_is_16_9(self):
        w, h = L.box_size(2000, 500)
        self.assertEqual(L.box_size(2000, 500), (888, 500), "as tall as the bottom half allows")
        self.assertAlmostEqual(w / h, 16 / 9, delta=0.01)
        w, h = L.box_size(1000, 900)
        self.assertEqual(w, int(1000 * L.BOX_MAX_SHARE), "at most this share of the width")
        self.assertAlmostEqual(w / h, 16 / 9, delta=0.01)
        w, h = L.box_size(700, 900, stacked=True)
        self.assertEqual(w, 700, "stacked: the full width")
        self.assertEqual(L.box_size(0, 10), (0, 0))
        self.assertTrue(L.stacked(L.STACK_BELOW_PX - 1) and not L.stacked(L.STACK_BELOW_PX))

    def test_fraction_clamped(self):
        self.assertEqual(L.clamp_fraction(0.01), L.MIN_FRACTION)
        self.assertEqual(L.clamp_fraction(2), L.MAX_FRACTION)
        self.assertEqual(L.clamp_fraction("x"), L.DEFAULT_FRACTION)
        self.assertEqual(L.clamp_fraction(float("nan")), L.DEFAULT_FRACTION)


class SplitterPersistence(unittest.TestCase):
    def test_fraction_saved_and_restored(self):
        qapp()
        d = tmpdir()
        lib = Library(os.path.join(d, "l.db"))
        b = Backend(lib, binary="/nonexistent", session_factory=lambda _b: StubSession())
        try:
            m = L.LayoutModel(b)
            self.assertEqual(m.splitFraction, L.DEFAULT_FRACTION)
            m.setSplitFraction(0.3)
            self.assertAlmostEqual(L.LayoutModel(b).splitFraction, 0.3, msg="a new window reads it back")
            m.setSplitFraction(0.99)
            self.assertEqual(L.LayoutModel(b).splitFraction, L.MAX_FRACTION)
        finally:
            b.shutdown()
            lib.close()


class MainWindowLayout(unittest.TestCase):
    """The real Main.qml at a representative window size."""

    def setUp(self):
        qapp()
        self.s = StubSession()
        self.h = Harness(self.s, tmpdir())
        self.h.populate()
        self.win, errs = self.h.load(QUrl.fromLocalFile(str(MAIN_QML)))
        self.assertEqual(errs, [])
        self.win.setProperty("nativeDialogs", False)
        self.win.resize(1680, 1250)
        spin(lambda: False, timeout=0.4)

    def tearDown(self):
        bad = [m for m in self.h.messages if ".qml" in m and "beamplay_ui" in m]
        self.win.deleteLater()
        self.h.close()
        self.assertEqual(bad, [], "\n".join(bad))

    def item(self, name):
        return self.win.findChild(QQuickItem, name)

    def rect(self, it):
        p = it.mapToScene(QPointF(0, 0))
        return (p.x(), p.y(), it.width(), it.height())

    def test_browser_top_box_left_playlist_right(self):
        lib, box, pl = self.item("folderView"), self.item("videoBox"), self.item("playlistView")
        lx, ly, lw, lh = self.rect(lib)
        bx, by, bw, bh = self.rect(box)
        px, py, pw, ph = self.rect(pl)
        self.assertGreater(lw, 1600, "the browser is full width")
        self.assertGreater(by, ly + lh, "the box is below the splitter")
        self.assertAlmostEqual(bw / bh, 16 / 9, delta=0.01, msg="always 16:9")
        self.assertGreater(px, bx + bw, "the playlist is to the right of the box")
        self.assertAlmostEqual(px + pw, lx + lw, delta=2, msg="and fills the rest of the width")
        self.assertTrue(pl.isVisible() and lib.isVisible() and box.isVisible())
        frac = self.h.engine._extras.layout.splitFraction
        split = self.item("mainSplit")
        self.assertAlmostEqual(lh / split.height(), frac, delta=0.02)

    def test_play_button_at_eof_offers_restart(self):
        self.s.connect_()
        self.s.set_status(paused=False, eof=True)
        button = self.item("nowPlayingPlay")
        self.assertEqual(button.property("text"), "Play from the start")
        self.assertFalse(button.property("offersPause"))
        self.s.set_status(eof=False)
        self.assertEqual(button.property("text"), "Pause")
        self.assertTrue(button.property("offersPause"))

    def test_still_letterboxed_in_the_box(self):
        x = self.h.engine._extras
        cur = self.h.backend.playlist.currentPath
        img = QImage(960, 720, QImage.Format.Format_RGB32)            # a 4:3 DVD frame
        img.fill(QColor("#405060"))
        os.makedirs(os.path.dirname(x.stills.out_path(cur)), exist_ok=True)
        img.save(x.stills.out_path(cur))
        x.stills._on_done(cur, x.stills.out_path(cur), 610.0)
        still = self.item("nowStill")
        box = self.item("videoBox")
        self.assertTrue(spin(lambda: still.isVisible(), timeout=10), "the still shows when stopped")
        self.assertAlmostEqual(still.height(), box.height(), delta=1)
        self.assertAlmostEqual(still.width() / still.height(), 4 / 3, delta=0.02, msg="never stretched")
        self.assertAlmostEqual(still.x(), (box.width() - still.width()) / 2, delta=1, msg="black bars both sides")
        spot = self.win.findChild(QObject, "boxRememberedSpot")
        self.assertEqual(spot.property("text"), "Remembered spot 10:10")

    def test_empty_box_shows_a_dim_title(self):
        self.h.backend.playlist.clear()
        spin(lambda: False, timeout=0.2)
        title = self.win.findChild(QObject, "videoBoxTitle")
        self.assertTrue(title.property("visible"))
        self.assertEqual(title.property("text"), "Nothing playing")

    def test_narrow_window_stacks_the_box_above_the_playlist(self):
        self.win.resize(L.STACK_BELOW_PX - 120, 1000)
        spin(lambda: False, timeout=0.4)
        box, pl = self.item("videoBox"), self.item("playlistView")
        bx, by, bw, bh = self.rect(box)
        px, py, pw, ph = self.rect(pl)
        self.assertGreater(py, by + bh - 1, "the playlist is below the box")
        self.assertAlmostEqual(bw / bh, 16 / 9, delta=0.01)
        self.assertGreater(ph, 100)

    def test_dragging_the_splitter_is_remembered(self):
        lib = self.item("folderView")
        split = self.item("mainSplit")
        _x, ly, _w, lh = self.rect(lib)
        start = QPoint(800, round(ly + lh + 3))
        end = QPoint(800, round(ly + split.height() * 0.3))

        def mouse(t, p, buttons):
            button = Qt.MouseButton.NoButton if t == QMouseEvent.Type.MouseMove else Qt.MouseButton.LeftButton
            ev = QMouseEvent(t, QPointF(p), QPointF(p), QPointF(p), button, buttons,
                             Qt.KeyboardModifier.NoModifier)
            qapp().sendEvent(self.win, ev)
            spin(lambda: False, timeout=0.02)
        mouse(QMouseEvent.Type.MouseButtonPress, start, Qt.MouseButton.LeftButton)
        for k in range(1, 9):
            mouse(QMouseEvent.Type.MouseMove,
                  QPoint(800, start.y() + (end.y() - start.y()) * k // 8), Qt.MouseButton.LeftButton)
        mouse(QMouseEvent.Type.MouseButtonRelease, end, Qt.MouseButton.NoButton)
        frac = self.h.engine._extras.layout.splitFraction
        self.assertAlmostEqual(frac, 0.3, delta=0.04, msg="the drag's end is saved")
        self.assertAlmostEqual(float(self.h.lib.setting(L.SETTING)), frac, places=3)
        # And the browser keeps that share when the window grows.
        self.win.resize(1680, 1400)
        spin(lambda: False, timeout=0.3)
        self.assertAlmostEqual(lib.height() / split.height(), frac, delta=0.02)


if __name__ == "__main__":
    unittest.main()
