"""Notification hold on a private bus, with a fake service and fake player."""

import contextlib
import io
import json
import os
import subprocess
import sys
import unittest

from helpers import FAKE_PLAYER, HERE, qapp, spin, tmpdir, touch
from test_dbus import DAEMON, PrivateBus

from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.notifications import NotificationHold, SETTING
from beamplay_ui.session import PlayerSession


@unittest.skipUnless(DAEMON, "dbus-daemon not installed")
class Notifications(unittest.TestCase):
    def setUp(self):
        qapp()
        self.bus = PrivateBus()
        self.log = os.path.join(self.bus.dir, "calls.jsonl")
        self.svc = None
        self.env = dict(os.environ)
        os.environ.update(FAKE_MODE="normal", FAKE_DURATION="100", FAKE_SPEED="1")
        self.lib = Library(os.path.join(self.bus.dir, "lib.db"))
        self.b = Backend(self.lib, binary="/nonexistent",
                         session_factory=lambda _b: PlayerSession(FAKE_PLAYER, retry_ms=20))
        self.x = Extras(self.b, system=False, offset_flag=True, config_sync=True)
        self.hold = self.x.notifications
        self.video = touch(os.path.join(self.bus.dir, "ep1.mkv"))

    def tearDown(self):
        self.x.shutdown()
        self.b.shutdown()
        self.lib.close()
        if self.svc is not None:
            self.svc.terminate()
            self.svc.wait(5)
            self.svc.stdout.close()
        self.bus.close()
        os.environ.clear()
        os.environ.update(self.env)

    def start_service(self, mode="notifications"):
        self.svc = subprocess.Popen([sys.executable, "-I", os.path.join(HERE, "fake_inhibit_service.py"),
                                     self.bus.address, mode, self.log], stdout=subprocess.PIPE, text=True)
        self.assertEqual(self.svc.stdout.readline().strip(), "ready")
        self.hold.start(self.bus.address)

    def calls(self):
        if not os.path.exists(self.log):
            return []
        with open(self.log) as f:
            return [json.loads(line) for line in f]

    def play(self):
        self.b.open(self.video)
        self.assertTrue(spin(lambda: self.b.session.connected and self.hold.active))

    def assert_released(self):
        self.assertTrue(spin(lambda: len(self.calls()) == 2 and not self.hold.active))
        calls = self.calls()
        self.assertEqual(calls[0], ["org.freedesktop.Notifications", "/org/freedesktop/Notifications",
                                    "Inhibit", "ssa{sv}", "beamplay-ui", "Playing video", {}])
        self.assertEqual(calls[1], ["org.freedesktop.Notifications", "/org/freedesktop/Notifications",
                                    "UnInhibit", "u", 101])

    def test_start_pause_eof_load_and_stop(self):
        self.start_service()
        self.play()
        s = self.b.session
        s.setPaused(True)
        self.assertTrue(spin(lambda: s.paused))
        self.assertTrue(self.hold.active, "pause keeps the notification hold")
        s.seekTo(100)
        s.setPaused(False)
        self.assertTrue(spin(lambda: s.eof))
        self.assertTrue(self.hold.active, "EOF hold lasts until player exit")
        self.assertEqual(len(self.calls()), 1)
        other = touch(os.path.join(self.bus.dir, "ep2.mkv"))
        s.load(other)
        self.assertTrue(spin(lambda: s.path == other))
        self.assertEqual(len(self.calls()), 1, "seamless load keeps the same hold")
        s.quit()
        self.assertTrue(spin(lambda: not s.running))
        self.assert_released()

    def test_release_on_startup_error(self):
        self.start_service()
        os.environ["FAKE_MODE"] = "crash"
        self.b.open(self.video)
        self.assertTrue(spin(lambda: not self.b.session.running))
        self.assertIn("fake decoder exploded", self.b.session.lastError)
        self.assert_released()

    def test_release_on_player_crash(self):
        self.start_service()
        self.play()
        self.b.session._proc.kill()
        self.assertTrue(spin(lambda: not self.b.session.running))
        self.assert_released()

    def test_release_on_ui_shutdown(self):
        self.start_service()
        self.play()
        self.x.shutdown()
        self.assertTrue(self.hold._bus.closed)
        self.assert_released()

    def test_setting_defaults_on_and_persists_off_without_calls(self):
        self.assertTrue(self.hold.enabled)
        self.hold.setEnabled(False)
        self.assertEqual(self.lib.setting(SETTING), "0")
        other = NotificationHold(self.b)
        self.assertFalse(other.enabled, "a new controller reads the stored setting")
        other.close()
        self.start_service()
        self.b.open(self.video)
        self.assertTrue(spin(lambda: self.b.session.connected))
        self.b.session.quit()
        self.assertTrue(spin(lambda: not self.b.session.running))
        self.assertEqual(self.calls(), [])

    def test_setting_changes_during_playback(self):
        self.start_service()
        self.play()
        self.hold.setEnabled(False)
        self.assert_released()
        self.hold.setEnabled(True)
        self.assertTrue(spin(lambda: self.hold.active))
        self.assertEqual([c[2] for c in self.calls()], ["Inhibit", "UnInhibit", "Inhibit"])

    def test_stop_before_inhibit_reply(self):
        self.start_service("notifications-delay")
        self.b.open(self.video)
        self.assertTrue(spin(lambda: bool(self.calls())))
        self.assertFalse(self.hold.active, "Inhibit reply still pending")
        self.b.session.quit()
        self.assertTrue(spin(lambda: not self.b.session.running))
        self.assert_released()

    def test_shutdown_before_inhibit_reply_closes_connection(self):
        self.start_service("notifications-delay")
        self.b.open(self.video)
        self.assertTrue(spin(lambda: bool(self.calls())))
        self.assertFalse(self.hold.active)
        self.x.shutdown()
        self.assertTrue(self.hold._bus.closed, "Plasma drops holds when their connection disappears")
        spin(lambda: False, timeout=0.4)
        self.assertFalse(self.hold.active)

    def test_missing_method_logs_once_and_playback_continues(self):
        self.start_service("notifications-missing")
        output = io.StringIO()
        with contextlib.redirect_stderr(output):
            self.b.open(self.video)
            self.assertTrue(spin(lambda: self.b.session.connected and self.hold._failed))
            self.b.session.quit()
            self.assertTrue(spin(lambda: not self.b.session.running))
            self.b.open(self.video)
            self.assertTrue(spin(lambda: self.b.session.connected))
        self.assertEqual(len(self.calls()), 1, "unsupported method is not retried")
        self.assertEqual(output.getvalue().count("notification hold unavailable"), 1)
        self.assertIn("UnknownMethod", output.getvalue())

    def test_release_error_drops_connection(self):
        self.start_service("notifications-release-error")
        self.play()
        output = io.StringIO()
        with contextlib.redirect_stderr(output):
            self.b.session.quit()
            self.assertTrue(spin(lambda: self.hold._bus.closed))
        self.assert_released()
        self.assertEqual(output.getvalue().count("notification hold unavailable"), 1)

    def test_timeout_keeps_playback_responsive_and_drops_connection(self):
        import time
        from PySide6.QtCore import QTimer
        self.hold.timeout = 0.1
        self.start_service("notifications-delay")
        ticks = []
        timer = QTimer(interval=10)
        timer.timeout.connect(lambda: ticks.append(1))
        timer.start()
        output = io.StringIO()
        try:
            with contextlib.redirect_stderr(output):
                started = time.monotonic()
                self.b.open(self.video)
                self.assertLess(time.monotonic() - started, 0.2)
                self.assertTrue(spin(lambda: self.hold._failed))
                self.assertTrue(self.hold._bus.closed, "late inhibition is removed by disconnect")
                self.assertTrue(spin(lambda: self.b.session.connected))
                self.assertFalse(self.hold.active)
        finally:
            timer.stop()
        self.assertGreater(len(ticks), 3, "the Qt loop ran during the D-Bus wait")
        self.assertEqual(output.getvalue().count("notification hold unavailable"), 1)


if __name__ == "__main__":
    unittest.main()
