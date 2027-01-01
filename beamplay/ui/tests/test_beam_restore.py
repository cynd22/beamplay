"""The beam back on after the shell's own transitions (autobeam.py), why it is
off (the bar and the library's now-playing line; no toast), and the player log
(session.py): scripted sessions with a fake clock, and the fake player."""

import json
import os
import unittest
from unittest.mock import patch

from helpers import FAKE_PLAYER, qapp, spin, tmpdir, touch

from PySide6.QtCore import QObject, QUrl

from beamplay_ui import keymap as K
from beamplay_ui import session as S
from beamplay_ui.app import MAIN_QML
from beamplay_ui.autobeam import SETTING as AUTO_BEAM
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.overlay import OverlayController
from beamplay_ui.session import PlayerSession
from overlay_harness import Harness
from test_overlay import FAST, StubSession
from test_shaders import FAKE_GRAB, RecordingStub, make_presets

BURST = "missed present burst: beam disabled"


class Clock:
    def __init__(self):
        self.t = 1000.0

    def __call__(self):
        return self.t


class StubBase(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.root = make_presets(self.d)
        self.lib = Library(os.path.join(self.d, "library.db"))
        self.s = RecordingStub()
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: self.s)
        self.x = Extras(self.b, presets_root=self.root, config_sync=True,
                        user_config=os.path.join(self.d, "config.toml"), offset_flag=True,
                        stills_dir=os.path.join(self.d, "stills"), still_command=FAKE_GRAB,
                        restart_delay_ms=40, custom_root=os.path.join(self.d, "shaders"))
        self.ab = self.x.autobeam
        self.clock = self.ab._clock = Clock()
        self.ov = OverlayController(self.b, keymap=K.build(), shaders=self.x.shaders,
                                    autobeam=self.ab, **FAST)
        self.ep = [touch(os.path.join(self.d, "Show", f"e{i}.mkv")) for i in (1, 2)]
        self.b.playlist.set_items(self.ep, 0)
        self.s.path = self.ep[0]

    def tearDown(self):
        self.x.shutdown()
        self.b.shutdown()
        self.lib.close()

    def beam_on_running(self):
        """Started, auto-beam sent, the beam on."""
        self.b.playCurrent()
        self.s.connect_()
        self.s.set_status(beam_ready=True, beam=False, beam_reason="")
        self.assertEqual(self.s.cmds("beam"), [{"cmd": "beam", "on": True, "auto": True}])
        self.s.set_status(beam=True)
        self.clock.t += 30                      # well past the start's window

    def ons(self):
        return [c for c in self.s.cmds("beam") if c.get("on") is True]

    def drop(self, reason, ready):
        self.s.set_status(beam=False, beam_ready=ready, beam_reason=reason)

    def key(self, name):
        self.s.keyEvent.emit({"ev": "key", "key": name, "mods": [], "repeat": False})


class SlowRate(StubBase):
    """25 fps on a 144 Hz panel plans a 25 Hz tube: only the user starts that."""

    def test_never_on_by_itself_at_a_slow_rate(self):
        self.b.playCurrent()
        self.s.connect_()
        self.s.set_status(beam_ready=True, beam_auto=False, beam=False, beam_reason="25 Hz flashes")
        self.assertEqual(self.s.cmds("beam"), [])
        self.s.set_status(beam_auto=True)       # the next file, or a faster panel mode
        self.assertEqual(len(self.ons()), 1)

    def test_a_load_into_a_slow_rate_is_not_restored(self):
        self.beam_on_running()
        self.s.client._send("load", path=self.ep[1])
        self.clock.t += 0.5
        self.s.set_status(beam=False, beam_ready=True, beam_auto=False, beam_reason="25 Hz flashes")
        self.s.set_status(beam_ready=True)
        self.assertEqual(len(self.ons()), 1, "the first file's automatic beam-on only")

    def test_the_users_own_choice_survives_a_seek_but_not_the_next_file(self):
        self.b.playCurrent()
        self.s.connect_()
        self.s.set_status(beam_ready=True, beam_auto=False, beam=False, crt_hz=48.0)
        self.ab._on_command("beam", {}, True, "")          # B
        self.s.set_status(beam=True)
        self.clock.t += 30
        self.s.replies["load"] = (False, "cannot open")
        self.s.client._send("load", path=self.ep[1])
        del self.s.replies["load"]
        self.s.client._send("seek", by=10.0)
        self.drop("warming up", False)
        self.s.set_status(beam_ready=True)
        self.assertEqual(len(self.ons()), 1)
        self.s.set_status(beam=True)
        self.clock.t += 30
        self.s.client._send("load", path=self.ep[1])
        self.drop("warming up", False)
        self.s.set_status(beam_ready=True)
        self.assertEqual(len(self.ons()), 1)


