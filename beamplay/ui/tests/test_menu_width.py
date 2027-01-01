"""Unrestricted media track titles fit in the fullscreen menu (offscreen)."""

import unittest

from helpers import qapp, spin, tmpdir
from overlay_harness import Harness
from test_overlay import StubSession

from PySide6.QtQuick import QQuickItem


class MenuWidth(unittest.TestCase):
    def test_long_track_title_stays_within_the_output(self):
        qapp()
        session = StubSession()
        h = Harness(session, tmpdir())
        win = None
        try:
            session.connect_()
            ov = h.overlay
            # Container track titles are strings with no 255-byte filename limit.
            ov._tracks = {"audio_tracks": [{"index": 0, "lang": "eng",
                                             "title": " ".join(["Commentary"] * 40)}]}
            ov._audio_idx = 0
            ov._screen_size = lambda: (1920, 1080)
            ov.openMenu(100, 100)
            ov.openSubmenu("audio")
            win, errors = h.load_preview(1920, 1080, menu=True)
            self.assertEqual(errors, [])
            win.show()
            column = win.findChild(QQuickItem, "menuSub")
            self.assertTrue(spin(lambda: column.width() > 100
                                 and ov.menuGeometry["width"] > 100, timeout=2))
            spin(lambda: False, timeout=0.1)
            geom = ov.menuGeometry
            main = win.findChild(QQuickItem, "menuMain")
            for width, height in ((1920, 1080), (640, 480)):
                with self.subTest(output=(width, height)):
                    ov._screen_size = lambda: (width, height)
                    ov._relayout()
                    ov.menuChanged.emit()
                    spin(lambda: False, timeout=0.1)
                    geom = ov.menuGeometry
                    self.assertLessEqual(geom["left"] + geom["width"], width,
                                         f"menu extends beyond the output: {geom}")
                    self.assertLessEqual(geom["top"] + geom["height"], height)
                    self.assertTrue(geom["mainX"] + main.width() <= geom["subX"]
                                    or geom["subX"] + column.width() <= geom["mainX"],
                                    "columns must not overlap")
            self.assertEqual(h.ours(), [])
        finally:
            if win is not None:
                win.hide()
                win.deleteLater()
            h.close()


if __name__ == "__main__":
    unittest.main()
