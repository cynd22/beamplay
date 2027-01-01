"""The seek drag and pointer hover independently keep the bar visible (offscreen)."""

import unittest

from helpers import qapp, spin, tmpdir
from overlay_harness import Harness
from test_overlay import StubSession

from PySide6.QtCore import QPoint, QPointF, Qt
from PySide6.QtQuick import QQuickItem
from PySide6.QtTest import QTest


class SeekHold(unittest.TestCase):
    def test_seek_release_keeps_the_hover_hold(self):
        qapp()
        session = StubSession()
        h = Harness(session, tmpdir())
        win = None
        try:
            session.connect_()
            session.set_status(position=30, duration=100, beam=True)
            ov = h.overlay
            ov._hide_timer.setInterval(150)  # same timer, shorter wait
            win, errors = h.load_preview(1920, 1080)
            self.assertEqual(errors, [])
            win.show()
            spin(lambda: False, timeout=0.1)
            ov.poke()
            seek = win.findChild(QQuickItem, "seek")
            p = seek.mapToScene(QPointF(seek.width() * 0.7, seek.height() / 2))
            p = QPoint(round(p.x()), round(p.y()))
            QTest.mouseMove(win, p)
            self.assertTrue(spin(lambda: ov._hold, timeout=1), "pointer holds the bar")
            QTest.mousePress(win, Qt.LeftButton, Qt.NoModifier, p)
            self.assertTrue(seek.property("pressed"))
            QTest.mouseRelease(win, Qt.LeftButton, Qt.NoModifier, p)
            self.assertFalse(seek.property("pressed"))
            self.assertEqual(len(session.cmds("seek")), 1, "the seek itself succeeded")
            # The pointer has never moved off the seek strip. README.md in ui/:
            # the bar stays "with the pointer on it" (lines 149-150).
            hidden = spin(lambda: not ov.barShown, timeout=0.5)
            self.assertFalse(hidden, "seek release hid the bar under a stationary pointer")
            QTest.mouseMove(win, QPoint(0, 0))
            self.assertTrue(spin(lambda: not ov.barShown, timeout=1),
                            "leaving the bar after release permits auto-hide")
        finally:
            if win is not None:
                win.hide()
                win.deleteLater()
            h.close()


if __name__ == "__main__":
    unittest.main()
