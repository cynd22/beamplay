"""Library and media Play controls restart a finished file from the start."""

from sequence_helpers import SequenceCase
from helpers import spin


class EndOfFileSequence(SequenceCase):
    def test_library_play_pause_at_eof_restarts_playback(self):
        self.start()
        self.s.seekTo(1000.0)
        self.assertTrue(spin(lambda: self.s.eof))
        self.ov.playPause()       # library Space / NowPlayingBar play button
        self.wait_commands("pause", 1)
        self.assertEqual(self.s.position, 0.0)
        self.assertFalse(self.s.paused)
        self.assertFalse(self.s.eof,
                         f"library Play left EOF set; paused={self.s.paused}, "
                         f"position={self.s.position}, seeks={self.commands('seek')}")

    def test_media_controls_play_at_eof_restarts_playback(self):
        self.start()
        self.s.seekTo(1000.0)
        self.assertTrue(spin(lambda: self.s.eof))
        self.assertEqual(self.x.adapter.state()["status"], "Paused")
        self.x.adapter.play()
        self.wait_commands("pause", 1)
        self.assertEqual(self.s.position, 0.0)
        self.assertFalse(self.s.paused)
        self.assertFalse(self.s.eof, "MPRIS Play succeeded but left the player at EOF")

    def test_media_controls_play_pause_at_eof_restarts_playback(self):
        self.start()
        self.s.seekTo(1000.0)
        self.assertTrue(spin(lambda: self.s.eof))
        self.x.adapter.play_pause()
        self.assertTrue(spin(lambda: not self.s.eof and not self.s.paused))
        self.assertEqual(self.s.position, 0.0)
