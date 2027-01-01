"""Natural sort, scanner, autoload ordering, db round trip, probe parsing."""

import json
import os
import random
import unittest

from helpers import executable, tmpdir, touch  # noqa: F401 (sets env first)

from beamplay_ui.db import Library
from beamplay_ui.extras import expand_paths
from beamplay_ui.natsort import natsorted, path_key
from beamplay_ui.probe import parse_inspect, run_inspect
from beamplay_ui.scanner import autoload_queue, folder_siblings, is_video, scan


class NaturalSort(unittest.TestCase):
    def test_numbers(self):
        names = ["ep10.mkv", "ep2.mkv", "ep1.mkv", "Ep3.mkv", "ep02b.mkv"]
        self.assertEqual(natsorted(names), ["ep1.mkv", "ep2.mkv", "ep02b.mkv", "Ep3.mkv", "ep10.mkv"])

    def test_mixed_no_type_error(self):
        self.assertEqual(natsorted(["10", "a", "2", "b1", "1a"]), ["1a", "2", "10", "a", "b1"])

    def test_case_insensitive_and_leading_zeros(self):
        self.assertEqual(natsorted(["B", "a", "C"]), ["a", "B", "C"])
        self.assertEqual(natsorted(["x 007", "x 7", "x 06"]), ["x 06", "x 007", "x 7"])

    def test_path_key_groups_folders(self):
        paths = ["/m/S10/e1.mkv", "/m/S2/e10.mkv", "/m/S2/e9.mkv"]
        self.assertEqual(sorted(paths, key=path_key), ["/m/S2/e9.mkv", "/m/S2/e10.mkv", "/m/S10/e1.mkv"])


class Scanner(unittest.TestCase):
    def setUp(self):
        self.root = tmpdir()
        for rel in ["Show/ep10.mkv", "Show/ep2.mkv", "Show/ep1.MP4", "Show/notes.txt",
                    "Show/.hidden.mkv", ".trash/x.mkv", "Show/Extras/op.webm", "film.avi"]:
            touch(os.path.join(self.root, rel))

    def test_is_video(self):
        self.assertTrue(is_video("a.MKV"))
        self.assertFalse(is_video("a.srt"))
        self.assertFalse(is_video(".a.mkv"))

    def test_scan_recursive_sorted(self):
        got = [os.path.relpath(f.path, self.root) for f in scan(self.root)]
        self.assertEqual(got, ["film.avi", "Show/ep1.MP4", "Show/ep2.mkv", "Show/ep10.mkv",
                               "Show/Extras/op.webm"])

    def test_scan_records_size_mtime(self):
        f = scan(self.root)[0]
        st = os.stat(f.path)
        self.assertEqual((f.size, f.mtime), (st.st_size, st.st_mtime))

    def test_missing_root(self):
        self.assertEqual(scan(os.path.join(self.root, "nope")), [])


class Autoload(unittest.TestCase):
    def test_siblings_after_in_natural_order(self):
        d = tmpdir()
        for n in ["e1.mkv", "e10.mkv", "e2.mkv", "e3.mp4", "e2.srt", "cover.jpg"]:
            touch(os.path.join(d, n))
        q = [os.path.basename(p) for p in autoload_queue(os.path.join(d, "e2.mkv"))]
        self.assertEqual(q, ["e2.mkv", "e3.mp4", "e10.mkv"])
        self.assertEqual([os.path.basename(p) for p in folder_siblings(os.path.join(d, "e1.mkv"))],
                         ["e1.mkv", "e2.mkv", "e3.mp4", "e10.mkv"])

    def test_last_file_alone(self):
        d = tmpdir()
        for n in ["a1.mkv", "a2.mkv"]:
            touch(os.path.join(d, n))
        self.assertEqual(autoload_queue(os.path.join(d, "a2.mkv")), [os.path.join(d, "a2.mkv")])

    def test_non_video_is_still_queued(self):
        d = tmpdir()
        p = touch(os.path.join(d, "weird.xyz"))
        self.assertEqual(autoload_queue(p), [p])


