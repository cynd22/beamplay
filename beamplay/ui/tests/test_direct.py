"""Direct display mode from the library (docs/kms.md): the setting, kms-send
in place of `play`, the fallback to a window without a kms-host, stop(), and
the overlay keeping its invisible surfaces and menus out of the way."""

import json
import os
import socket
import sys
import unittest
from unittest.mock import patch

from helpers import HERE, qapp, spin, tmpdir, touch

from beamplay_ui import backend as backend_mod
from beamplay_ui import paths as P
from beamplay_ui.backend import Backend, kms_host_alive
from beamplay_ui.db import Library
from beamplay_ui.session import PlayerSession

FAKE_KMS = [sys.executable, "-I", os.path.join(HERE, "fake_kms_send.py")]


def argv_log(path):
    if not os.path.exists(path):
        return []
    with open(path) as f:
        return [json.loads(l) for l in f if l.strip()]


class DirectSessionTest(unittest.TestCase):
    def setUp(self):
        qapp()
        self.dir = tmpdir()
        self.media = touch(os.path.join(self.dir, "Show", "ep1.mkv"))
        self._env = dict(os.environ)
        self.argv = os.path.join(self.dir, "argv.jsonl")
        os.environ.update({"FAKE_MODE": "normal", "FAKE_DURATION": "100", "FAKE_KMS_ARGV": self.argv,
                           "FAKE_KMS_SIGNALS": os.path.join(self.dir, "signals")})
        self.s = PlayerSession(FAKE_KMS, connect_timeout=30, retry_ms=20)
        self.finished = []
        self.s.finished.connect(self.finished.append)

    def tearDown(self):
        if self.s.running:
            self.s.stop()
            self.s.wait_finished(3000)
        os.environ.clear()
        os.environ.update(self._env)

    def test_direct_runs_kms_send_with_the_play_args(self):
        sock = P.new_socket_path()
        self.s.start(self.media, sock, 12.5, extra_args=["--look", "/x.toml"], direct=True)
        self.assertTrue(spin(lambda: self.s.connected), self.s.stderr_tail())
        self.assertTrue(self.s.direct)
        argv = argv_log(self.argv)[0]
        self.assertEqual(argv[:2], ["kms-send", "--"])
        self.assertNotIn("play", argv)
        self.assertEqual(argv[2:4], ["--control", sock])
        self.assertIn("--start", argv)
        self.assertEqual(argv[-3:], ["--look", "/x.toml", self.media])
        # The control socket, commands and quit are the same as in a window.
        self.s.seekTo(30.0)
        self.assertTrue(spin(lambda: abs(self.s.position - 30.0) < 0.5))
        self.s.quit()
        self.assertTrue(spin(lambda: self.finished))
        self.assertEqual(self.finished[0]["exit_code"], 0)
        self.assertTrue(self.finished[0]["direct"])

    def test_window_mode_unchanged(self):
        os.environ.pop("FAKE_KMS_ARGV")
        from helpers import FAKE_PLAYER
        s = PlayerSession(FAKE_PLAYER, connect_timeout=30, retry_ms=20)
        s.start(self.media, P.new_socket_path())
        self.assertTrue(spin(lambda: s.connected))
        self.assertFalse(s.direct)
        s.stop()
        self.assertTrue(spin(lambda: not s.running))

    def test_stop_before_connect_terminates_kms_send(self):
        # stop() while not connected sends SIGTERM to kms-send, which
        # forwards it to the host (the Go side); the fake records it.
        os.environ["FAKE_KMS"] = "hang"
        self.s.start(self.media, P.new_socket_path(), direct=True)
        self.assertTrue(spin(lambda: any("phase=started" in l for l in self.s.stderr_tail())))
        self.s.stop()
        self.assertTrue(spin(lambda: self.finished, timeout=10))
        with open(os.environ["FAKE_KMS_SIGNALS"]) as f:
            self.assertEqual(f.read(), "TERM\n")
        self.assertEqual(self.finished[0]["exit_code"], 0)

    def test_no_host_exit_code_reaches_the_summary(self):
        os.environ["FAKE_KMS"] = "nohost"
        self.s.start(self.media, P.new_socket_path(), direct=True)
        self.assertTrue(spin(lambda: self.finished))
        f = self.finished[0]
        self.assertEqual((f["exit_code"], f["connected"], f["direct"]), (69, False, True))
        self.assertIn("no kms-host is running", f["error"])

    def test_stop_stuck_player_keeps_relay_for_exit_report(self):
        # The first SIGTERM asks the host to stop; the second requests
        # SIGKILL for the player without killing the relay itself.
        os.environ["FAKE_KMS"] = "stuck"
        self.s.start(self.media, P.new_socket_path(), direct=True)
        self.assertTrue(spin(lambda: any("phase=started" in l for l in self.s.stderr_tail())))
        with patch("beamplay_ui.session.STOP_GRACE_MS", 100):
            self.s.stop()
            self.assertTrue(spin(lambda: self.finished), self.s.stderr_tail())
        with open(os.environ["FAKE_KMS_SIGNALS"]) as f:
            self.assertEqual(f.read(), "TERM\nTERM\n")
        self.assertEqual(self.finished[0]["exit_code"], 137)
        self.assertTrue(any("phase=exit code=137" in l for l in self.s.stderr_tail()),
                        "relay was killed before reporting the player's exit")

    def test_stop_after_connection_uses_second_term_before_killing_relay(self):
        os.environ["FAKE_KMS"] = "stuck"
        self.s.start(self.media, P.new_socket_path(), direct=True)
        self.assertTrue(spin(lambda: any("phase=started" in l for l in self.s.stderr_tail())))
        # Model a previously connected player that no longer answers quit.
        # The live fake relay records the real signals and reports its exit.
        with patch.object(self.s, "_connected", True), patch.object(self.s.client, "quit") as quit, \
                patch("beamplay_ui.session.STOP_GRACE_MS", 100):
            self.s.stop()
            quit.assert_called_once_with()
            self.assertTrue(spin(lambda: self.finished), self.s.stderr_tail())
        with open(os.environ["FAKE_KMS_SIGNALS"]) as f:
            self.assertEqual(f.read(), "TERM\nTERM\n")
        self.assertEqual(self.finished[0]["exit_code"], 137)
        self.assertTrue(any("phase=exit code=137" in l for l in self.s.stderr_tail()))


