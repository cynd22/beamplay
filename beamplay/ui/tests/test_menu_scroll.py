"""Overflowing fullscreen shader menus, with forwarded keys and real wheel input."""

import os
import unittest

from helpers import qapp, spin, tmpdir, touch
from overlay_harness import Harness
from test_overlay import StubSession

from PySide6.QtCore import QPoint, QPointF, Qt
from PySide6.QtGui import QWheelEvent
from PySide6.QtQuick import QQuickItem


class ShaderMenuScroll(unittest.TestCase):
    def test_overflow_keyboard_wheel_and_submenu_reset(self):
        # Include the test machine's scaled desktop size (4K at 1.45) as well as physical 4K.
        for width, height in ((1920, 1080), (2649, 1490), (3840, 2160)):
            with self.subTest(height=height):
                self.check_menu(width, height)

    def check_menu(self, width, height):
        qapp()
        session = StubSession()
        h = Harness(session, tmpdir(), shaders=True)
        win = None
        try:
            ov = h.overlay
            for i in range(60):
                touch(os.path.join(ov.shaders.custom_root, f"custom-{i:02}.toml"),
                      f"# name: Custom {i:02}\n# why: A custom shader with a second line.\n".encode())
            ov.shaders.refresh_custom()
            session.connect_()
            ov._screen_size = lambda: (width, height)
            ov.openMenu(width - 10, height - 10)
            main_index = next(i for i, row in enumerate(ov.menuItems) if row["id"] == "shaders")
            ov.menuHover(False, main_index)

            def key(name):
                session.keyEvent.emit({"ev": "key", "key": name, "mods": [], "repeat": False})

            key("Right")
            win, errors = h.load_preview(width, height, menu=True)
            self.assertEqual(errors, [])
            win.show()
            col = win.findChild(QQuickItem, "menuSub")
            viewport = col.findChild(QQuickItem, "menuViewport")
            self.assertTrue(spin(lambda: viewport.property("contentHeight") > viewport.height()
                                 and col.height() == height, timeout=5))
            geom = ov.menuGeometry
            self.assertLessEqual(geom["top"] + geom["height"], height)
            self.assertGreater(viewport.property("contentHeight"), height)

            # Traverse every selectable row, including wraparound. Check its
            # entire rectangle in QML so Python never wraps private style items.
            visible = h.engine.evaluate("""
                (function(col, id) {
                    function find(item) {
                        if (item.objectName === "menuRow:" + id) return item;
                        for (const child of item.children) {
                            const hit = find(child);
                            if (hit) return hit;
                        }
                        return null;
                    }
                    const row = find(col);
                    if (!row) return false;
                    const y = row.mapToItem(col, 0, 0).y;
                    return y >= col.st.gap - 1 && y + row.height <= col.height - col.st.gap + 1;
                })
            """)

            def current_visible():
                row_id = ov.menuSubItems[ov.menuSubIndex]["id"]
                return visible.call([h.engine.newQObject(col), h.engine.toScriptValue(row_id)]).toBool()

            scrolled = False
            for _ in range(len(ov.menuSubItems) + 1):
                key("Down")
                self.assertTrue(spin(current_visible, timeout=1), ov.menuSubIndex)
                scrolled |= viewport.property("contentY") > 0
            self.assertTrue(scrolled)
            for _ in range(5):
                key("Up")
                self.assertTrue(spin(current_visible, timeout=1), ov.menuSubIndex)

            # Reopening starts at the top; a real wheel event over the column
            # scrolls it without sending volume commands to the player.
            key("Left")
            key("Right")
            self.assertTrue(spin(lambda: viewport.property("contentY") == 0))
            pos = col.mapToScene(QPointF(col.width() / 2, col.height() / 2))
            wheel = QWheelEvent(pos, pos, QPoint(), QPoint(0, -120), Qt.MouseButton.NoButton,
                                Qt.KeyboardModifier.NoModifier, Qt.ScrollPhase.NoScrollPhase, False)
            qapp().sendEvent(win, wheel)
            self.assertTrue(spin(lambda: viewport.property("contentY") > 0))
            self.assertEqual(session.cmds("volume"), [])
            # A short shader folder must not inherit the long column's offset.
            ov.openSubmenu("shaders:look")
            self.assertTrue(spin(lambda: viewport.property("contentY") == 0
                                 and col.height() < height))
            self.assertEqual(h.ours(), [], "\n".join(h.ours()))
        finally:
            if win is not None:
                win.hide()
                win.deleteLater()
            h.close()


if __name__ == "__main__":
    unittest.main()
