#!/usr/bin/env python3
"""Stream ordinary timing logs; see TESTING.md for counting and pause policy."""

import gzip
import argparse
from collections import deque
from datetime import date, datetime
import json
import os
from pathlib import Path
import re
import sys


NS = 1_000_000_000
EPISODE_GAP_NS = 100_000_000  # ab_report.run_stats / pipeline.Safety: >100 ms starts anew.
STAMP = re.compile(r"^(?:timing|kms)-(\d{8}-\d{6})(?:-|\.|$)")


def rows(path):
    """Bounded memory even for per-refresh logs; tolerate killed writers."""
    opener = gzip.open if path.name.endswith(".gz") else open
    with opener(path, "rt", encoding="utf-8", errors="replace") as stream:
        try:
            for line in stream:
                try:
                    row = json.loads(line)
                except ValueError:
                    continue
                if isinstance(row, dict):
                    yield row
        except EOFError:
            pass    # a killed player leaves an unfinished compressed file


def declared_timing(path):
    # UI headers precede stderr. Do not scan every large player log to match it.
    with path.open(encoding="utf-8", errors="replace") as stream:
        for _ in range(12):
            line = stream.readline(65536)
            if not line:
                break
            if line.startswith("# argv: "):
                try:
                    argv = json.loads(line[8:])
                    for i, arg in enumerate(argv):
                        if arg == "--timing-log":
                            return argv[i + 1]
                        if arg.startswith("--timing-log="):
                            return arg.split("=", 1)[1]
                except (ValueError, TypeError, IndexError, AttributeError):
                    pass
    return None


def match_companion(path):
    """Unique argv path wins; otherwise unique exact same-session filename."""
    matches = []
    declared = {}
    for candidate in sorted(path.parent.glob("player-*.log")):
        target = declared_timing(candidate)
        declared[candidate] = target
        if target and Path(target).is_absolute() and Path(target).resolve() == path.resolve():
            matches.append(candidate)
    if len(matches) == 1:
        return matches[0], "argv"
    if len(matches) > 1:
        return None, "ambiguous"
    stem = path.with_suffix("") if path.suffix == ".gz" else path
    candidates = [stem.with_suffix(".stderr"), stem.with_suffix(".log")]
    if path.name.startswith("timing-"):
        candidates.append(path.with_name("player-" + path.stem[7:] + ".log"))
    matches = []
    for candidate in candidates:
        # Relative argv paths have no recorded cwd: do not guess their meaning.
        if candidate.is_file():
            target = declared[candidate] if candidate in declared else declared_timing(candidate)
            if target is None:
                matches.append(candidate)
    matches = sorted(set(matches))
    if len(matches) > 1:
        return None, "ambiguous"
    return (matches[0], "filename") if matches else (None, "none")


def native_pauses(path):
    for row in rows(path):
        if row.get("event") == "display_state" and isinstance(row.get("Paused"), bool):
            ns = row.get("StateTimestampNS", 0)
            if isinstance(ns, int) and ns > 0:
                yield ns, row["Paused"]


def companion_pauses(path):
    """Relative times; caller aligns start to the first valid present."""
    origin = None
    last = -1
    for row in rows(path):
        if row.get("event") != "av_sync" or not isinstance(row.get("paused"), bool):
            continue
        elapsed = row.get("elapsed_s")
        if not isinstance(elapsed, (int, float)) or not 0 <= elapsed < float("inf"):
            continue
        ns = round(elapsed * NS)
        if origin is None:
            if row.get("reason") != "start":
                return  # Missing beginning: no reliable initial pause state.
            origin = ns
        elif row.get("reason") == "start" or ns < last:
            yield last - origin, None  # Appended/restarted session: coverage ends.
            return
        last = ns
        yield ns - origin, row["paused"]


class PauseTimeline:
    def __init__(self, changes):
        self.changes = changes
        self.next = next(changes, None)
        self.paused = None

    def split(self, start, end):
        """Consume transitions, returning active/paused/unknown nanoseconds."""
        active = paused = unknown = 0
        cursor = start
        while self.next is not None and self.next[0] <= end:
            ns, state = self.next
            duration = max(0, ns - cursor)
            if self.paused is None:
                unknown += duration
            elif self.paused:
                paused += duration
            else:
                active += duration
            cursor = max(cursor, ns)
            self.paused = state
            self.next = next(self.changes, None)
        duration = end - cursor
        if self.paused is None:
            unknown += duration
        elif self.paused:
            paused += duration
        else:
            active += duration
        return active, paused, unknown

    def close(self):
        self.changes.close()


