"""Cancel queued, preparing, spawning and running grabs, and delayed results."""

import os
import subprocess
import sys
import threading
import unittest
from unittest.mock import patch

from sequence_helpers import SequenceCase
from helpers import qapp, spin, tmpdir, touch
from beamplay_ui import stills as ST
from test_overlay import StubSession
from test_shaders import FAKE_GRAB


class StillSequence(SequenceCase):
    def test_resume_cancels_grab_waiting_for_worker(self):
        self.start()
        grabber = self.x.stills
        grabber._timer.setInterval(1)
        launched = os.path.join(self.d, "grab-started")
        grabber._command = lambda _path, out, _at: [
            sys.executable, "-I", "-c",
            "import pathlib,sys; pathlib.Path(sys.argv[1]).write_text('started'); "
            "pathlib.Path(sys.argv[2]).write_bytes(b'jpg')", launched, out]
        gate = threading.Event()
        occupied = threading.Event()

        def earlier_work():
            occupied.set()
            gate.wait(5)

        earlier = grabber._pool.submit(earlier_work)
        self.assertTrue(occupied.wait(1))
        try:
            self.s.setPaused(True)
            self.assertTrue(spin(lambda: self.s.paused and len(grabber.grabs) == 1))
            self.assertIsNone(grabber._proc, "grab is queued behind earlier work")
            self.s.setPaused(False)
            self.assertTrue(spin(lambda: not self.s.paused))
            self.assertTrue(grabber._playing())
        finally:
            gate.set()
        earlier.result(timeout=1)
        grabber.wait_idle()
        spin(lambda: False, timeout=0.05)
        self.assertFalse(os.path.exists(launched),
                         "queued frame-grab child started after playback resumed; "
                         f"stale still published={os.path.exists(grabber.out_path(self.media))}")


