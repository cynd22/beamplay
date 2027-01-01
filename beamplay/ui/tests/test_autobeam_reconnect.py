"""A control reconnect preserves the beam history of the running player."""

import os
import unittest
from helpers import qapp, tmpdir, touch
from beamplay_ui.autobeam import AutoBeam
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.session import PlayerSession


class ReconnectAfterSafetyDrop(unittest.TestCase):
    def test_reconnect_does_not_reenable_the_beam(self):
        qapp()
        d = tmpdir()
        lib = Library(os.path.join(d, "library.db"))
        s = PlayerSession("/nonexistent")
        b = Backend(lib, binary="/nonexistent", session_factory=lambda _b: s)
        now = [1000.]
        auto = AutoBeam(b, clock=lambda: now[0])

        class Wire:
            def write(self, data):
                return len(data)

            def flush(self):
                pass

        # Only the OS socket is replaced. Commands, session events and AutoBeam
        # are production code. No local socket permissions or real display needed.
        s._sock = Wire()
        hello = {"ev": "hello", "file": touch(os.path.join(d, "movie.mkv")),
                 "duration": 100., "position": 0.}
        try:
            s._handle(hello)
            s._handle({"ev": "status", "beam": False, "beam_ready": True})
            self.assertEqual(auto.sent, 1)
            s._handle({"ev": "reply", "id": 2, "ok": True})
            s._handle({"ev": "status", "beam": True, "beam_ready": True})
            now[0] += 10.  # no shell transition in the restore window
            s._handle({"ev": "status", "beam": False, "beam_ready": True,
                       "beam_reason": "missed present burst: beam disabled"})
            self.assertEqual(auto.sent, 1, "plain playback drop correctly stays off initially")
            s._on_disconnected()
            s._handle(hello)  # same player reconnects: hello is once per connection
            s._handle({"ev": "status", "beam": False, "beam_ready": True,
                       "beam_reason": "missed present burst: beam disabled"})
            self.assertEqual(auto.sent, 1,
                             "socket reconnect must leave the safety-dropped beam off")
        finally:
            s._sock = None
            b.shutdown()
            lib.close()


if __name__ == "__main__":
    unittest.main()
