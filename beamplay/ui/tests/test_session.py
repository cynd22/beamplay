"""PlayerSession against tests/fake_player.py (a unix-socket server speaking PROTOCOL.md)."""

import json
import os
import unittest
from unittest.mock import patch

from helpers import FAKE_PLAYER, qapp, spin, tmpdir, touch

from beamplay_ui import paths as P
from beamplay_ui.session import PlayerSession


class SessionTest(unittest.TestCase):
    def setUp(self):
        qapp()
        self.dir = tmpdir()
        self.media = touch(os.path.join(self.dir, "Show", "ep1.mkv"))
        self.log = os.path.join(self.dir, "cmds.jsonl")
        self._env = dict(os.environ)
        os.environ.update({"FAKE_MODE": "normal", "FAKE_DURATION": "100", "FAKE_SPEED": "1",
                           "FAKE_LOG": self.log})
        self.s = PlayerSession(FAKE_PLAYER, connect_timeout=30, retry_ms=20)
        self.finished, self.errors, self.saves, self.replies = [], [], [], []
        self.s.finished.connect(self.finished.append)
        self.s.errorOccurred.connect(self.errors.append)
        self.s.savePosition.connect(lambda p, pos, d: self.saves.append((p, pos, d)))
        self.s.replyReceived.connect(lambda i, ok, err: self.replies.append((i, ok, err)))

    def tearDown(self):
        if self.s.running:
            self.s.stop()
            self.s.wait_finished(3000)
        os.environ.clear()
        os.environ.update(self._env)

    def commands(self):
        if not os.path.exists(self.log):
            return []
        with open(self.log) as f:
            return [json.loads(l) for l in f if l.strip()]

    def start(self, start_at=0.0):
        sock = P.new_socket_path()
        self.s.start(self.media, sock, start_at)
        return sock

    def test_hello_status_reply_and_quit(self):
        sock = self.start()
        self.assertTrue(spin(lambda: self.s.connected), self.s.stderr_tail())
        self.assertEqual(self.s.hello["version"], 1)
        self.assertEqual(self.s.duration, 100.0)
        self.assertTrue(spin(lambda: self.s.position > 0.05))
        self.assertEqual(self.s.status.fph, "5/2")
        self.assertFalse(self.s.paused)

        cid = self.s.client.pause(paused=True)
        self.assertTrue(spin(lambda: any(r[0] == cid for r in self.replies)))
        self.assertEqual([r for r in self.replies if r[0] == cid], [(cid, True, "")])
        self.assertTrue(spin(lambda: self.s.paused))

        got = []
        bid = self.s.client.beam(callback=lambda ok, err, msg: got.append((ok, err)))
        self.assertTrue(spin(lambda: got))
        self.assertEqual(got, [(False, "no hardware timing")])
        self.assertNotEqual(bid, cid)

        self.s.seekTo(42.0)
        self.assertTrue(spin(lambda: abs(self.s.position - 42.0) < 0.5))
        self.s.quit()
        self.assertTrue(spin(lambda: self.finished))
        summary = self.finished[0]
        self.assertEqual((summary["reason"], summary["exit_code"], summary["eof"]), ("quit", 0, False))
        self.assertEqual(summary["path"], os.path.abspath(self.media))
        self.assertAlmostEqual(summary["position"], 42.0, delta=0.5)
        self.assertFalse(self.s.running)
        self.assertFalse(os.path.exists(sock))
        self.assertTrue(self.saves, "position saved on exit")
        self.assertEqual(self.commands()[0]["cmd"], "status")

    def test_resume_uses_start_flag(self):
        argv_log = os.path.join(self.dir, "argv.jsonl")
        os.environ["FAKE_ARGV_LOG"] = argv_log
        self.start(start_at=30.0)
        self.assertTrue(spin(lambda: self.s.connected))
        self.assertTrue(spin(lambda: self.s.position >= 30.0))
        with open(argv_log) as f:
            argv = json.loads(f.readline())
        self.assertEqual(argv[argv.index("--start") + 1], "30.000")
        self.assertNotIn("seek", [c["cmd"] for c in self.commands()], "no visible seek")

    def test_load_switches_media_in_place(self):
        other = touch(os.path.join(self.dir, "Show", "ep2.mkv"))
        os.environ.update({"FAKE_CHAPTERS": json.dumps([{"start": 0, "title": "A"}, {"start": 9, "title": "B"}]),
                           "FAKE_LOAD_DURATION": "50"})
        self.start(start_at=12.0)
        self.assertTrue(spin(lambda: self.s.connected))
        self.assertEqual([c["title"] for c in self.s.chapters], ["A", "B"], "chapters from hello")
        loaded, replies = [], []
        self.s.loaded.connect(loaded.append)
        self.s.load(other, start=7.5, callback=lambda ok, err, _m: replies.append((ok, err)),
                    audio_track=1, sub_track=None, audio_offset=0.2)
        self.assertTrue(spin(lambda: loaded))
        self.assertEqual(replies, [(True, "")])
        self.assertEqual(self.s.path, os.path.abspath(other))
        self.assertEqual(self.s.duration, 50.0)
        self.assertGreaterEqual(self.s.position, 7.5)
        self.assertFalse(self.s.eof)
        self.assertTrue(self.s.running, "same process")
        # The old file's position was saved before the switch.
        self.assertTrue(any(p == os.path.abspath(self.media) and pos >= 12.0 for p, pos, _d in self.saves))
        load = [c for c in self.commands() if c["cmd"] == "load"][0]
        self.assertEqual({k: v for k, v in load.items() if k != "id"},
                         {"cmd": "load", "path": os.path.abspath(other), "start": 7.5,
                          "audio_track": 1, "sub_track": None, "audio_offset": 0.2})
        self.assertTrue(spin(lambda: self.s.status.has_sub_track and self.s.status.sub_track is None))

    def test_load_refused_keeps_old_file(self):
        os.environ["FAKE_LOAD_REFUSE"] = "different frame rate"
        self.start()
        self.assertTrue(spin(lambda: self.s.connected))
        replies = []
        self.s.load(touch(os.path.join(self.dir, "x.mkv")),
                    callback=lambda ok, err, _m: replies.append((ok, err)))
        self.assertTrue(spin(lambda: replies))
        self.assertEqual(replies, [(False, "different frame rate")])
        self.assertEqual(self.s.path, os.path.abspath(self.media))

    def test_load_reply_timeout(self):
        os.environ["FAKE_LOAD_DROP"] = "1"
        self.start()
        self.assertTrue(spin(lambda: self.s.connected))
        replies, done = [], []
        self.s.commandDone.connect(lambda *args: done.append(args))
        with patch("beamplay_ui.player_client.LOAD_REPLY_TIMEOUT_MS", 100):
            cid = self.s.load(self.media, callback=lambda *args: replies.append(args))
            self.assertTrue(spin(lambda: replies))
        self.assertFalse(replies[0][0])
        self.assertIn("did not reply to load within 0.1 s", replies[0][1])
        self.assertEqual(self.errors, [replies[0][1]])
        self.assertEqual(self.s.lastError, replies[0][1])
        self.assertNotIn(cid, self.s._callbacks)
        self.assertEqual([d[2:] for d in done if d[0] == "load"], [(False, replies[0][1])])
        # A reply arriving after the timeout must not call the callback twice.
        self.s._handle({"ev": "reply", "id": cid, "ok": True})
        self.assertEqual(len(replies), 1)

    def test_load_reply_cancels_timeout(self):
        self.start()
        self.assertTrue(spin(lambda: self.s.connected))
        replies = []
        with patch("beamplay_ui.player_client.LOAD_REPLY_TIMEOUT_MS", 200):
            self.s.load(self.media, callback=lambda *args: replies.append(args))
            self.assertTrue(spin(lambda: replies))
            spin(lambda: False, timeout=0.3)
            self.assertEqual(self.errors, [])

    def test_exit_cancels_load_timeout(self):
        os.environ["FAKE_LOAD_DROP"] = "1"
        self.start()
        self.assertTrue(spin(lambda: self.s.connected))
        replies = []
        with patch("beamplay_ui.player_client.LOAD_REPLY_TIMEOUT_MS", 200):
            self.s.load(self.media, callback=lambda *args: replies.append(args))
            self.s.stop()
            self.assertTrue(spin(lambda: self.finished))
            spin(lambda: False, timeout=0.3)
        self.assertEqual(self.errors, [])
        self.assertEqual(replies, [])

    def test_connect_retry_when_socket_late(self):
        os.environ["FAKE_MODE"] = "delay"
        self.start()
        self.assertTrue(spin(lambda: self.s.connected, timeout=15))
        self.assertEqual(self.errors, [])

    def test_eof_exit(self):
        os.environ.update({"FAKE_MODE": "eof", "FAKE_DURATION": "0.5", "FAKE_SPEED": "2"})
        self.start()
        self.assertTrue(spin(lambda: self.finished, timeout=15))
        self.assertTrue(self.finished[0]["eof"])
        self.assertEqual(self.finished[0]["reason"], "quit")

    def test_refusal_stops_retrying(self):
        os.environ["FAKE_MODE"] = "refuse"
        self.start()
        self.assertTrue(spin(lambda: self.errors))
        self.assertIn("another client is connected", self.errors[0])
        self.assertFalse(self.s.connected)
        spin(lambda: False, timeout=0.3)
        self.assertEqual(len(self.errors), 1, "no retry storm after a refusal")
        self.assertTrue(self.s.running, "a refusal does not kill the player")

    def test_reconnect_after_drop(self):
        os.environ["FAKE_MODE"] = "drop"
        self.start(start_at=20.0)
        hellos = []
        self.s.helloReceived.connect(hellos.append)
        self.assertTrue(spin(lambda: self.s.connected and len(hellos) >= 1 and self.s.position > 0))
        # Resume is `--start`: a reconnect never seeks (back) on its own.
        self.assertGreaterEqual(self.s.position, 20.0)
        spin(lambda: False, timeout=0.3)
        self.assertEqual(sum(1 for c in self.commands() if c["cmd"] == "seek"), 0)

    def test_crash_before_socket(self):
        os.environ["FAKE_MODE"] = "crash"
        self.start()
        self.assertTrue(spin(lambda: self.finished))
        s = self.finished[0]
        self.assertEqual(s["exit_code"], 3)
        self.assertFalse(s["connected"])
        self.assertIn("fake decoder exploded", s["error"])

    def test_missing_binary(self):
        self.s.binary = os.path.join(self.dir, "no-such-beamplay")
        self.start()
        self.assertTrue(spin(lambda: self.finished))
        self.assertTrue(self.errors)
        self.assertFalse(self.s.running)


if __name__ == "__main__":
    unittest.main()
