"""Beam-on rate denominators must exclude gaps while the beam is off."""
import contextlib
import io
import json
from pathlib import Path
import runpy
import sys
import tempfile
import unittest
from unittest.mock import patch


class BeamExposure(unittest.TestCase):
    def test_rearming_does_not_count_the_off_gap_as_beam_on(self):
        with tempfile.TemporaryDirectory() as folder:
            script = Path(__file__).with_name("ab_report.py")
            with patch.object(sys, "argv", [str(script), folder]), contextlib.redirect_stdout(io.StringIO()):
                report = runpy.run_path(str(script))
            path = Path(folder) / "before-1.jsonl"
            rows = []
            for i in range(601):
                # Beam-on 10..20 s and 50..60 s: twenty seconds total.
                beam = 100 <= i < 200 or i >= 500
                rows.append(dict(event="present", Beam=beam, Missed=int(i >= 150),
                                 feedback=dict(TimestampNS=100_000_000_000 + i * 100_000_000)))
            path.write_text("".join(json.dumps(r) + "\n" for r in rows))
            stats = report["run_stats"](str(path))
            self.assertEqual(stats["spans"], [(110_000_000_000, 120_000_000_000), (150_000_000_000, 160_000_000_000)])
            self.assertAlmostEqual(stats["minutes"] * 60, 20, delta=0.11, msg=str(stats))


if __name__ == "__main__":
    unittest.main()
