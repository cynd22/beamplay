"""Regression checks for worker counts and failed go-test invocations."""
import contextlib
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import os

spec = importlib.util.spec_from_file_location("summary", Path(__file__).with_name("summarize-tests.py"))
summary = importlib.util.module_from_spec(spec)
spec.loader.exec_module(summary)

class SummaryTests(unittest.TestCase):
    def run_summary(self, events):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "plain.jsonl"
            path.write_text("".join(json.dumps(e) + "\n" for e in events))
            output = io.StringIO()
            with contextlib.redirect_stdout(output):
                failed = summary.summarize([str(path)])
            return failed, output.getvalue()

    def test_leaf_counts_and_resource_reasons(self):
        def event(action, name=None, **values):
            return dict(Action=action, Package="pkg", **({"Test": name} if name else {}), **values)
        failed, output = self.run_summary([
            event("output", "TestGPU", Output=summary.GPU_REASON),
            event("skip", "TestGPU"),
            event("output", "TestSocket/child", Output=summary.SOCKET_REASON),
            event("skip", "TestSocket/child"),
            event("pass", "TestSocket"),
            event("pass", "TestTable/a"), event("pass", "TestTable/b"),
            event("pass", "TestTable"), event("skip", "TestOptional"),
            event("pass"),
        ])
        self.assertFalse(failed)
        self.assertIn("2 ran, 3 skipped (1 GPU, 1 local sockets", output)

    def test_package_failure_preserves_diagnostics(self):
        failed, output = self.run_summary([
            dict(Action="output", Package="pkg", Output="build failed\n"),
            dict(Action="fail", Package="pkg"),
        ])
        self.assertTrue(failed)
        self.assertIn("build failed", output)

    def test_checker_trace_in_expected_child_failure_still_fails(self):
        trace = "ERROR: AddressSanitizer: heap-use-after-free\n    #0 native_read\n"
        failed, output = self.run_summary([
            dict(Action="output", Package="pkg", Test="TestChild", Output=trace),
            dict(Action="pass", Package="pkg", Test="TestChild"),
            dict(Action="pass", Package="pkg"),
        ])
        self.assertTrue(failed)
        self.assertIn(trace, output)

    def test_sanitizer_skip_reason_is_visible_and_counted(self):
        with patch.dict(os.environ, {"BEAMPLAY_SANITIZE": "1"}):
            failed, output = self.run_summary([
                dict(Action="output", Package="pkg", Test="TestAlloc",
                     Output="BEAMPLAY_SANITIZE=1: allocation counts change\n"),
                dict(Action="skip", Package="pkg", Test="TestAlloc"),
                dict(Action="pass", Package="pkg"),
            ])
        self.assertFalse(failed)
        self.assertIn("allocation counts change", output)
        self.assertIn("1 sanitizer", output)
        self.assertIn("0 ran, 1 skipped", output)

    def test_undefined_behaviour_trace_cannot_be_swallowed(self):
        trace = "shim.c:12:3: runtime error: signed integer overflow\n    #0 add\n"
        failed, output = self.run_summary([
            dict(Action="output", Package="pkg", Test="TestChild", Output=trace),
            dict(Action="pass", Package="pkg", Test="TestChild"),
            dict(Action="pass", Package="pkg"),
        ])
        self.assertTrue(failed)
        self.assertIn(trace, output)

    def test_missing_results_fail(self):
        failed, output = self.run_summary([])
        self.assertTrue(failed)
        self.assertIn("No package results", output)

if __name__ == "__main__":
    unittest.main()
