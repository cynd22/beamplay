"""Discarded Wayland presents have no TimestampNS but still need counting."""
import contextlib
import io
import json
from pathlib import Path
import runpy
import sys
import tempfile
import unittest
from unittest.mock import patch


class DiscardedPresents(unittest.TestCase):
    def test_frame_suite_counts_discarded_feedback(self):
        with tempfile.TemporaryDirectory() as folder:
            script = Path(__file__).with_name("frame_suite_report.py")
            with patch.object(sys, "argv", [str(script), folder]), contextlib.redirect_stdout(io.StringIO()):
                report = runpy.run_path(str(script))
            path = Path(folder) / "defaults.jsonl"
            rows = []
            for second in range(6):
                rows.append(dict(event="present", Beam=True, Missed=0,
                                 feedback=dict(TimestampNS=100_000_000_000 + second * 1_000_000_000)))
                if second in (0, 1, 3):
                    # The first two are startup and must be excluded.
                    # Native feedback and present_log tests use this shape:
                    # discarded has no presentation time, TimestampNS stays 0.
                    rows.append(dict(event="present", Beam=True, Missed=0,
                                     feedback=dict(TimestampNS=0, Discarded=True)))
            path.write_text("".join(json.dumps(r) + "\n" for r in rows))
            stats = report["analyse"](str(path))
            self.assertEqual(stats["discards"], 1, stats)


if __name__ == "__main__":
    unittest.main()
