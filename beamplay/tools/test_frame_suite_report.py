"""CPU-only report check; never starts frame_suite.sh or a player."""

from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class FrameSuiteReportTests(unittest.TestCase):
    def test_report_explains_beam_exposure_and_rate_window(self):
        with tempfile.TemporaryDirectory() as folder:
            result = subprocess.run(
                [sys.executable, "-I", str(Path(__file__).with_name("frame_suite_report.py")), folder],
                check=True, capture_output=True, text=True,
            )
        self.assertIn("beam-on minutes now end at the first missed-present burst", result.stdout)
        self.assertIn("Older suites automatically re-armed", result.stdout)
        self.assertIn("including time after the beam turns off", result.stdout)


if __name__ == "__main__":
    unittest.main()
