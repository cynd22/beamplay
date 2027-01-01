"""Client wire parity, old-player defaults and the UI protocol boundary."""

import ast
from dataclasses import fields
from pathlib import Path
import unittest
from unittest.mock import Mock

from helpers import qapp, UI_DIR
from beamplay_ui.player_client import PlayerClient, Status
from beamplay_ui.session import PlayerSession
from beamplay_ui.playback_settings import correction_of
from test_protocol import fixture, REQUIRED


def boundary_violations(source):
    """Follow status aliases within a function; setting dictionaries are separate.

    Also reject private writer calls and raw command construction, even through
    an alias. Session process/socket lifecycle may live outside the client.
    """
    tree = ast.parse(source)
    errors = []
    for scope in [tree] + [n for n in ast.walk(tree) if isinstance(n, ast.FunctionDef)]:
        aliases = set()
        if isinstance(scope, ast.FunctionDef):
            aliases.update(a.arg for a in scope.args.args if a.arg == "status")
            if scope.name in {"_on_drop", "_base", "_correction", "offset_base", "from_status"}:
                aliases.add("st")
            if scope.name == "_apply_status":
                aliases.add("msg")
        def is_status(node):
            return ((isinstance(node, ast.Attribute) and node.attr in
                     {"status", "_status", "_player_status"})
                    or (isinstance(node, ast.Name) and node.id in aliases))
        def scope_nodes(node):
            yield node
            for child in ast.iter_child_nodes(node):
                if isinstance(child, (ast.FunctionDef, ast.ClassDef)):
                    continue
                yield from scope_nodes(child)
        nodes = list(scope_nodes(scope))
        # Fixed point handles a = status; b = a in either order.
        for _ in nodes:
            old = set(aliases)
            for node in nodes:
                if isinstance(node, ast.Assign) and is_status(node.value):
                    aliases.update(t.id for t in node.targets if isinstance(t, ast.Name))
            if aliases == old:
                break
        for node in nodes:
            bad = False
            if isinstance(node, ast.Subscript) and is_status(node.value):
                bad = True
            elif isinstance(node, ast.Compare) and any(isinstance(op, (ast.In, ast.NotIn)) for op in node.ops):
                bad = any(is_status(n) for n in node.comparators)
            elif isinstance(node, ast.Call):
                f = node.func
                if isinstance(f, ast.Attribute):
                    bad = ((is_status(f.value) and f.attr in {"get", "pop", "setdefault", "__getitem__"})
                           or f.attr == "_send"
                           or (f.attr == "_command" and isinstance(f.value, ast.Attribute)
                               and f.value.attr == "client")
                           or (f.attr == "send" and (
                               (isinstance(f.value, ast.Name) and f.value.id in {"s", "session"})
                               or (isinstance(f.value, ast.Attribute) and f.value.attr in {"session", "_session"})
                               or (node.args and isinstance(node.args[0], ast.Constant)
                                   and isinstance(node.args[0].value, str)))))
                elif isinstance(f, ast.Name) and f.id == "getattr" and node.args:
                    bad = is_status(node.args[0])
                elif isinstance(f, ast.Name) and f.id == "dict":
                    bad = any(k.arg == "cmd" for k in node.keywords)
            elif isinstance(node, ast.Dict):
                # keymap's modifier alias {"cmd": "meta"} is not a command.
                bad = any(isinstance(k, ast.Constant) and k.value == "cmd"
                          and not (isinstance(v, ast.Constant) and v.value == "meta")
                          for k, v in zip(node.keys, node.values))
            if bad:
                errors.append(node.lineno)
    return sorted(set(errors))


