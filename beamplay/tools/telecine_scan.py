#!/usr/bin/env python3
"""Sample video cadence without playing it. --json emits one object per input.

Requires ffmpeg, ffprobe and numpy (Arch: python-numpy). Scores are heuristic
sample evidence, not proof of a file's origin or an inverse-telecine recipe.
"""
import argparse
from collections import Counter
from fractions import Fraction
import json
import math
from pathlib import Path
import re
import subprocess
import sys

import numpy as np

FILM = 'progressive_24'
VIDEO = 'true_30_60'
FIELDS = 'interlaced_3_2'
REPEAT = 'progressive_repeat_5'
BLEND = 'progressive_blend_5'
MIXED = 'mixed_variable'
UNKNOWN = 'undetermined'
PATTERNS = (FILM, VIDEO, FIELDS, REPEAT, BLEND, MIXED, UNKNOWN)
EXTENSIONS = {'.mkv', '.mp4', '.m4v', '.avi', '.mov', '.mpg', '.mpeg', '.vob',
              '.ts', '.m2ts', '.mts', '.webm', '.ogm', '.ogv', '.3gp', '.wmv', '.flv'}


def run(args, timeout):
    """Every child has a deadline; subprocess.run kills and reaps on timeout."""
    try:
        result = subprocess.run(args, capture_output=True, timeout=timeout)
    except subprocess.TimeoutExpired as exc:
        raise RuntimeError(f'{args[0]} timed out after {timeout:g}s') from exc
    except OSError as exc:
        raise RuntimeError(f'{args[0]}: {exc}') from exc
    if result.returncode:
        raise RuntimeError(f'{args[0]}: {result.stderr.decode(errors="replace")[-1500:].strip()}')
    return result


def number(value):
    try:
        result = float(Fraction(str(value)))
        return result if math.isfinite(result) else None
    except (ValueError, ZeroDivisionError):
        return None


def probe(source, timeout):
    data = json.loads(run([
        'ffprobe', '-v', 'error', '-probesize', '5000000', '-analyzeduration', '5000000',
        '-select_streams', 'v:0', '-show_streams', '-show_format', '-of', 'json',
        '-i', source], timeout).stdout)
    streams = data.get('streams', [])
    if not streams:
        raise RuntimeError('no video stream')
    stream = streams[0]
    return dict(avg_frame_rate=stream.get('avg_frame_rate'),
                r_frame_rate=stream.get('r_frame_rate'),
                field_order=stream.get('field_order', 'unknown'),
                start_time=number(stream.get('start_time')) or number(data.get('format', {}).get('start_time')) or 0,
                duration=number(stream.get('duration')) or number(data.get('format', {}).get('duration')))


def sample_starts(duration, count, seconds, skip):
    if duration is None or duration <= 0:
        raise RuntimeError('duration is unknown; cannot seek to spread-out samples')
    if duration <= 2 * skip:
        raise RuntimeError('file is shorter than the skipped ends; reduce --skip-ends')
    length = min(seconds, duration - 2 * skip)
    last = duration - skip - length
    if count == 1:
        return [((skip + last) / 2, length)]
    # Do not count overlapping samples as independent evidence in short files.
    count = min(count, max(1, int((duration - 2 * skip) / length)))
    if count == 1:
        return [((skip + last) / 2, length)]
    return [(skip + i * (last - skip) / (count - 1), length) for i in range(count)]


def cycle(scores, eligible, wanted, limit, contrast):
    """Find a fixed mask of low scores in complete five-frame motion cycles.

    Stability is the fraction of eligible cycles matching the modal phase mask;
    coverage is the fraction of eligible cycles passing the score test at all.
    Neither includes still cycles. Phase is relative to this sample, not the file.
    """
    masks = []
    total = 0
    for start in range(0, len(scores) - 4, 5):
        if not eligible[start:start + 5].all():
            continue
        total += 1
        values = scores[start:start + 5]
        order = np.argsort(values)
        low, high = values[order[:wanted]], values[order[wanted:]]
        if max(low) <= limit and float(np.mean(low)) <= contrast * float(np.mean(high)):
            masks.append(tuple(sorted(int(i) for i in order[:wanted])))
    phase, hits = Counter(masks).most_common(1)[0] if masks else ((), 0)
    return dict(phase=list(phase), stability=round(hits / total, 4) if total else 0,
                coverage=round(len(masks) / total, 4) if total else 0,
                eligible_cycles=total)