class DirectBackendTest(unittest.TestCase):
    def setUp(self):
        qapp()
        self.dir = tmpdir()
        self.root = os.path.join(self.dir, "videos")
        for n in ("ep1.mkv", "ep2.mkv"):
            touch(os.path.join(self.root, "Show", n))
        self._env = dict(os.environ)
        self.argv = os.path.join(self.dir, "argv.jsonl")
        os.environ.update({"FAKE_MODE": "normal", "FAKE_DURATION": "100", "FAKE_KMS_ARGV": self.argv})
        self.lib = Library(os.path.join(self.dir, "library.db"))
        # The binary: fake kms-send when asked for `kms-send`, else the fake player.
        self.b = Backend(self.lib, session_factory=lambda _b: PlayerSession(FAKE_KMS, connect_timeout=30, retry_ms=20))
        self.alive = True
        self.b.kms_host_alive = lambda: self.alive
        self.service = False
        self.b.console_service_installed = lambda: self.service
        self.notices = []
        self.b.notice.connect(self.notices.append)

    def tearDown(self):
        s = self.b.session
        if s.running:
            s.stop()
            s.wait_finished(3000)
        self.b.shutdown()
        os.environ.clear()
        os.environ.update(self._env)

    def play(self):
        self.b.open(os.path.join(self.root, "Show", "ep1.mkv"))

    def test_setting_off_by_default_and_saved(self):
        self.assertFalse(self.b.directDisplay)
        self.b.setDirectDisplay(True)
        self.assertTrue(self.b.directDisplay)
        self.assertEqual(self.lib.setting(backend_mod.DIRECT_SETTING), "1")
        self.b.setDirectDisplay(False)
        self.assertFalse(Backend(self.lib, session_factory=lambda _b: PlayerSession(FAKE_KMS)).directDisplay)

    def test_setting_on_with_host_plays_direct(self):
        self.b.setDirectDisplay(True)
        self.play()
        s = self.b.session
        self.assertTrue(spin(lambda: s.connected), s.stderr_tail())
        self.assertTrue(s.direct)
        self.assertEqual(argv_log(self.argv)[0][:2], ["kms-send", "--"])
        self.assertEqual(self.notices, [])

    def test_installed_service_plays_a_single_file_direct(self):
        self.b.setDirectDisplay(True)
        self.alive, self.service = False, True
        self.assertEqual(self.b.directReady(), "service")
        self.play()
        s = self.b.session
        self.assertTrue(spin(lambda: s.connected), s.stderr_tail())
        self.assertTrue(s.direct)
        self.assertEqual(argv_log(self.argv)[0][:3], ["kms-send", "--start-service", "--"])
        self.assertEqual(self.notices, [])

    def test_waiting_host_is_preferred_to_the_service(self):
        self.b.setDirectDisplay(True)
        self.service = True
        self.play()
        self.assertTrue(spin(lambda: self.b.session.connected), self.b.session.stderr_tail())
        self.assertEqual(argv_log(self.argv)[0][:2], ["kms-send", "--"])

    def test_no_host_falls_back_to_window_and_says_so_once(self):
        # The fake binary is fake_kms_send.py; a window start gives it `play`,
        # which it refuses, so watch the argv instead of the connection.
        self.b.setDirectDisplay(True)
        self.alive = False
        self.play()
        s = self.b.session
        self.assertTrue(spin(lambda: not s.running and argv_log(self.argv)))
        self.assertFalse(s.direct)
        self.assertEqual(argv_log(self.argv)[0][0], "play")
        hints = [n for n in self.notices if "kms-host" in n]
        self.assertEqual(len(hints), 1)
        self.assertIn("Ctrl+Alt+F3", hints[0])
        self.b.playCurrent()
        self.assertTrue(spin(lambda: not s.running and len(argv_log(self.argv)) == 2))
        self.assertEqual(len([n for n in self.notices if "kms-host" in n]), 1, self.notices)

    def test_host_gone_after_check_restarts_in_a_window(self):
        self.b.setDirectDisplay(True)
        os.environ["FAKE_KMS"] = "nohost"
        self.play()
        s = self.b.session
        self.assertTrue(spin(lambda: len(argv_log(self.argv)) >= 2), argv_log(self.argv))
        runs = argv_log(self.argv)
        self.assertEqual(runs[0][:2], ["kms-send", "--"])
        self.assertEqual(runs[1][0], "play")
        self.assertEqual(len([n for n in self.notices if "kms-host" in n]), 1, self.notices)
        self.assertTrue(spin(lambda: not s.running))

    def test_setting_off_never_checks_the_host(self):
        self.b.kms_host_alive = lambda: self.fail("checked the host")
        self.play()
        self.assertTrue(spin(lambda: argv_log(self.argv)))
        self.assertEqual(argv_log(self.argv)[0][0], "play")


