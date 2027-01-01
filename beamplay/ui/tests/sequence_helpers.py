"""Offscreen fake-player fixtures for action sequences with delayed replies."""

import json
import os
import signal
import unittest
from contextlib import contextmanager

from helpers import FAKE_PLAYER, qapp, spin, tmpdir, touch
from beamplay_ui import keymap as K
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.overlay import OverlayController
from beamplay_ui.session import PlayerSession
from test_shaders import FAKE_GRAB, make_presets


class SequenceCase(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.env = dict(os.environ)
        for key in list(os.environ):
            if key.startswith("FAKE_"):
                del os.environ[key]
        self.command_log = os.path.join(self.d, "commands.jsonl")
        os.environ.update(FAKE_SPEED="0", FAKE_DURATION="1000", FAKE_LOG=self.command_log)
        self.lib = Library(os.path.join(self.d, "library.db"))
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _: PlayerSession(
            FAKE_PLAYER, retry_ms=10, log_dir=os.path.join(self.d, "logs")))
        self.s = self.b.session
        self.x = Extras(self.b, presets_root=make_presets(self.d), config_sync=True,
                        offset_flag=True, user_config=os.path.join(self.d, "config.toml"),
                        custom_root=os.path.join(self.d, "shaders"),
                        stills_dir=os.path.join(self.d, "stills"), still_command=FAKE_GRAB)
        self.ov = OverlayController(self.b, keymap=K.build(), shaders=self.x.shaders,
                                    saver=self.x.saver, fixes=self.x.source)
        self.media = touch(os.path.join(self.d, "Show", "episode.mkv"))
        self.b.queue_autoload(self.media)
        self.replies = []
        self.s.commandDone.connect(lambda *args: self.replies.append(args))

    def start(self):
        self.b.playCurrent()
        self.assertTrue(spin(lambda: self.s.connected and self.s.status.tune is not None),
                        self.s.stderr_tail())

    @contextmanager
    def stalled_player(self):
        """Hold our fake child while UI actions queue, modelling a busy player."""
        pid = self.s._proc.pid
        os.kill(pid, signal.SIGSTOP)
        try:
            yield
        finally:
            os.kill(pid, signal.SIGCONT)

    def commands(self, name):
        with open(self.command_log) as f:
            return [m for line in f if (m := json.loads(line))["cmd"] == name]

    def wait_commands(self, name, count):
        self.assertTrue(spin(lambda: sum(r[0] == name for r in self.replies) >= count),
                        f"waiting for {count} {name} replies")
        # The fake sends the new status immediately after its reply.
        spin(lambda: False, timeout=0.15)

    def tearDown(self):
        self.x.shutdown()
        self.b.shutdown()
        spin(lambda: False, timeout=0.02)
        self.lib.close()
        os.environ.clear()
        os.environ.update(self.env)
