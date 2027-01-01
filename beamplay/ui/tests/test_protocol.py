"""Shared Go-generated wire samples: UI requirements and fake-player parity.

Required fields are audited from player_client.py, session.py and the overlay consumers. Keep
these lists when regenerating fixtures: deleting a consumer's field must fail
even after the Go golden test has been updated. Optional reply/mouse fields
are checked in the variant where the player actually emits them.
"""

import ast
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time
import unittest

from helpers import FAKE_PLAYER, UI_DIR
from beamplay_ui.overlay_tune import TUNE_SPECS
from beamplay_ui.source_fixes import KEYS as SOURCE_KEYS


PROTOCOL = Path(__file__).with_name("protocol")


def fixture(name):
    return json.loads((PROTOCOL / (name + ".json")).read_text())


# session._handle/_on_loaded/_apply_status, session properties;
# overlay._player_status, overlay_bar, overlay_tracks, overlay_tune;
# autobeam, source_fixes, shaders and playback_settings.
REQUIRED = {
    "hello": "ev file duration position chapters presets preset",
    "status": "ev position duration paused eof volume muted beam beam_ready beam_auto beam_reason "
              "message fph decode source_rate crt_hz misses audio_offset audio_offset_base audio_device "
              "preset tuned tune white_nits audio_track sub_track sidecar_subtitle look source",
    "reply": "ev id ok",
    "reply_error": "ev id ok error",
    "reply_saved": "ev id ok path",
    "reply_no_id": "ev ok",
    "error": "ev error",
    "loaded": "ev file duration position chapters",
    "exit": "ev reason error",
    # overlay_input.route_key_event/route_mouse (including double-click timing).
    "key": "ev key mods repeat",
    "mouse": "ev kind x y button dy timestamp_ns",
    "mouse_untimed": "ev kind x y button dy",
}


class ProtocolFieldsTest(unittest.TestCase):
    def test_fields_read_by_ui_exist(self):
        for name, fields in REQUIRED.items():
            with self.subTest(message=name):
                self.assertLessEqual(set(fields.split()), fixture(name).keys())
        for name in ("hello", "loaded"):
            for chapter in fixture(name)["chapters"]:
                self.assertLessEqual({"start", "end", "title"}, chapter.keys())
        for name in ("status", "status_no_tracks", "status_sidecar"):
            st = fixture(name)
            self.assertLessEqual(set(REQUIRED["status"].split()), st.keys())
            self.assertLessEqual({spec[1] for spec in TUNE_SPECS}, st["tune"].keys())
            self.assertLessEqual(set(SOURCE_KEYS) | {"set", "deband_error"}, st["source"].keys())
        self.assertIsNone(fixture("status_no_tracks")["audio_track"])
        self.assertIsNone(fixture("status_no_tracks")["sub_track"])
        self.assertEqual(fixture("status_sidecar")["sub_track"], "sidecar")
        self.assertEqual(fixture("hello_empty")["chapters"], [])
        self.assertNotIn("timestamp_ns", fixture("mouse_untimed"))

    def test_overlay_status_attributes_are_in_audited_fields(self):
        # Chapter data comes from hello; all other overlay status attributes
        # must be backed by the shared Go samples.
        audited = set(REQUIRED["status"].split()) | {"chapters"}
        # This typed presence property reads the wire field's presence, not a
        # second wire key. test_player_client pins missing versus null behavior.
        accessors = {"has_audio_offset": "audio_offset"}
        for path in (Path(UI_DIR) / "beamplay_ui").glob("overlay*.py"):
            for node in ast.walk(ast.parse(path.read_text())):
                if (isinstance(node, ast.Attribute) and isinstance(node.value, ast.Attribute)
                        and node.value.attr == "_player_status"):
                    with self.subTest(file=path.name, line=node.lineno):
                        self.assertIn(accessors.get(node.attr, node.attr), audited)


class FakeProtocolTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="bp-proto-", dir="/tmp")
        self.addCleanup(self.tmp.cleanup)
        self.sock_path = str(Path(self.tmp.name) / "control.sock")
        self.media = Path(self.tmp.name) / "episode.mkv"
        self.media.touch()
        env = {k: v for k, v in os.environ.items() if not k.startswith("FAKE_")}
        env.update(FAKE_SPEED="0", FAKE_CHAPTERS=json.dumps(fixture("hello")["chapters"]),
                   FAKE_STATUS=json.dumps({"audio_track": None, "sub_track": None}))
        self.proc = subprocess.Popen(
            [*FAKE_PLAYER, "play", "--control", self.sock_path, str(self.media)],
            env=env, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        self.addCleanup(self.stop_player)
        self.sock = socket.socket(socket.AF_UNIX)
        self.addCleanup(self.sock.close)
        deadline = time.monotonic() + 5
        while True:
            try:
                self.sock.connect(self.sock_path)
                break
            except (FileNotFoundError, ConnectionRefusedError):
                if self.proc.poll() is not None or time.monotonic() >= deadline:
                    self.fail("fake player did not listen")
                time.sleep(0.01)
        self.sock.settimeout(5)
        self.reader = self.sock.makefile("rb")
        self.addCleanup(self.reader.close)

    def stop_player(self):
        if self.proc.poll() is None:
            self.proc.terminate()
        try:
            self.proc.communicate(timeout=5)
        except subprocess.TimeoutExpired:
            self.proc.kill()
            self.proc.communicate(timeout=5)

    def receive(self, ev, **matching):
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline:
            line = self.reader.readline()
            self.assertTrue(line, "fake player closed the socket")
            msg = json.loads(line)
            if msg.get("ev") == ev and all(msg.get(k) == v for k, v in matching.items()):
                return msg
        self.fail(f"no {ev} message matching {matching}")

    def send(self, cmd, **fields):
        self.sock.sendall((json.dumps(dict(cmd=cmd, **fields)) + "\n").encode())

    def assert_shape(self, actual, expected, path=""):
        # Compare every nested object's keys, not values that depend on fake
        # playback state. Types also protect the UI's bool/number/null checks.
        if type(expected) in (int, float):
            self.assertIn(type(actual), (int, float), path)
            return
        self.assertIs(type(actual), type(expected), path)
        if isinstance(expected, dict):
            self.assertEqual(actual.keys(), expected.keys(), path)
            for key in expected:
                self.assert_shape(actual[key], expected[key], f"{path}.{key}")
        elif isinstance(expected, list):
            if expected:
                for item in actual:
                    self.assert_shape(item, expected[0], path + "[]")

    def check(self, name, **matching):
        expected = fixture(name)
        msg = self.receive(expected["ev"], **matching)
        self.assert_shape(msg, expected, name)
        return msg

    def test_fake_wire_messages_match_player(self):
        self.check("hello")
        self.check("status_no_tracks")
        # A second connection exercises the fake's real refusal path.
        with socket.socket(socket.AF_UNIX) as second:
            second.settimeout(5)
            second.connect(self.sock_path)
            with second.makefile("rb") as reader:
                self.assert_shape(json.loads(reader.readline()), fixture("error"))
        self.send("audio_track", index=0, id=1)
        self.check("reply", id=1)
        self.send("sub_track", index=0, id=2)
        self.check("reply", id=2)
        self.check("status", audio_track=0, sub_track=0)
        self.send("status", id=7)
        self.check("reply", id=7)
        self.send("chapter", by=-1, id=8)
        self.check("reply", id=8)
        self.send("not_a_command", id="request")
        self.check("reply_error", id="request")
        self.send("status")
        self.check("reply_no_id")
        self.send("tune", action="save", path=str(Path(self.tmp.name) / "custom.toml"), id=9)
        self.check("reply_saved", id=9)
        self.send("load", path=str(self.media), start=12.5, id=10)
        self.check("reply", id=10)
        self.check("loaded")
        self.send("sub_track", index="sidecar", id=11)
        self.check("reply", id=11)
        self.check("status_sidecar", sub_track="sidecar")
        # fake_input is intentionally just a forwarding hook. Build the
        # payloads independently so fixture key changes still fail here.
        for name, event in (
                ("key", dict(ev="key", key="Space", mods=["shift"], repeat=True)),
                ("mouse", dict(ev="mouse", kind="down", x=100, y=200, button=1,
                               dx=0, dy=0, timestamp_ns=123456789)),
                ("mouse_untimed", dict(ev="mouse", kind="wheel", x=100, y=200,
                                       button=0, dx=0, dy=-1))):
            self.send("fake_input", event=event, id=14)
            self.check("reply", id=14)
            self.check(name)
        self.send("quit", id=15)
        self.check("reply", id=15)
        self.check("exit")
        self.assertEqual(self.proc.wait(timeout=5), 0)