class GivenOrder(unittest.TestCase):
    """Several files opened or dropped together come out in natural order,
    whatever order they arrive in (Haruna's QCollator numeric sort)."""

    def names(self, paths):
        return [os.path.basename(p) for p in expand_paths(paths)]

    def make(self, names, d=None):
        d = d or tmpdir()
        return [touch(os.path.join(d, n)) for n in names]

    def test_release_group_names_1_to_1000(self):
        # Each episode has its own CRC; digits in it never outrank the number.
        rng = random.Random(7)
        names = ["[Group] Show - %d [1080p][%08X].mkv" % (i, rng.getrandbits(32)) for i in range(1, 1001)]
        paths = self.make(names)
        rng.shuffle(paths)
        self.assertEqual(self.names(paths), names)

    def test_zero_padded_1_to_1000(self):
        names = ["Show - %03d.mkv" % i for i in range(1, 1001)]
        paths = self.make(names)
        random.Random(3).shuffle(paths)
        self.assertEqual(self.names(paths), names)

    def test_season_episode(self):
        names = ["Show.S01E02.mkv", "Show.S01E10.mkv", "Show.S02E01.mkv", "Show.S01E01.mkv", "Show.S10E01.mkv"]
        self.assertEqual(self.names(list(reversed(self.make(names)))),
                         ["Show.S01E01.mkv", "Show.S01E02.mkv", "Show.S01E10.mkv",
                          "Show.S02E01.mkv", "Show.S10E01.mkv"])

    def test_point_five_special(self):
        # Not special-cased: "12.5" splits into 12, ".", 5, and "." sorts before
        # ".mkv", so the special lands after 11 and BEFORE 12 (QCollator's
        # numeric mode does the same: after "12", "." ties and "5" < "m").
        names = ["Show - 11.mkv", "Show - 12.mkv", "Show - 12.5.mkv", "Show - 13.mkv"]
        self.assertEqual(self.names(self.make(names)[::-1]),
                         ["Show - 11.mkv", "Show - 12.5.mkv", "Show - 12.mkv", "Show - 13.mkv"])

    def test_folder_breaks_ties_and_folders_expand_in_place(self):
        root = tmpdir()
        a = self.make(["ep1.mkv", "ep2.mkv"], os.path.join(root, "B"))
        b = self.make(["ep1.mkv"], os.path.join(root, "A"))
        self.make(["x2.mkv", "x10.mkv"], os.path.join(root, "S2"))
        got = expand_paths([a[1], a[0], b[0], os.path.join(root, "S2"), "", os.path.join(root, "nope.mkv")])
        self.assertEqual([os.path.relpath(p, root) for p in got],
                         ["A/ep1.mkv", "B/ep1.mkv", "B/ep2.mkv", "S2/x2.mkv", "S2/x10.mkv"])

    def test_duplicates_and_non_videos_dropped(self):
        p = self.make(["b.mkv", "a.mkv", "a.srt"])
        self.assertEqual(self.names([p[0], p[1], p[0], p[2]]), ["a.mkv", "b.mkv"])


class DB(unittest.TestCase):
    def test_batch_file_rows_keep_resume_and_probe_metadata(self):
        lib = Library(os.path.join(tmpdir(), "library.db"))
        try:
            lib.ensure_file("/a.mkv", 10, 1)
            lib.set_probe("/a.mkv", 10, 1, 100, {"audio_tracks": []})
            lib.set_position("/a.mkv", 25, watched=True, played_at=3)
            lib.ensure_files([("/a.mkv", 20, 2), ("/b.mkv", 30, 4)])
            a, b = lib.file("/a.mkv"), lib.file("/b.mkv")
            self.assertEqual((a.size, a.mtime, b.size, b.mtime), (20, 2, 30, 4))
            self.assertEqual((a.duration, a.tracks, a.last_position, a.watched, a.last_played),
                             (100, {"audio_tracks": []}, 25, True, 3))
            self.assertFalse(a.probe_fresh)
            lib.ensure_files([])
            self.assertEqual(lib.file("/a.mkv"), a)
        finally:
            lib.close()

    def test_round_trip(self):
        path = os.path.join(tmpdir(), "sub", "library.db")
        lib = Library(path)
        lib.ensure_file("/media/v/a.mkv", 10, 1.5)
        lib.ensure_file("/media/v/b.mkv", 20, 2.5)
        tracks = {"audio_tracks": [{"index": 0, "lang": "jpn"}]}
        lib.set_probe("/media/v/a.mkv", 10, 1.5, 1440.0, tracks)
        lib.set_position("/media/v/a.mkv", 600.0)
        lib.set_setting("beamplay_bin", "/x/beamplay")
        lib.save_playlist(["/media/v/b.mkv", "/media/v/a.mkv"], 1)
        lib.close()

        lib = Library(path)
        a = lib.file("/media/v/a.mkv")
        self.assertEqual((a.duration, a.tracks, a.last_position, a.watched), (1440.0, tracks, 600.0, False))
        self.assertTrue(a.probe_fresh)
        self.assertAlmostEqual(a.progress, 600 / 1440)
        self.assertFalse(lib.file("/media/v/b.mkv").probe_fresh)
        self.assertEqual(lib.setting("beamplay_bin"), "/x/beamplay")
        self.assertEqual(lib.setting("missing", "d"), "d")
        self.assertEqual(lib.playlist(), ["/media/v/b.mkv", "/media/v/a.mkv"])
        self.assertEqual(lib.playlist_current(), 1)

        # A changed file keeps its resume state but its probe goes stale.
        lib.ensure_file("/media/v/a.mkv", 11, 9.0)
        a = lib.file("/media/v/a.mkv")
        self.assertEqual(a.last_position, 600.0)
        self.assertFalse(a.probe_fresh)

        lib.set_position("/media/v/a.mkv", 0.0, watched=True)
        self.assertEqual(lib.file("/media/v/a.mkv").progress, 1.0)
        lib.close()

    def test_a_library_era_db_still_opens(self):
        """A legacy library.db (roots, files.root, the
        index) keeps working: positions, settings, playlist and the folder
        memory are read; the roots table is ignored."""
        import sqlite3
        path = os.path.join(tmpdir(), "library.db")
        c = sqlite3.connect(path)
        c.executescript("""
            CREATE TABLE roots (path TEXT PRIMARY KEY, added REAL NOT NULL DEFAULT 0);
            CREATE TABLE files (path TEXT PRIMARY KEY, root TEXT, size INTEGER NOT NULL DEFAULT 0,
                mtime REAL NOT NULL DEFAULT 0, duration REAL, tracks TEXT, probe_error TEXT,
                probed_size INTEGER, probed_mtime REAL, last_position REAL NOT NULL DEFAULT 0,
                watched INTEGER NOT NULL DEFAULT 0, last_played REAL);
            CREATE INDEX files_root ON files(root);
            CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT);
            CREATE TABLE playlist (pos INTEGER PRIMARY KEY, path TEXT NOT NULL);
            INSERT INTO roots(path) VALUES ('/m');
            INSERT INTO files(path, root, size, mtime, duration, last_position, last_played)
                VALUES ('/m/Show/e1.mkv', '/m', 5, 1.0, 100.0, 40.0, 1000.0);
            INSERT INTO settings VALUES ('layout_split', '0.4');
            INSERT INTO playlist VALUES (0, '/m/Show/e1.mkv');
            PRAGMA user_version=1;
        """)
        c.commit()
        c.close()
        lib = Library(path)
        e1 = lib.file("/m/Show/e1.mkv")
        self.assertEqual((e1.last_position, e1.root, e1.last_played), (40.0, "/m", 1000.0))
        self.assertEqual([r.path for r in lib.files_in("/m/Show")], ["/m/Show/e1.mkv"])
        self.assertEqual(lib.setting("layout_split"), "0.4")
        self.assertEqual(lib.playlist(), ["/m/Show/e1.mkv"])
        lib.ensure_file("/m/Show/e2.mkv", 6, 2.0)
        self.assertIsNone(lib.file("/m/Show/e2.mkv").root)
        lib.close()


