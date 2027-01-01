"""An apply reply confirms only the revision that was sent to the player."""

from test_shader_editor import EditorBase


class ShaderEditSequence(EditorBase):
    def test_edit_while_apply_waits_remains_unapplied_after_old_reply(self):
        self.s.path = "/video/episode.mkv"
        self.s.connect_()
        self.s.set_status(look=self.custom)
        self.ed.open(self.custom)
        self.ed.setValue("gain", "0.7")
        self.assertTrue(self.ed.dirty)
        self.s.held["look"] = []
        self.assertTrue(self.ed.apply())
        # The player has read the 0.7 file and is still planning its switch.
        self.ed.setValue("gain", "0.9")
        self.assertEqual(self.ed.text("gain"), "0.9")
        self.assertTrue(self.ed.dirty)
        self.s.release("look")   # acknowledgement for the earlier 0.7 apply
        self.assertTrue(self.ed.dirty,
                        f"newer gain=0.9 was never applied; UI says {self.ed.applyMessage!r}")
        self.assertEqual(self.ed.applyState, "", "Apply stays available for the newer edits")
        self.assertNotIn("player shows these edits", self.ed.applyMessage)
        self.assertTrue(self.ed.apply())
        self.s.release("look")
        self.assertFalse(self.ed.dirty)
        self.assertEqual(self.ed.applyState, "applied")

    def test_second_apply_waits_for_the_earlier_reply(self):
        self.s.connect_()
        self.s.set_status(look=self.custom)
        self.ed.open(self.custom)
        self.ed.setValue("gain", "0.7")
        self.s.held["look"] = []
        self.assertTrue(self.ed.apply())
        self.ed.setValue("gain", "0.9")
        self.assertFalse(self.ed.apply())
        self.assertEqual(len(self.s.held["look"]), 1)
        self.s.release("look")
        self.assertTrue(self.ed.dirty)
        self.assertTrue(self.ed.apply())
        self.s.release("look")
        self.assertFalse(self.ed.dirty)

    def test_reply_for_a_previous_open_does_not_confirm_the_reopened_target(self):
        self.s.connect_()
        self.s.set_status(look=self.custom)
        self.ed.open(self.custom)
        self.ed.setValue("gain", "0.7")
        self.s.held["look"] = []
        self.ed.apply()
        self.ed.open("")
        self.ed.open(self.custom)
        self.ed.setValue("gain", "0.9")
        self.s.release("look")
        self.assertTrue(self.ed.dirty)
        self.assertEqual(self.ed.applyState, "")