def idet_evidence(stderr):
    values = {}
    for kind in ('repeated', 'single', 'multiple'):
        values[kind] = re.findall(r'lavfi\.idet\.' + kind + r'\.current_frame=(\w+)', stderr)
    return values


def analyse(raw, idet, frame_info, metadata, args, frame_differences=None):
    pixels = args.width * args.height
    if len(raw) % pixels:
        raise RuntimeError('incomplete raw video frame')
    frames = np.frombuffer(raw, dtype=np.uint8).reshape(-1, pixels).astype(np.float32)
    if len(frames) < 32:
        raise RuntimeError('fewer than 32 decoded frames in sample')
    diff = (np.asarray(frame_differences[1:len(frames)], dtype=float)
            if frame_differences is not None else np.abs(frames[1:] - frames[:-1]).mean(axis=1))
    if len(diff) != len(frames) - 1:
        raise RuntimeError('missing signalstats frame differences')
    neighbours = np.abs(frames[2:] - frames[:-2]).mean(axis=1)
    residual = np.abs(frames[1:-1] - (frames[:-2] + frames[2:]) / 2).mean(axis=1)
    # Two-frame distance admits a duplicate inside a moving sequence; a cut
    # (large whole-picture change) must not supply positive cadence evidence.
    moving = (neighbours >= args.motion_threshold) & (neighbours < 40)
    ratios = residual / np.maximum(neighbours, 0.001)
    repeat_scores = diff[:-1] / np.maximum(np.maximum(diff[:-1], diff[1:]), 0.001)
    repeat = cycle(repeat_scores, moving, 1, 0.12, 0.2)
    blend = cycle(ratios, moving, 2, 0.4, 0.75)
    repeated = idet['repeated'][:len(moving)]
    # idet reports which single field repeats; film repeats both top and bottom
    # once per five frames. Keep all source lines before this detector.
    field_scores = np.array([0. if v in ('top', 'bottom') else 1. for v in repeated])
    fields = cycle(field_scores, moving[:len(repeated)], 2, 0.01, 0.1)
    field_counts = Counter(repeated)
    single = Counter(idet['single'])
    interlaced = (single['tff'] + single['bff']) / max(1, sum(single.values()))
    # Fine horizontal detail can make idet alternate TFF/BFF even on pristine
    # progressive frames (including testsrc2). Coherent field order is needed
    # before treating that result as evidence of interlacing.
    order_consistency = max(single['tff'], single['bff']) / max(1, single['tff'] + single['bff'])
    coherent_interlace = interlaced >= 0.75 and order_consistency >= 0.9
    records = frame_info.get('frames', [])
    repeats = [int(f.get('repeat_pict', 0)) for f in records]
    # Soft telecine carries an alternating extra-field flag on 24 decoded
    # pictures, rather than five decoded pictures. Require both phases.
    soft_stability = (sum(a != b for a, b in zip(repeats, repeats[1:])) / (len(repeats) - 1)
                      if len(repeats) >= 2 else 0)
    soft = len(repeats) >= 20 and set(repeats) == {0, 1} and soft_stability >= 0.9
    times = [number(f.get('best_effort_timestamp_time')) for f in records]
    times = [t for t in times if t is not None]
    intervals = np.diff(times)
    intervals = intervals[intervals > 0]
    variable = (len(intervals) >= 20 and
                float(np.mean(np.abs(intervals / np.median(intervals) - 1) > 0.1)) > 0.15)
    fps = number(metadata['avg_frame_rate']) or number(metadata['r_frame_rate']) or 0
    informative = int(moving.sum()) >= 25 and repeat['eligible_cycles'] >= 5
    result = dict(frames=len(frames), informative=informative,
                  motion_fraction=round(float(moving.mean()), 4),
                  median_difference=round(float(np.median(diff)), 4),
                  repeat_pict=dict(Counter(map(str, repeats))),
                  repeat_pict_alternation=round(soft_stability, 4),
                  decoded_interlaced_flags=dict(Counter(str(f.get('interlaced_frame', 'unknown')) for f in records)),
                  soft_telecine_flags=bool(soft), variable_timestamps=bool(variable),
                  interlace_fraction=round(interlaced, 4), field_order_consistency=round(order_consistency, 4),
                  idet={k: dict(Counter(v)) for k, v in idet.items()},
                  cycles=dict(repeat=repeat, blend=blend, fields=fields))
    label, confidence = UNKNOWN, 0.0
    if informative:
        if soft and 23 <= fps <= 31:
            label, confidence = FIELDS, 0.9
        elif 29 <= fps <= 31 and fields['stability'] >= 0.7 and coherent_interlace and field_counts['top'] and field_counts['bottom']:
            label, confidence = FIELDS, fields['stability']
        elif variable:
            label, confidence = MIXED, 0.6
        elif 29 <= fps <= 31 and repeat['stability'] >= 0.7:
            label, confidence = REPEAT, repeat['stability']
        elif 29 <= fps <= 31 and blend['stability'] >= 0.7 and not coherent_interlace:
            label, confidence = BLEND, blend['stability']
        elif 29 <= fps <= 31 and max(repeat['coverage'], blend['coverage'], fields['coverage'] if coherent_interlace else 0) >= 0.3:
            label, confidence = MIXED, 0.5
        elif not coherent_interlace:
            if 23 <= fps <= 24.5:
                label, confidence = FILM, 0.85
            elif 29 <= fps <= 31 or 59 <= fps <= 61:
                label, confidence = VIDEO, 0.65
    result.update(classification=label, confidence=round(confidence, 4))
    return result