class Episodes:
    def __init__(self):
        self.single_misses = self.bursts = self.burst_misses = 0
        self.pending = 0
        self.last = None

    def finish_episode(self):
        if self.pending == 1:
            self.single_misses += 1
        elif self.pending > 1:
            self.bursts += 1
            self.burst_misses += self.pending
        self.pending = 0
        self.last = None

    def add(self, ns, count):
        if self.last is not None and ns - self.last > EPISODE_GAP_NS:
            self.finish_episode()
        self.pending += count
        self.last = ns

    def result(self):
        self.finish_episode()
        return dict(single_misses=self.single_misses, bursts=self.bursts,
                    burst_misses=self.burst_misses,
                    misses=self.single_misses + self.burst_misses,
                    episodes=self.single_misses + self.bursts)


class WindowMisses:
    """Count viewing misses within +/-1 s of an observed window change once.

    Events can follow the miss in file order. Retain only the last second of
    unmatched misses, rather than loading a whole per-refresh log.
    """
    def __init__(self):
        self.pending = deque()
        self.last = None
        self.events = self.near = self.dropped = 0

    def change(self, row):
        if row.get("event") not in ("window_focus", "window_fullscreen"):
            return
        change = row.get("Window") or {}
        ns = change.get("monotonic_ns", 0)
        if not isinstance(ns, int) or ns <= 0:
            return
        self.events += 1
        self.dropped = max(self.dropped, change.get("dropped", 0))
        self.last = ns
        remaining = deque()
        for at, count in self.pending:
            if abs(at-ns) <= NS:
                self.near += count
            elif at > ns:
                remaining.append((at, count))
        self.pending = remaining

    def miss(self, ns, count):
        while self.pending and self.pending[0][0] < ns-NS:
            self.pending.popleft()
        if self.last is not None and abs(ns-self.last) <= NS:
            self.near += count
        else:
            self.pending.append((ns, count))


def session_start(path):
    match = STAMP.match(path.name)
    if match:
        try:
            return datetime.strptime(match[1], "%Y%m%d-%H%M%S")
        except ValueError:
            pass
    return None


