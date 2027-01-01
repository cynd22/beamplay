"""MPRIS and the sleep inhibitor on a PRIVATE dbus-daemon (never the user's
session bus: helpers.py points DBUS_SESSION_BUS_ADDRESS at nothing, and every
connection here gets the private address explicitly). Also the single-instance
hand-off, on a socket in the test's temp dir."""

import json
import os
import shutil
import subprocess
import sys
import threading
import unittest

from helpers import FAKE_PLAYER, HERE, qapp, spin, tmpdir, touch

from PySide6.QtCore import QObject, QTimer, Signal

DAEMON = shutil.which("dbus-daemon")
BUSCTL = shutil.which("busctl")

CONF = """<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:dir={dir}</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
"""


class PrivateBus:
    """dbus-daemon with no service directories (nothing gets auto-started)."""

    def __init__(self):
        self.dir = tmpdir()
        conf = os.path.join(self.dir, "bus.conf")
        with open(conf, "w") as f:
            f.write(CONF.format(dir=self.dir))
        self.proc = subprocess.Popen([DAEMON, f"--config-file={conf}", "--nofork", "--print-address=1"],
                                     stdout=subprocess.PIPE, text=True)
        self.address = self.proc.stdout.readline().strip()
        assert self.address.startswith("unix:"), self.address

    def close(self):
        self.proc.terminate()
        self.proc.wait(5)
        self.proc.stdout.close()


