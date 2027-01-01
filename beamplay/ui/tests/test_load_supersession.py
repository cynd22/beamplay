"""Superseded loads cannot clear, retry or restart the current navigation."""

from unittest.mock import patch

from test_shaders import ShaderBase


class RevisitedLoadSequence(ShaderBase):
    def test_cancelled_old_load_does_not_restart_new_load_of_same_path(self):
        self.start()
        self.s.held["load"] = []
        # Keep the existing scripted session's commands/replies, but leave
        # `loaded` pending, as a real background media open would do.
        self.s.load = self.s.client.load
        self.b.go_to(1)       # A
        self.b.go_to(2)       # B supersedes A
        self.b.go_to(1)       # a NEW A supersedes B
        self.assertEqual(len(self.s.held["load"]), 3)
        callback, fields = self.s.held["load"].pop(0)
        self.assertEqual(fields["path"], self.ep[1])
        callback(False, "load: cancelled by a newer load", {})
        self.assertFalse(self.s.cmds("quit"),
                         "the old A cancellation killed the player serving the newer A load")
        self.assertFalse(self.b._restart_pending)
        self.assertEqual(self.b._loading, self.ep[1], "the newer A is still loading")

    def test_old_retry_does_not_resend_after_revisiting_its_path(self):
        self.start()
        self.s.held["load"] = []
        self.s.load = self.s.client.load
        self.b.go_to(1)
        callback, _fields = self.s.held["load"].pop(0)
        with patch("beamplay_ui.backend.QTimer.singleShot") as later:
            callback(False, "load: a look is being prepared", {})
        retry = later.call_args.args[1]
        self.b.go_to(2)
        self.b.go_to(1)
        retry()
        self.assertEqual(len(self.s.cmds("load")), 3,
                         "a retired A retry must not supersede the new A request")

    def test_old_save_continuation_does_not_send_a_revisited_path(self):
        self.start()
        continuations = []
        self.b.before_switch = continuations.append
        self.b.go_to(1)
        self.b.go_to(2)
        self.b.go_to(1)
        continuations[0]()
        self.assertEqual(self.s.cmds("load"), [])
        continuations[-1]()
        self.assertEqual([c["path"] for c in self.s.cmds("load")], [self.ep[1]])

    def test_current_refusal_still_restarts_and_current_busy_still_retries(self):
        self.start()
        self.s.held["load"] = []
        self.s.load = self.s.client.load
        self.b.go_to(1)
        callback, _fields = self.s.held["load"].pop(0)
        with patch("beamplay_ui.backend.QTimer.singleShot") as later:
            callback(False, "load: a look is being prepared", {})
        later.call_args.args[1]()
        self.assertEqual(len(self.s.cmds("load")), 2)
        callback, _fields = self.s.held["load"].pop(0)
        callback(False, "unsupported", {})
        self.assertEqual(len(self.s.cmds("quit")), 1)
        self.assertTrue(self.b._restart_pending)
