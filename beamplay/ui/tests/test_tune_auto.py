"""H SOFTNESS auto (beam_h_sigma -1, a round spot): the shell mirrors tune.go's
AUTO -> 0 -> 0.05 steps, reads "H SOFTNESS AUTO", and shows it as auto."""

import unittest

import helpers  # noqa: F401  (isolated XDG dirs, Qt offscreen)

from beamplay_ui import overlay as O


class HSoftnessAuto(unittest.TestCase):
    def setUp(self):
        self.i = next(k for k, s in enumerate(O.TUNE_SPECS) if s[1] == "beam_h_sigma")
        self.spec = O.TUNE_SPECS[self.i]

    def test_steps(self):
        self.assertEqual(O.tune_step(-1.0, self.spec, -1), -1.0)
        self.assertEqual(O.tune_step(-1.0, self.spec, 1), 0.0)
        self.assertAlmostEqual(O.tune_step(0.0, self.spec, 1), 0.05)
        self.assertEqual(O.tune_step(0.0, self.spec, -1), -1.0)
        self.assertEqual(O.tune_steps_to(-1.0, 0.0, self.spec), 1)
        self.assertEqual(O.tune_steps_to(-1.0, 0.5, self.spec), 11)
        self.assertEqual(O.tune_steps_to(0.2, 0.5, self.spec), 6)

    def test_message_and_row(self):
        st = O.TuneState()
        st.reset_from(lambda k: "-1" if k == "beam_h_sigma" else None)
        row = st.rows()[self.i]
        self.assertIn("auto", row["text"])
        self.assertEqual(row["value"], self.spec[3], "the slider sits at its low end")
        self.assertTrue(st.from_message("H SOFTNESS 0.05"))
        self.assertEqual(st.value[self.i], 0.05)
        self.assertTrue(st.from_message("H SOFTNESS AUTO"))
        self.assertEqual(st.value[self.i], -1.0)
        self.assertEqual(st.rows()[self.i]["text"], "auto (round)")


if __name__ == "__main__":
    unittest.main()