class ProtocolBoundary(unittest.TestCase):
    def test_only_client_reads_raw_status_or_writes_commands(self):
        for path in (Path(UI_DIR) / "beamplay_ui").rglob("*.py"):
            if path.name == "player_client.py":
                continue
            with self.subTest(module=path.name):
                self.assertEqual(boundary_violations(path.read_text()), [])

    def test_guard_catches_raw_access_through_aliases_and_raw_commands(self):
        for source in (
                'x = session.status; y = x; y.get("new_field")',
                'def f(status):\n return status["new_field"]',
                'def f():\n st = session.status\n return "beam" in st',
                's.send("beam", on=True)', 's.send(command, **fields)', 's._send(command)',
                'socket.write({"cmd": "beam"})', 'dict(cmd="beam")'):
            with self.subTest(source=source):
                self.assertTrue(boundary_violations(source))
        self.assertFalse(boundary_violations('st = config.steps(); st["volume"]'))


class TypedStatus(unittest.TestCase):
    def test_shared_status_samples(self):
        for name in ("status", "status_no_tracks", "status_sidecar"):
            wire = fixture(name)
            status = Status.from_wire(wire)
            for key in REQUIRED["status"].split():
                if key != "ev":
                    self.assertEqual(getattr(status, key), wire[key], (name, key))
        self.assertIsNone(Status.from_wire(fixture("status_no_tracks")).sub_track)
        self.assertEqual(Status.from_wire(fixture("status_sidecar")).sub_track, "sidecar")
        audited = set(REQUIRED["status"].split()) | {"chapters", "_present"}
        self.assertLessEqual({f.name for f in fields(Status)}, audited)

    def test_missing_fields_and_explicit_null(self):
        old = Status()
        self.assertFalse(old)
        for key, default in dict(volume=1.0, muted=False, message="", fph="", crt_hz=0,
                                 misses=0, audio_offset=0.0, audio_device="", preset=0).items():
            self.assertEqual(getattr(old, key), default)
            self.assertIsNone(getattr(Status.from_wire({key: None}), key))
        for key in ("beam", "beam_ready", "beam_reason", "audio_offset_base", "audio_track",
                    "sub_track", "look", "tuned", "tune", "white_nits", "source", "chapters",
                    "decode", "source_rate"):
            self.assertIsNone(getattr(old, key))
        for key in ("position", "duration", "paused", "eof", "beam", "beam_ready", "audio_offset",
                    "audio_offset_base", "audio_track", "sub_track", "sidecar_subtitle"):
            self.assertFalse(getattr(old, "has_" + key))
            self.assertTrue(getattr(Status.from_wire({key: None}), "has_" + key))
        self.assertEqual(old.sidecar_subtitle_or("cached.ass"), "cached.ass")
        self.assertIsNone(Status.from_wire({"sidecar_subtitle": None}).sidecar_subtitle_or("cached.ass"))
        self.assertEqual(old.audio_offset_base_or(0.3), 0.3)
        self.assertIsNone(Status.from_wire({"audio_offset_base": None}).audio_offset_base_or(0.3))
        self.assertIsNone(correction_of(old))
        self.assertAlmostEqual(correction_of(Status.from_wire({"audio_offset": 0.3}), 0.1), 0.2)
        self.assertAlmostEqual(correction_of(Status.from_wire({"audio_offset": 0.3, "audio_offset_base": None}), 0.1), 0.2)

    def test_partial_updates_load_and_hello_fallback(self):
        first = Status.from_wire(fixture("status"))
        updated = first.merged({"paused": True})
        self.assertEqual(updated.audio_track, first.audio_track)
        self.assertTrue(updated.paused)
        loaded = updated.after_load()
        self.assertFalse(loaded.eof)
        self.assertTrue(loaded.has_eof)
        self.assertFalse(loaded.has_position)
        self.assertFalse(loaded.has_duration)
        self.assertEqual(loaded.message, "")
        self.assertIsNone(loaded.decode)
        self.assertIsNone(loaded.source_rate)
        self.assertEqual(loaded.look, first.look)
        self.assertEqual(Status().with_hello({"fph": "5/2", "preset": 2}).preset, 2)
        self.assertIsNone(Status.from_wire({"fph": None}).with_hello({"fph": "5/2"}).fph)
        self.assertFalse(Status().with_hello({}).has_beam)

    def test_session_old_player_partial_updates_keep_playback_state(self):
        qapp()
        s = PlayerSession("/unused")
        self.assertEqual(s.volume, 1.0)
        self.assertFalse(s.beam)
        s._apply_status({"position": 10, "duration": 100, "paused": True, "eof": True})
        s._apply_status({"message": "hello"})
        self.assertEqual((s.position, s.duration, s.paused, s.eof), (10, 100, True, True))
        s._apply_status({"position": None, "duration": None, "paused": None, "eof": None})
        self.assertEqual((s.position, s.duration, s.paused, s.eof), (0, 100, False, False))

    def test_merge_preserves_presence_and_nested_values(self):
        source = {"set": {"matrix": "bt709"}}
        first = Status.from_wire({"paused": True, "sub_track": None, "source": source,
                                  "future_status": 1, "_present": "wire value"})
        update = {"paused": False, "future_update": 2}
        merged = first.merged(update)
        self.assertTrue(first.paused)
        self.assertFalse(merged.paused)
        self.assertIsNone(merged.sub_track)
        self.assertIs(merged.source, source)
        self.assertEqual(merged._present, first._present | set(update))
        hello = {"paused": True, "sub_track": 2, "duration": 90, "future_hello": 3}
        view = merged.with_hello(hello)
        self.assertFalse(view.paused)
        self.assertIsNone(view.sub_track)
        self.assertEqual(view.duration, 90)
        self.assertIs(view.source, source)
        # Hello keeps its unknown wire keys; only known status values overlay it.
        self.assertEqual(view._present, set(hello) | {"paused", "sub_track", "source"})
        self.assertEqual(update, {"paused": False, "future_update": 2})
        self.assertEqual(hello["sub_track"], 2)