class PlayersOwnControls(StubBase):
    def test_off_in_the_players_menu_stays_off(self):
        self.b.playCurrent()
        self.s.connect_()
        self.s.set_status(beam_ready=True, beam_auto=True, beam=False)
        self.s.set_status(beam=True)
        self.clock.t += 3                       # inside the restore window
        self.s.beamChosen.emit(False)
        self.s.set_status(beam=False, beam_ready=True, beam_reason="")
        self.assertEqual(len(self.ons()), 1, "the start's automatic beam-on only")
        self.s.client.look(path="/p/x.toml")
        self.s.set_status(beam_ready=True)
        self.assertEqual(len(self.ons()), 1, "and it stays off")

    def test_a_slow_rate_is_approved_only_for_itself(self):
        self.b.playCurrent()
        self.s.connect_()
        self.s.set_status(beam_ready=True, beam_auto=False, beam=False, crt_hz=48.0)
        self.s.beamChosen.emit(True)
        self.s.set_status(beam=True)
        self.clock.t += 30
        self.s.client.look(path="/p/slower.toml")
        self.clock.t += 0.5
        self.s.set_status(beam=False, beam_ready=True, crt_hz=24.0, beam_reason="24 Hz flashes")
        self.assertEqual(self.ons(), [], "48 was a yes to 48")
        self.s.set_status(crt_hz=47.98)
        self.assertEqual(len(self.ons()), 1, "back at the approved rate")


