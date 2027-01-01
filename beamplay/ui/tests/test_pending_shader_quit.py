"""App quit resolves a pending shader even while another file is playing."""

import os
import unittest

from helpers import touch
from test_leaving import Base


class PendingShaderWhileAnotherFilePlays(Base):
    def test_quit_cannot_silently_abandon_a_cancelled_pending_shader(self):
        self.start()
        self.s.set_status(tuned=True)
        self.s.held["tune"] = []
        self.sv.leave_player()
        self.write_saved(self.s.cmds("tune")[-1])
        self.s.release("tune")
        self.s.end()
        self.assertTrue(self.sv.pendingExists and self.sv.promptOpen)
        self.sv.promptCancel()  # promised: pending look remains available to name later

        other = touch(os.path.join(self.d, "Other show", "episode.mkv"))
        self.b.queue_autoload(other)
        self.start()
        self.s.set_status(tuned=False)
        self.assertTrue(self.s.running)
        self.assertTrue(self.sv.pendingExists)
        self.x.requestQuit(True)
        self.assertEqual(self.quits, [], "quitting must first resolve the older unsaved look")
        self.assertTrue(self.sv.promptOpen)
        self.assertEqual(self.sv.promptKind, "app-pending")
        self.sv.promptCancel()
        self.assertTrue(self.s.running)
        self.assertTrue(self.sv.pendingExists)
        self.assertEqual(self.quits, [])

        # A quit from fullscreen waits until the library can show the prompt.
        self.x.requestQuit(False)
        self.assertFalse(self.sv.promptOpen)
        self.assertEqual(len(self.s.cmds("quit")), 2)  # original exit and this one
        self.assertEqual(self.quits, [])
        self.s.end()
        self.assertEqual(self.sv.promptKind, "app-pending")
        self.sv.promptSave("Kept changes")
        self.assertFalse(self.sv.pendingExists)
        self.assertTrue(os.path.isfile(os.path.join(self.custom, "kept-changes.toml")))
        self.assertEqual(self.quits, [1])


if __name__ == "__main__":
    unittest.main()
