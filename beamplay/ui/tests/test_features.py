"""Track memory, continue watching / next unwatched, opening files, stepping."""

import json
import os
import time
import unittest
from unittest.mock import patch

import shutil
import sys

from helpers import FAKE_PLAYER, HERE, executable, qapp, spin, tmpdir, touch

from PySide6.QtCore import QObject, Signal

from beamplay_ui import probe as probe_mod
from beamplay_ui import track_memory as T
from beamplay_ui import watching as W
from beamplay_ui.backend import Backend
from beamplay_ui.db import FileRow, Library
from beamplay_ui.extras import Extras, expand_paths
from beamplay_ui.session import PlayerSession
from beamplay_ui.player_client import PlayerClient, Status



def fake_cli_binary(d):
    """fake_cli.py as a single executable path (probe.run_inspect takes a str)."""
    return executable(os.path.join(d, "beamplay"),
                      f"import sys; sys.path.insert(0, {HERE!r})\n"
                      "import fake_cli; sys.exit(fake_cli.main(sys.argv[1:]))\n")

AUD = [{"index": 0, "lang": "jpn", "title": ""}, {"index": 1, "lang": "eng", "title": "Commentary"},
       {"index": 2, "lang": "eng", "title": ""}]
SUBS = [{"index": 0, "lang": "eng", "title": "Signs"}, {"index": 1, "lang": "eng", "title": "Full"}]


class MatchTrack(unittest.TestCase):
    def test_language_and_title_beat_index(self):
        stored = {"index": 2, "lang": "eng", "title": ""}
        swapped = [{"index": 0, "lang": "eng", "title": ""}, {"index": 1, "lang": "jpn", "title": ""}]
        self.assertEqual(T.match_track(stored, AUD), 2)
        self.assertEqual(T.match_track(stored, swapped), 0)

    def test_unique_language_then_index_fallback(self):
        self.assertEqual(T.match_track({"index": 5, "lang": "jpn", "title": "Main"}, AUD), 0)
        self.assertEqual(T.match_track({"index": 1, "lang": "fre", "title": "x"}, AUD), 1)
        self.assertIsNone(T.match_track({"index": 7, "lang": "fre", "title": "x"}, AUD))
        self.assertEqual(T.match_track({"index": 3}, None), 3, "not probed: index")

    def test_start_args(self):
        mem = {"audio": {"index": 1, "lang": "eng", "title": "Commentary"},
               "sub": {"index": 1, "lang": "eng", "title": "Full"}, "audio_offset": 0.25}
        tracks = {"audio_tracks": AUD, "subtitle_tracks": list(reversed(SUBS))}
        args, late = T.start_args(mem, tracks)
        self.assertEqual(args, ["--audio-track", "1", "--sub-track", "1", "--audio-offset-extra", "0.25"],
                         "the folder's correction, on top of the device's offset")
        self.assertIsNone(late)
        args, late = T.start_args({"audio_offset": 0.25}, None, offset_flag="seconds", base=0.1)
        self.assertEqual((args, late), (["--audio-offset-seconds", "0.35"], None), "older player: base + correction")
        args, late = T.start_args({"sub": {"off": True}, "audio_offset": -0.5}, tracks, offset_flag=False, base=0.2)
        self.assertEqual((args, late), (["--no-subs"], -0.3))
        self.assertEqual(T.load_fields({"audio_offset": 0.05}, None, base=-0.2), {"sub_track": "auto", "audio_offset": -0.15},
                         "load: the open device's base + the correction")
        self.assertEqual(T.start_args(None, tracks), ([], None))

    def test_sidecar_memory(self):
        mem = {"sub": {"index": "sidecar"}}
        tracks = {"subtitle_tracks": SUBS, "sidecar_subtitle": "/show/ep2.ass"}
        self.assertEqual(T.start_args(mem, tracks), (["--sub-track", "sidecar"], None))
        self.assertEqual(T.load_fields(mem, tracks), {"sub_track": "sidecar"})
        self.assertEqual(T.load_fields(mem, {"subtitle_tracks": SUBS}), {"sub_track": "auto"})
        self.assertEqual(T.track_info(tracks, "sub", "sidecar"), {"index": "sidecar"})
        qapp()
        lib = Library(":memory:")
        memory = T.SeriesMemory(lib)
        session = FakeSession()
        tracker = T.SeriesTracker(session, memory, lambda p: tracks)
        session.helloReceived.emit({})
        session.push(sub_track=0)
        session.push(sub_track="sidecar")
        self.assertEqual(memory.get("/show")["sub"], {"index": "sidecar"})
        lib.close()

    def test_db_round_trip(self):
        lib = Library(":memory:")
        m = T.SeriesMemory(lib)
        m.set_audio("/s", {"index": 1, "lang": "eng", "title": ""})
        m.set_sub("/s", None)
        m.set_offset("/s", 0.1)
        self.assertEqual(m.get("/s"), {"audio": {"index": 1, "lang": "eng", "title": ""},
                                       "sub": {"off": True}, "audio_offset": 0.1})
        self.assertEqual(T.describe(m.get("/s")["sub"]), "off")
        m.forget("/s")
        self.assertIsNone(m.get("/s"))
        lib.close()