def scan_window(source, start, seconds, metadata, args):
    # -ss before -i seeks remotely; -t limits decoding, -fps_mode preserves
    # duplicates and VFR. Horizontal-only scaling preserves combing for idet.
    filters = (f'scale={args.width}:ih,idet,'
               f'scale={args.width}:{args.height}:flags=area,signalstats,'
               'metadata=mode=print,format=gray')
    decoded = run(['ffmpeg', '-hide_banner', '-nostdin', '-nostats', '-v', 'info',
                   '-threads', '1', '-filter_threads', '1', '-ss', str(start), '-i', source,
                   '-t', str(seconds), '-map', '0:v:0', '-an', '-sn', '-dn',
                   '-vf', filters, '-fps_mode', 'passthrough', '-threads', '1',
                   '-f', 'rawvideo', 'pipe:1'], args.timeout)
    # ffprobe seeks to a preceding keyframe. Filter timestamps explicitly so
    # GOP preroll does not masquerade as evidence from the requested window.
    absolute_start = start + metadata.get('start_time', 0)
    info = json.loads(run(['ffprobe', '-v', 'error', '-threads', '1',
                          '-select_streams', 'v:0', '-read_intervals', f'{absolute_start}%{absolute_start + seconds}',
                          '-show_frames', '-show_entries',
                          'frame=best_effort_timestamp_time,repeat_pict,interlaced_frame,top_field_first',
                          '-of', 'json', '-i', source], args.timeout).stdout)
    info['frames'] = [f for f in info.get('frames', [])
                      if absolute_start <= (number(f.get('best_effort_timestamp_time')) or 0) < absolute_start + seconds]
    stderr = decoded.stderr.decode(errors='replace')
    differences = [float(v) for v in re.findall(r'lavfi\.signalstats\.YDIF=([\d.eE+-]+)', stderr)]
    result = analyse(decoded.stdout, idet_evidence(stderr), info, metadata, args, differences)
    result.update(start=start, seconds=seconds)
    return result


def aggregate(windows):
    valid = [w for w in windows if w['informative']]
    counts = Counter(w['classification'] for w in valid)
    fractions = {p: round(counts[p] / len(valid), 4) if valid else 0 for p in PATTERNS}
    if not valid:
        return UNKNOWN, 0.0, fractions
    label = counts.most_common(1)[0][0]
    if len(counts) > 1:
        label = MIXED
    confidence = sum(w['confidence'] for w in valid) / len(valid)
    # Missing/failed windows reduce confidence and remain visible in output.
    confidence *= len(valid) / len(windows)
    return label, round(confidence, 4), fractions


