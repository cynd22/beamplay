"""Shader saves and their continuations belong to the process that requested them."""

import os
import unittest

from helpers import spin, touch
from test_leaving import Base


class StashTimeoutAcrossRestart(Base):
    def test_old_save_timeout_cannot_quit_the_new_player(self):
        self.start()
        self.sv._timeout = 50
        self.s.set_status(tuned=True)
        self.s.held["tune"] = []  # player never gets to answer the tune-save request
        self.sv.leave_player()
        self.assertEqual(self.s.cmds("quit"), [], "waiting for the shader save first")
        notices = []
        self.sv.notice.connect(notices.append)
        self.s.end()  # old process exits/crashes while its save is in flight
        self.assertFalse(self.sv._busy)
        self.assertTrue(any("exited before answering" in n for n in notices))
        other = touch(os.path.join(self.d, "Other show", "episode.mkv"))
        self.b.queue_autoload(other)
        self.start()
        self.s.set_status(tuned=False)
        self.s.sent.clear()
        spin(lambda: bool(self.s.cmds("quit")), timeout=0.2)
        self.assertEqual(self.s.cmds("quit"), [],
                         "the old timeout must not run stop() against this new process")
        self.s.release("tune")  # a stale callback must also remain inert
        self.assertEqual(self.s.cmds("quit"), [])
        self.assertFalse(self.sv.pendingExists)

    def test_old_stash_cannot_load_into_the_replacement(self):
        self.start()
        self.sv._timeout = 50
        self.s.set_status(tuned=True)
        self.s.held["tune"] = []
        self.b.go_to(1)
        self.assertEqual(self.s.cmds("load"), [])
        self.s.end()
        self.start()
        self.s.set_status(tuned=False)
        self.s.sent.clear()
        spin(lambda: bool(self.s.cmds("load")), timeout=0.2)
        self.s.release("tune")
        self.assertEqual(self.s.cmds("load"), [])

    def test_live_save_timeout_still_allows_leaving(self):
        self.start()
        self.sv._timeout = 10
        self.s.set_status(tuned=True)
        self.s.held["tune"] = []
        self.sv.leave_player()
        self.assertTrue(spin(lambda: bool(self.s.cmds("quit"))))
        self.assertFalse(self.sv._busy)


if __name__ == "__main__":
    unittest.main()