class Restore(StubBase):
    def test_look_switch_drop_restored_once_when_ready(self):
        self.beam_on_running()
        self.s.client.look(path="/p/x.toml")
        self.clock.t += 0.5
        self.drop("warming up hardware feedback", False)
        self.assertEqual(len(self.ons()), 1, "not while timing isn't ready")
        self.assertEqual(self.ov.toast, "", "no toast")
        self.assertEqual(self.ov.autobeam.offText, "BEAM OFF · warming up hardware feedback")
        self.clock.t += 1.0
        self.s.set_status(beam_ready=True, beam_reason="")
        self.assertEqual(len(self.ons()), 2, "restored as soon as beam_ready")
        self.assertEqual(self.ab.restored, 1)
        self.s.set_status(beam_ready=True)
        self.assertEqual(len(self.ons()), 2, "once")
        self.s.set_status(beam=True)
        self.assertEqual(self.ov.autobeam.offText, "")

    def test_every_transition_counts_and_the_window_is_5_s(self):
        for cmd, fields in (("load", {"path": self.ep[1]}), ("seek", {"by": 10.0}),
                            ("chapter", {"by": 1}), ("audio_track", {"index": 1}),
                            ("sub_track", {"index": None})):
            with self.subTest(cmd=cmd):
                self.s.end()
                self.s.sent.clear()
                self.ab._user_off = False
                self.beam_on_running()
                self.s.client._send(cmd, **fields)
                self.clock.t += 4.0
                self.drop(BURST, True)
                self.assertEqual(len(self.ons()), 2, f"{cmd}: restored")
        self.s.set_status(beam=True)
        self.clock.t += 20
        self.s.client.seek(by=10.0)
        self.clock.t += 6.0                       # outside the window
        self.drop(BURST, True)
        self.assertEqual(len(self.ons()), 2, "a drop 6 s later isn't the transition's")

    def test_transition_with_the_beam_off_does_nothing(self):
        self.b.playCurrent()
        self.s.connect_()
        self.s.set_status(beam_ready=False, beam=False)     # never ready yet
        self.s.client.look(path="/p/x.toml")
        self.s.set_status(beam_ready=True)
        self.assertEqual(len(self.ons()), 1, "only the start's auto-beam")

    def test_no_restore_when_the_user_turned_it_off(self):
        self.beam_on_running()
        self.s.client.look(path="/p/x.toml")
        self.key("B")                                        # the user's toggle, in the window
        self.assertEqual(self.s.cmds("beam")[-1], {"cmd": "beam"})
        self.drop("", True)
        self.s.set_status(beam_ready=True)
        self.assertEqual(len(self.ons()), 1, "the user's off stands")
        self.assertEqual(self.ov.autobeam.offText, "", "the user turned it off: no BEAM OFF")
        self.assertEqual(self.ov.toast, "")
        # A later transition with the beam off: still nothing.
        self.s.client.seek(by=10.0)
        self.drop(BURST, True)
        self.assertEqual(len(self.ons()), 1)

    def test_no_restore_for_a_plain_playback_burst(self):
        self.beam_on_running()
        self.drop(BURST, True)                              # no transition near it
        self.s.set_status(beam_ready=True)
        self.clock.t += 1
        self.s.set_status(beam_ready=True)
        self.assertEqual(len(self.ons()), 1, "a burst during playback stays off")
        self.assertEqual(self.ov.autobeam.offText, "BEAM OFF · " + BURST)
        self.assertFalse(hasattr(self.ab, "notice"), "no 'B turns it back on' toast")
        self.assertEqual(self.ov.toast, "", "the bar's beam-off slot says why; no toast")

    def test_gives_up_after_a_second_drop(self):
        self.beam_on_running()
        self.s.client.look(path="/p/x.toml")
        self.drop(BURST, True)
        self.assertEqual(len(self.ons()), 2, "the first drop: restored")
        self.s.set_status(beam=True)
        self.clock.t += 3
        self.drop(BURST, True)                              # same transition: no window left
        self.assertEqual(len(self.ons()), 2)
        self.s.set_status(beam=True)                        # (the user's B, say)
        self.clock.t += 2
        self.s.client.look(path="/p/y.toml")               # a new switch, 5 s after the restore
        self.drop(BURST, True)
        self.assertEqual(len(self.ons()), 2, "within 10 s of a restore: given up")
        self.assertEqual(self.ov.toast, "")
        self.s.set_status(beam=True)
        self.clock.t += 11
        self.s.client.look(path="/p/z.toml")
        self.drop(BURST, True)
        self.assertEqual(len(self.ons()), 3, "later switches restore again")

    def test_setting_off_never_restores(self):
        self.beam_on_running()
        self.ab.setEnabled(False)
        self.assertEqual(self.lib.setting(AUTO_BEAM), "0")
        self.s.client.look(path="/p/x.toml")
        self.drop(BURST, True)
        self.assertEqual(len(self.ons()), 1)

    def test_a_restart_counts(self):
        self.beam_on_running()
        self.s.end()
        self.b.playCurrent()                                # restart at the spot
        self.s.connect_()
        self.s.set_status(beam_ready=True, beam=False)
        self.assertEqual(len(self.ons()), 2, "the start's auto-beam")
        self.s.set_status(beam=True)
        self.clock.t += 2
        self.drop(BURST, True)                              # the restart's warm-up
        self.assertEqual(len(self.ons()), 3, "restored once")
        self.s.set_status(beam=True)
        self.clock.t += 1
        self.drop(BURST, True)
        self.assertEqual(len(self.ons()), 3, "not twice")


class BarText(unittest.TestCase):
    def test_bar_and_now_playing_show_why(self):
        qapp()
        s = StubSession()
        h = Harness(s, tmpdir())
        try:
            win, errs = h.load(QUrl.fromLocalFile(str(MAIN_QML)))
            self.assertEqual(errs, [])
            win.hide()
            s.connect_()
            s.running = True
            s.set_status(beam_ready=True, beam=False)
            s.set_status(beam=True)
            s.set_status(beam=False, beam_reason=BURST)
            self.assertEqual(h.overlay.autobeam.offText, "BEAM OFF · " + BURST)
            line = win.findChild(QObject, "nowPlayingStatus")
            self.assertTrue(spin(lambda: line.property("text") == "BEAM OFF · " + BURST, timeout=5),
                            line.property("text"))
            prev, errs = h.load_preview(1280, 720)
            self.assertEqual(errs, [])
            item = prev.findChild(QObject, "beamOff")
            reason = prev.findChild(QObject, "beamOffReason")
            self.assertIsNotNone(item)
            self.assertEqual((item.property("text"), reason.property("text")), ("beam off · ", BURST))
            self.assertTrue(item.property("visible"))
            s.set_status(beam=True)
            self.assertFalse(item.property("visible"))
            self.assertTrue(spin(lambda: line.property("text") != "BEAM OFF · " + BURST, timeout=5))
            self.assertEqual(h.ours(), [], "\n".join(h.ours()))
            prev.deleteLater()
            win.deleteLater()
        finally:
            h.close()


