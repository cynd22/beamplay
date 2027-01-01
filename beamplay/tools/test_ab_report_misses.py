"""The A/B report must count missed refreshes, including batched increments."""
import contextlib
import io
import json
from pathlib import Path
import runpy
import sys
import tempfile
import unittest
from unittest.mock import patch


class BatchedMisses(unittest.TestCase):
    def test_report_counts_refreshes_instead_of_notifications(self):
        with tempfile.TemporaryDirectory() as folder:
            script = Path(__file__).with_name("ab_report.py")
            with patch.object(sys, "argv", [str(script), folder]), contextlib.redirect_stdout(io.StringIO()):
                report = runpy.run_path(str(script))
            path = Path(folder) / "before-1.jsonl"
            rows = []
            for i in range(201):
                # Two notifications: three lost refreshes, then two more.
                missed = (3 if i >= 120 else 0) + (2 if i >= 140 else 0)
                rows.append(dict(event="present", Beam=True, Missed=missed,
                                 feedback=dict(TimestampNS=100_000_000_000 + i * 100_000_000)))
            path.write_text("".join(json.dumps(r) + "\n" for r in rows))
            stats = report["run_stats"](str(path))
            self.assertEqual(stats["episodes"], 2)
            self.assertEqual(stats["misses"], 5, stats)


if __name__ == "__main__":
    unittest.main()
