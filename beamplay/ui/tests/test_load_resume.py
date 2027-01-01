"""Resume saves remain attached to the outgoing file until loaded arrives."""

import json
import os
import unittest

from helpers import qapp, tmpdir, touch
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.session import PlayerSession


class SaveBeforeLoad(unittest.TestCase):
    def test_loading_status_does_not_replace_the_old_files_resume_spot(self):
        qapp()
        d = tmpdir()
        old = touch(os.path.join(d, "episode1.mkv"))
        new = touch(os.path.join(d, "episode2.mkv"))
        lib = Library(os.path.join(d, "library.db"))
        s = PlayerSession("/nonexistent")
        b = Backend(lib, binary="/nonexistent", session_factory=lambda _b: s)
        try:
            b.queue_autoload(old)
            s._handle({"ev": "hello", "file": old, "duration": 1000., "position": 0.})
            s._handle({"ev": "status", "position": 420., "duration": 1000., "eof": False})
            # Replace only the wire write: exercise the real Backend -> Session load path.
            commands = []

            class Wire:
                def write(self, data):
                    commands.append(json.loads(data))
                    return len(data)

                def flush(self):
                    pass

            s._sock = Wire()
            b.go_to(1)
            # This is the real Go controlLoop.loadStep(LoadOpened) sequence:
            # it sets m.MediaPTS=p.start and statusNow=true before LoadSwapped.
            s._handle({"ev": "reply", "id": commands[-1]["id"], "ok": True})
            s._handle({"ev": "status", "position": 0., "duration": 1000.,
                       "message": "LOADING - ESC QUITS", "eof": False})
            s._handle({"ev": "loaded", "file": new, "duration": 1000., "position": 0.})
            self.assertEqual(lib.file(old).last_position, 420.,
                             "opening episode 2 must save episode 1 at its old position")
        finally:
            s._connected = False
            s._sock = None
            b.shutdown()
            lib.close()


class SaveDuringLoad(unittest.TestCase):
    def setUp(self):
        qapp()
        self.s = PlayerSession("/nonexistent")
        self.commands, self.saves = [], []
        commands = self.commands

        class Wire:
            def write(self, data):
                commands.append(json.loads(data))
                return len(data)

            def flush(self):
                pass

            def abort(self):
                pass

        self.s._sock = Wire()
        self.s.savePosition.connect(lambda *args: self.saves.append(args))
        self.s._handle({"ev": "hello", "file": "/old.mkv", "duration": 1000.})
        self.s._handle({"ev": "status", "position": 420.})

    def load_reply(self, ok):
        cid = self.s.load("/new.mkv")
        self.s._handle({"ev": "reply", "id": cid, "ok": ok})

    def test_exit_before_loaded_saves_the_outgoing_position(self):
        self.load_reply(True)
        self.s._handle({"ev": "status", "position": 0.})
        self.s._finish(3)
        self.assertEqual(self.saves, [("/old.mkv", 420., 1000.)])

    def test_reconnect_after_load_landed_switches_resume_ownership(self):
        self.load_reply(True)
        self.s._handle({"ev": "status", "position": 0.})
        self.s._on_disconnected()
        self.s._handle({"ev": "hello", "file": "/new.mkv", "position": 7., "duration": 500.})
        self.s.save_now()
        self.assertEqual(self.saves, [("/old.mkv", 420., 1000.), ("/new.mkv", 7., 500.)])

    def test_refused_load_keeps_saving_current_playback(self):
        self.load_reply(False)
        self.s._handle({"ev": "status", "position": 425.})
        self.s.save_now()
        self.assertEqual(self.saves, [("/old.mkv", 425., 1000.)])

    def test_loaded_releases_the_outgoing_snapshot(self):
        self.load_reply(True)
        self.s._handle({"ev": "status", "position": 0.})
        self.s._handle({"ev": "loaded", "file": "/new.mkv", "position": 7., "duration": 500.})
        self.s.save_now()
        self.assertEqual(self.saves, [("/old.mkv", 420., 1000.), ("/new.mkv", 7., 500.)])


if __name__ == "__main__":
    unittest.main()
