"""Run with python3 -I tools/test_av_drift.py; no player or display needed."""

import importlib.util
import io
import json
from pathlib import Path
import subprocess
import sys
import unittest


spec = importlib.util.spec_from_file_location("av_drift", Path(__file__).with_name("av_drift.py"))
av_drift = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = av_drift
spec.loader.exec_module(av_drift)


def sample(wall, media, offset, segment=1, **kw):
    row = dict(event="av_sync", elapsed_s=wall, media_s=media, offset_s=offset,
               device='DAC "USB" 音', beam=True, paused=False, valid=True,
               segment=segment, generation=0, device_offset_s=0,
               wall_utc="2026-11-09T00:00:00Z", reason="sample")
    row.update(kw)
    return json.dumps(row) + "\n"


class DriftTests(unittest.TestCase):
    def test_seek_load_and_pause_jumps_do_not_become_drift(self):
        # 36 ms/hour, with large offset steps and a 1.01 media speed. Wall
        # time is the fit axis; media positions identify where to watch.
        lines = ["unrelated stderr\n", '{"event":"present"}\n']
        for segment, start, base in [(1, 0, .02), (2, 1000, -.4), (3, 2100, .8)]:
            if segment > 1:
                lines.append(sample(start - 10, 0, 99, segment, valid=False,
                                    paused=segment == 3, reason="pause" if segment == 3 else "seek_or_load"))
            for dt in (0, 30, 60, 90):
                lines.append(sample(start + dt, 500 * segment + dt * 1.01,
                                    base + dt * .00001, segment))
        sessions, malformed = av_drift.read_sessions(lines)
        self.assertEqual(malformed, 0)
        self.assertEqual(len(sessions), 1)
        self.assertEqual([len(s) for s in sessions[0].segments], [4, 4, 4])
        self.assertAlmostEqual(av_drift.slope(sessions[0].segments), 36)
        output = io.StringIO()
        av_drift.report("synthetic", sessions, output)
        self.assertIn("samples=12 segments=3 fit_span_s=270.0 drift_ms_per_hour=+36.000", output.getvalue())

    def test_sessions_split_on_header_and_elapsed_reset(self):
        lines = [sample(0, 0, 0), sample(30, 30, -.003),
                 "event=display_start output=DP-1\n",
                 sample(1, 500, 0), sample(31, 530, .006),
                 sample(0, 0, 0), sample(30, 30, 0)]
        sessions, malformed = av_drift.read_sessions(lines)
        self.assertEqual(malformed, 0)
        self.assertEqual(len(sessions), 3)
        for session, expected in zip(sessions, (-360, 720, 0)):
            self.assertAlmostEqual(av_drift.slope(session.segments), expected)

    def test_invalid_malformed_and_sparse_samples(self):
        lines = [sample(0, 0, 0), sample(30, 30, .003),
                 '{"event":"av_sync",broken\n',
                 sample(60, 400, .9), sample(60, 400, .9),
                 sample(90, 430, float("nan")), sample(120, 600, .1)]
        sessions, malformed = av_drift.read_sessions(lines)
        self.assertEqual(malformed, 2)
        self.assertEqual([len(s) for s in sessions[0].segments], [2, 1, 1])
        self.assertAlmostEqual(av_drift.slope(sessions[0].segments), 360)
        self.assertIsNone(av_drift.slope([sessions[0].segments[-1]]))

    def test_valid_boundary_rows_are_not_samples(self):
        # The anchor row reads ~0 before the startup step; it must cut, not
        # fit (otherwise a flat 300 ms segment reads as positive drift).
        lines = [sample(0, 0, 0, reason="start"), sample(30, 30, .3), sample(60, 60, .3),
                 sample(90, 90, .3, segment=2, reason="seek_or_load"),
                 sample(120, 120, .1, segment=2), sample(150, 150, .1, segment=2,
                                                        rate_correction_ppm=21.5)]
        sessions, malformed = av_drift.read_sessions(lines)
        self.assertEqual(malformed, 0)
        self.assertEqual([len(s) for s in sessions[0].segments], [2, 2])
        self.assertAlmostEqual(av_drift.slope(sessions[0].segments), 0)
        output = io.StringIO()
        av_drift.report("synthetic", sessions, output)
        self.assertIn("correction_ppm=+21.5..+21.5", output.getvalue())

    def test_cli_in_isolated_mode(self):
        command = [sys.executable, "-I", str(Path(__file__).with_name("av_drift.py"))]
        result = subprocess.run(command, input=sample(0, 0, 0) + sample(30, 30, .0003),
                                text=True, capture_output=True, check=True)
        self.assertIn("drift_ms_per_hour=+36.000", result.stdout)
        empty = subprocess.run(command, input="old log\n", text=True, capture_output=True)
        self.assertEqual(empty.returncode, 1)
        self.assertIn("No usable av_sync", empty.stderr)


if __name__ == "__main__":
    unittest.main()
