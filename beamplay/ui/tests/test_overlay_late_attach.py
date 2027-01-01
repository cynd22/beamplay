"""Player connection and asynchronous overlay loading may complete in either order."""

import unittest

from helpers import qapp, spin, tmpdir
from overlay_harness import Harness
from test_overlay import StubSession


class LateOverlay(unittest.TestCase):
    def test_connect_before_async_overlay_ready_still_shows_the_bar(self):
        qapp()
        session = StubSession()
        h = Harness(session, tmpdir())
        root = None
        try:
            # app.ready starts loading Overlay.qml asynchronously, then opens
            # command-line media immediately. Its connect signal can arrive
            # before OverlayController.loaded -> attach. Exercise that order.
            session.connect_()
            self.assertTrue(h.overlay.barShown)
            self.assertIsNone(h.overlay.bar.window)
            root, errors = h.load_overlay()
            self.assertEqual(errors, [])
            h.overlay.attach(root)
            bar = root.property("barWindow")
            h.overlay.poke()  # even a show-bar key cannot recover the first show
            spin(lambda: False, timeout=0.05)
            self.assertTrue(bar.isVisible(),
                            "bar is logically shown but its late-attached window remains hidden")
        finally:
            if root is not None:
                root.deleteLater()
            h.close()


if __name__ == "__main__":
    unittest.main()