class FakeSession(QObject):
    helloReceived = Signal("QVariantMap")
    statusChanged = Signal()
    commandDone = Signal(str, "QVariantMap", bool, str)

    def __init__(self):
        super().__init__()
        self.path = "/show/ep1.mkv"
        self.status = Status()
        self.client = PlayerClient(self)
        self.client._send = self.send
        self.sent = []

    def send(self, cmd, callback=None, **fields):
        self.sent.append((cmd, fields))

    def push(self, **st):
        self.status = self.status.merged(st)
        self.statusChanged.emit()


class Tracker(unittest.TestCase):
    def test_status_changes_after_baseline(self):
        qapp()
        lib = Library(":memory:")
        mem = T.SeriesMemory(lib)
        s = FakeSession()
        tracks = {"audio_tracks": AUD, "subtitle_tracks": SUBS}
        tr = T.SeriesTracker(s, mem, lambda p: tracks)
        tr.arm_late_offset(0.3)
        s.helloReceived.emit({})
        self.assertEqual(s.sent, [("audio_offset", {"to": 0.3})])
        s.push(audio_offset=0.0, audio_track=0, sub_track=0)        # baseline
        self.assertIsNone(mem.get("/show"))
        s.push(audio_track=1)
        self.assertEqual(mem.get("/show")["audio"], {"index": 1, "lang": "eng", "title": "Commentary"})
        s.push(sub_track=None)
        self.assertEqual(mem.get("/show")["sub"], {"off": True})
        s.push(audio_offset=0.05)
        self.assertEqual(mem.get("/show")["audio_offset"], 0.05)
        lib.close()


class Watching(unittest.TestCase):
    def row(self, p, pos=0.0, watched=False, played=None, dur=100.0):
        return FileRow(path=p, last_position=pos, watched=watched, last_played=played, duration=dur)

    def test_continue_one_per_folder_newest_first(self):
        rows = [self.row("/a/1", 30, played=10), self.row("/a/2", 40, played=20),
                self.row("/b/1", 50, played=15), self.row("/b/2", 95, played=30),   # past 92%
                self.row("/c/1", 2, played=40), self.row("/d/1", watched=True, played=50)]
        got = [r.path for r in W.continue_watching(rows, exists=lambda p: True)]
        self.assertEqual(got, ["/a/2", "/b/1"])

    def test_next_unwatched(self):
        files = ["/s/e1", "/s/e2", "/s/e3", "/s/e10"]
        rows = {"/s/e1": self.row("/s/e1", watched=True, played=1),
                "/s/e2": self.row("/s/e2", watched=True, played=2)}
        self.assertEqual(W.next_unwatched("/s", rows, files), "/s/e3")
        rows["/s/e10"] = self.row("/s/e10", 30, played=9)
        self.assertEqual(W.next_unwatched("/s", rows, files), "/s/e10", "started one wins")
        rows = {p: self.row(p, watched=True) for p in files}
        self.assertEqual(W.next_unwatched("/s", rows, files), "")


