"""Beam intent follows accepted replies until the next status snapshot."""

from test_leaving import Base


class BeamIntentSequence(Base):
    def assert_next_start_autobeam(self, expected):
        before = len([c for c in self.s.cmds("beam") if c.get("on") is True])
        self.s.end()
        self.start()
        self.s.set_status(beam_ready=True, beam=False)
        after = len([c for c in self.s.cmds("beam") if c.get("on") is True])
        self.assertEqual(after - before, expected)

    def test_off_then_on_before_status_does_not_disable_future_autobeam(self):
        self.start()
        self.s.set_status(beam_ready=True, beam=True)
        # The real control loop can acknowledge several immediate commands
        # in one input poll before publishing the resulting status.
        self.key("B")       # accepted: on -> off
        self.key("B")       # accepted: off -> on; no status between replies
        self.s.set_status(beam_ready=True, beam=True)
        self.assertEqual(len(self.s.cmds("beam")), 2)
        self.s.end()
        self.start()
        self.s.set_status(beam_ready=True, beam=False)
        automatic = [c for c in self.s.cmds("beam") if c.get("on") is True]
        self.assertEqual(len(automatic), 1,
                         "last user choice was on, but stale status recorded both toggles as off")

    def test_on_then_off_before_status_keeps_future_autobeam_off(self):
        self.x.autobeam.setEnabled(False)
        self.start()
        self.s.set_status(beam_ready=True, beam=False)
        self.key("B")
        self.key("B")
        self.s.set_status(beam_ready=True, beam=False)
        self.x.autobeam.setEnabled(True)
        self.assert_next_start_autobeam(0)

    def test_refused_on_does_not_undo_accepted_off(self):
        self.start()
        self.s.set_status(beam_ready=True, beam=True)
        self.key("B")
        self.s.replies["beam"] = (False, "not ready")
        self.key("B")
        self.s.set_status(beam_ready=False, beam=False)
        self.s.replies.pop("beam")
        self.assert_next_start_autobeam(0)

    def test_status_between_toggles_supplies_the_new_baseline(self):
        self.start()
        self.s.set_status(beam_ready=True, beam=True)
        self.key("B")
        self.s.set_status(beam_ready=True, beam=False)
        self.key("B")
        self.s.set_status(beam_ready=True, beam=True)
        self.assert_next_start_autobeam(1)

    def test_explicit_on_overrides_an_accepted_toggle_off(self):
        self.start()
        self.s.set_status(beam_ready=True, beam=True)
        self.key("B")
        self.s.client.beam(on=True)
        self.s.set_status(beam_ready=True, beam=True)
        self.assert_next_start_autobeam(1)

    def test_user_toggle_after_automatic_on_reply_turns_it_off(self):
        self.start()
        self.s.set_status(beam_ready=True, beam=False)  # automatic on accepted, status still off
        self.key("B")
        self.s.set_status(beam_ready=True, beam=False)
        self.assert_next_start_autobeam(0)
