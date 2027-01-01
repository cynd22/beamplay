"""Models and the Backend controller (scan, probe, playlist, play/advance)."""

import json
import os
import unittest

from helpers import FAKE_PLAYER, executable, qapp, spin, tmpdir, touch

from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.models import PlaylistModel, format_time
from beamplay_ui.session import PlayerSession


class PlaylistModelTest(unittest.TestCase):
    def setUp(self):
        qapp()
        self.m = PlaylistModel()
        self.m.set_items(["a", "b", "c", "d"], 1)   # current = b

    def test_move_tracks_current(self):
        self.m.move(1, 3)
        self.assertEqual((self.m.paths(), self.m.current), (["a", "c", "d", "b"], 3))
        self.m.move(0, 3)                            # a moves past the current item
        self.assertEqual((self.m.paths(), self.m.current), (["c", "d", "b", "a"], 2))
        self.m.move(3, 0)
        self.assertEqual((self.m.paths(), self.m.current), (["a", "c", "d", "b"], 3))
        self.m.move(0, 9)                            # out of range: ignored
        self.assertEqual(self.m.paths(), ["a", "c", "d", "b"])

    def test_remove_and_clear(self):
        self.m.remove(0)
        self.assertEqual((self.m.paths(), self.m.current_path()), (["b", "c", "d"], "b"))
        self.m.remove(0)                             # removing current: next becomes current
        self.assertEqual(self.m.current_path(), "c")
        self.m.clear()
        self.assertEqual((self.m.count, self.m.current), (0, -1))


class FormatTime(unittest.TestCase):
    def test_format_time(self):
        self.assertEqual(format_time(3725), "1:02:05")
        self.assertEqual(format_time(65), "1:05")


class BackendTest(unittest.TestCase):
    def setUp(self):
        qapp()
        self.dir = tmpdir()
        self.root = os.path.join(self.dir, "videos")
        for n in ("ep1.mkv", "ep2.mkv", "ep10.mkv", "ep3.mkv"):
            touch(os.path.join(self.root, "Show", n))
        touch(os.path.join(self.root, "Show", "ep2.ass"))
        # Fake inspect: duration 100 for everything, exit-1 error for ep3.
        self.inspect = executable(os.path.join(self.dir, "inspect"), (
            "import json, sys\n"
            "p = sys.argv[-1]\n"
            "if p.endswith('ep3.mkv'):\n"
            "    print(json.dumps({'error': 'invalid data found'})); sys.exit(1)\n"
            "print(json.dumps({'path': p, 'duration': 100.0, 'audio_tracks': []}))\n"))
        self._env = dict(os.environ)
        os.environ.update({"FAKE_MODE": "eof", "FAKE_DURATION": "0.4", "FAKE_SPEED": "2"})
        self.lib = Library(os.path.join(self.dir, "library.db"))
        # Session uses the fake player; probes use the fake inspect.
        self.b = Backend(self.lib, binary=self.inspect, session_factory=lambda _b: PlayerSession(FAKE_PLAYER, connect_timeout=30, retry_ms=20))
        self.b.binaryChanged.connect(lambda: None)
        self.notices = []
        self.b.notice.connect(self.notices.append)

    def tearDown(self):
        self.b.shutdown()
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)

    def test_playlist_files_are_probed_and_cached(self):
        self.b.queue_autoload(os.path.join(self.root, "Show", "ep1.mkv"))
        self.assertTrue(spin(lambda: len([r for r in self.lib.files() if r.probe_fresh]) == 4, timeout=10))
        rows = {os.path.basename(r.path): r for r in self.lib.files()}
        self.assertEqual(rows["ep1.mkv"].duration, 100.0)
        self.assertEqual(rows["ep3.mkv"].probe_error, "invalid data found")
        pl = self.b.playlist
        self.assertEqual(pl.data(pl.index(0), pl.DurationRole), "1:40")

    def test_open_autoloads_plays_and_advances_without_starting(self):
        show = os.path.join(self.root, "Show")
        self.b.open(os.path.join(show, "ep2.mkv"))
        self.assertEqual([os.path.basename(p) for p in self.b.playlist.paths()],
                         ["ep2.mkv", "ep3.mkv", "ep10.mkv"])
        self.assertEqual(self.b.playlist.current, 0)
        self.assertTrue(spin(lambda: self.b.session.running))
        # Fake reaches EOF and exits; the next item becomes current but must not start.
        self.assertTrue(spin(lambda: not self.b.session.running and self.b.playlist.current == 1, timeout=8))
        spin(lambda: False, timeout=0.4)
        self.assertFalse(self.b.session.running, "next item must not auto-start")
        row = self.lib.file(os.path.join(show, "ep2.mkv"))
        self.assertTrue(row.watched)
        # Playlist persisted.
        self.assertEqual(self.lib.playlist()[0], os.path.join(show, "ep2.mkv"))
        self.assertEqual(self.lib.playlist_current(), 1)

    def test_resume_position_and_save(self):
        show = os.path.join(self.root, "Show")
        p = os.path.join(show, "ep1.mkv")
        st = os.stat(p)
        self.lib.ensure_file(p, st.st_size, st.st_mtime)
        self.lib.set_probe(p, st.st_size, st.st_mtime, 100.0, {})
        self.lib.set_position(p, 40.0)
        os.environ.update({"FAKE_MODE": "normal", "FAKE_DURATION": "100", "FAKE_SPEED": "1"})
        self.b.open(p)
        s = self.b.session
        self.assertTrue(spin(lambda: s.connected and s.position >= 40.0, timeout=15))
        s.quit()
        self.assertTrue(spin(lambda: not s.running, timeout=15))
        row = self.lib.file(p)
        self.assertGreaterEqual(row.last_position, 40.0)
        self.assertFalse(row.watched)
        self.assertEqual(self.b.playlist.current, 0, "quitting early keeps the item current")

    def test_player_keys_map_to_commands(self):
        os.environ.update({"FAKE_MODE": "normal", "FAKE_DURATION": "100"})
        log = os.path.join(self.dir, "cmds.jsonl")
        os.environ["FAKE_LOG"] = log
        self.b.open(os.path.join(self.root, "Show", "ep1.mkv"))
        s = self.b.session
        self.assertTrue(spin(lambda: s.connected, timeout=15))
        s.keyEvent.emit({"ev": "key", "key": "Space", "mods": [], "repeat": False})
        s.keyEvent.emit({"ev": "key", "key": "Right", "mods": ["shift"], "repeat": False})
        self.assertTrue(spin(lambda: s.paused, timeout=15))
        with open(log) as f:
            cmds = [json.loads(l) for l in f]
        self.assertIn({"cmd": "seek", "by": 60.0}, [{k: v for k, v in c.items() if k != "id"} for c in cmds])


if __name__ == "__main__":
    unittest.main()


class ProbedSignalTest(unittest.TestCase):
    def test_sizes_over_2_gib_reach_the_slot(self):
        # Files over 2 GiB overflowed a Signal(str, int, ...) in shiboken
        # (OverflowError, the probe result dropped). Size travels as object.
        from beamplay_ui.backend import _Bridge
        qapp()
        b, got = _Bridge(), []
        b.probed.connect(lambda path, size, mtime, res: got.append(size))
        b.probed.emit("/x.mkv", 4695362011, 1.5, None)
        self.assertEqual(got, [4695362011])
