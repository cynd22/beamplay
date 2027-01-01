"""Media-control seeks identify files independently of playlist row numbers."""

import os
import unittest

from ui_sequence_support import SequenceCase
from helpers import spin, touch
from beamplay_ui.mpris import BUS_NAME, PATH, PLAYER, Mpris, metadata
from test_dbus import BUSCTL, DAEMON, PrivateBus, run_cli


@unittest.skipUnless(DAEMON and BUSCTL, "private D-Bus test tools not installed")
class MediaIdentitySequence(SequenceCase):
    def test_old_file_set_position_is_ignored_after_playlist_replacement(self):
        self.start()
        bus = PrivateBus()
        mpris = Mpris(self.x.adapter, bus.address)
        try:
            before = self.x.adapter.state()
            old_track = metadata(before)["mpris:trackid"][1]
            other = touch(os.path.join(self.d, "Other", "new.mkv"))
            self.b.open(other)
            self.assertTrue(spin(lambda: self.s.path == other))
            self.assertNotEqual(self.x.adapter.state()["url"], before["url"])
            self.assertEqual(self.s.position, 0.0)
            code, stdout, stderr = run_cli([
                BUSCTL, f"--address={bus.address}", "call", BUS_NAME, PATH, PLAYER,
                "SetPosition", "ox", old_track, "42000000"])
            self.assertEqual(code, 0, stdout + stderr)
            spin(lambda: False, timeout=0.15)
            self.assertEqual(self.s.position, 0.0,
                             f"SetPosition for the previous file's id {old_track} "
                             f"sought the new file to {self.s.position}")
            current_track = metadata(self.x.adapter.state())["mpris:trackid"][1]
            self.assertNotEqual(current_track, old_track)
            self.b.playlist.insert(0, [self.media])
            self.assertEqual(metadata(self.x.adapter.state())["mpris:trackid"][1], current_track,
                             "inserting a row does not change the playing media's identity")
            code, stdout, stderr = run_cli([
                BUSCTL, f"--address={bus.address}", "call", BUS_NAME, PATH, PLAYER,
                "SetPosition", "ox", current_track, "42000000"])
            self.assertEqual(code, 0, stdout + stderr)
            self.assertTrue(spin(lambda: self.s.position == 42.0),
                            "SetPosition for the current file must still work")
        finally:
            mpris.close()
            bus.close()
