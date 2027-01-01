"""A menu status refresh preserves an in-progress pointer click (offscreen)."""

import unittest

from helpers import qapp, spin, tmpdir
from overlay_harness import Harness
from test_overlay import StubSession

from PySide6.QtCore import QPoint, QPointF, Qt
from PySide6.QtQuick import QQuickItem
from PySide6.QtTest import QTest


class MenuPress(unittest.TestCase):
    def test_offset_status_during_press_does_not_eat_the_next_click(self):
        qapp()
        session = StubSession()
        h = Harness(session, tmpdir())
        win = None
        try:
            session.connect_()
            session.set_status(audio_offset=0)
            ov = h.overlay
            ov._screen_size = lambda: (1920, 1080)
            ov.openMenu(100, 100)
            ov.openSubmenu("timing")
            win, errors = h.load_preview(1920, 1080, menu=True)
            self.assertEqual(errors, [])
            win.show()
            spin(lambda: False, timeout=0.15)
            column = win.findChild(QQuickItem, "menuSub")
            # Repeater rows are visual children, not QObject children.
            find = h.engine.evaluate("""
                (function find(item, name) {
                    if (item.objectName === name) return item;
                    for (const child of item.children) {
                        const hit = find(child, name);
                        if (hit) return hit;
                    }
                    return null;
                })
            """)
            row = find.call([h.engine.newQObject(column),
                             h.engine.toScriptValue("menuRow:audio_offset_up")]).toQObject()
            self.assertIsNotNone(row)
            p = row.mapToScene(QPointF(row.width() / 2, row.height() / 2))
            p = QPoint(round(p.x()), round(p.y()))
            QTest.mouseMove(win, p)
            spin(lambda: False, timeout=0.02)
            QTest.mouseClick(win, Qt.LeftButton, Qt.NoModifier, p)
            self.assertEqual(len(session.cmds("audio_offset")), 1, "control click works")
            self.assertTrue(ov.menuShown, "offset nudges deliberately keep the menu open")
            QTest.mousePress(win, Qt.LeftButton, Qt.NoModifier, p)
            # The next ~10 Hz status confirms the FIRST click while the user
            # holds down the second click. This is an ordinary legal event order.
            session.set_status(audio_offset=0.01)
            spin(lambda: False, timeout=0.03)
            QTest.mouseRelease(win, Qt.LeftButton, Qt.NoModifier, p)
            spin(lambda: False, timeout=0.03)
            self.assertEqual(len(session.cmds("audio_offset")), 2,
                             "the status refresh discarded the second menu click")
            self.assertEqual(h.ours(), [])
        finally:
            if win is not None:
                win.hide()
                win.deleteLater()
            h.close()


if __name__ == "__main__":
    unittest.main()
