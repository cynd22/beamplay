"""Reverting a Source edit while its command is pending reaches the player."""

from sequence_helpers import SequenceCase


class SourceSequence(SequenceCase):
    def test_on_then_off_before_reply_applies_the_last_setting(self):
        src = self.x.source
        src.setDefaultState("deband", "off")
        self.start()
        self.assertFalse(self.s.status.source["deband"])
        with self.stalled_player():
            src.setDefaultState("deband", "on")
            src.setDefaultState("deband", "off")
        self.wait_commands("source", 2)
        self.assertEqual(src.defaultSettings["deband_state"], "off")
        self.assertFalse(self.s.status.source["deband"],
                         f"saved setting is off, but player is on; commands={self.commands('source')}")