class FakePlayerBase(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self._env = dict(os.environ)
        self.logs = os.path.join(self.d, "state")
        os.environ.update({"XDG_STATE_HOME": self.logs, "FAKE_LOG": os.path.join(self.d, "cmds.jsonl"),
                           "FAKE_DURATION": "500", "FAKE_BEAM_READY": "0.2"})
        self.lib = Library(os.path.join(self.d, "library.db"))
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: PlayerSession(FAKE_PLAYER, connect_timeout=30,
                                                                  retry_ms=20))
        self.root = make_presets(self.d)
        self.x = None

    def make_extras(self):
        self.x = Extras(self.b, presets_root=self.root, config_sync=True,
                        user_config=os.path.join(self.d, "config.toml"),
                        stills_dir=os.path.join(self.d, "stills"), still_command=FAKE_GRAB,
                        custom_root=os.path.join(self.d, "shaders"), offset_flag=True)
        return self.x

    def tearDown(self):
        s = self.b.session
        if s.running:
            s.quit()
            spin(lambda: not s.running, timeout=15)
        if self.x is not None:
            self.x.shutdown()
        self.b.shutdown()
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)

    def cmds(self):
        try:
            with open(os.environ["FAKE_LOG"]) as f:
                return [json.loads(l) for l in f if l.strip()]
        except OSError:
            return []


class ThroughFakePlayer(FakePlayerBase):
    def test_look_switch_drop_restored(self):
        os.environ["FAKE_LOOK_DROP"] = "0.4"
        x = self.make_extras()
        video = touch(os.path.join(self.d, "Show", "e1.mkv"))
        self.b.open(video)
        s = self.b.session
        self.assertTrue(spin(lambda: s.status.beam is True, timeout=15), "auto-beam")
        target = os.path.join(self.root, "look", "a.toml")
        self.assertTrue(os.path.isfile(target), os.listdir(self.root))
        s.client.look(path=target)
        self.assertTrue(spin(lambda: s.status.look == target, timeout=15))
        self.assertTrue(spin(lambda: s.status.beam is True, timeout=15),
                        "back on once beam_ready returned")
        self.assertEqual(x.autobeam.restored, 1)
        ons = [c for c in self.cmds() if c["cmd"] == "beam" and c.get("on") is True]
        self.assertEqual(len(ons), 2, "the start's auto-beam and one restore")
        with open(s.log_path) as f:
            text = f.read()
        self.assertIn("event=look path=", text)
        self.assertIn("# ui: ", text)
        self.assertIn("event=beam_off reason=requalify", text)
        self.assertIn("beam off: warming up hardware feedback (after a transition)", text)
        self.assertIn("beam restored after a transition", text)

    def test_plain_playback_burst_stays_off(self):
        os.environ["FAKE_DROP_AT"] = "1.2"
        x = self.make_extras()
        x.autobeam._window_s = 0.3      # the start's own window is long over at the burst
        video = touch(os.path.join(self.d, "Show", "e1.mkv"))
        self.b.open(video)
        s = self.b.session
        self.assertTrue(spin(lambda: s.status.beam is True, timeout=15))
        self.assertTrue(spin(lambda: s.status.beam_reason == BURST, timeout=15))
        spin(lambda: False, timeout=0.5)
        self.assertFalse(s.status.beam)
        self.assertEqual(x.autobeam.restored, 0)
        self.assertEqual(x.autobeam.offText, "BEAM OFF · " + BURST)


