"""Source strength checks describe the player, including after a refusal."""

import os

from ui_sequence_support import SequenceCase
from helpers import spin


class SourceStatusSequence(SequenceCase):
    def test_refused_strength_change_keeps_the_actual_strength_checked(self):
        os.environ["FAKE_SOURCE_BUSY"] = "100"
        src = self.x.source
        src.setDefaultState("deband", "on")
        self.start()
        notices = []
        src.toast.connect(notices.append)
        src.setDebandStrength("strong")
        self.assertTrue(spin(lambda: any(t.startswith("Source:") for t in notices), timeout=10),
                        "wait for the normal retry budget to be exhausted")
        self.assertEqual(self.s.status.source["deband_threshold"], 48)
        self.assertFalse(src._inflight)
        self.ov.openMenu(10, 10)
        self.ov.openSubmenu("source")
        checked = [r["id"] for r in self.ov.menuSubItems
                   if r["checked"] and r["id"].startswith("source:deband_strength:")]
        self.assertEqual(checked, ["source:deband_strength:normal"],
                         f"player still uses Normal (threshold 48), but menu checks {checked}")
