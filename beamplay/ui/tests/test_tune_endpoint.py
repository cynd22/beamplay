"""Regression: an off-grid starting value needs an extra tune step."""

import unittest

import test_overlay as support


class TuneEndpoint(unittest.TestCase):
    def test_bloom_slider_can_reach_zero_from_a_shipped_presets_value(self):
        b = support.Base()
        b.setUp()
        try:
            b.s.connect_()
            # beam/2-spot-soft.toml and beam/6-tv.toml both ship this pair.
            b.s.set_status(tune={"beam_sigma": 0.45, "beam_bloom": 0.25})
            b.ov.set_tune(True)
            b.ov.tuneTo(1, 0.0)
            self.assertEqual(b.ov.tuneRows[1]["value"], 0.0,
                             "dragging bloom to zero leaves one step of bloom")
        finally:
            b.tearDown()


if __name__ == "__main__":
    unittest.main()