class PlayerLog(FakePlayerBase):
    def test_timing_logs_pruned_at_start_and_after_growth(self):
        d = os.path.join(self.logs, "beamplay", "logs")
        os.makedirs(d)
        for i in range(S.TIMING_LOG_KEEP + 1):
            p = touch(os.path.join(d, f"timing-{i}.jsonl"))
            os.utime(p, ns=(1_000_000_000 * (i + 1),) * 2)
        argv_log = os.path.join(self.d, "argv.jsonl")
        os.environ.update({"BEAMPLAY_TIMING_LOG": "1", "FAKE_ARGV_LOG": argv_log})
        self.b.open(touch(os.path.join(self.d, "film.mkv")))
        s = self.b.session
        self.assertTrue(spin(lambda: s.connected, timeout=15))
        self.assertFalse(os.path.exists(os.path.join(d, "timing-0.jsonl")))
        with open(argv_log) as f:
            argv = json.loads(f.readline())
        path = argv[argv.index("--timing-log") + 1]
        self.assertEqual(os.path.dirname(path), d)
        # The fake player does not write timing data: simulate a long run using
        # a sparse file, so the test consumes no gigabytes of disk space.
        with open(path, "w") as f:
            f.truncate(S.TIMING_LOG_MAX_BYTES)
        self.assertTrue(s.running)
        self.assertTrue(os.path.exists(path))
        s.quit()
        self.assertTrue(spin(lambda: not s.running, timeout=15))
        self.assertTrue(spin(lambda: s._finished_emitted, timeout=15))
        self.assertEqual([n for n in os.listdir(d) if n.startswith("timing-")],
                         [os.path.basename(path)], "growth pruned on exit, newest kept")

    def test_log_written_and_rotated(self):
        d = os.path.join(self.logs, "beamplay", "logs")
        os.makedirs(d)
        for i in range(25):                               # older runs
            p = os.path.join(d, f"player-20200101-0000{i:02d}.log")
            with open(p, "w") as f:
                f.write("old\n")
            os.utime(p, ns=(1_000_000_000 * (i + 1),) * 2)
        x = self.make_extras()
        video = touch(os.path.join(self.d, "Show", "e1.mkv"))
        self.b.open(video)
        s = self.b.session
        self.assertTrue(spin(lambda: s.connected, timeout=15))
        path = s.log_path
        self.assertEqual(os.path.dirname(path), d)
        self.assertRegex(os.path.basename(path), r"^player-\d{8}-\d{6}(-\d+)?\.log$")
        names = sorted(n for n in os.listdir(d) if n.startswith("player-"))
        self.assertEqual(len(names), S.LOG_KEEP, "the newest 20 kept")
        self.assertNotIn("player-20200101-000000.log", names, "the oldest went")
        self.assertIn("player-20200101-000024.log", names)
        s.quit()
        self.assertTrue(spin(lambda: not s.running, timeout=15))
        with open(path) as f:
            text = f.read()
        lines = text.splitlines()
        self.assertEqual(lines[0], "# beamplay player log")
        self.assertTrue(lines[1].startswith("# time: "))
        self.assertEqual(lines[2], f"# file: {video}")
        argv = json.loads(lines[3][len("# argv: "):])
        self.assertIn("--control", argv)
        self.assertEqual(argv[-1], video)
        self.assertIn("event=fake_start", text)
        self.assertTrue(lines[-1].startswith("# exit: code 0"), lines[-1])
        # View → Open player log opens the newest.
        opened = []
        x.open_folder_fn = lambda p: opened.append(p) or True
        self.assertTrue(x.openPlayerLog())
        self.assertEqual(opened, [path])

    def test_problem_report_is_written_and_opened(self):
        x = self.make_extras()
        tool = os.path.join(self.d, "player")
        for body, opens in (('[ "$1 $2" = "report --out" ] && echo ok > "$3"', True), ("exit 1", False)):
            with open(tool, "w") as f:
                f.write("#!/bin/sh\n" + body + "\n")
            os.chmod(tool, 0o755)
            self.b._binary_override = tool
            opened, notices = [], []
            x.open_folder_fn = lambda p: opened.append(p) or True
            self.b.notice.connect(notices.append)
            self.assertTrue(x.makeReport())
            self.assertTrue(spin(lambda: notices, timeout=15))
            self.assertEqual(len(opened), int(opens))
            self.assertIn("read it through" if opens else "no problem report", notices[0].lower())
            self.b.notice.disconnect(notices.append)
        self.b._binary_override = os.path.join(self.d, "missing")
        self.b.notice.connect(notices.append)
        notices.clear()
        x.makeReport()
        self.assertTrue(spin(lambda: notices, timeout=15))
        self.assertIn("No problem report", notices[0])

    def test_open_player_log_without_any(self):
        x = self.make_extras()
        notices = []
        self.b.notice.connect(notices.append)
        x.open_folder_fn = lambda p: self.fail("nothing to open")
        self.assertFalse(x.openPlayerLog())
        self.assertEqual(notices, ["No player log yet"])

    def test_rotate_keeps_newest(self):
        d = tmpdir()
        for i in range(5):
            p = os.path.join(d, f"player-{i}.log")
            open(p, "w").close()
            os.utime(p, ns=(1_000_000_000 * (i + 1),) * 2)
        open(os.path.join(d, "other.txt"), "w").close()
        S.rotate_logs(d, keep=2)
        self.assertEqual(sorted(os.listdir(d)), ["other.txt", "player-3.log", "player-4.log"])
        self.assertEqual(S.newest_log(d), os.path.join(d, "player-4.log"))