class StillWorkerCancellation(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.s = StubSession()
        self.s.path = touch(os.path.join(self.d, "episode.mkv"))
        self.g = ST.StillGrabber(self.s, os.path.join(self.d, "stills"),
                                delay_ms=60000, command=FAKE_GRAB)
        self.s.connect_()
        self.s.set_status(paused=False)
        self.s.set_status(paused=True)

    def tearDown(self):
        self.g.shutdown()

    def test_resume_before_spawn_invalidates_work_already_running_in_executor(self):
        entered, release = threading.Event(), threading.Event()
        makedirs = os.makedirs

        def prepare(*a, **kw):
            entered.set()
            release.wait(5)
            return makedirs(*a, **kw)

        with patch.object(ST.os, "makedirs", prepare), patch.object(ST.subprocess, "Popen") as launch:
            self.g.request(self.s.path, 10.0)
            try:
                self.assertTrue(entered.wait(1))
                self.s.set_status(paused=False)
            finally:
                release.set()
            self.g.wait_idle()
            launch.assert_not_called()
        self.assertFalse(os.path.exists(self.g.out_path(self.s.path)))

    def test_resume_kills_running_helper_and_preserves_cached_still(self):
        launched = os.path.join(self.d, "started")
        self.g._command = lambda path, out, at: [
            sys.executable, "-I", "-c",
            "import pathlib,sys,time; pathlib.Path(sys.argv[1]).write_bytes(b'partial'); "
            "pathlib.Path(sys.argv[2]).touch(); time.sleep(10)", out, launched]
        cached = self.g.out_path(self.s.path)
        touch(cached, b"previous still")
        self.g.request(self.s.path, 20.0)
        self.assertTrue(spin(lambda: os.path.exists(launched)))
        process = self.g._proc
        self.s.set_status(paused=False)
        self.g.wait_idle()
        self.assertIsNotNone(process.poll(), "the cancelled child is reaped")
        with open(cached, "rb") as f:
            self.assertEqual(f.read(), b"previous still")
        self.assertFalse(os.path.exists(cached + ".part.jpg"))
        spin(lambda: False, timeout=0.02)
        self.assertEqual(self.g.revision, 0)

    def test_resume_ignores_a_completion_queued_for_the_gui(self):
        self.g.request(self.s.path, 30.0)
        self.g.wait_idle()     # worker emitted; the GUI has not dispatched it
        self.assertTrue(os.path.isfile(self.g.out_path(self.s.path)))
        self.s.set_status(paused=False)
        spin(lambda: False, timeout=0.02)
        self.assertEqual(self.g.revision, 0)
        self.assertEqual(self.g._positions, {})


class StillSpawnCancellation(unittest.TestCase):
    def test_resume_drops_queued_grabs_before_process_creation(self):
        qapp()
        d = tmpdir()
        session = StubSession()
        session.path = touch(os.path.join(d, "episode.mkv"))
        session.connect_()
        session.set_status(paused=True)
        grabber = ST.StillGrabber(session, os.path.join(d, "stills"))
        entering, release = threading.Event(), threading.Event()

        def occupied():
            entering.set()
            release.wait(5)

        try:
            grabber._pool.submit(occupied)
            self.assertTrue(entering.wait(5))
            with patch.object(ST.subprocess, "Popen") as spawn:
                self.assertTrue(grabber.request(session.path, 12))
                self.assertTrue(grabber.request(session.path, 13))
                session.set_status(paused=False)
                release.set()
                grabber.wait_idle()
                spawn.assert_not_called()
        finally:
            release.set()
            grabber.shutdown()
            grabber._pool.shutdown(wait=True, cancel_futures=True)

    def test_cancelled_spawn_cannot_publish_a_completed_frame(self):
        qapp()
        d = tmpdir()
        session = StubSession()
        session.path = touch(os.path.join(d, "episode.mkv"))
        session.connect_()
        session.set_status(paused=True)
        grabber = ST.StillGrabber(
            session, os.path.join(d, "stills"),
            command=lambda path, out, at: [sys.executable, "-c",
                f"from pathlib import Path; Path({out!r}).write_bytes(b'frame')"])
        entering, release = threading.Event(), threading.Event()
        real_popen = subprocess.Popen

        def completed_spawn(*args, **kwargs):
            child = real_popen(*args, **kwargs)
            child.wait(timeout=5)
            entering.set()
            release.wait(5)
            return child

        try:
            with patch.object(ST.subprocess, "Popen", completed_spawn):
                self.assertTrue(grabber.request(session.path, 12))
                self.assertTrue(entering.wait(5))
                session.set_status(paused=False)
                release.set()
                grabber.wait_idle()
            self.assertFalse(os.path.exists(grabber.out_path(session.path)))
            self.assertFalse(os.path.exists(grabber.out_path(session.path) + ".part.jpg"))
        finally:
            release.set()
            grabber.shutdown()
            grabber._pool.shutdown(wait=True, cancel_futures=True)

    def test_resume_after_process_publication_cancels_the_grab(self):
        qapp()
        d = tmpdir()
        session = StubSession()
        session.path = touch(os.path.join(d, "episode.mkv"))
        session.connect_()
        session.set_status(paused=True)
        grabber = ST.StillGrabber(session, os.path.join(d, "stills"),
                                  command=lambda *_: [sys.executable, "-c", "import time; time.sleep(30)"])
        child = None
        try:
            self.assertTrue(grabber.request(session.path, 12.0))
            self.assertTrue(spin(lambda: grabber._proc is not None, timeout=5))
            child = grabber._proc
            session.set_status(paused=False)
            self.assertTrue(spin(lambda: child.poll() is not None, timeout=2),
                            "control case: normal resume must kill an already-published process")
        finally:
            grabber.shutdown()
            if child is not None:
                if child.poll() is None:
                    child.kill()
                child.wait(timeout=5)
            grabber._pool.shutdown(wait=True, cancel_futures=True)

    def test_resume_cancels_a_grab_already_entering_popen(self):
        self._cancel_during_spawn(shutdown=False)

    def test_shutdown_cancels_a_grab_already_entering_popen(self):
        self._cancel_during_spawn(shutdown=True)

    def _cancel_during_spawn(self, shutdown):
        qapp()
        d = tmpdir()
        session = StubSession()
        session.path = touch(os.path.join(d, "episode.mkv"))
        session.connect_()
        session.set_status(paused=True)
        grabber = ST.StillGrabber(session, os.path.join(d, "stills"),
                                  command=lambda *_: [sys.executable, "-c", "import time; time.sleep(30)"])
        entering = threading.Event()
        release = threading.Event()
        children = []
        real_popen = subprocess.Popen

        def slow_popen(*args, **kwargs):
            # A process open can overlap the GUI's resume callback. Hold at
            # that exact boundary, before StillGrabber has its process handle.
            entering.set()
            if not release.wait(5):
                raise AssertionError("test did not release process creation")
            child = real_popen(*args, **kwargs)
            children.append(child)
            return child

        try:
            with patch.object(ST.subprocess, "Popen", slow_popen):
                self.assertTrue(grabber.request(session.path, 12.0))
                self.assertTrue(entering.wait(5), "grab worker did not enter process creation")
                if shutdown:
                    grabber.shutdown()
                else:
                    session.set_status(paused=False)
                    self.assertTrue(grabber._playing())
                release.set()
                self.assertTrue(spin(lambda: bool(children), timeout=5))
                child = children[0]
                self.assertTrue(
                    spin(lambda: child.poll() is not None, timeout=1),
                    ("closed the UI" if shutdown else "resumed playback")
                    + ", but the still-grab subprocess remains alive; "
                    "_cancel() saw no handle while Popen was opening")
        finally:
            release.set()
            grabber.shutdown()
            for child in children:
                if child.poll() is None:
                    child.kill()
                child.wait(timeout=5)
            grabber._pool.shutdown(wait=True, cancel_futures=True)


if __name__ == "__main__":
    unittest.main()
