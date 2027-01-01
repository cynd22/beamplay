"""python3 -I beamplay/tools/test_misses_per_min.py; synthetic files only."""

import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("misses_per_min.py")
spec = importlib.util.spec_from_file_location("misses_per_min", SCRIPT)
missrate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(missrate)
BASE = 100_000_000_000
STEP = 50_000_000
NS = missrate.NS


def fixture(path, native=False):
    """15 s, 13 s beam-on, 3 s paused; 7 startup / 5 viewing / 15 tail misses."""
    missed = 0
    with path.open("w") as stream:
        for i in range(301):
            beam = 20 <= i < 280
            if native and i in (0, 20, 100, 160, 280):
                stream.write(json.dumps(dict(event="display_state", Beam=beam, Missed=0,
                    StateTimestampNS=BASE + i * STEP, Paused=100 <= i < 160)) + "\n")
            if i == 70:  # Non-present counters are zero, not counter resets.
                stream.write('{"event":"plan","Missed":0}\n')
            missed += {4: 5, 6: 2, 40: 1, 60: 1, 61: 2, 120: 1, 281: 12, 282: 3}.get(i, 0)
            stream.write(json.dumps(dict(event="present", Beam=beam, Missed=missed,
                feedback=dict(TimestampNS=BASE + i * STEP))) + "\n")
        stream.write('{"event":"display_hide_begin","Missed":0}\n')
        stream.write('{"event":"present","feed')  # Killed mid-write.


def companion(path, timing=None):
    with path.open("w") as stream:
        if timing:
            stream.write("# argv: " + json.dumps(["beamplay", "play", "--timing-log", str(timing)]) + "\n")
        for elapsed, paused, reason in ((7, False, "start"), (12, True, "pause"), (15, False, "pause")):
            stream.write(json.dumps(dict(event="av_sync", elapsed_s=elapsed, paused=paused,
                reason=reason, valid=False, wall_utc="2026-11-12T00:00:00Z")) + "\n")


class MissRateTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.folder = Path(self.temp.name)
        self.path = self.folder / "timing-20261112-120000.jsonl"

    def assert_counts(self, stats):
        self.assertAlmostEqual(stats["beam_on_minutes"], 13 / 60)
        self.assertEqual(stats["misses"], 5)
        self.assertEqual(stats["single_misses"], 2)
        self.assertEqual(stats["bursts"], 1)
        self.assertEqual(stats["burst_misses"], 3)
        self.assertEqual(stats["episodes"], 3)
        self.assertEqual(stats["startup_misses"], 7)
        self.assertEqual(stats["shutdown_misses"], 15)
        self.assertEqual(stats["counter_resets"], 0)
        self.assertAlmostEqual(stats["misses_per_min"], 5 * 60 / 13)
        self.assertAlmostEqual(stats["episodes_per_min"], 3 * 60 / 13)

    def assert_pause_counts(self, stats):
        self.assertAlmostEqual(stats["active_minutes"], 10 / 60)
        self.assertAlmostEqual(stats["paused_minutes"], 3 / 60)
        self.assertEqual(stats["active_misses"], 4)
        self.assertEqual(stats["paused_misses"], 1)
        self.assertAlmostEqual(stats["active_misses_per_min"], 24)

    def test_old_log_without_pause_data(self):
        fixture(self.path)
        stats = missrate.run_stats(self.path)
        self.assert_counts(stats)
        self.assertEqual(stats["pause_data"], "none")
        self.assertIsNone(stats["active_minutes"])
        self.assertIsNone(stats["paused_misses"])
        self.assertEqual(stats["start_time"], "2026-11-12 12:00:00")
        self.assertEqual(stats["mode"], "window")
        self.assertEqual(stats["present_rows"], 301)

    def test_native_pause_events_are_exact_and_take_precedence(self):
        fixture(self.path, native=True)
        # A conflicting old companion must not override native state events.
        other = self.folder / "player-other.log"
        other.write_text('# argv: ' + json.dumps(["--timing-log", str(self.path)]) + '\n' +
            '{"event":"av_sync","reason":"start","elapsed_s":0,"paused":true}\n')
        stats = missrate.run_stats(self.path)
        self.assert_counts(stats)
        self.assert_pause_counts(stats)
        self.assertEqual(stats["pause_data"], "native")
        self.assertFalse(stats["active_minutes_estimated"])
        self.assertFalse(stats["paused_misses_estimated"])

    def test_companion_argv_match_and_estimated_totals(self):
        fixture(self.path)
        log = self.folder / "player-20261112-120001.log"  # Header handles a second boundary.
        companion(log, self.path)
        stats = missrate.run_stats(self.path)
        self.assert_counts(stats)
        self.assert_pause_counts(stats)
        self.assertEqual(stats["companion_match"], "argv")
        self.assertEqual(stats["pause_data"], "companion")
        self.assertTrue(stats["active_minutes_estimated"])
        self.assertTrue(stats["paused_misses_estimated"])
        new_path = self.folder / "timing-20261113-120000.jsonl"
        fixture(new_path, native=True)
        exact = missrate.run_stats(new_path)
        total = missrate.total_stats([exact, stats])
        self.assertAlmostEqual(total["active_minutes"], 20 / 60)
        self.assertEqual(total["paused_misses"], 2)
        self.assertTrue(total["active_minutes_estimated"])
        self.assertTrue(total["active_misses_per_min_estimated"])
        old_path = self.folder / "timing-20261114-120000.jsonl"
        fixture(old_path)
        unknown = missrate.total_stats([exact, missrate.run_stats(old_path)])
        self.assertIsNone(unknown["active_minutes"])
        self.assertFalse(unknown["pause_data_complete"])

    def test_ambiguous_companion_is_not_guessed(self):
        fixture(self.path)
        for name in ("player-first.log", "player-second.log"):
            companion(self.folder / name, self.path)
        stats = missrate.run_stats(self.path)
        self.assertEqual(stats["companion_match"], "ambiguous")
        self.assertEqual(stats["pause_data"], "none")
        self.assertIsNone(stats["active_minutes"])

    def test_kms_filename_fallback_and_ambiguity(self):
        path = self.folder / "kms-20261112-130000.jsonl"
        fixture(path)
        companion(path.with_suffix(".stderr"))
        stats = missrate.run_stats(path)
        self.assert_pause_counts(stats)
        self.assertEqual(stats["mode"], "direct")
        self.assertEqual(stats["companion_match"], "filename")
        companion(path.with_suffix(".log"))
        self.assertEqual(missrate.run_stats(path)["companion_match"], "ambiguous")

    def test_native_pause_boundary_splits_present_interval(self):
        # Pause starts between samples. Its exact timestamp determines duration.
        self.path.write_text('\n'.join(json.dumps(row) for row in [
            dict(event="display_state", Paused=False, StateTimestampNS=BASE),
            dict(event="present", Beam=True, Missed=0, feedback=dict(TimestampNS=BASE)),
            dict(event="display_state", Paused=True, StateTimestampNS=BASE + STEP // 2),
            dict(event="present", Beam=True, Missed=1, feedback=dict(TimestampNS=BASE + STEP)),
        ]) + '\n')
        stats = missrate.run_stats(self.path)
        self.assertAlmostEqual(stats["active_minutes"], .025 / 60)
        self.assertAlmostEqual(stats["paused_minutes"], .025 / 60)
        self.assertEqual(stats["paused_misses"], 1)

    def test_missing_native_coverage_or_dropped_rows_is_not_exact(self):
        fixture(self.path, native=True)
        # Losing pause state before the first beam-on sample leaves viewing unknown.
        lines = self.path.read_text().splitlines(keepends=True)
        self.path.write_text(''.join(line for line in lines if
            '"display_state"' not in line or json.loads(line)["StateTimestampNS"] >= BASE + 100 * STEP))
        stats = missrate.run_stats(self.path)
        self.assertEqual(stats["pause_data"], "native")
        self.assertFalse(stats["pause_data_complete"])
        self.assertIsNone(stats["active_minutes"])
        fixture(self.path, native=True)
        with self.path.open("a") as stream:
            stream.write('\n' + json.dumps(dict(event="present", Beam=False, Missed=27,
                LogRowsDropped=1, feedback=dict(TimestampNS=BASE + 301 * STEP))) + '\n')
        stats = missrate.run_stats(self.path)
        self.assertEqual(stats["log_rows_dropped"], 1)
        self.assertFalse(stats["pause_data_complete"])
        self.assertIsNone(stats["active_minutes"])

    def test_companion_without_start_or_with_conflicting_argv_is_not_used(self):
        fixture(self.path)
        log = self.folder / "player-20261112-120000.log"
        log.write_text('{"event":"av_sync","reason":"pause","elapsed_s":5,"paused":true}\n')
        self.assertEqual(missrate.run_stats(self.path)["pause_data"], "none")
        companion(log, self.folder / "different.jsonl")
        stats = missrate.run_stats(self.path)
        self.assertEqual(stats["companion_match"], "none")
        self.assertEqual(stats["pause_data"], "none")

    def test_cli_dates_default_folder_json_and_empty_log(self):
        state = self.folder / "beamplay/logs"
        state.mkdir(parents=True)
        for day in (10, 11, 12):
            fixture(state / f"timing-202611{day}-120000.jsonl")
        env = dict(os.environ, XDG_STATE_HOME=str(self.folder))
        result = subprocess.run([sys.executable, "-I", str(SCRIPT), "--json",
            "--since", "2026-11-11", "--until", "2026-11-12"],
            env=env, text=True, capture_output=True, check=True)
        data = json.loads(result.stdout)
        self.assertEqual(len(data["sessions"]), 2)
        self.assertEqual(data["total"]["misses"], 10)
        self.assertAlmostEqual(data["total"]["misses_per_min"], 5 * 60 / 13)
        text = subprocess.run([sys.executable, "-I", str(SCRIPT), str(state)],
            text=True, capture_output=True, check=True).stdout
        self.assertIn("beam-on minutes, pauses included", text)
        self.assertIn("misses within +/-1s of focus/fullscreen change", text.splitlines()[0])
        self.assertIn("pause data: none", text)
        self.path.write_text('{"event":')
        empty = missrate.run_stats(self.path)
        self.assertEqual(empty["misses"], 0)
        self.assertIsNone(empty["misses_per_min"])
        self.assertIsNone(empty["active_minutes"])

    def test_off_gaps_shutdown_and_batched_counter_increments(self):
        records = []
        for ns, beam, missed in ((1, False, 2), (2, True, 2), (3, False, 5),
                                  (4, True, 5), (5, True, 9)):
            records.append(dict(event="present", Beam=beam, Missed=missed,
                feedback=dict(TimestampNS=ns * missrate.NS)))
        records += [dict(event="display_hide_begin", Missed=0),
                    dict(event="present", Beam=True, Missed=30,
                         feedback=dict(TimestampNS=6 * missrate.NS))]
        self.path.write_text('\n'.join(map(json.dumps, records)) + '\n')
        stats = missrate.run_stats(self.path)
        self.assertEqual(stats["startup_misses"], 2)
        self.assertEqual(stats["beam_off_misses"], 3)
        self.assertEqual(stats["shutdown_misses"], 21)
        self.assertEqual(stats["bursts"], 1)
        self.assertEqual(stats["burst_misses"], 4)
        self.assertAlmostEqual(stats["beam_on_minutes"], 2 / 60)


class WindowChangeTests(unittest.TestCase):
    setUp = MissRateTests.setUp
    def test_window_change_counts_before_after_and_once(self):
        # Two nearby changes must not double-count a miss. Boundaries count;
        # a miss just outside one second does not. Startup/tail stay separate.
        records = [
            dict(event="window_focus", Window=dict(monotonic_ns=BASE, on=True)),
            dict(event="present", Beam=False, Missed=0, feedback=dict(TimestampNS=BASE)),
            dict(event="present", Beam=True, Missed=0, feedback=dict(TimestampNS=BASE+NS)),
            dict(event="present", Beam=True, Missed=1, feedback=dict(TimestampNS=BASE+2*NS)),
            dict(event="window_focus", Window=dict(monotonic_ns=BASE+3*NS, on=False)),
            dict(event="window_fullscreen", Window=dict(monotonic_ns=BASE+3*NS, on=False)),
            dict(event="present", Beam=True, Missed=3, feedback=dict(TimestampNS=BASE+4*NS)),
            dict(event="present", Beam=True, Missed=4, feedback=dict(TimestampNS=BASE+4*NS+1)),
        ]
        self.path.write_text('\n'.join(map(json.dumps, records))+'\n')
        stats = missrate.run_stats(self.path)
        self.assertEqual(stats["window_change_misses"], 3)
        self.assertEqual(stats["misses"], 4)
        self.assertEqual(missrate.total_stats([stats])["window_change_misses"], 3)
        records.insert(1, dict(event="window_fullscreen", Window=dict(monotonic_ns=BASE, on=True, dropped=1)))
        self.path.write_text('\n'.join(map(json.dumps, records))+'\n')
        self.assertIsNone(missrate.run_stats(self.path)["window_change_misses"])

    def test_old_window_logs_have_no_coverage_claim(self):
        fixture(self.path)
        self.assertIsNone(missrate.run_stats(self.path)["window_change_misses"])


if __name__ == "__main__":
    unittest.main()