GOOD = {"path": "/abs/x.mkv", "duration": 5400.1, "start": 0.0, "width": 1920, "height": 1080,
        "frame_rate": "24000/1001", "vfr": False, "codec": "h264",
        "audio_tracks": [{"index": 0, "lang": "jpn", "title": "", "codec": "aac", "channels": 2, "default": True}],
        "subtitle_tracks": [], "sidecar_subtitle": None, "chosen": {"audio_track": 0, "subtitle_track": None}}


class Probe(unittest.TestCase):
    def test_ok(self):
        r = parse_inspect(0, json.dumps(GOOD))
        self.assertTrue(r.ok and r.cacheable)
        self.assertEqual(r.duration, 5400.1)
        self.assertEqual(r.tracks["audio_tracks"][0]["lang"], "jpn")

    def test_contract_error_is_cached(self):
        r = parse_inspect(1, '{"error":"open input: no such file"}\n')
        self.assertEqual(r.error, "open input: no such file")
        self.assertTrue(r.cacheable)

    def test_other_failures_not_cached(self):
        r = parse_inspect(2, "", "flag provided but not defined: -json\nusage: ...")
        self.assertFalse(r.ok or r.cacheable)
        self.assertIn("usage", r.error)
        r = parse_inspect(0, "Duration: 01:30:00\n")  # old plain-text inspect
        self.assertFalse(r.ok or r.cacheable)
        r = parse_inspect(-11, "")
        self.assertIn("-11", r.error)

    def test_bad_duration_and_log_noise(self):
        bad = dict(GOOD, duration=None)
        self.assertIsNone(parse_inspect(0, json.dumps(bad)).duration)
        self.assertIsNone(parse_inspect(0, json.dumps(dict(GOOD, duration="x"))).duration)
        self.assertEqual(parse_inspect(0, "warning: x\n" + json.dumps(GOOD)).duration, 5400.1)

    def test_run_inspect_with_fake_binary(self):
        d = tmpdir()
        fake = executable(os.path.join(d, "beamplay"), (
            "import json, sys\n"
            "assert sys.argv[1:3] == ['inspect', '--json'], sys.argv\n"
            "p = sys.argv[3]\n"
            "if p.endswith('bad.mkv'):\n"
            "    print(json.dumps({'error': 'invalid data'})); sys.exit(1)\n"
            "print(json.dumps({'path': p, 'duration': 12.5}))\n"))
        self.assertEqual(run_inspect(fake, "/x/good.mkv").duration, 12.5)
        r = run_inspect(fake, "/x/bad.mkv")
        self.assertEqual((r.error, r.cacheable), ("invalid data", True))
        r = run_inspect(os.path.join(d, "missing"), "/x/good.mkv")
        self.assertFalse(r.cacheable)


if __name__ == "__main__":
    unittest.main()