class HostAliveTest(unittest.TestCase):
    def test_alive_and_stale(self):
        d = tmpdir()
        path = os.path.join(d, "h.sock")
        self.assertFalse(kms_host_alive(path))
        srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        srv.bind(path)
        srv.listen(1)
        self.assertTrue(kms_host_alive(path))
        srv.close()                       # the file stays: a killed host
        self.assertFalse(kms_host_alive(path))


class DirectOverlayTest(unittest.TestCase):
    """The overlay in direct mode: no surface maps (the desktop isn't on
    screen), the menu and tune mode (which would take keys while unseen)
    stay shut, Esc still goes back to the library, and Ctrl+Q goes back
    before it quits (a question in the library window couldn't be seen)."""

    def setUp(self):
        qapp()
        from test_overlay import FAST, StubSession
        from beamplay_ui import keymap as K
        from beamplay_ui.overlay import OverlayController
        self.dir = tmpdir()
        self.lib = Library(os.path.join(self.dir, "library.db"))
        self.s = StubSession()
        self.s.direct = True
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: self.s)
        self.ov = OverlayController(self.b, keymap=K.build(), **FAST)
        self.s.connect_()

    def tearDown(self):
        self.b.shutdown()
        self.lib.close()

    def key(self, name, *mods):
        self.s.keyEvent.emit({"ev": "key", "key": name, "mods": list(mods), "repeat": False})

    def test_no_surfaces_menu_or_tune(self):
        self.key("Space")
        self.key("Right")
        self.assertEqual(self.s.cmds("pause")[-1:], [{"cmd": "pause"}])
        self.assertEqual(self.s.cmds("seek")[-1:], [{"cmd": "seek", "by": 10.0}])
        self.assertFalse(self.ov.bar.mapped)
        self.key("T")
        self.assertFalse(self.ov.tuneMode)
        self.key("C")
        self.assertFalse(self.ov.menu.mapped)
        # Arrows still seek: no unseen menu took them.
        self.key("Left")
        self.assertEqual(self.s.cmds("seek")[-1], {"cmd": "seek", "by": -10.0})

    def test_native_menu_navigates_the_library_playlist(self):
        session = PlayerSession("/nonexistent")
        session._got_hello = True
        session.playlistStep.connect(self.ov._player_playlist_step)
        with patch.object(self.ov, "next_item") as next_item, patch.object(self.ov, "prev_item") as prev_item:
            for direction in (1, -1, True, 0, 2, "1"):
                session._handle({"ev": "playlist_step", "direction": direction})
            next_item.assert_called_once_with()
            prev_item.assert_called_once_with()
            self.s.direct = False
            session._handle({"ev": "playlist_step", "direction": 1})
            next_item.assert_called_once_with()

    def test_esc_goes_back(self):
        self.key("Escape")
        self.assertEqual(self.s.cmds("quit"), [{"cmd": "quit"}])

    def test_ctrl_q_goes_back_first(self):
        quits = []
        self.ov.quitApp.connect(lambda: quits.append(1))
        self.key("Q", "ctrl")
        self.assertEqual(self.s.cmds("quit"), [{"cmd": "quit"}])
        self.assertEqual(quits, [], "quit before the player is gone")
        self.s.end()
        self.assertTrue(spin(lambda: quits))


if __name__ == "__main__":
    unittest.main()