class Commands(unittest.TestCase):
    def test_named_commands_preserve_fields_ids_callbacks_and_omission(self):
        client = PlayerClient(Mock())
        client._send = Mock(return_value=42)
        done = Mock()
        cases = [
            ("pause", {}, {}), ("pause", {"paused": False}, {"paused": False}),
            ("beam", {}, {}), ("beam", {"on": True}, {"on": True}),
            ("beam", {"on": True, "auto": True}, {"on": True, "auto": True}),
            ("seek", {"by": -10.0}, {"by": -10.0}),
            ("seek", {"to": 0.0}, {"to": 0.0}),
            ("volume", {"level": 0.5}, {"level": 0.5}), ("mute", {}, {}),
            ("audio_offset", {"by": -0.01}, {"by": -0.01}),
            ("chapter", {"by": -1}, {"by": -1}),
            ("audio_track", {"index": 2}, {"index": 2}),
            ("sub_track", {"index": None}, {"index": None}),
            ("sub_track", {"index": "sidecar"}, {"index": "sidecar"}),
            ("cursor", {"visible": False}, {"visible": False}),
            ("tune", {"action": "save", "path": "x.toml"}, {"action": "save", "path": "x.toml"}),
            ("tune", {"code": 1}, {"code": 1}),
            ("tune", {"action": "save", "name": "Sharper"}, {"action": "save", "name": "Sharper"}),
            ("look", {"path": ""}, {"path": ""}),
            ("load", {"path": "/x.mkv", "sub_track": None}, {"path": "/x.mkv", "sub_track": None}),
            ("load", {"path": "/x.mkv", "sub_track": "auto"}, {"path": "/x.mkv", "sub_track": "auto"}),
            ("source", {"deband": None, "deflicker_window": 0.5}, {"deband": None, "deflicker_window": 0.5}),
            ("status", {}, {}), ("quit", {}, {}),
        ]
        for command, args, expected in cases:
            with self.subTest(command=command, args=args):
                self.assertEqual(getattr(client, command)(callback=done, **args), 42)
                client._send.assert_called_with(command, callback=done, **expected)
