"""Discover removable drives when mount bases appear or are recreated."""

import os
import shutil
import unittest

from helpers import qapp, spin, tmpdir
from beamplay_ui.browser import Browser
from beamplay_ui.db import Library


class FirstMountedDrive(unittest.TestCase):
    def test_mount_base_created_after_launch_is_discovered(self):
        qapp()
        d = tmpdir()
        base = os.path.join(d, "run", "media", "user")
        os.makedirs(os.path.dirname(base))  # /run/media exists, /run/media/user doesn't yet
        drive = os.path.join(base, "USB")
        lib = Library(os.path.join(d, "library.db"))
        browser = Browser(lib, bases=[base], is_mount=lambda p: p == drive, home=d)
        try:
            self.assertTrue(spin(lambda: not browser.model.loading))
            self.assertFalse(any(p["kind"] == "drive" for p in browser.places))
            os.makedirs(drive)  # first UDisks mount creates the user's base and mount point
            found = spin(lambda: any(p["path"] == drive for p in browser.places), timeout=2)
            self.assertTrue(found, "the first mounted drive must appear without restarting the UI")
            shutil.rmtree(base)
            self.assertTrue(spin(lambda: not any(p["kind"] == "drive" for p in browser.places)))
            os.makedirs(drive)
            self.assertTrue(spin(lambda: any(p["path"] == drive for p in browser.places)),
                            "removing and recreating a mount base must keep discovery working")
        finally:
            browser.shutdown()
            lib.close()


if __name__ == "__main__":
    unittest.main()