def scan(source, args):
    result = dict(file=source, classification=UNKNOWN, confidence=0.0)
    try:
        metadata = probe(source, args.timeout)
        result['container'] = metadata
        windows = []
        for start, seconds in sample_starts(metadata['duration'], args.windows, args.seconds, args.skip_ends):
            try:
                windows.append(scan_window(source, start, seconds, metadata, args))
            except (RuntimeError, ValueError) as exc:
                windows.append(dict(start=start, seconds=seconds, informative=False, error=str(exc)))
        label, confidence, fractions = aggregate(windows)
        result.update(classification=label, confidence=confidence,
                      pattern_fractions=fractions, informative_windows=sum(w['informative'] for w in windows),
                      excluded_windows=sum(not w['informative'] for w in windows), windows=windows)
        if any('error' in w for w in windows):
            result['error'] = 'one or more windows failed; see windows'
    except (RuntimeError, ValueError) as exc:
        result['error'] = str(exc)
    return result


def inputs(values):
    for value in values:
        if re.match(r'^[a-zA-Z][a-zA-Z0-9+.-]*:', value):
            yield value  # URL/protocol string is never normalised or opened here.
        elif Path(value).is_dir():
            videos = sorted(p for p in Path(value).rglob('*') if p.is_file() and p.suffix.lower() in EXTENSIONS)
            if videos:
                yield from map(str, videos)
            else:
                yield value  # report an error instead of silently emitting nothing
        else:
            yield value


def parser():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('inputs', nargs='+', help='files, local folders (recursive), or ffmpeg URLs')
    p.add_argument('--json', action='store_true', help='JSON lines, one object per file')
    p.add_argument('--windows', type=int, default=3, help='maximum sample windows (default: 3)')
    p.add_argument('--seconds', type=float, default=20, help='seconds per window (default: 20)')
    p.add_argument('--skip-ends', type=float, default=60, help='seconds excluded at each end (default: 60)')
    p.add_argument('--timeout', type=float, default=90, help='deadline per subprocess in seconds (default: 90)')
    p.add_argument('--width', type=int, default=160, help='analysis width (default: 160)')
    p.add_argument('--height', type=int, default=96, help='frame comparison height (default: 96)')
    p.add_argument('--motion-threshold', type=float, default=0.35, help='minimum mean luma change, 0..255 (default: 0.35)')
    return p


def table_evidence(windows):
    parts = []
    for i, w in enumerate(windows, 1):
        if 'error' in w:
            parts.append(f'w{i}:error={w["error"]}')
        elif not w['informative']:
            parts.append(f'w{i}:still/insufficient motion')
        else:
            single, repeated = w['idet']['single'], w['idet']['repeated']
            votes = '/'.join(str(single.get(k, 0)) for k in ('tff', 'bff', 'progressive', 'undetermined'))
            fields = '/'.join(str(repeated.get(k, 0)) for k in ('top', 'bottom', 'neither'))
            phases = ','.join(f'{k}:{v["phase"]}@{v["stability"]:.2f}' for k, v in w['cycles'].items())
            parts.append(f'w{i}:rpic={w["repeat_pict"]},idet(T/B/P/U)={votes},'
                         f'fields(T/B/N)={fields},{phases}')
    return '; '.join(parts)


def main(argv=None):
    p = parser()
    args = p.parse_args(argv)
    if (args.windows < 1 or args.width < 16 or args.height < 16 or
            any(not math.isfinite(v) or v <= 0 for v in (args.seconds, args.timeout, args.motion_threshold)) or
            not math.isfinite(args.skip_ends) or args.skip_ends < 0):
        p.error('positive sampling values and dimensions >=16 are required; --skip-ends may be zero')
    if not args.json:
        print('FILE\tRATE\tFIELD_ORDER\tCLASSIFICATION\tCONFIDENCE\tPATTERN FRACTIONS (others=0)\tEVIDENCE / PHASE@STABILITY')
    failed = False
    for source in inputs(args.inputs):
        result = scan(source, args)
        failed |= 'error' in result
        if args.json:
            print(json.dumps(result, allow_nan=False), flush=True)
        else:
            container = result.get('container', {})
            fractions = ','.join(f'{k}={v:g}' for k, v in result.get('pattern_fractions', {}).items() if v)
            evidence = table_evidence(result.get('windows', []))
            print('\t'.join([source, str(container.get('avg_frame_rate', '?')),
                             container.get('field_order', '?'), result['classification'],
                             str(result['confidence']), fractions or 'none',
                             evidence or result.get('error', '')]), flush=True)
    return int(failed)


if __name__ == '__main__':
    sys.exit(main())
