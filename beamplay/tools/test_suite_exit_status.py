"""A test suite must fail when every attempted player run fails.

Disposable copies of the real suite/report scripts use an executable that
only prints a diagnostic and exits 42. No player or display is started.
"""
from pathlib import Path
import os
import shutil
import subprocess
import tempfile
import unittest


class FailedSuiteRuns(unittest.TestCase):
    def run_suite(self, script, args, player_status=42, report_status=0):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            tools = root / "tools"
            scripts = root / "scripts"
            fakebin = root / "bin"
            for directory in (tools, scripts, fakebin):
                directory.mkdir()
            originals = Path(__file__).parent
            for name in (script, "ab_report.py", "frame_suite_report.py"):
                shutil.copyfile(originals / name, tools / name)
            if report_status:
                (tools / ("frame_suite_report.py" if script == "frame_suite.sh" else "ab_report.py")).write_text(
                    "raise SystemExit(" + str(report_status) + ")\n")
            shutil.copyfile(originals.parent / "scripts/env.sh", scripts / "env.sh")
            (tools / "gpu_sampler.py").write_text("# No GPU sampling in this fixture.\n")
            # Make the suite instantaneous without changing any control flow.
            for name in ("sleep", "go"):
                path = fakebin / name
                path.write_text("#!/bin/sh\nexit 0\n")
                path.chmod(0o755)
            player = root / "beamplay"
            player.write_text("#!/bin/sh\necho 'fixture player ran' >&2\nexit " + str(player_status) + "\n")
            player.chmod(0o755)
            arguments = [str(player) if arg == "PLAYER" else arg for arg in args]
            result = subprocess.run(["bash", str(tools / script), *arguments], cwd=root,
                                    env=dict(os.environ, PATH=str(fakebin) + os.pathsep + os.environ["PATH"]),
                                    text=True, capture_output=True, timeout=10)
            failures = [path for path in (root / "logs").rglob("*.txt")
                        if "fixture player ran" in path.read_text()]
            self.assertTrue(failures, "fixture did not run its executable")
            if player_status or report_status:
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
            else:
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_frame_suite_propagates_failed_player(self):
        self.run_suite("frame_suite.sh", ["-s", "1", "-r", "defaults", "missing.mkv"])

    def test_ab_suite_propagates_failed_players(self):
        self.run_suite("ab_suite.sh", ["-r", "1", "-s", "1", "PLAYER", "PLAYER", "missing.mkv"])


    def test_successful_players_and_reports_succeed(self):
        self.run_suite("frame_suite.sh", ["-s", "1", "-r", "defaults", "clip.mkv"], player_status=0)
        self.run_suite("ab_suite.sh", ["-r", "1", "-s", "1", "PLAYER", "PLAYER", "clip.mkv"], player_status=0)

    def test_report_failures_are_propagated(self):
        self.run_suite("frame_suite.sh", ["-s", "1", "-r", "defaults", "clip.mkv"], player_status=0, report_status=17)
        self.run_suite("ab_suite.sh", ["-r", "1", "-s", "1", "PLAYER", "PLAYER", "clip.mkv"], player_status=0, report_status=17)


if __name__ == "__main__":
    unittest.main()