class FeatureBackend(unittest.TestCase):
    def setUp(self):
        qapp()
        self.dir = tmpdir()
        self.show = os.path.join(self.dir, "Show")
        self.other = os.path.join(self.dir, "Other")
        for n in ("ep1.mkv", "ep2.mkv", "ep3.mkv"):
            touch(os.path.join(self.show, n))
        for n in ("a.mkv", "b.mkv"):
            touch(os.path.join(self.other, n))
        touch(os.path.join(self.other, "notes.txt"))
        self._env = dict(os.environ)
        self.argv_log = os.path.join(self.dir, "argv.jsonl")
        self.cmd_log = os.path.join(self.dir, "cmds.jsonl")
        os.environ.update({"FAKE_MODE": "normal", "FAKE_DURATION": "100", "FAKE_ARGV_LOG": self.argv_log,
                           "FAKE_LOG": self.cmd_log, "FAKE_CONFIG": os.path.join(self.dir, "cfg.json"),
                           "FAKE_INSPECT_DIR": os.path.join(self.dir, "inspect")})
        self.lib = Library(os.path.join(self.dir, "library.db"))
        self.b = Backend(self.lib, binary=fake_cli_binary(self.dir), session_factory=lambda _b: PlayerSession(FAKE_PLAYER, connect_timeout=30, retry_ms=20))
        self.x = Extras(self.b, system=False, offset_flag=True, config_sync=True,
                        presets_root=os.path.join(self.dir, "nopresets"))
        self.notices = []
        self.b.notice.connect(self.notices.append)

    def tearDown(self):
        self.x.shutdown()
        self.b.shutdown()
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)

    def argvs(self):
        if not os.path.exists(self.argv_log):
            return []
        with open(self.argv_log) as f:
            return [json.loads(l) for l in f]

    def cmds(self):
        if not os.path.exists(self.cmd_log):
            return []
        with open(self.cmd_log) as f:
            return [json.loads(l) for l in f]

    def play(self, path):
        self.b.open(path)
        s = self.b.session
        self.assertTrue(spin(lambda: s.connected, timeout=15))
        spin(lambda: s.status.audio_offset is not None, timeout=15)

    def stop(self):
        s = self.b.session
        s.quit()
        self.assertTrue(spin(lambda: not s.running, timeout=15))

    def test_output_passed_only_when_config_has_none(self):
        # No config.toml: the player would refuse ("display requires an explicit
        # --output"), so the shell names the overlay's output.
        ep1 = os.path.join(self.show, "ep1.mkv")
        self.play(ep1)
        argv = self.argvs()[-1]
        self.assertIn("--output", argv)
        self.assertEqual(argv[argv.index("--output") + 1], "DP-1")
        self.stop()
        self.x.config.setValue("output", "DP-2")
        self.assertTrue(spin(lambda: self.x.config.text("output") == "DP-2", timeout=15), (self.x.config.error, self.x.config.errorFor("output")))
        self.play(ep1)
        self.assertNotIn("--output", self.argvs()[-1])
        self.stop()

    def test_offset_change_is_remembered_and_passed_next_time(self):
        ep1 = os.path.join(self.show, "ep1.mkv")
        self.play(ep1)
        self.b.session.client.audio_offset(to=0.25)
        self.assertTrue(spin(lambda: (self.x.memory.get(self.show) or {}).get("audio_offset") == 0.25, timeout=15))
        self.stop()
        self.assertIn("offset +250 ms", self.x.memorySummary(ep1))
        self.play(os.path.join(self.show, "ep2.mkv"))
        self.assertEqual(self.argvs()[-1][-3:-1], ["--audio-offset-extra", "0.25"])
        self.stop()
        # Another folder gets nothing.
        self.play(os.path.join(self.other, "a.mkv"))
        self.assertNotIn("--audio-offset-extra", self.argvs()[-1])
        self.stop()

    def test_offset_by_nudge_recorded_from_status_and_late_command(self):
        self.x._offset_flag = False
        self.play(os.path.join(self.show, "ep1.mkv"))
        self.b.session.client.audio_offset(by=-0.1)
        self.assertTrue(spin(lambda: (self.x.memory.get(self.show) or {}).get("audio_offset") == -0.1, timeout=15))
        self.stop()
        self.play(os.path.join(self.show, "ep2.mkv"))
        self.assertNotIn("--audio-offset-seconds", self.argvs()[-1])
        self.assertNotIn("--audio-offset-extra", self.argvs()[-1])
        self.assertTrue(spin(lambda: {"cmd": "audio_offset", "to": -0.1} in
                             [{k: v for k, v in c.items() if k != "id"} for c in self.cmds()], timeout=15))
        self.stop()

    def test_tracks_from_status_matched_by_language(self):
        insp = os.path.join(self.dir, "inspect")
        os.makedirs(insp)
        with open(os.path.join(insp, "ep1.mkv.json"), "w") as f:
            json.dump({"audio_tracks": AUD, "subtitle_tracks": SUBS}, f)
        # ep2 has the English track first.
        with open(os.path.join(insp, "ep2.mkv.json"), "w") as f:
            json.dump({"audio_tracks": [{"index": 0, "lang": "eng", "title": ""},
                                        {"index": 1, "lang": "jpn", "title": ""}],
                       "subtitle_tracks": SUBS}, f)
        ep1 = os.path.join(self.show, "ep1.mkv")
        st = os.stat(ep1)
        self.lib.ensure_file(ep1, st.st_size, st.st_mtime)
        self.lib.set_probe(ep1, st.st_size, st.st_mtime, 100.0, {"audio_tracks": AUD, "subtitle_tracks": SUBS})
        os.environ["FAKE_TRACKS_OK"] = "1"      # a player that accepts track commands
        self.play(ep1)
        s = self.b.session
        s.client.audio_track(index=2)
        s.client.sub_track(index=None)
        self.assertTrue(spin(lambda: (self.x.memory.get(self.show) or {}).get("sub") == {"off": True}, timeout=15))
        self.assertEqual(self.x.memory.get(self.show)["audio"], {"index": 2, "lang": "eng", "title": ""})
        spin(lambda: False, timeout=0.3)    # later statuses carry the same values: no re-record
        self.assertEqual(self.x.memory.get(self.show)["audio"]["index"], 2)
        self.stop()
        os.environ.pop("FAKE_TRACKS_OK")
        self.play(os.path.join(self.show, "ep2.mkv"))   # not probed: inspected at start
        argv = self.argvs()[-1]
        self.assertEqual(argv[argv.index("--audio-track") + 1], "0")
        self.assertIn("--no-subs", argv)
        self.stop()
        self.x.forgetFolder(self.show)
        self.assertIsNone(self.x.memory.get(self.show))
        self.play(os.path.join(self.show, "ep3.mkv"))
        self.assertNotIn("--audio-track", self.argvs()[-1])
        self.stop()

    def test_track_commands_recorded_when_ok_on_old_player(self):
        os.environ["FAKE_OLD"] = "1"          # "unsupported", no track fields in status
        s = self.b.session
        self.play(os.path.join(self.show, "ep1.mkv"))
        s.client.audio_track(index=1)
        spin(lambda: False, timeout=0.3)
        self.assertIsNone((self.x.memory.get(self.show) or {}).get("audio"))
        # Without status track fields, an ok reply is what gets recorded.
        s.commandDone.emit("sub_track", {"index": 1}, True, "")
        self.assertEqual(self.x.memory.get(self.show)["sub"], {"index": 1})
        self.stop()

    def test_tracks_learned_from_status_not_from_the_ok(self):
        s = self.b.session
        self.play(os.path.join(self.show, "ep1.mkv"))
        self.assertTrue(spin(lambda: s.status.has_sub_track))
        # An ok whose switch never lands (e.g. the load failed) records nothing.
        s.commandDone.emit("audio_track", {"index": 3}, True, "")
        self.assertIsNone((self.x.memory.get(self.show) or {}).get("audio"))
        s.client.sub_track(index=None)             # lands in status as null = off
        self.assertTrue(spin(lambda: (self.x.memory.get(self.show) or {}).get("sub") == {"off": True}))
        s.client.audio_track(index=1)
        self.assertTrue(spin(lambda: ((self.x.memory.get(self.show) or {}).get("audio") or {}).get("index") == 1))
        self.stop()

    def test_open_one_vs_several_and_add(self):
        a, b_ = os.path.join(self.other, "a.mkv"), os.path.join(self.other, "b.mkv")
        e3, e1 = os.path.join(self.show, "ep3.mkv"), os.path.join(self.show, "ep1.mkv")
        self.x.openPaths([e1], play=False)
        self.assertEqual([os.path.basename(p) for p in self.b.playlist.paths()], ["ep1.mkv", "ep2.mkv", "ep3.mkv"])
        self.x.openPaths([e3, a, e1], play=False)
        self.assertEqual(self.b.playlist.paths(), [a, e1, e3], "those, in natural order")
        self.x.openUrls(["file://" + b_], )
        self.assertTrue(spin(lambda: self.b.session.running))
        self.stop()
        self.x.addPaths([a, os.path.join(self.other, "notes.txt")])
        self.assertEqual(self.b.playlist.paths()[-1], a)
        self.assertEqual(expand_paths([self.other]), [a, b_])

    def test_handoff_while_running_adds(self):
        a = os.path.join(self.other, "a.mkv")
        self.play(os.path.join(self.show, "ep1.mkv"))
        n = self.b.playlist.count
        self.x.receivePaths([a], False)
        self.assertEqual(self.b.playlist.count, n + 1)
        self.assertTrue(self.b.session.path.endswith("ep1.mkv"))
        self.stop()

    def test_add_many_preserves_current_and_persists_one_batch(self):
        files = [touch(os.path.join(self.other, f"batch-{i:03d}.mkv")) for i in range(100)]
        self.lib.ensure_file(files[0], 123, 456)
        self.lib.set_probe(files[0], 123, 456, 2400, {"audio_tracks": AUD})
        self.lib.set_position(files[0], 600, watched=True, played_at=12)
        existing = self.lib.file(files[0])
        current = os.path.join(self.show, "ep2.mkv")
        self.b.playlist.set_items([current], 0)
        with patch.object(self.lib, "save_playlist", wraps=self.lib.save_playlist) as save:
            added = self.x.addPaths(list(reversed(files)))
        self.assertEqual(added, files)
        self.assertEqual(self.b.playlist.paths(), [current] + files)
        self.assertEqual(self.b.playlist.current_path(), current)
        self.assertEqual(self.lib.playlist(), [current] + files)
        self.assertEqual(self.lib.playlist_current(), 0)
        self.assertEqual(save.call_count, 1)
        self.assertTrue(all(self.lib.file(p) is not None for p in files))
        self.assertEqual(self.lib.file(files[0]), existing)
        reader = Library(self.lib.path)
        try:
            self.assertTrue(all(reader.file(p) is not None for p in files))
        finally:
            reader.close()

    def test_add_many_to_empty_selects_first_and_empty_add_is_noop(self):
        files = [os.path.join(self.other, name) for name in ("a.mkv", "b.mkv")]
        self.x.addPaths(list(reversed(files)))
        self.assertEqual(self.b.playlist.paths(), files)
        self.assertEqual(self.b.playlist.current, 0)
        self.assertEqual(self.lib.playlist_current(), 0)
        with patch.object(self.lib, "save_playlist", wraps=self.lib.save_playlist) as save:
            self.x.addPaths([os.path.join(self.other, "notes.txt")])
        save.assert_not_called()

    def test_step_loads_next_in_the_running_player(self):
        ep1, ep2 = os.path.join(self.show, "ep1.mkv"), os.path.join(self.show, "ep2.mkv")
        self.x.memory.set_sub(self.show, None)
        self.x.memory.set_offset(self.show, 0.15)
        st = os.stat(ep2)
        self.lib.ensure_file(ep2, st.st_size, st.st_mtime)
        self.lib.set_probe(ep2, st.st_size, st.st_mtime, 100.0, {"audio_tracks": AUD, "subtitle_tracks": SUBS})
        self.lib.set_position(ep2, 33.0)
        self.play(ep1)
        s = self.b.session
        loaded = []
        s.loaded.connect(loaded.append)
        self.x.step(1)                         # MPRIS Next
        self.assertTrue(spin(lambda: loaded and s.path == ep2, timeout=10))
        self.assertEqual(len(self.argvs()), 1, "same player process: no window close/reopen")
        self.assertEqual(self.b.playlist.current, 1)
        load = [c for c in self.cmds() if c["cmd"] == "load"][-1]
        self.assertEqual({k: v for k, v in load.items() if k != "id"},
                         {"cmd": "load", "path": ep2, "start": 33.0, "sub_track": None, "audio_offset": 0.15})
        self.assertTrue(spin(lambda: s.position >= 33.0, timeout=15))
        self.assertIsNotNone(self.lib.file(ep1).last_played, "the old file's position was saved")
        self.x.step(-1)                        # MPRIS Previous
        self.assertTrue(spin(lambda: s.path == ep1, timeout=10))
        self.assertEqual(len(self.argvs()), 1)
        self.stop()
        self.x.step(1)
        self.assertEqual(self.b.playlist.current, 1)
        self.assertFalse(s.running, "stepping while stopped doesn't start")

    def _restart_fallback(self):
        self.play(os.path.join(self.show, "ep1.mkv"))
        s = self.b.session
        self.x.step(1)
        self.assertTrue(spin(lambda: len(self.argvs()) == 2 and s.connected and s.path.endswith("ep2.mkv"),
                             timeout=15))
        self.assertEqual(self.b.playlist.current, 1)
        self.stop()

    def test_old_player_falls_back_to_restart(self):
        os.environ["FAKE_OLD"] = "1"           # replies "unsupported" to load
        self._restart_fallback()

    def test_refused_load_falls_back_to_restart(self):
        os.environ["FAKE_LOAD_REFUSE"] = "frame rate differs (23.976 vs 25)"
        self._restart_fallback()

    def test_autoplay_off_by_default(self):
        os.environ.update({"FAKE_DURATION": "1.5", "FAKE_SPEED": "3"})
        self.assertFalse(self.b.autoplayNext)
        self.play(os.path.join(self.show, "ep1.mkv"))
        s = self.b.session
        self.assertTrue(spin(lambda: s.eof, timeout=10))
        spin(lambda: False, timeout=0.5)
        self.assertNotIn("load", [c["cmd"] for c in self.cmds()])
        self.assertTrue(s.path.endswith("ep1.mkv"))
        self.stop()

    def test_autoplay_loads_next_seamlessly(self):
        os.environ.update({"FAKE_DURATION": "1.5", "FAKE_SPEED": "3", "FAKE_LOAD_DURATION": "100"})
        self.b.setAutoplayNext(True)
        self.play(os.path.join(self.show, "ep1.mkv"))
        s = self.b.session
        self.assertTrue(spin(lambda: s.path.endswith("ep2.mkv"), timeout=10))
        self.assertEqual(len(self.argvs()), 1)
        self.assertEqual(self.b.playlist.current, 1)
        self.stop()

    def test_autoplay_never_restarts_when_load_refused(self):
        os.environ.update({"FAKE_DURATION": "1.5", "FAKE_SPEED": "3", "FAKE_LOAD_REFUSE": "frame rate differs"})
        self.b.setAutoplayNext(True)
        self.play(os.path.join(self.show, "ep1.mkv"))
        s = self.b.session
        self.assertTrue(spin(lambda: any("Next episode not started" in n for n in self.notices), timeout=10))
        spin(lambda: False, timeout=0.5)
        self.assertEqual(len(self.argvs()), 1, "no restart: the window flash strains the eyes")
        self.assertTrue(s.running and s.path.endswith("ep1.mkv"))
        self.assertEqual(self.b.playlist.current, 1, "the next one is up for Enter")
        self.stop()

    def test_background_work_waits_while_playing(self):
        self.play(os.path.join(self.show, "ep1.mkv"))
        self.x.enqueuePaths([self.other])       # probes of the new items queued, not run
        a = os.path.join(self.other, "a.mkv")
        spin(lambda: False, timeout=0.6)
        self.assertFalse(self.lib.file(a).probe_fresh)
        self.assertGreater(self.b.deferred_jobs, 0)
        self.stop()
        self.assertTrue(spin(lambda: self.lib.file(a).probe_fresh, timeout=10), "resumes when the player is gone")

    def test_background_subprocesses_run_at_idle_priority(self):
        cmd = probe_mod.low_priority([sys.executable, "-c", "pass"])
        self.assertEqual(cmd[-3:], [sys.executable, "-c", "pass"])
        if shutil.which("nice"):
            self.assertIn("19", cmd)
        if shutil.which("ionice"):
            self.assertEqual(cmd[cmd.index(shutil.which("ionice")) + 1:][:2], ["-c", "3"])
        with self.assertRaises(FileNotFoundError):
            probe_mod.low_priority([os.path.join(self.dir, "missing-binary"), "inspect"])
        res = probe_mod.run_inspect(os.path.join(self.dir, "missing-binary"), "/x.mkv")
        self.assertIn("not found", res.error)

    def test_continue_items_and_next_unwatched(self):
        e1, e2 = os.path.join(self.show, "ep1.mkv"), os.path.join(self.show, "ep2.mkv")
        for p in (e1, e2):
            st = os.stat(p)
            self.lib.ensure_file(p, st.st_size, st.st_mtime)
            self.lib.set_probe(p, st.st_size, st.st_mtime, 100.0, {})
        self.lib.set_position(e1, 0.0, watched=True, played_at=time.time() - 10)
        self.assertEqual(self.x.nextUnwatched(e1), e2)
        self.lib.set_position(e2, 40.0, played_at=time.time())
        self.x._rebuild_continue()
        self.assertEqual([c["path"] for c in self.x.continueItems], [e2])
        self.x.playNextUnwatched(self.show)
        self.assertTrue(spin(lambda: self.b.session.connected and self.b.session.position >= 40, timeout=15))
        self.stop()

    def test_history_queries_match_full_library_results(self):
        paths = [os.path.join(folder, name) for folder, name in
                 [(self.show, "ep1.mkv"), (self.show, "ep2.mkv"), (self.show, "ep3.mkv"),
                  (self.other, "a.mkv"), (self.other, "b.mkv")]]
        for i, p in enumerate(paths):
            self.lib.ensure_file(p, 1, 1)
            self.lib.set_probe(p, 1, 1, 100, {"audio_tracks": AUD, "subtitle_tracks": SUBS})
            self.lib.set_position(p, 40, watched=i == 3,
                                  played_at=[None, 0, 10, 10, 10][i])
        full_files = self.lib.files

        def snapshot():
            self.x._rebuild_continue()
            return (self.x.continueItems, self.x.recentItems, self.x.browser.recentFolders,
                    [self.x.nextUnwatched(p) for p in [self.show, self.show + "/", self.other]])

        # Original queries, with identical tie order and path matching.
        with patch.object(self.lib, "files", side_effect=lambda **_: full_files()), \
             patch.object(self.lib, "files_in", side_effect=lambda f: [
                 r for r in full_files() if os.path.dirname(r.path) == f]):
            expected = snapshot()
        self.assertEqual(snapshot(), expected)
        self.assertEqual([r.path for r in self.lib.files(played_only=True)], paths[1:])


if __name__ == "__main__":
    unittest.main()
