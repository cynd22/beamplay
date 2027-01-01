"""Volume steps accumulate while the player is still answering earlier requests."""

import unittest

from sequence_helpers import SequenceCase
from helpers import spin


class VolumeSequence(SequenceCase):
    def test_two_down_presses_before_status_keep_both_steps(self):
        self.start()
        self.s.setVolume(0.5)
        self.assertTrue(spin(lambda: self.s.volume == 0.5))
        with self.stalled_player():
            self.ov.runAction("volume_down")
            self.ov.runAction("volume_down")
        self.wait_commands("volume", 3)
        levels = [c["level"] for c in self.commands("volume")]
        self.assertAlmostEqual(self.s.volume, 0.4,
                               msg=f"50% minus two 5% steps; sent levels={levels}")


class VolumeRequests(unittest.TestCase):
    def setUp(self):
        from helpers import qapp
        from beamplay_ui.session import PlayerSession
        qapp()
        self.s = PlayerSession("/nonexistent")
        self.s._apply_status({"volume": 0.5})
        self.sent = []

        def send(cmd, callback=None, **fields):
            self.sent.append((fields["level"], callback))
            return len(self.sent)
        self.s.client._send = send

    def test_pending_steps_survive_older_status_and_reply(self):
        self.s.adjustVolume(-0.1)
        self.s.adjustVolume(-0.1)
        self.sent[0][1](True, "", {})
        self.s._apply_status({"volume": 0.4})
        self.s.adjustVolume(0.1)
        self.assertEqual([v for v, cb in self.sent], [0.4, 0.3, 0.4])
        self.sent[-1][1](True, "", {})
        self.s._apply_status({"paused": False})
        self.assertIsNotNone(self.s._volume_request, "partial status cannot settle a volume request")
        self.s._apply_status({"volume": 0.4})
        self.s._apply_status({"volume": 0.7})  # later external change
        self.s.adjustVolume(-0.1)
        self.assertEqual(self.sent[-1][0], 0.6)

    def test_absolute_requests_and_clamping_are_used_by_the_next_step(self):
        self.s.setVolume(2.0)
        self.s.adjustVolume(-0.05)
        self.s.setVolume(-1.0)
        self.s.adjustVolume(0.05)
        self.assertEqual([v for v, cb in self.sent], [1.0, 0.95, 0.0, 0.05])

    def test_refused_or_unsent_request_does_not_become_the_next_base(self):
        self.s.adjustVolume(-0.1)
        self.sent[-1][1](False, "refused", {})
        self.s.adjustVolume(-0.1)
        self.assertEqual(self.sent[-1][0], 0.4)
        self.s.client._send = lambda *a, **kw: None
        self.s.setVolume(0.2)
        self.assertIsNone(self.s._volume_request)
