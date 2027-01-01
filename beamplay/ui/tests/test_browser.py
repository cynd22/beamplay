"""The folder browser (browser.py): listing, order, marks, navigation, Places,
the remembered folder, and Continue watching / recent folders from the db."""

import os
import time
import unittest

from helpers import qapp, spin, tmpdir, touch

from beamplay_ui import browser as B
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras


def listed(model, folder=None, timeout=10):
    ok = spin(lambda: not model.loading and (folder is None or model.folder == folder), timeout=timeout)
    if not ok:
        raise AssertionError(f"listing of {folder or model.folder} never finished")
    return [(k, n) for k, n, _p in model.rows()]


class ListFolder(unittest.TestCase):
    def test_folders_first_then_videos_natural_order(self):
        d = tmpdir()
        for n in ("ep10.mkv", "ep2.mkv", "Ep1.MP4", "notes.txt", "cover.jpg", ".hidden.mkv", "sub.srt"):
            touch(os.path.join(d, n))
        for n in ("Season 10", "Season 2", "extras", ".trash"):
            os.makedirs(os.path.join(d, n))
        dirs, files = B.list_folder(d)
        self.assertEqual(dirs, ["extras", "Season 2", "Season 10"])
        self.assertEqual(files, ["Ep1.MP4", "ep2.mkv", "ep10.mkv"], "videos only, hidden skipped")

    def test_missing_folder_raises(self):
        with self.assertRaises(OSError):
            B.list_folder(os.path.join(tmpdir(), "nope"))

    def test_big_folder_is_quick(self):
        d = tmpdir()
        for i in range(3000):
            open(os.path.join(d, f"Show - {i:04d}.mkv"), "wb").close()
        t = time.monotonic()
        _dirs, files = B.list_folder(d)
        self.assertEqual(len(files), 3000)
        self.assertEqual(files[:2], ["Show - 0000.mkv", "Show - 0001.mkv"])
        self.assertLess(time.monotonic() - t, 2.0)

    def test_drives_are_mount_points_only(self):
        base = tmpdir()
        for n in ("Storage", "USB 2", "USB 10", "stale"):
            os.makedirs(os.path.join(base, n))
        mounts = {os.path.join(base, n) for n in ("Storage", "USB 2", "USB 10")}
        got = B.mounted_drives([base, os.path.join(base, "missing")], is_mount=lambda p: p in mounts)
        self.assertEqual([n for n, _p in got], ["Storage", "USB 2", "USB 10"])
        self.assertIn("/run/media/alex", B.drive_bases("alex"))


