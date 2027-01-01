import json
from pathlib import Path
import unittest
from unittest.mock import patch

from helpers import executable, qapp, spin, tmpdir
from beamplay_ui import console_playlist as console
from beamplay_ui import paths as P
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras


class ConsolePlaylistTest(unittest.TestCase):
    def setUp(self):
        self.dir = Path(tmpdir())
        self.db = Library(":memory:")
        self.addCleanup(self.db.close)

    def tab(self, binary=None):
        qapp()
        player = P.MODULE_DIR / "beamplay"
        if not player.is_file():
            self.skipTest("build beamplay for the console list reader")
        backend = Backend(self.db, binary=str(binary or player))
        self.addCleanup(backend.shutdown)
        dest = self.dir / "list.m3u"
        with patch.object(console, "default_list", return_value=dest):
            extras = Extras(backend, system=False, config_sync=True)
        self.addCleanup(extras.shutdown)
        output = [{"name": "DP-1", "reference_nits": 255, "peak_nits": 359}]
        lights = patch("beamplay_ui.playback_settings.probe_outputs", return_value=output)
        lights.start()
        self.addCleanup(lights.stop)
        return backend, extras, extras.directList

    def movies(self):
        paths = [str(self.dir / name) for name in ("01 日本.mkv", "02.mkv", "03.mkv")]
        for f in paths:
            Path(f).touch()
            self.db.ensure_file(f, 0, 0)
            self.db.set_probe(f, 0, 0, 600, {"audio_tracks": [{"index": 1, "lang": "ja"}]})
        return paths

    def settled(self, tab):
        self.assertTrue(spin(lambda: not tab.busy, timeout=10))
        self.assertEqual(tab.error, "")

    def test_edits_save_and_resume_follows_path(self):
        backend, extras, tab = self.tab()
        a, b, c = self.movies()
        self.db.set_position(a, 0, True, 12)
        self.db.set_position(b, 100, False, 20)
        extras.memory.set_audio(str(self.dir), {"index": 1, "lang": "ja"})
        extras.memory.set_sub(str(self.dir), None)
        with patch.object(extras.shaders, "chosen_for", return_value="/shader.toml"):
            tab.add([b, a, c])
            self.settled(tab)
        lines = tab.path.read_text().splitlines()
        self.assertEqual(lines[3::2], [a, b, c])
        display = json.loads(lines[1].split(" ", 1)[1])
        self.assertEqual(display, dict(output="DP-1", reference_nits=255, peak_nits=359, current=0))
        row = json.loads(lines[4].split(" ", 1)[1])
        self.assertEqual((row["audio_track"], row["subtitle"], row["look"], row["position"]),
                         (1, "off", "/shader.toml", 100))
        record = dict(version=1, files={}, index=1, path=b, position=100, updated=20)
        Path(str(tab.path) + ".resume.json").write_text(json.dumps(record))
        tab.reload()
        self.settled(tab)
        self.assertEqual((tab.summary["current"], tab.summary["position"], tab.summary["remaining"]), (1, 100, 1100))
        self.assertTrue(tab.summary["rows"][0]["watched"])
        tab.move(1, 2)
        self.settled(tab)
        self.assertEqual((tab.summary["current"], tab.summary["remaining"]), (2, 500))
        tab.remove(2)
        self.settled(tab)
        self.assertEqual((tab.summary["current"], tab.summary["remaining"]), (1, 600))
        self.assertEqual(tab.path.read_text().splitlines()[3::2], [a, c])
        self.assertEqual(backend.playlist.paths(), [])
        for i in (1, 0):
            tab.remove(i)
            self.settled(tab)
        self.assertEqual(tab.summary["rows"], [])
        self.assertEqual(tab.path.read_text().splitlines()[3::2], [])

    def test_list_exit_updates_open_library_and_window_uses_same_list(self):
        player = P.MODULE_DIR / "beamplay"
        argslog = self.dir / "launch.json"
        wrapper = executable(str(self.dir / "fake"), f"""import json, os, sys
from pathlib import Path
args = sys.argv[1:]
if args[:2] == ["list", "--json"]:
    os.execv({str(player)!r}, [{str(player)!r}, *args])
if args[0] == "kms-send" or args[:2] == ["list", "play"]:
    Path({str(argslog)!r}).write_text(json.dumps(args))
    path = Path(args[-1])
    a, b, c = path.read_text().splitlines()[3::2]
    progress = dict(position=0, duration=600, watched=True, updated=111)
    Path(str(path) + ".resume.json").write_text(json.dumps(dict(version=1,
        files={{a: progress}}, path=b, position=43, index=1, updated=111)))
    sys.exit(0)
sys.exit(1)
""")
        backend, extras, tab = self.tab(wrapper)
        a, b, c = self.movies()
        tab.add([a, b, c])
        self.settled(tab)
        backend.kms_host_alive = lambda: True
        with patch.object(extras.shaders, "chosen_for", return_value="/changed.toml"):
            tab.play(False, False)
            self.assertTrue(spin(lambda: tab.summary.get("position") == 43, timeout=10))
        self.assertEqual(json.loads(argslog.read_text()), ["kms-send", "--list", "--", str(tab.path)])
        self.assertIn("/changed.toml", tab.path.read_text())
        self.assertTrue(self.db.file(a).watched)
        self.assertTrue(tab.summary["rows"][0]["watched"])
        self.assertEqual((tab.summary["current"], tab.summary["remaining"]), (1, 1157))
        backend.kms_host_alive = lambda: False
        argslog.unlink()
        tab.play(True, True)
        self.assertTrue(spin(lambda: argslog.exists() and not backend.session.running and not tab.busy))
        self.assertEqual(json.loads(argslog.read_text()),
                         ["list", "play", "--window", "--restart", "--file", str(tab.path)])

    def test_service_lookup_ignores_the_machine_running_the_tests(self):
        import os
        units = Path(os.environ["BEAMPLAY_CONSOLE_UNIT_DIR"])
        self.assertNotEqual(units, Path("/etc/systemd/system"))
        self.assertFalse(P.console_service_installed())
        unit = units / f"beamplay-console-{os.getuid()}.service"
        unit.write_text("")
        self.addCleanup(unit.unlink)
        self.assertTrue(P.console_service_installed())

    def test_installed_service_waits_for_export_then_receives_playlist(self):
        player = P.MODULE_DIR / "beamplay"
        launched = self.dir / "started"
        received = self.dir / "handed-over"
        wrapper = executable(str(self.dir / "fake"), f"""import os, sys
from pathlib import Path
args = sys.argv[1:]
if args[:2] == ["list", "--json"]:
    os.execv({str(player)!r}, [{str(player)!r}, *args])
assert args[:3] == ["kms-send", "--list", "--start-service"]
Path({str(launched)!r}).touch()
assert sys.stdin.buffer.read(1) == b"P"
Path({str(received)!r}).write_text(Path(args[-1]).read_text())
""")
        backend, extras, tab = self.tab(wrapper)
        tab.add(self.movies())
        self.settled(tab)
        backend.kms_host_alive = lambda: False
        with patch("beamplay_ui.direct_playlist.console_service_installed", return_value=True), \
                patch.object(extras.shaders, "chosen_for", return_value="/fresh.toml"):
            tab.checkHelper()
            self.assertTrue(tab.helper)
            tab.play(False, False)
            self.assertTrue(spin(lambda: received.exists() and not backend.session.running and not tab.busy))
        self.assertTrue(launched.exists())
        self.assertIn("/fresh.toml", received.read_text())

    def test_import_respects_newer_library_play_and_later_manual_mark(self):
        record = self.dir / "list.m3u.resume.json"
        a, b = str(self.dir / "a"), str(self.dir / "b")
        files = {a: dict(position=119, duration=120, watched=True, updated=100),
                 b: dict(position=37, duration=180, watched=False, updated=101)}
        record.write_text(json.dumps(dict(version=1, files=files)))
        with patch.object(P, "state_dir", return_value=self.dir):
            self.assertEqual(list(console.import_saved_lists(self.db)), [])
        self.assertTrue(self.db.file(a).watched)
        self.assertEqual((self.db.file(b).last_position, self.db.file(b).duration), (37, 180))
        self.db.set_position(a, 0, watched=False)
        self.db.set_position(b, 60, played_at=102)
        console.import_resume(self.db, record)
        self.assertFalse(self.db.file(a).watched)
        self.assertEqual(self.db.file(b).last_position, 60)

    def test_invalid_record_rolls_back_all_rows(self):
        paths = [str(self.dir / k) for k in ("one", "two")]
        valid = dict(position=30, duration=120, watched=False, updated=42)
        record = self.dir / "bad.json"
        record.write_text(json.dumps(dict(version=1, files={paths[0]: valid, paths[1]: {}})))
        with self.assertRaises(ValueError):
            console.import_resume(self.db, record)
        self.assertIsNone(self.db.file(paths[0]))

    def test_bad_export_preserves_previous_list_and_bounds_peak(self):
        dest = self.dir / "list.m3u"
        dest.write_text("original")
        with self.assertRaises(ValueError):
            console.export_list(dest, {}, 0, [("bad\npath", {})])
        self.assertEqual(dest.read_text(), "original")
        outputs = [{"name": "DP-2", "reference_nits": 250, "peak_nits": 400}]
        self.assertEqual(console.display_values(outputs, "DP-2", 800, 900),
                         dict(output="DP-2", reference_nits=400, peak_nits=400))
        with self.assertRaises(ValueError):
            console.display_values(outputs, "wrong", 0, 0)