class TimingLogRotation(unittest.TestCase):
    def setUp(self):
        self.d = tmpdir()

    def log(self, i, size=10):
        p = os.path.join(self.d, f"timing-{i}.jsonl")
        with open(p, "wb") as f:
            f.truncate(size)
        os.utime(p, ns=(1_000_000_000 * (i + 1),) * 2)
        return p

    def names(self):
        return sorted(os.listdir(self.d))

    def test_count_limit_keeps_newest_by_mtime(self):
        for i in range(5):
            self.log(i)
        os.utime(os.path.join(self.d, "timing-0.jsonl"), ns=(9_000_000_000,) * 2)
        S.rotate_logs(self.d, timing_keep=2)
        self.assertEqual(self.names(), ["timing-0.jsonl", "timing-4.jsonl"])

    def test_size_limit_removes_oldest_until_at_cap(self):
        for i in range(5):
            self.log(i)
        S.rotate_logs(self.d, timing_max_bytes=20)
        self.assertEqual(self.names(), ["timing-3.jsonl", "timing-4.jsonl"])

    def test_running_file_is_kept_and_counts_toward_limits(self):
        active = self.log(0, size=15)  # deliberately oldest
        for i in range(1, 5):
            self.log(i)
        S.rotate_logs(self.d, timing_keep=2, timing_max_bytes=25, active_timing=active)
        self.assertEqual(self.names(), ["timing-0.jsonl", "timing-4.jsonl"])

    def test_running_file_can_exceed_cap_until_exit(self):
        active = self.log(0, size=30)
        self.log(1)
        S.rotate_logs(self.d, timing_max_bytes=20, active_timing=active)
        self.assertEqual(self.names(), ["timing-0.jsonl"])
        S.rotate_logs(self.d, timing_max_bytes=20)
        self.assertEqual(self.names(), [])

    def test_pending_file_reserves_a_count_slot(self):
        for i in range(3):
            self.log(i)
        pending = os.path.join(self.d, "timing-next.jsonl")
        S.rotate_logs(self.d, timing_keep=2, active_timing=pending)
        self.assertEqual(self.names(), ["timing-2.jsonl"])
        self.assertFalse(os.path.exists(pending), "the player creates the file")

    def test_nonmatching_files_untouched_and_player_retention_independent(self):
        for n in ("other.txt", "timing-a.log", "timing-a.jsonl.bak", "other.jsonl",
                  "player-a.log", "player-b.log"):
            touch(os.path.join(self.d, n))
        self.log(0)
        S.rotate_logs(self.d, timing_keep=0, timing_max_bytes=0)
        self.assertEqual(self.names(), ["other.jsonl", "other.txt", "player-a.log",
                                       "player-b.log", "timing-a.jsonl.bak", "timing-a.log"])

    def test_pruning_errors_do_not_interrupt_session(self):
        self.log(0)
        with patch.object(S.os, "unlink", side_effect=OSError("cannot unlink")):
            S.rotate_logs(self.d, timing_keep=0)
        self.assertEqual(self.names(), ["timing-0.jsonl"])
        S.rotate_logs(os.path.join(self.d, "missing"))


if __name__ == "__main__":
    unittest.main()