def run_cli(args, timeout=10):
    """Run a bus client while spinning our Qt loop (we may be the server)."""
    p = subprocess.Popen(args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    spin(lambda: p.poll() is not None, timeout=timeout)
    if p.poll() is None:
        p.kill()
    out, err = p.communicate()
    return p.returncode, out, err


class FakeAdapter(QObject):
    changed = Signal()
    seeked = Signal(float)

    def __init__(self):
        super().__init__()
        self.st = {"status": "Playing", "title": "ep1", "url": "file:///v/ep1.mkv", "length": 1440.5,
                   "position": 61.25, "volume": 0.8, "track": 3, "can_next": True, "can_prev": False,
                   "can_play": True, "can_seek": True}
        self.calls = []

    def state(self):
        return dict(self.st)

    def __getattr__(self, name):
        if name in ("play", "pause", "play_pause", "stop", "next", "previous", "seek_by", "seek_to",
                    "set_volume", "raise_", "quit", "open_uri"):
            return lambda *a: self.calls.append((name,) + a)
        raise AttributeError(name)


@unittest.skipUnless(DAEMON and BUSCTL, "dbus-daemon/busctl not installed")
class Mpris(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        qapp()
        cls.bus = PrivateBus()

    @classmethod
    def tearDownClass(cls):
        cls.bus.close()

    def setUp(self):
        from beamplay_ui.mpris import Mpris
        self.a = FakeAdapter()
        self.m = Mpris(self.a, self.bus.address)

    def tearDown(self):
        self.m.close()
        self.m.bus.close()

    def busctl(self, *args):
        code, out, err = run_cli([BUSCTL, f"--address={self.bus.address}", "--json=short", "--", *args])
        self.assertEqual(code, 0, err)
        return json.loads(out) if out.strip() else None

    def call(self, iface, member, sig="", *args):
        return self.busctl("call", "org.mpris.MediaPlayer2.beamplay", "/org/mpris/MediaPlayer2",
                           iface, member, *([sig, *map(str, args)] if sig else []))

    def test_properties_have_the_right_types(self):
        r = self.call("org.freedesktop.DBus.Properties", "GetAll", "s", "org.mpris.MediaPlayer2.Player")
        props = r["data"][0]
        self.assertEqual(props["PlaybackStatus"], {"type": "s", "data": "Playing"})
        self.assertEqual(props["Position"], {"type": "x", "data": 61250000})
        self.assertEqual(props["Volume"]["type"], "d")
        md = props["Metadata"]["data"]
        self.assertEqual(md["mpris:length"], {"type": "x", "data": 1440500000})
        self.assertEqual(md["mpris:trackid"], {"type": "o", "data": "/org/beamplay/track/3"})
        self.assertEqual(md["xesam:url"]["data"], "file:///v/ep1.mkv")
        root = self.call("org.freedesktop.DBus.Properties", "Get", "ss", "org.mpris.MediaPlayer2", "Identity")
        self.assertEqual(root["data"][0], {"type": "s", "data": "beamplay"})
        xml = self.call("org.freedesktop.DBus.Introspectable", "Introspect")["data"][0]
        self.assertIn('name="org.mpris.MediaPlayer2.Player"', xml)

    def test_methods_map_to_adapter(self):
        P = "org.mpris.MediaPlayer2.Player"
        for m in ("PlayPause", "Pause", "Play", "Stop", "Next", "Previous"):
            self.call(P, m)
        self.call(P, "Seek", "x", -5000000)
        self.call(P, "SetPosition", "ox", "/org/beamplay/track/3", 30000000)
        self.call(P, "SetPosition", "ox", "/org/beamplay/track/9", 30000000)    # stale id: ignored
        self.busctl("set-property", "org.mpris.MediaPlayer2.beamplay", "/org/mpris/MediaPlayer2", P,
                    "Volume", "d", "0.5")
        self.call("org.mpris.MediaPlayer2", "Raise")
        self.assertEqual(self.a.calls, [("play_pause",), ("pause",), ("play",), ("stop",), ("next",),
                                        ("previous",), ("seek_by", -5.0), ("seek_to", 30.0),
                                        ("set_volume", 0.5), ("raise_",)])

    def test_properties_changed_and_seeked_signals(self):
        from jeepney import MatchRule, HeaderFields
        from jeepney.bus_messages import message_bus
        from jeepney.io.blocking import open_dbus_connection
        from jeepney import new_method_call
        c = open_dbus_connection(self.bus.address)
        try:
            for iface in ("org.freedesktop.DBus.Properties", "org.mpris.MediaPlayer2.Player"):
                rule = MatchRule(type="signal", interface=iface, path="/org/mpris/MediaPlayer2")
                c.send_and_get_reply(new_method_call(message_bus, "AddMatch", "s", (rule.serialise(),)))
            self.a.st.update(status="Paused", position=70.0)
            self.a.changed.emit()
            self.a.seeked.emit(120.0)
            spin(lambda: False, timeout=0.4)
            got = {}
            while len(got) < 2:
                msg = c.receive(timeout=15)
                got[msg.header.fields.get(HeaderFields.member)] = msg.body
            iface, changed, _inv = got["PropertiesChanged"]
            self.assertEqual(iface, "org.mpris.MediaPlayer2.Player")
            self.assertEqual(changed, {"PlaybackStatus": ("s", "Paused"), "CanPause": ("b", True)}
                             if "CanPause" in changed else {"PlaybackStatus": ("s", "Paused")})
            self.assertNotIn("Position", changed)
            self.assertEqual(got["Seeked"], (120000000,))
        finally:
            c.close()

    def test_name_released_on_close(self):
        from beamplay_ui.mpris import Mpris
        self.m.close()
        self.assertTrue(self.m.bus.closed)
        self.m = Mpris(self.a, self.bus.address)     # can be taken again
        self.m.close()
        code, out, _ = run_cli([BUSCTL, f"--address={self.bus.address}", "--json=short", "call",
                                "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
                                "NameHasOwner", "s", "org.mpris.MediaPlayer2.beamplay"])
        self.assertEqual(json.loads(out)["data"], [False])

    def test_control_burst_does_not_postpone_property_notification(self):
        self.a.st["volume"] = .25
        self.a.changed.emit()
        updates = QTimer(interval=20)
        updates.timeout.connect(self.a.changed)
        updates.start()
        try:
            self.assertTrue(spin(lambda: self.m._last["Volume"] == ("d", .25), timeout=.3),
                            "a continuing status burst postponed the volume notification")
        finally:
            updates.stop()
        self.m.close()
        self.a.changed.emit()
        self.assertFalse(self.m._pending.isActive(), "closed service resumed periodic work")


@unittest.skipUnless(DAEMON, "dbus-daemon not installed")
class Inhibit(unittest.TestCase):
    def setUp(self):
        qapp()
        self.bus = PrivateBus()
        self.log = os.path.join(self.bus.dir, "calls.jsonl")
        self.svc = None

    def tearDown(self):
        if self.svc is not None:
            self.svc.terminate()
            self.svc.wait(5)
            self.svc.stdout.close()
        self.bus.close()

    def start_service(self, mode):
        self.svc = subprocess.Popen([sys.executable, "-I", os.path.join(HERE, "fake_inhibit_service.py"),
                                     self.bus.address, mode, self.log], stdout=subprocess.PIPE, text=True)
        self.assertEqual(self.svc.stdout.readline().strip(), "ready")

    def calls(self):
        if not os.path.exists(self.log):
            return []
        with open(self.log) as f:
            return [json.loads(l) for l in f]

    def test_portal_inhibit_and_release(self):
        from beamplay_ui.inhibit import Inhibitor
        self.start_service("portal")
        inh = Inhibitor(self.bus.address)
        inh.set_playing(True)
        self.assertTrue(spin(lambda: inh.active, timeout=10))
        inh.set_playing(True)                     # idempotent
        inh.set_playing(False)
        self.assertFalse(inh.active)
        spin(lambda: len(self.calls()) >= 2, timeout=10)
        inh.close()
        c = self.calls()
        self.assertEqual(c[0][:5], ["org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop",
                                    "Inhibit", "sua{sv}", ""])
        self.assertEqual(c[0][5], 12, "flags idle|suspend as uint32")
        self.assertEqual(c[1][1:3], ["/org/freedesktop/portal/desktop/request/x/t1", "Close"])
        self.assertEqual(len(c), 2)

    def test_fallback_to_screensaver_and_power_management(self):
        from beamplay_ui.inhibit import Inhibitor
        self.start_service("legacy")
        inh = Inhibitor(self.bus.address)
        self.assertTrue(inh.inhibit())
        inh.close()
        members = [(c[0], c[2]) for c in self.calls()]
        self.assertEqual(members, [("org.freedesktop.ScreenSaver", "Inhibit"),
                                   ("org.freedesktop.PowerManagement", "Inhibit"),
                                   ("org.freedesktop.ScreenSaver", "UnInhibit"),
                                   ("org.freedesktop.PowerManagement", "UnInhibit")])

    def test_set_playing_never_blocks_on_a_stuck_portal(self):
        import time
        from beamplay_ui.inhibit import Inhibitor
        self.start_service("hang")
        inh = Inhibitor(self.bus.address, timeout=1.0)
        ticks = []
        from PySide6.QtCore import QTimer
        t = QTimer(interval=20)
        t.timeout.connect(lambda: ticks.append(1))
        t.start()
        t0 = time.monotonic()
        inh.set_playing(True)
        inh.set_playing(False)
        inh.set_playing(True)
        self.assertLess(time.monotonic() - t0, 0.2, "play/pause must not wait for D-Bus")
        self.assertTrue(inh.busy)
        # The loop keeps running while the portal stays silent; the calls time
        # out and fall back (no legacy services here), without a retry storm.
        self.assertTrue(spin(lambda: not inh.busy, timeout=15))
        t.stop()
        self.assertGreater(len(ticks), 10, "the event loop ran during the wait")
        self.assertFalse(inh.active)
        self.assertIn("portal", inh.last_error)
        spin(lambda: False, timeout=0.3)
        self.assertEqual(len([c for c in self.calls() if c[2] == "Inhibit"]), 1, "no retry storm")
        inh.close()

    def test_nothing_available_is_not_fatal(self):
        from beamplay_ui.inhibit import Inhibitor
        inh = Inhibitor(self.bus.address, timeout=1.0)
        self.assertFalse(inh.inhibit())
        self.assertIn("portal", inh.last_error)
        inh.close()

    def test_session_drives_inhibit_and_mpris(self):
        """Backend + Extras(system=True) on the private bus with the fake player."""
        from beamplay_ui.backend import Backend
        from beamplay_ui.db import Library
        from beamplay_ui.extras import Extras
        from beamplay_ui.session import PlayerSession
        self.start_service("desktop")
        d = tmpdir()
        video = touch(os.path.join(d, "Show", "ep1.mkv"))
        env = dict(os.environ)
        os.environ.update({"FAKE_MODE": "normal", "FAKE_DURATION": "100"})
        lib = Library(os.path.join(d, "lib.db"))
        b = Backend(lib, binary=os.path.join(d, "nobin"), session_factory=lambda _b: PlayerSession(FAKE_PLAYER, connect_timeout=30, retry_ms=20))
        x = Extras(b, system=True, bus=self.bus.address, offset_flag=True, config_sync=True)
        try:
            self.assertIsNotNone(x.mpris)
            b.open(video)
            s = b.session
            self.assertTrue(spin(lambda: s.connected and x.inhibitor.active, timeout=15))
            self.assertTrue(spin(lambda: x.notifications.active))
            self.assertEqual(x.adapter.state()["status"], "Playing")
            s.setPaused(True)
            self.assertTrue(spin(lambda: not x.inhibitor.active, timeout=15), "released on pause")
            self.assertTrue(x.notifications.active, "notification hold survives pause")
            s.setPaused(False)
            self.assertTrue(spin(lambda: x.inhibitor.active, timeout=15))
            s.quit()
            self.assertTrue(spin(lambda: not s.running and not x.inhibitor.active, timeout=15), "released on stop")
            self.assertTrue(spin(lambda: not x.notifications.active))
            self.assertEqual(x.adapter.state()["status"], "Stopped")
        finally:
            x.shutdown()
            b.shutdown()
            lib.close()
            os.environ.clear()
            os.environ.update(env)
        spin(lambda: len(self.calls()) >= 6, timeout=10)    # async calls: the log may lag
        members = [c[2] for c in self.calls() if c[0] != "org.freedesktop.Notifications"]
        self.assertEqual(members, ["Inhibit", "Close", "Inhibit", "Close"])
        notifications = [c[2] for c in self.calls() if c[0] == "org.freedesktop.Notifications"]
        self.assertEqual(notifications, ["Inhibit", "UnInhibit"])


class SingleInstance(unittest.TestCase):
    def test_hand_off_reaches_the_running_instance(self):
        from beamplay_ui import single_instance as S
        qapp()
        path = os.path.join(tmpdir(), "ui.sock")
        self.assertFalse(S.hand_off(["/x.mkv"], path=path), "nobody running")
        srv = S.InstanceServer(path)
        got = []
        srv.pathsReceived.connect(lambda p, n: got.append((p, n)))
        result = {}
        t = threading.Thread(target=lambda: result.update(ok=S.hand_off(["/a.mkv", "/b.mkv"], True, path=path)))
        t.start()
        self.assertTrue(spin(lambda: got and "ok" in result, timeout=15))
        t.join()
        self.assertTrue(result["ok"])
        self.assertEqual(got, [(["/a.mkv", "/b.mkv"], True)])
        srv.close()
        self.assertFalse(os.path.exists(path))

    def test_stale_socket_file_is_replaced(self):
        import socket
        from beamplay_ui import single_instance as S
        qapp()
        path = os.path.join(tmpdir(), "ui.sock")
        s = socket.socket(socket.AF_UNIX)
        s.bind(path)          # a dead leftover: bound, never listening
        s.close()
        self.assertFalse(S.hand_off([], path=path))
        srv = S.InstanceServer(path)
        got = []
        srv.pathsReceived.connect(lambda p, n: got.append(p))
        t = threading.Thread(target=lambda: S.hand_off(["/c.mkv"], path=path))
        t.start()
        self.assertTrue(spin(lambda: got, timeout=15))
        t.join()
        srv.close()


if __name__ == "__main__":
    unittest.main()