def run_stats(path):
    companion, matching = match_companion(path)
    native = PauseTimeline(native_pauses(path))
    # One extra streaming pass; no per-present list or pause-history list.
    native_available = native.next is not None
    pause_source = "native" if native_available else "none"
    timeline = native
    estimated = False
    viewing = Episodes()
    window = WindowMisses()
    beam_ns = active_ns = paused_ns = unknown_ns = 0
    paused_misses = active_misses = unknown_misses = 0
    startup = off = tail = shutdown = unattributed = resets = dropped = 0
    last_missed = None
    previous = None
    ever_on = hiding = False
    present_rows = 0
    try:
        for row in rows(path):
            event = row.get("event")
            window.change(row)
            if event == "display_hide_begin":
                hiding = True
                viewing.finish_episode()
            if event != "present":
                continue  # State/plan rows carry Missed=0: miss_watch's rule.
            missed = row.get("Missed")
            if not isinstance(missed, int) or missed < 0:
                continue
            delta = max(0, missed - last_missed) if last_missed is not None else 0
            if last_missed is None:
                # A nonzero first sample has no observed increment/baseline.
                if row.get("Beam"):
                    unattributed += missed
                else:
                    startup += missed
            else:
                resets += missed < last_missed
            last_missed = missed
            dropped = max(dropped, row.get("LogRowsDropped", 0))
            feedback = row.get("feedback") or {}
            ns = feedback.get("TimestampNS", 0)
            beam = bool(row.get("Beam")) and not hiding
            valid = isinstance(ns, int) and ns > 0 and not feedback.get("Discarded")
            if valid:
                present_rows += 1
                if previous is None and not native_available and companion:
                    relative = companion_pauses(companion)
                    first = next(relative, None)
                    if first is not None:
                        def aligned(first=first, relative=relative, anchor=ns):
                            try:
                                yield anchor + first[0], first[1]
                                for offset, state in relative:
                                    yield anchor + offset, state
                            finally:
                                relative.close()
                        timeline = PauseTimeline(aligned())
                        pause_source, estimated = "companion", True
                prev_ns, prev_beam = previous if previous else (ns, False)
                if ns >= prev_ns:
                    a, p, u = timeline.split(prev_ns, ns)
                    if prev_beam and not hiding:
                        beam_ns += ns - prev_ns
                        active_ns += a
                        paused_ns += p
                        unknown_ns += u
                    previous = ns, beam
                else:
                    unattributed += delta
                    continue
            if hiding:
                shutdown += delta
            elif not beam:
                viewing.finish_episode()
                if ever_on:
                    tail += delta
                else:
                    startup += delta
            else:
                ever_on = True
                off += tail
                tail = 0
                if delta:
                    if not valid:
                        unattributed += delta
                    else:
                        viewing.add(ns, delta)
                        window.miss(ns, delta)
                        if timeline.paused is None:
                            unknown_misses += delta
                        elif timeline.paused:
                            paused_misses += delta
                        else:
                            active_misses += delta
    finally:
        timeline.close()
        if timeline is not native:
            native.close()
    result = viewing.result()
    complete = (pause_source != "none" and unknown_ns == 0 and unknown_misses == 0
                and not (native_available and dropped))
    start = session_start(path)
    result.update(path=str(path), start_time=start.isoformat(sep=" ") if start else None,
                  mode="direct" if path.name.startswith("kms-") else
                       "window" if path.name.startswith("timing-") else "unknown",
                  mode_source="filename", beam_on_minutes=beam_ns / (60 * NS),
                  beam_on_minutes_include_pauses=True,
                  active_minutes=active_ns / (60 * NS) if complete else None,
                  paused_minutes=paused_ns / (60 * NS) if complete else None,
                  paused_misses=paused_misses if complete else None,
                  active_misses=active_misses if complete else None,
                  pause_unknown_minutes=unknown_ns / (60 * NS),
                  pause_data=pause_source, pause_data_complete=complete,
                  active_minutes_estimated=estimated,
                  paused_minutes_estimated=estimated, paused_misses_estimated=estimated,
                  active_misses_estimated=estimated,
                  pause_alignment="first av_sync/start to first present" if estimated else
                                  "CLOCK_MONOTONIC" if native_available else None,
                  pause_alignment_uncertainty=("Unknown startup-to-first-present delay; "
                      "rendering/warmup can take seconds. Constant offset, no bound in stored logs."
                      if estimated else None),
                  companion=str(companion) if companion else None,
                  companion_match=matching, startup_misses=startup,
                  beam_off_misses=off, shutdown_misses=shutdown + tail,
                  unattributed_misses=unattributed, counter_resets=resets,
                  log_rows_dropped=dropped, present_rows=present_rows)
    result.update(window_change_events=window.events,
                  window_change_misses=window.near if window.events and not window.dropped and not dropped else None)
    add_rates(result)
    return result


def add_rates(result):
    minutes = result["beam_on_minutes"]
    result["misses_per_min"] = result["misses"] / minutes if minutes else None
    result["episodes_per_min"] = result["episodes"] / minutes if minutes else None
    active = result["active_minutes"]
    result["active_misses_per_min"] = result["active_misses"] / active if active else None
    result["active_misses_per_min_estimated"] = result["active_minutes_estimated"]


