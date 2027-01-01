"""Overlapping named saves preserve the first shader and refuse the second."""

import os

from sequence_helpers import SequenceCase
from beamplay_ui import custom_shaders as C


class SaveSequence(SequenceCase):
    def test_colliding_names_during_save_do_not_overwrite_first_shader(self):
        self.start()
        notices = []
        self.x.saver.notice.connect(notices.append)
        with self.stalled_player():
            self.x.saver.save_named("Night")
            # Punctuation is valid in display names; both names slug to night.
            # This proves name loss independently of Go's tune-code batching.
            self.x.saver.save_named("Night!")
        self.assertTrue(any("still in progress" in n for n in notices))
        self.wait_commands("tune", 1)
        saved = [c["path"] for c in self.commands("tune") if c.get("action") == "save"]
        names = {os.path.basename(path): C.read_name(path) for path in set(saved)}
        # A safe implementation may queue the second save with another path,
        # or refuse it while busy. Either way the first saved version survives.
        self.assertEqual(names.get("night.toml"), "Night",
                         f"first named shader was overwritten; paths={saved}, names={names}")
        self.assertEqual(len(saved), 1)
        # Retrying after completion chooses the next available slug.
        self.x.saver.save_named("Night!")
        self.wait_commands("tune", 2)
        self.assertEqual(C.read_name(os.path.join(self.x.saver.root, "night.toml")), "Night")
        self.assertEqual(C.read_name(os.path.join(self.x.saver.root, "night-2.toml")), "Night!")