class Model(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.lib = Library(os.path.join(self.d, "library.db"))
        self.show = os.path.join(self.d, "Show")
        self.eps = [touch(os.path.join(self.show, f"ep{i}.mkv")) for i in (1, 2, 10)]
        touch(os.path.join(self.show, "ep1.srt"))
        os.makedirs(os.path.join(self.show, "Specials"))
        self.m = B.FolderModel(B.db_marks(self.lib))

    def tearDown(self):
        self.m.shutdown()
        self.lib.close()

    def test_listing_and_marks(self):
        for p in self.eps:
            st = os.stat(p)
            self.lib.ensure_file(p, st.st_size, st.st_mtime)
        self.lib.set_duration(self.eps[1], 100.0)
        self.lib.set_position(self.eps[1], 40.0)
        self.lib.set_position(self.eps[2], 0.0, watched=True)
        self.lib.ensure_file(os.path.join(self.show, "Specials", "sp1.mkv"), 1, 1.0)   # not in this folder
        self.assertTrue(self.m.setFolder(self.show))
        self.assertEqual(listed(self.m, self.show), [("dir", "Specials"), ("file", "ep1.mkv"),
                                                     ("file", "ep2.mkv"), ("file", "ep10.mkv")])
        idx = lambda i: self.m.index(i)  # noqa: E731
        self.assertAlmostEqual(self.m.data(idx(2), B.FolderModel.ProgressRole), 0.4)
        self.assertFalse(self.m.data(idx(2), B.FolderModel.WatchedRole))
        self.assertTrue(self.m.data(idx(3), B.FolderModel.WatchedRole))
        self.assertEqual(self.m.data(idx(3), B.FolderModel.TitleRole), "ep10")
        self.assertEqual(self.m.selectIndex, 0)
        # A mark changes: re-read without relisting.
        self.lib.set_position(self.eps[0], 0.0, watched=True)
        self.m.refresh_marks()
        self.assertTrue(self.m.data(idx(1), B.FolderModel.WatchedRole))

    def test_up_back_and_selection(self):
        self.m.setFolder(self.show)
        listed(self.m, self.show)
        self.assertTrue(self.m.canUp)
        self.assertFalse(self.m.canBack)
        self.m.up()
        listed(self.m, self.d)
        self.assertEqual(self.m.pathAt(self.m.selectIndex), self.show, "the folder we came from")
        self.assertTrue(self.m.canBack)
        self.m.setFolder(os.path.join(self.show, "Specials"))
        self.assertEqual(listed(self.m, os.path.join(self.show, "Specials")), [])
        self.m.back()
        listed(self.m, self.d)
        self.m.back()
        listed(self.m, self.show)
        self.assertFalse(self.m.canBack)
        # A file: its folder, with it selected.
        self.m.show(self.eps[2])
        listed(self.m, self.show)
        self.assertEqual(self.m.pathAt(self.m.selectIndex), self.eps[2])
        # A relist keeps the cursor where the view put it.
        self.m.noteCurrent(2)
        touch(os.path.join(self.show, "ep0.mkv"))
        self.m.refresh()
        listed(self.m)
        self.assertEqual(self.m.pathAt(self.m.selectIndex), self.eps[1])
        self.assertFalse(self.m.setFolder(os.path.join(self.d, "nope")))
        self.assertEqual(self.m.folder, self.show)
        self.assertIn("Not a folder", self.m.error)

    def test_no_parent_row_and_root(self):
        m = B.FolderModel(watch=False)
        try:
            m.setFolder(self.show)
            rows = listed(m, self.show)
            self.assertNotIn("parent", [r[0] for r in rows])
            self.assertTrue(m.canUp)
            m.setFolder("/")
            listed(m, "/")
            self.assertFalse(m.canUp)
        finally:
            m.shutdown()

    def test_unreadable_folder_shows_an_error(self):
        locked = os.path.join(self.d, "locked")
        os.makedirs(locked)
        os.chmod(locked, 0)
        try:
            if os.access(locked, os.R_OK):
                self.skipTest("running as root")
            self.m.setFolder(locked)
            self.assertEqual(listed(self.m, locked), [])
            self.assertIn("Can't open", self.m.error)
        finally:
            os.chmod(locked, 0o755)

    def test_a_newer_request_wins(self):
        self.m.setFolder(self.d)
        self.m.setFolder(self.show)
        listed(self.m, self.show)
        spin(lambda: False, timeout=0.2)
        self.assertEqual(self.m.folder, self.show)
        self.assertEqual(self.m.rows()[0][2], os.path.join(self.show, "Specials"))

    def test_watcher_relists(self):
        self.m.setFolder(self.show)
        listed(self.m, self.show)
        touch(os.path.join(self.show, "ep11.mkv"))
        self.assertTrue(spin(lambda: self.m.count == 5, timeout=5), "a new episode shows up")


class BrowserAndExtras(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.lib = Library(os.path.join(self.d, "library.db"))
        self.home = os.path.join(self.d, "home")
        self.show = os.path.join(self.home, "Show")
        self.eps = [touch(os.path.join(self.show, f"ep{i}.mkv")) for i in (1, 2, 3)]
        self.other = os.path.join(self.home, "Other")
        self.o1 = touch(os.path.join(self.other, "o1.mkv"))

    def tearDown(self):
        self.lib.close()

    def make(self):
        b = Backend(self.lib, binary="/nonexistent")
        x = Extras(b, system=False, browser_home=self.home, drive_bases=[])
        return b, x

    def close(self, b, x):
        x.shutdown()
        b.shutdown()
        spin(lambda: False, timeout=0.02)

    def test_starts_at_home_then_remembers_the_last_folder(self):
        b, x = self.make()
        m = x.browser.model
        self.assertEqual(listed(m, self.home), [("dir", "Other"), ("dir", "Show")])
        self.assertEqual(x.browser.places[0], {"kind": "home", "name": "Home", "path": self.home,
                                               "icon": "user-home"})
        m.setFolder(self.show)
        listed(m, self.show)
        self.close(b, x)
        b, x = self.make()
        self.assertEqual(listed(x.browser.model), [("file", "ep1.mkv"), ("file", "ep2.mkv"), ("file", "ep3.mkv")])
        self.assertEqual(x.browser.model.folder, self.show, "remembered across launches")
        self.close(b, x)
        os.rename(self.show, self.show + " (old)")
        b, x = self.make()
        self.assertEqual(listed(x.browser.model, self.home)[0], ("dir", "Other"), "gone: back to Home")
        self.close(b, x)

    def test_continue_watching_and_recent_folders(self):
        now = time.time()
        for p in self.eps + [self.o1]:
            st = os.stat(p)
            self.lib.ensure_file(p, st.st_size, st.st_mtime)
            self.lib.set_duration(p, 1000.0)
        self.lib.set_position(self.eps[1], 300.0, played_at=now - 100)
        self.lib.set_position(self.eps[0], 0.0, watched=True, played_at=now - 200)
        self.lib.set_position(self.o1, 50.0, played_at=now - 10)
        b, x = self.make()
        try:
            self.assertEqual([c["path"] for c in x.continueItems], [self.o1, self.eps[1]], "newest first")
            self.assertEqual(x.continueItems[1]["folder"], "Show")
            self.assertAlmostEqual(x.continueItems[1]["progress"], 0.3)
            self.assertEqual([r["path"] for r in x.browser.recentFolders], [self.other, self.show])
            # Marking watched (a never-played file has no row yet) updates the list's marks.
            m = x.browser.model
            m.setFolder(self.show)
            listed(m, self.show)
            x.setWatched([self.show], True)
            self.assertTrue(spin(lambda: all(m.data(m.index(i), B.FolderModel.WatchedRole)
                                             for i in range(3)), timeout=5))
            self.assertTrue(x.allWatched([self.show]))
            self.assertEqual([c["path"] for c in x.continueItems], [self.o1], "watched leaves Continue watching")
        finally:
            self.close(b, x)

    def test_player_duration_is_kept_for_progress(self):
        b, x = self.make()
        try:
            x._ensure_row(self.eps[2])
            b._on_save_position(self.eps[2], 250.0, 1000.0)
            row = self.lib.file(self.eps[2])
            self.assertEqual((row.duration, row.last_position), (1000.0, 250.0))
            self.assertAlmostEqual(row.progress, 0.25)
        finally:
            self.close(b, x)

    def test_files_in(self):
        for p in self.eps + [self.o1, os.path.join(self.show, "Sub", "x.mkv"), self.show + "2/y.mkv"]:
            self.lib.ensure_file(p, 1, 1.0)
        self.assertEqual(sorted(r.path for r in self.lib.files_in(self.show)), self.eps)
        self.assertEqual(sorted(r.path for r in self.lib.files_in(self.show + "/")), self.eps)


if __name__ == "__main__":
    unittest.main()
