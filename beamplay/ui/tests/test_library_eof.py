"""Library playback controls restart the finished file like fullscreen Space."""

from PySide6.QtCore import Qt

from test_overlay import Base


class LibraryEndOfFile(Base):
    def test_space_in_library_replays_finished_file(self):
        # ui/README.md: Space at EOF plays again from the start; keys not
        # used by a library control go to the running player. Keep the
        # library focused while the separate player is at EOF.
        self.s.connect_()
        self.s.set_status(position=100.0, duration=100.0, eof=True, paused=False)
        self.s.sent.clear()
        self.assertTrue(self.ov.libraryKey(Qt.Key.Key_Space.value, 0, " ", False))
        self.assertEqual(self.s.sent,
                         [{"cmd": "pause", "paused": False}, {"cmd": "seek", "to": 0.0}],
                         "Space in the library only toggles pause at EOF; it never restarts the film")

    def test_library_play_button_replays_finished_file(self):
        self.s.connect_()
        for paused in (True, False):
            with self.subTest(paused=paused):
                self.s.set_status(position=100.0, duration=100.0, eof=True, paused=paused)
                self.s.sent.clear()
                self.ov.playPause()
                self.assertEqual(self.s.sent,
                                 [{"cmd": "pause", "paused": False}, {"cmd": "seek", "to": 0.0}])

    def test_held_space_in_library_does_not_repeat_replay(self):
        self.s.connect_()
        self.s.set_status(position=100.0, duration=100.0, eof=True)
        self.s.sent.clear()
        self.assertTrue(self.ov.libraryKey(Qt.Key.Key_Space.value, 0, " ", True))
        self.assertEqual(self.s.sent, [])
