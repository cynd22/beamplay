#!/usr/bin/env python3
"""Fit A/V drift from normal player stderr logs (stdlib; python3 -I).

Slopes use monotonic wall elapsed seconds, with a separate intercept for each
uninterrupted segment. Positive drift means video moves ahead of estimated
audible audio. This measures the player's queue-based estimate, not acoustic
lip sync. Invalid/boundary records never contribute measurements: that
includes a valid boundary (reason other than "sample"), which is taken at
the anchor, before the estimate's startup step (up to ~0.3 s within 30 s,
reviews/2026-11-12-av-drift.md), and would read as drift.

Rows from players with drift correction also carry ratio,
rate_correction_ppm and drift_error_s; segments print the correction range.
"""

import argparse
from dataclasses import dataclass, field
import json
import math
from pathlib import Path
import sys


@dataclass
class Session:
    segments: list = field(default_factory=list)


def read_sessions(lines):
    """Return sessions and malformed-record count; ignore unrelated stderr."""
    sessions = []
    session = Session()
    segment = []
    key = None
    last_elapsed = None
    malformed = 0

    def cut():
        nonlocal segment, key
        if segment:
            session.segments.append(segment)
        segment, key = [], None

    def end_session():
        nonlocal session, last_elapsed
        cut()
        if session.segments:
            sessions.append(session)
        session = Session()
        last_elapsed = None

    for line in lines:
        if line.startswith("event=display_start "):
            end_session()
            continue
        if not line.lstrip().startswith("{"):
            continue
        try:
            row = json.loads(line)
        except (ValueError, TypeError):
            if '"av_sync"' in line:
                malformed += 1
                cut()  # a damaged boundary must not bridge two segments
            continue
        if not isinstance(row, dict) or row.get("event") != "av_sync":
            continue
        try:
            elapsed = float(row["elapsed_s"])
            if not math.isfinite(elapsed) or elapsed < 0:
                raise ValueError("invalid elapsed time")
            if last_elapsed is not None and elapsed < last_elapsed:
                end_session()  # also handles concatenated logs without headers
            last_elapsed = elapsed
            if (row["valid"] is not True or row["paused"] is not False
                    or row.get("reason", "sample") != "sample"):
                cut()
                continue
            media, offset = float(row["media_s"]), float(row["offset_s"])
            device_offset = float(row["device_offset_s"])
            if not all(map(math.isfinite, (media, offset, device_offset))):
                raise ValueError("non-finite measurement")
            if (not isinstance(row["device"], str) or type(row["beam"]) is not bool
                    or type(row["segment"]) is not int or type(row["generation"]) is not int):
                raise ValueError("invalid sample metadata")
            # Explicit segment IDs cover pause, seek/load, track/device/offset
            # changes and loss of a usable audio clock, even between samples.
            new_key = (row["segment"], row["generation"], row["device"], device_offset)
            if new_key != key:
                cut()
                key = new_key
            if segment and elapsed <= segment[-1]["elapsed_s"]:
                continue  # duplicate sample
            segment.append(dict(row, elapsed_s=elapsed, media_s=media, offset_s=offset))
        except (KeyError, ValueError, TypeError):
            malformed += 1
            cut()
    end_session()
    return sessions, malformed


def moments(segment):
    """Centered least-squares sums (offset in ms, wall elapsed time in s)."""
    x_mean = math.fsum(r["elapsed_s"] for r in segment) / len(segment)
    y_mean = math.fsum(r["offset_s"] * 1000 for r in segment) / len(segment)
    xx = math.fsum((r["elapsed_s"] - x_mean) ** 2 for r in segment)
    xy = math.fsum((r["elapsed_s"] - x_mean) * (r["offset_s"] * 1000 - y_mean)
                   for r in segment)
    return xx, xy


def slope(segments):
    """Common slope, allowing a separate offset intercept per segment."""
    sums = [moments(s) for s in segments if len(s) >= 2]
    xx = math.fsum(x for x, _ in sums)
    return math.fsum(y for _, y in sums) / xx * 3600 if xx else None


def format_slope(value):
    return "n/a" if value is None else f"{value:+.3f}"


def report(label, sessions, out):
    for number, session in enumerate(sessions, 1):
        segments = session.segments
        samples = sum(len(s) for s in segments)
        span = sum(s[-1]["elapsed_s"] - s[0]["elapsed_s"] for s in segments)
        print(f"{label}: session {number}: samples={samples} segments={len(segments)} "
              f"fit_span_s={span:.1f} drift_ms_per_hour={format_slope(slope(segments))}", file=out)
        for i, segment in enumerate(segments, 1):
            first, last = segment[0], segment[-1]
            beam = {r["beam"] for r in segment}
            beam_text = "mixed" if len(beam) > 1 else ("on" if True in beam else "off")
            ppm = [r["rate_correction_ppm"] for r in segment
                   if isinstance(r.get("rate_correction_ppm"), (int, float))]
            ppm_text = f" correction_ppm={ppm[0]:+.1f}..{ppm[-1]:+.1f}" if ppm else ""
            print(f"  segment {i}: samples={len(segment)} "
                  f"wall_s={first['elapsed_s']:.3f}..{last['elapsed_s']:.3f} "
                  f"media_s={first['media_s']:.3f}..{last['media_s']:.3f} "
                  f"device={json.dumps(first['device'], ensure_ascii=False)} beam={beam_text} "
                  f"drift_ms_per_hour={format_slope(slope([segment]))}{ppm_text}", file=out)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("logs", nargs="*", default=["-"], help="player logs (default: stdin; '-' for stdin)")
    args = parser.parse_args(argv)
    total = 0
    for name in args.logs:
        try:
            if name == "-":
                sessions, malformed = read_sessions(sys.stdin)
            else:
                with Path(name).open(encoding="utf-8", errors="replace") as stream:
                    sessions, malformed = read_sessions(stream)
        except OSError as exc:
            parser.exit(2, f"{name}: {exc}\n")
        if malformed:
            print(f"{name}: warning: skipped {malformed} malformed A/V records; cut segments", file=sys.stderr)
        report(name, sessions, sys.stdout)
        total += len(sessions)
    if not total:
        print("No usable av_sync samples (older logs do not contain A/V measurements).", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
