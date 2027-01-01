"""Failed or cancelled still grabs remain retryable over an older cache."""

import os
import sys
import threading
import unittest
from unittest.mock import patch

from helpers import qapp, spin, tmpdir, touch
from test_overlay import StubSession
from beamplay_ui.stills import StillGrabber
from beamplay_ui import stills as ST


class UnsuccessfulStillDeduplication(unittest.TestCase):
    def test_returning_to_cached_spot_queues_after_a_different_pending_spot(self):
        qapp()
        d = tmpdir()
        session = StubSession()
        session.path = touch(os.path.join(d, "episode.mkv"))
        session.connect_()
        session.set_status(paused=True)
        grabber = StillGrabber(
            session, os.path.join(d, "stills"),
            command=lambda path, out, at: [sys.executable, "-c",
                f"from pathlib import Path; Path({out!r}).write_text({str(at)!r})"])
        entering, release = threading.Event(), threading.Event()
        real_popen = ST.subprocess.Popen

        def slow_spawn(*args, **kwargs):
            entering.set()
            release.wait(5)
            return real_popen(*args, **kwargs)

        try:
            self.assertTrue(grabber.request(session.path, 10))
            self.assertTrue(spin(lambda: grabber.revision == 1, timeout=5))
            with patch.object(ST.subprocess, "Popen", slow_spawn):
                self.assertTrue(grabber.request(session.path, 20))
                self.assertTrue(entering.wait(5))
                self.assertTrue(grabber.request(session.path, 10),
                                "20 s is pending, so the current 10 s cache will be replaced")
                release.set()
                self.assertTrue(spin(lambda: grabber.revision == 3, timeout=5))
            self.assertEqual(grabber._positions[session.path], 10)
            with open(grabber.out_path(session.path)) as result:
                self.assertEqual(result.read(), "10")
        finally:
            release.set()
            grabber.shutdown()
            grabber._pool.shutdown(wait=True, cancel_futures=True)

    def test_cancelled_new_spot_is_not_confused_with_an_older_cached_frame(self):
        self._unsuccessful_new_spot(cancel=True)

    def test_failed_new_spot_can_be_retried_with_an_older_cached_frame(self):
        self._unsuccessful_new_spot(cancel=False)

    def _unsuccessful_new_spot(self, cancel):
        qapp()
        d = tmpdir()
        session = StubSession()
        session.path = touch(os.path.join(d, "episode.mkv"))
        session.connect_()
        session.set_status(paused=True)
        commands = []

        def command(path, output, position):
            commands.append(position)
            failure = "import time; time.sleep(30)" if cancel else "import sys; sys.exit(1)"
            code = (failure if len(commands) == 2 else
                    f"from pathlib import Path; Path({output!r}).write_bytes(b'cached frame')")
            return [sys.executable, "-c", code]

        grabber = StillGrabber(session, os.path.join(d, "stills"), delay_ms=10000, command=command)
        child = None
        try:
            self.assertTrue(grabber.request(session.path, 10.0))
            self.assertTrue(spin(lambda: grabber.revision == 1, timeout=5))
            self.assertEqual(grabber._positions[session.path], 10.0)
            self.assertTrue(grabber.request(session.path, 20.0))
            if cancel:
                self.assertTrue(spin(lambda: grabber._proc is not None, timeout=5))
                child = grabber._proc
                session.set_status(paused=False)
                self.assertTrue(spin(lambda: child.poll() is not None, timeout=5))
            grabber.wait_idle()
            self.assertEqual(grabber._positions[session.path], 10.0,
                             "control: the unsuccessful request never replaced the old still")
            session.set_status(paused=True)
            self.assertTrue(grabber.request(session.path, 20.0),
                            "the cached still is at 10 s; an unsuccessful 20 s request must not "
                            "suppress the next 20 s grab as if that frame were already cached")
            self.assertTrue(spin(lambda: grabber.revision == 2, timeout=5))
            self.assertEqual(grabber._positions[session.path], 20.0)
            self.assertEqual(commands, [10.0, 20.0, 20.0])
            self.assertFalse(grabber.request(session.path, 20.04),
                             "a successfully cached spot still suppresses a rounded duplicate")
        finally:
            grabber.shutdown()
            if child is not None:
                if child.poll() is None:
                    child.kill()
                child.wait(timeout=5)
            grabber._pool.shutdown(wait=True, cancel_futures=True)


if __name__ == "__main__":
    unittest.main()