def total_stats(sessions):
    result = {key: sum(s[key] for s in sessions) for key in (
        "single_misses", "bursts", "burst_misses", "misses", "episodes", "beam_on_minutes",
        "startup_misses", "beam_off_misses", "shutdown_misses", "unattributed_misses",
        "counter_resets", "log_rows_dropped", "present_rows", "pause_unknown_minutes")}
    result["window_change_events"] = sum(s["window_change_events"] for s in sessions)
    result["window_change_misses"] = (sum(s["window_change_misses"] for s in sessions)
        if sessions and all(s["window_change_misses"] is not None for s in sessions) else None)
    complete = bool(sessions) and all(s["pause_data_complete"] for s in sessions)
    for key in ("active_minutes", "paused_minutes", "paused_misses", "active_misses"):
        result[key] = sum(s[key] for s in sessions) if complete else None
        result[key + "_estimated"] = any(s[key + "_estimated"] for s in sessions)
    result.update(path="TOTAL", start_time=None, mode="all", pause_data="all" if complete else "incomplete",
                  pause_data_complete=complete, beam_on_minutes_include_pauses=True,
                  pause_alignment_uncertainty=("Includes companion estimates with unknown startup offset."
                      if result["active_minutes_estimated"] else None))
    add_rates(result)
    return result


def number(value):
    return "n/a" if value is None else f"{value:.3f}"


def print_table(sessions, total):
    print("start (local)\tmode\tbeam-on minutes, pauses included\tsingle misses\tbursts\tburst misses"
          "\tmisses/min\tepisodes/min\tactive minutes (est. if companion)"
          "\tpaused misses (est. if companion)\tactive misses/min (est. if companion)"
          "\tstartup misses\tbeam-off misses\tshutdown/tail misses\tunattributed misses"
          "\tmisses within +/-1s of focus/fullscreen change\tpause data\tfile")
    for s in [*sessions, total]:
        pause = s["pause_data"]
        if pause == "none":
            pause = "pause data: none"
            if s["companion_match"] == "ambiguous":
                pause += " (ambiguous companion)"
        elif s["active_minutes_estimated"]:
            pause += " (estimated)"
        if not s["pause_data_complete"] and s["pause_data"] not in ("none", "incomplete"):
            pause += " (incomplete)"
        print("\t".join(map(str, [s["start_time"] or "—", s["mode"], number(s["beam_on_minutes"]),
              s["single_misses"], s["bursts"], s["burst_misses"], number(s["misses_per_min"]),
              number(s["episodes_per_min"]), number(s["active_minutes"]),
              s["paused_misses"] if s["paused_misses"] is not None else "n/a",
              number(s["active_misses_per_min"]), s["startup_misses"], s["beam_off_misses"],
              s["shutdown_misses"], s["unattributed_misses"],
              s["window_change_misses"] if s["window_change_misses"] is not None else "n/a", pause, s["path"]])))
    if total["active_minutes_estimated"]:
        print("Companion estimates have an unknown startup alignment offset; warmup can take seconds.")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("paths", nargs="*", type=Path, help="timing files or folders (timing-*.jsonl and kms-*.jsonl)")
    parser.add_argument("--json", action="store_true", help="JSON sessions and weighted total; unavailable figures are null")
    parser.add_argument("--since", type=date.fromisoformat, help="inclusive local session start date (YYYY-MM-DD)")
    parser.add_argument("--until", type=date.fromisoformat, help="inclusive local session start date (YYYY-MM-DD)")
    args = parser.parse_args(argv)
    if args.since and args.until and args.since > args.until:
        parser.error("--since is later than --until")
    paths = args.paths or [Path(os.environ.get("XDG_STATE_HOME", Path.home() / ".local/state")) / "beamplay/logs"]
    files = set()
    for path in paths:
        if path.is_dir():
            for name in ("timing-*.jsonl", "kms-*.jsonl"):
                files.update(path.glob(name))
                files.update(path.glob(name + ".gz"))
        elif path.is_file():
            files.add(path)
        else:
            parser.error(f"no such file or folder: {path}")
    sessions = []
    try:
        for path in sorted({p.resolve() for p in files}):
            start = session_start(path)
            if args.since or args.until:
                if start is None:
                    print(f"Skipping {path}: no session date in filename", file=sys.stderr)
                    continue
                if args.since and start.date() < args.since or args.until and start.date() > args.until:
                    continue
            sessions.append(run_stats(path))
    except OSError as error:
        parser.error(str(error))
    total = total_stats(sessions)
    if args.json:
        print(json.dumps(dict(sessions=sessions, total=total), indent=2, allow_nan=False))
    else:
        print_table(sessions, total)
    return 0


if __name__ == "__main__":
    sys.exit(main())
