#!/usr/bin/env python3
"""Find short viewing-test passages without opening a window.

Python standard library + ffmpeg/ffprobe. All scores are heuristics, not a
judgement of picture quality. URLs (including sftp://) go unchanged to FFmpeg.
"""
import argparse
import copy
from collections import Counter, deque
import hashlib
import json
import math
from pathlib import Path
import re
import shlex
import statistics
import subprocess
import sys
import tempfile
import threading
import time
from urllib.parse import unquote, urlsplit

WIDTH, HEIGHT, FPS = 96, 54, 3  # Small RGB frames; three samples/s retain slow pans.
WINDOW = 4.0  # Require four continuous seconds rather than an isolated moving frame.
DARK_MEAN, DARK_P95 = 0.24, 0.50  # Dim body; permit isolated lamps above the 95th percentile.
BRIGHT_MEAN = 0.33  # Separate the brighter trailing-copy test from the dark tests.
EDGE = 0.025  # A neighbour difference of about six code values survives mild noise.
MIN_EDGES, BRIGHT_DETAIL = 0.003, 0.10  # Some edges for dark pans; much more for bright motion.
SMOOTH_RANGE, MIN_SMOOTH = 0.035, 0.55  # Most 4x4 tiles should span fewer than nine codes for stills.
SATURATION, SAT_FRACTION = 0.55, 0.30  # Strong HSV saturation over a substantial part of the picture.
COLOUR_FRACTION = 0.08  # Reward orange/red and mid-blue when each covers at least 8%.
SAT_MIN_VALUE = 0.20  # Ignore nominally saturated pixels too close to black.
ORANGE_R, ORANGE_RG, ORANGE_BR = 90, 1.2, 0.45  # Broad orange/red sector, excluding yellow and magenta.
BLUE_B, BLUE_BR, BLUE_BG = 77, 1.25, 1.05  # A visible mid-blue region rather than cyan or purple.
BAR_BLACK, BAR_FLAT = 8, 3  # Only symmetric, flat, near-black edge strips are treated as bars.
BAR_MIN, BAR_ASYMMETRY = 2, 2  # Require strips at both ends and allow two rows/columns of rounding.
BLACK, CARD_BLACK = 0.02, 0.72  # Reject sparse lettering against a mostly black field.
CARD_ROWS, CARD_SMOOTH = 0.45, 0.90  # Isolated lettering on an otherwise flat card is unhelpful.
MIN_RANGE = 0.02  # A uniform field has too little picture information to recommend.
HIGHLIGHT_GAIN, HIGHLIGHT_DELTA = 1.4, 8 / 255  # Brighter pixels must stand out from the mean and quantization noise.
HIGHLIGHT_MIN, HIGHLIGHT_MAX = 0.005, 0.30  # A few bright features, rather than none or most of the image.
SEARCH = 3  # +/-3 half-resolution pixels per sample covers up to ~19% width/s.
PATCH_RANGE, MATCH_GAIN, MATCH_ERROR = 3, 0.20, 6  # Reject flat patches and weak/inaccurate matches (0..255).
MOTION_COVERAGE = 0.55  # A foreground object alone must not look like a camera pan.
MIN_SPEED, MAX_SPEED = 0.25, 8.0  # Half-resolution pixels/s: slow enough to follow, above quantization noise.
DIRECTION, MAX_SPEED_CV = 0.90, 0.85  # Reject reversals and irregular motion within a passage.
MOVING_FRACTION = 0.45  # Allow zero-pixel steps in a slow, integer-quantized pan.
HOLD_DIFF = 0.001  # Near-identical sampled drawings; do not count noise as motion.
STILL_DIFF, STILL_SPEED = 0.004, 0.25  # Nearly static means <=one code of change and almost no motion.
CUT_DIFF, CUT_RESIDUAL = 0.18, 0.05  # Large raw changes or unmatched changes break a passage.
LINE_MIN, LINE_MAX, LINE_GAP = 1.0, 6.0, 1.0  # Prefer readable lines after at least a second of silence.
SEEK_BACK = 10.0  # Give the listener ten seconds of playback before the subtitle line.
KINDS = ('dark-pan', 'dark-still', 'saturated-pan', 'dialogue', 'bright-motion')
TEXT_SUBTITLES = {'subrip', 'srt', 'ass', 'ssa', 'webvtt', 'mov_text', 'text', 'sami',
                  'microdvd', 'mpl2', 'realtext', 'subviewer', 'subviewer1', 'vplayer', 'jacosub'}


def run(command, timeout):
    try:
        result = subprocess.run(command, capture_output=True, timeout=timeout)
    except subprocess.TimeoutExpired as exc:
        raise RuntimeError(f'{command[0]} timed out after {timeout:g}s') from exc
    except OSError as exc:
        raise RuntimeError(f'{command[0]}: {exc}') from exc
    if result.returncode:
        raise RuntimeError(f'{command[0]}: {result.stderr.decode(errors="replace")[-1500:].strip()}')
    return result.stdout


def number(value, default=0.0):
    try:
        result = float(value)
        return result if math.isfinite(result) else default
    except (ValueError, TypeError):
        return default


def probe(source, timeout):
    data = json.loads(run(['ffprobe', '-v', 'error', '-probesize', '5000000',
                          '-analyzeduration', '5000000', '-show_streams', '-show_format',
                          '-of', 'json', '-i', source], timeout))
    videos = [s for s in data.get('streams', []) if s.get('codec_type') == 'video'
              and not s.get('disposition', {}).get('attached_pic')]
    if not videos:
        raise RuntimeError('no video stream')
    fmt = data.get('format', {})
    return dict(video=videos[0], subtitles=[s for s in data['streams'] if s.get('codec_type') == 'subtitle'],
                duration=number(fmt.get('duration')), start_time=number(fmt.get('start_time')))


def frames(source, video_index, timeout, limit, start=0, threads=2):
    """Stream bounded-size frames; timer also covers a stalled pipe/remote input."""
    command = ['ffmpeg', '-v', 'error', '-nostdin', '-threads', str(threads)]
    if start:
        command += ['-ss', str(start)]
    command += ['-i', source]
    if limit:
        command += ['-t', str(limit)]
    command += ['-map', f'0:{video_index}', '-an', '-sn', '-dn', '-filter_threads', '1',
                '-vf', f'setpts=PTS-STARTPTS,fps={FPS}:start_time=0,'
                       f'scale={WIDTH}:{HEIGHT}:flags=area:out_range=full,format=rgb24',
                '-threads', '1', '-f', 'rawvideo', 'pipe:1']
    with tempfile.TemporaryFile() as errors:
        try:
            child = subprocess.Popen(command, stdout=subprocess.PIPE, stderr=errors)
        except OSError as exc:
            raise RuntimeError(f'ffmpeg: {exc}') from exc
        expired = threading.Event()

        def expire():
            expired.set()
            child.kill()

        timer = threading.Timer(timeout, expire)
        timer.daemon = True
        timer.start()
        try:
            size = WIDTH * HEIGHT * 3
            while True:
                raw = child.stdout.read(size)
                if not raw:
                    break
                if len(raw) != size:
                    raise RuntimeError('incomplete raw video frame')
                yield raw
            code = child.wait()
            if expired.is_set():
                raise RuntimeError(f'ffmpeg timed out after {timeout:g}s')
            if code:
                errors.seek(0, 2)
                errors.seek(max(0, errors.tell() - 1500))
                raise RuntimeError(f'ffmpeg: {errors.read().decode(errors="replace").strip()}')
        finally:
            timer.cancel()
            if child.poll() is None:
                child.kill()
            child.wait()
            child.stdout.close()


def picture(raw):
    # Code-weighted luma, NOT linear light or nits. HDR gets an explicit warning.
    gray = [round(0.2126 * r + 0.7152 * g + 0.0722 * b)
            for r, g, b in zip(raw[::3], raw[1::3], raw[2::3])]

    def bar(values):
        return max(values) <= BAR_BLACK and max(values) - min(values) <= BAR_FLAT

    def margins(lines):
        a = b = 0
        while a < len(lines) // 4 and bar(lines[a]):
            a += 1
        while b < len(lines) // 4 and bar(lines[-1 - b]):
            b += 1
        return (a, len(lines) - b) if min(a, b) >= BAR_MIN and abs(a - b) <= BAR_ASYMMETRY else (0, len(lines))

    top, bottom = margins([gray[y * WIDTH:(y + 1) * WIDTH] for y in range(HEIGHT)])
    left, right = margins([gray[x::WIDTH] for x in range(WIDTH)])
    pixels = [y * WIDTH + x for y in range(top, bottom) for x in range(left, right)]
    values = [gray[i] / 255 for i in pixels]
    mean = statistics.fmean(values)
    edges = rows = 0
    for y in range(top, bottom - 1):
        row_edges = 0
        for x in range(left, right - 1):
            i = y * WIDTH + x
            row_edges += max(abs(gray[i] - gray[i + 1]), abs(gray[i] - gray[i + WIDTH])) > EDGE * 255
        edges += row_edges
        rows += row_edges > 0
    detail = edges / max(1, (bottom - top - 1) * (right - left - 1))
    smooth = tiles = 0
    for y in range(top, bottom - 3, 4):
        for x in range(left, right - 3, 4):
            tile = [gray[(y + j) * WIDTH + x + k] for j in range(4) for k in range(4)]
            smooth += max(tile) - min(tile) <= SMOOTH_RANGE * 255
            tiles += 1
    saturated = orange = blue = 0
    for i in pixels:
        r, g, b = raw[3 * i:3 * i + 3]
        hi, lo = max(r, g, b), min(r, g, b)
        sat = hi >= SAT_MIN_VALUE * 255 and hi - lo >= SATURATION * hi
        saturated += sat
        orange += sat and r >= ORANGE_R and r > ORANGE_RG * g and b < ORANGE_BR * r
        blue += sat and b >= BLUE_B and b > BLUE_BR * r and b > BLUE_BG * g
    black = sum(v < BLACK for v in values) / len(values)
    smooth /= max(1, tiles)
    spread = max(values) - min(values)
    card = (black >= CARD_BLACK or spread < MIN_RANGE or
            (detail > MIN_EDGES and rows / (bottom - top) < CARD_ROWS and smooth > CARD_SMOOTH))
    # Motion uses half-size pixels in the active picture, not its letterbox.
    # Average rather than subsample: subpixel pans through fine detail otherwise
    # alias into unrelated patterns, particularly after timestamp rounding.
    small = [round(statistics.fmean(gray[j * WIDTH + k]
                                   for j in range(y, min(y + 2, bottom))
                                   for k in range(x, min(x + 2, right))))
             for y in range(top, bottom, 2) for x in range(left, right, 2)]
    return dict(mean=mean, p95=sorted(values)[int(.95 * (len(values) - 1))], peak=max(values), edges=detail, smooth=smooth,
                saturated=saturated / len(values), orange=orange / len(values), blue=blue / len(values),
                bright_fraction=sum(v > max(mean * HIGHLIGHT_GAIN, mean + HIGHLIGHT_DELTA) for v in values) / len(values),
                card=card, bounds=(left, top, right, bottom), gray=small,
                width=(right - left + 1) // 2, height=(bottom - top + 1) // 2)


SHIFTS = sorted(((x, y) for y in range(-SEARCH, SEARCH + 1) for x in range(-SEARCH, SEARCH + 1)),
                key=lambda xy: xy[0] ** 2 + xy[1] ** 2)


def motion(before, after):
    if before['bounds'] != after['bounds']:
        return dict(dx=0, dy=0, coverage=0, difference=1, residual=1, cut=True)
    a, b = before['gray'], after['gray']
    w, h = after['width'], after['height']
    difference = statistics.fmean(abs(x - y) for x, y in zip(a, b)) / 255
    vectors, errors = [], []
    for fy in (0, 0.5, 1):
        for fx in (0, 0.5, 1):
            # Broad patches catch edges in otherwise flat animation backgrounds.
            x, y = round(9 + fx * (w - 19)), round(5 + fy * (h - 11))
            indices = [(y + j) * w + x + k for j in range(-2, 3) for k in range(-6, 7, 2)]
            old = [a[i] for i in indices]
            if max(old) - min(old) < PATCH_RANGE:
                continue
            baseline = statistics.fmean(abs(v - b[i]) for v, i in zip(old, indices))
            best, vector = baseline, (0, 0)
            for dx, dy in SHIFTS[1:]:
                error = sum(abs(v - b[i + dy * w + dx]) for v, i in zip(old, indices)) / len(indices)
                if error < best:
                    best, vector = error, (dx, dy)
            errors.append(best / 255)
            if baseline > 0 and best <= MATCH_ERROR and best <= baseline * (1 - MATCH_GAIN):
                vectors.append(vector)
    dx, dy = Counter(vectors).most_common(1)[0][0] if vectors else (0, 0)
    # Count exact block agreement: a small local object cannot supply nine votes.
    coverage = vectors.count((dx, dy)) / 9 if (dx, dy) != (0, 0) else 0
    residual = statistics.fmean(errors) if errors else difference
    cut = difference > CUT_DIFF or (difference > EDGE and residual > CUT_RESIDUAL)
    if coverage < MOTION_COVERAGE:
        dx = dy = 0
    return dict(dx=dx, dy=dy, coverage=coverage, difference=difference, residual=residual, cut=cut)


def measurements(pictures, movements):
    values = {key: statistics.fmean(p[key] for p in pictures)
              for key in ('mean', 'edges', 'smooth', 'saturated', 'orange', 'blue', 'bright_fraction')}
    values['peak'] = max(p['peak'] for p in pictures)
    values['p95'] = max(p['p95'] for p in pictures)
    active = [m for m in movements if m['dx'] or m['dy']]
    speeds = [math.hypot(m['dx'], m['dy']) / m.get('elapsed', 1 / FPS) for m in active]
    distance = sum(math.hypot(m['dx'], m['dy']) for m in active)
    duration = len(movements) / FPS
    speed = distance / duration
    direction = math.hypot(sum(m['dx'] for m in active), sum(m['dy'] for m in active)) / max(distance, 1e-9)
    cv = statistics.pstdev(speeds) / max(statistics.fmean(speeds), 1e-9) if speeds else 0
    moving = min(1, sum(m.get('elapsed', 1 / FPS) for m in active) / duration)
    values.update(speed_pixels_s=speed, direction=direction, speed_cv=cv,
                  motion_fraction=moving, coverage=statistics.fmean(m['coverage'] for m in active) if active else 0,
                  held_fraction=sum(m.get('held', False) for m in movements) / len(movements),
                  difference=max(m['difference'] for m in movements),
                  residual=statistics.fmean(m['residual'] for m in movements))
    return values


def passage(pictures, movements):
    if any(p['card'] for p in pictures) or any(m['cut'] for m in movements):
        return {}
    values = measurements(pictures, movements)
    speed, direction, cv, moving = (values[k] for k in ('speed_pixels_s', 'direction', 'speed_cv', 'motion_fraction'))
    dark = values['mean'] <= DARK_MEAN and values['p95'] <= DARK_P95
    pan = (MIN_SPEED <= speed <= MAX_SPEED and direction >= DIRECTION and cv <= MAX_SPEED_CV
           and moving >= MOVING_FRACTION and values['edges'] >= MIN_EDGES)
    scores = {}
    if dark and pan and HIGHLIGHT_MIN <= values['bright_fraction'] <= HIGHLIGHT_MAX:
        scores['dark-pan'] = (1 - values['mean']) * direction * moving
    if dark and speed <= STILL_SPEED and values['difference'] <= STILL_DIFF and values['smooth'] >= MIN_SMOOTH:
        scores['dark-still'] = (1 - values['mean']) * values['smooth']
    if pan and values['saturated'] >= SAT_FRACTION:
        both = min(1, values['orange'] / COLOUR_FRACTION) * min(1, values['blue'] / COLOUR_FRACTION)
        scores['saturated-pan'] = values['saturated'] * direction * (1 + both)
    if pan and values['mean'] >= BRIGHT_MEAN and values['edges'] >= BRIGHT_DETAIL:
        scores['bright-motion'] = values['mean'] * values['edges'] * direction
    return {kind: dict(score=round(score, 5), metrics={k: round(v, 5) for k, v in values.items()})
            for kind, score in scores.items()}


def coarse_regions(source, metadata, args):
    """Keyframes shortlist regions; only the second pass can qualify motion.

    Raw bytes go to a temporary file, not memory. showinfo supplies the actual
    keyframe times: fps duplication would invent stills and lose cut positions.
    """
    command = ['ffmpeg', '-v', 'info', '-nostdin', '-threads', str(args.decode_threads),
               '-skip_frame', 'nokey']
    if args.start_seconds:
        command += ['-ss', str(args.start_seconds)]
    command += ['-i', source]
    if args.limit_seconds:
        command += ['-t', str(args.limit_seconds)]
    command += ['-map', f'0:{metadata["video"]["index"]}', '-an', '-sn', '-dn', '-filter_threads', '1',
                '-vf', f'scale={WIDTH}:{HEIGHT}:flags=area:out_range=full,format=rgb24,showinfo',
                '-fps_mode', 'passthrough', '-threads', '1', '-f', 'rawvideo', 'pipe:1']
    with tempfile.TemporaryFile() as raw, tempfile.TemporaryFile() as errors:
        try:
            result = subprocess.run(command, stdout=raw, stderr=errors, timeout=args.timeout)
        except subprocess.TimeoutExpired as exc:
            raise RuntimeError(f'ffmpeg coarse pass timed out after {args.timeout:g}s') from exc
        errors.seek(0)
        log = errors.read().decode(errors='replace')
        if result.returncode:
            raise RuntimeError('ffmpeg coarse pass: ' + log[-1500:])
        times = [float(t) + args.start_seconds for t in re.findall(r'\bn:\s*\d+.*?\bpts_time:([\d.eE+-]+)', log)]
        raw.seek(0)
        seeds = []
        for t in times:
            frame = raw.read(WIDTH * HEIGHT * 3)
            if len(frame) != WIDTH * HEIGHT * 3:
                raise RuntimeError('coarse frame/timestamp count mismatch')
            p = picture(frame)
            if p['card']:
                continue
            # Relaxed spatial gates: no temporal evidence is claimed here.
            scores = {}
            if p['mean'] <= DARK_MEAN * 1.25:
                scores['dark-pan'] = (1 - p['mean']) * min(1, p['edges'] / .05)
                scores['dark-still'] = (1 - p['mean']) * p['smooth']
            if p['saturated'] >= SAT_FRACTION * .75:
                scores['saturated-pan'] = p['saturated'] * (1 + min(1, p['orange'] / COLOUR_FRACTION) * min(1, p['blue'] / COLOUR_FRACTION))
            if p['mean'] >= BRIGHT_MEAN * .8 and p['edges'] >= BRIGHT_DETAIL * .75:
                scores['bright-motion'] = p['mean'] * p['edges']
            seeds.extend(dict(kind=kind, file=source, start=max(args.start_seconds, t - 10),
                              duration=20, score=score) for kind, score in scores.items() if kind in args.kinds)
        if raw.read(1):
            raise RuntimeError('coarse frame/timestamp count mismatch')
    # Several distinct, temporally spread seeds per requested kind. Do not merge
    # coarse seeds into shots: neighbouring keyframes can be different shots.
    selected = []
    for kind in args.kinds:
        remaining = sorted((s for s in seeds if s['kind'] == kind), key=lambda s: -s['score'])
        chosen = []
        while remaining and len(chosen) < max(24, args.top * 8):
            near = [s for s in remaining if s['score'] >= remaining[0]['score'] * .85]
            candidate = max(near, key=lambda s: min((abs(s['start'] - c['start']) for c in chosen), default=float('inf')))
            chosen.append(candidate)
            remaining = [s for s in remaining if abs(s['start'] - candidate['start']) >= 20]
        selected.extend(chosen)
    end = min(metadata['duration'], args.start_seconds + args.limit_seconds) if args.limit_seconds else metadata['duration']
    return verification_regions(selected, args.start_seconds, end), len(times)


def verification_regions(selected, start, end):
    # Spatial ranks alone can discard genuine pans whose keyframes look very
    # different. Always verify 20s every two minutes as a coverage floor.
    intervals = [(seed['start'], min(end, seed['start'] + seed['duration'])) for seed in selected]
    for i in range(math.ceil(max(0, end - start) / 120)):
        t = start + i * 120
        intervals.append((t, min(end, t + 20)))
    regions = []
    for begin, stop in sorted(intervals):
        if stop - begin < WINDOW:
            continue
        if regions and begin <= regions[-1][1]:
            regions[-1] = (regions[-1][0], max(stop, regions[-1][1]))
        else:
            regions.append((begin, stop))
    return regions


def visual_candidates(source, metadata, args):
    available = max(0, metadata['duration'] - args.start_seconds)
    span = min(args.limit_seconds, available) if args.limit_seconds and available else args.limit_seconds or available
    if args.exhaustive or span <= 120:
        args.scan_note = 'exhaustive sampled decode'
        return scan_region(source, metadata, args)
    regions, keyframes = coarse_regions(source, metadata, args)
    candidates, decoded = [], 0
    for region, (start, end) in enumerate(regions):
        local = copy.copy(args)
        local.start_seconds, local.limit_seconds = start, end - start
        found, seconds = scan_region(source, metadata, local)
        for candidate in found:
            candidate['shot'] = f'{region}:{candidate["shot"]}'
        candidates.extend(found)
        decoded += seconds
    args.scan_note = (f'keyframe shortlist: {keyframes} keyframes; {len(regions)} regions; '
                      f'{decoded:.1f}s fully decoded of {span:.1f}s; '
                      'can miss shots between keyframes or outside the shortlist; --exhaustive scans all frames')
    return candidates, span


def scan_region(source, metadata, args):
    pictures, movements, candidates = deque(maxlen=round(WINDOW * FPS) + 1), deque(maxlen=round(WINDOW * FPS)), []
    count = shot = 0
    origin = (args.start_seconds if args.start_seconds else
              number(metadata['video'].get('start_time'), metadata['start_time']) - metadata['start_time'])
    anchor = None
    anchor_count = 0
    stats = args.window_stats.open('a', encoding='utf-8') if args.window_stats else None
    try:
        for raw in frames(source, metadata['video']['index'], args.timeout, args.limit_seconds,
                          args.start_seconds, args.decode_threads):
            current = picture(raw)
            if pictures:
                step = motion(pictures[-1], current)
                held = step['difference'] <= HOLD_DIFF
                # Accumulate subpixel steps and held drawings for at most two seconds.
                # Only an agreed global shift spends the anchor's elapsed time.
                movement = motion(anchor, current) if anchor_count != count - 1 else step.copy()
                movement.update(elapsed=(count - anchor_count) / FPS, held=held,
                                difference=step['difference'], cut=step['cut'])
                if held:
                    movement['dx'] = movement['dy'] = 0
                if movement['cut']:
                    shot += 1
                movements.append(movement)
                if (movement['dx'] or movement['dy'] or movement['cut'] or count - anchor_count >= 2 * FPS):
                    anchor, anchor_count = current, count
            else:
                anchor, anchor_count = current, count
            pictures.append(current)
            if len(pictures) == pictures.maxlen and count % FPS == 0:
                start = max(0, origin + count / FPS - WINDOW)
                qualified = passage(pictures, movements)
                if stats:
                    stats.write(json.dumps(dict(file=source, start=start, shot=shot,
                        card=any(p['card'] for p in pictures), cut=any(m['cut'] for m in movements),
                        kinds=list(qualified), **measurements(pictures, movements))) + '\n')
                for kind, result in qualified.items():
                    if kind in args.kinds:
                        candidates.append(dict(kind=kind, file=source, start=start,
                                               duration=WINDOW, shot=shot, **result))
            count += 1
    finally:
        if stats:
            stats.close()
    if not count:
        raise RuntimeError('no decoded video frames')
    return candidates, count / FPS


def subtitle_candidates(source, metadata, args):
    subtitles = metadata['subtitles']
    choices = [(i, s) for i, s in enumerate(subtitles) if s.get('codec_name') in TEXT_SUBTITLES]
    if args.subtitle_track is not None:
        choices = [(i, s) for i, s in choices if i == args.subtitle_track]
    if not choices:
        return [], 'no text subtitle track' + (' at the requested index' if args.subtitle_track is not None else '')
    assessed = []
    for track, stream in choices:
        # Preserve source timestamps, then subtract the container origin.
        raw = run(['ffmpeg', '-v', 'error', '-nostdin', '-threads', '1', '-copyts', '-i', source,
                   '-map', f'0:{stream["index"]}', '-vn', '-an', '-c:s', 'srt', '-f', 'srt', 'pipe:1'], args.timeout)
        cues = subtitle_cues(raw, metadata['start_time'])
        typical = [(start, end) for start, end, _ in cues if LINE_MIN <= end - start <= LINE_MAX]
        duration = metadata.get('duration') or max((end for _, end, _ in cues), default=1)
        spread = len({min(9, max(0, int(start / max(1, duration) * 10))) for start, _ in typical}) / 10
        evidence = len(typical) * (0.5 + 0.5 * spread) * len(typical) / max(1, len(cues))
        title = stream.get('tags', {}).get('title', '')
        flags = stream.get('disposition', {})
        excluded = bool(re.search(r'(?i)\b(signs?|songs?|karaoke|commentary)\b', title) or
                        any(flags.get(k) for k in ('comment', 'lyrics', 'karaoke')))
        assessed.append(dict(track=track, stream=stream, cues=cues, typical=len(typical),
                             spread=spread, evidence=evidence, excluded=excluded))
    pool = [a for a in assessed if not a['excluded'] and a['cues']] or assessed
    best = max(pool, key=lambda a: (a['evidence'],
               a['stream'].get('disposition', {}).get('default', 0),
               -a['stream'].get('disposition', {}).get('forced', 0), -a['track']))
    track, stream, cues = best['track'], best['stream'], best['cues']
    candidates, previous_end = [], 0.0
    for start, end, text in sorted(cues):
        gap = max(0, start - previous_end)
        previous_end = max(previous_end, end)
        duration = end - start
        if (start < 0 or not LINE_MIN <= duration <= LINE_MAX or gap < LINE_GAP or
                start < args.start_seconds or
                (args.limit_seconds and end > args.start_seconds + args.limit_seconds)):
            continue
        candidates.append(dict(kind='dialogue', file=source, start=round(start, 3), duration=round(duration, 3),
                               seek_back=round(max(0, start - SEEK_BACK), 3),
                               score=round(min(gap, SEEK_BACK) / SEEK_BACK + 1 / (1 + abs(duration - 3)), 5),
                               metrics=dict(gap_seconds=round(gap, 3), subtitle_track=track), text=text))
    reason = 'explicit selection' if args.subtitle_track is not None else 'dialogue evidence; signs/song/commentary titles skipped when alternatives exist; flags break ties'
    evidence = '; '.join(f"track {a['track']}: {len(a['cues'])} cues, {a['typical']} lasting 1–6s, "
                         f"{a['spread']:.0%} film bins" + (' (signs/song/commentary)' if a['excluded'] else '')
                         for a in assessed)
    return candidates, (f'text subtitle track {track} ({stream.get("tags", {}).get("language", "und")}, '
                        f'{stream.get("tags", {}).get("title", "untitled")}); {reason}; {evidence}; '
                        'timings are subtitle cues, not audio detection')


def subtitle_cues(raw, origin):
    pattern = re.compile(r'(?m)^(\d+):(\d+):(\d+)[,.](\d+) --> (\d+):(\d+):(\d+)[,.](\d+)[^\n]*\n(.*?)(?=\n\s*\n|\Z)', re.S)
    cues = []
    for match in pattern.finditer(raw.decode(errors='replace').replace('\r\n', '\n')):
        v = match.groups()
        times = [int(v[i]) * 3600 + int(v[i + 1]) * 60 + int(v[i + 2]) + int(v[i + 3]) / 1000
                 - origin for i in (0, 4)]
        text = re.sub(r'<[^>]*>|\{[^}]*\}', '', v[8]).strip()
        if text:
            cues.append((*times, text))
    return cues


def playback(candidate):
    start = candidate.get('seek_back', candidate['start'])
    if candidate['kind'] in ('dark-pan', 'dark-still'):
        command = ['./beamplay', 'pattern', '--fullscreen', '--crt-hz', '96', '--clip', candidate['file'],
                   '--look', 'presets/sd480.toml', '--start', f'{start:.3f}',
                   '--timing-log', './logs/decay-film.jsonl', 'decay']
    else:
        command = ['./beamplay', 'play', '--fullscreen', '--look', 'presets/sd480.toml',
                   '--start', f'{start:.3f}', '--timing-log', f'./logs/{candidate["kind"]}-film.jsonl', candidate['file']]
    return shlex.join(command)


def merge_passages(candidates):
    passages = []
    for candidate in sorted(candidates, key=lambda c: (c['file'], c['kind'], c['start'])):
        if candidate['kind'] == 'dialogue':
            passages.append(candidate.copy())
            continue
        previous = passages[-1] if passages else None
        end = candidate['start'] + candidate['duration']
        same = (previous and previous['kind'] == candidate['kind'] and previous['file'] == candidate['file'] and
                (previous.get('shot') == candidate['shot'] if 'shot' in candidate else
                 candidate['start'] <= previous['passage_end'] + 1e-6))
        if same:
            start, end = previous['passage_start'], max(previous['passage_end'], end)
            if candidate['score'] > previous['score']:
                previous.update(candidate)
            previous.update(passage_start=start, passage_end=end)
        else:
            passages.append(dict(candidate, passage_start=candidate['start'], passage_end=end))
    return passages


def ranked(candidates, kinds, top):
    result = []
    passages = merge_passages(candidates)
    for kind in kinds:
        chosen = []
        remaining = sorted((c for c in passages if c['kind'] == kind), key=lambda c: -c['score'])
        while remaining and len(chosen) < top:
            near = [c for c in remaining if c['score'] >= remaining[0]['score'] * 0.90]
            def separation(c):
                return min((abs(c['start'] - other['start']) for other in chosen if other['file'] == c['file']), default=float('inf'))
            candidate = max(near, key=separation) if chosen else remaining[0]
            remaining.remove(candidate)
            if any(c['file'] == candidate['file'] and
                   max(c['start'], candidate['start']) < min(c['start'] + c['duration'], candidate['start'] + candidate['duration'])
                   for c in chosen):
                continue
            candidate['command'] = playback(candidate)
            chosen.append(candidate)
        result.extend(chosen)
    return result


def cut(candidate, directory, timeout):
    source = candidate['file']
    name = unquote(urlsplit(source).path) if re.match(r'^[a-zA-Z][a-zA-Z0-9+.-]*:', source) else source
    path = Path(name)
    stem = re.sub(r'[^\w.-]+', '-', path.stem)[:70] or 'video'
    digest = hashlib.sha256(source.encode()).hexdigest()[:8]
    extension = path.suffix.lower() if path.suffix.lower() in {'.mkv', '.mp4', '.m4v', '.mov', '.avi', '.webm', '.ts', '.m2ts', '.mpg', '.mpeg', '.vob', '.ogm'} else '.mkv'
    output = directory / f'{candidate["kind"]}-{stem}-{digest}-{candidate["start"]:.3f}{extension}'
    start = candidate.get('seek_back', candidate['start'])
    duration = candidate['start'] + candidate['duration'] - start
    candidate['cut'] = dict(file=str(output), requested_start=start, requested_duration=duration,
                            note='stream copy: starts on an earlier keyframe; timestamps may shift, use the original-file command for exact seeking')
    try:
        run(['ffmpeg', '-v', 'error', '-nostdin', '-n', '-threads', '1', '-ss', str(start), '-i', source,
             '-t', str(duration), '-map', '0', '-c', 'copy', '-avoid_negative_ts', 'make_zero', str(output)], timeout)
    except RuntimeError as exc:
        candidate['cut']['error'] = str(exc)


def timestamp(seconds):
    seconds = max(0, int(seconds))
    return f'{seconds // 3600}:{seconds // 60 % 60:02d}:{seconds % 60:02d}'


def file_label(source):
    name = unquote(urlsplit(source).path) if re.match(r'^[a-zA-Z][a-zA-Z0-9+.-]*:', source) else source
    return Path(name).name


def parser():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('inputs', nargs='+', help='video files or FFmpeg URLs, including sftp://')
    p.add_argument('--top', type=int, default=3, help='different shots per kind, across all inputs (default: 3)')
    p.add_argument('--kinds', default=','.join(KINDS), help='comma-separated kinds: ' + ','.join(KINDS))
    p.add_argument('--json', type=Path, default=Path('scene-candidates.json'), help='new JSON output file (default: scene-candidates.json; never overwrites)')
    p.add_argument('--cut', type=Path, metavar='DIR', help='copy selected passages, with audio/subtitles, into DIR')
    p.add_argument('--subtitle-track', type=int, help='file subtitle index, counting all subtitle tracks from zero')
    p.add_argument('--timeout', type=float, default=1800, help='deadline per subprocess, seconds (default: 1800)')
    p.add_argument('--limit-seconds', type=float, default=0, help='only analyse this many seconds after --start-seconds (default: entire file)')
    p.add_argument('--start-seconds', type=float, default=0, help='seek before decoding (default: 0)')
    p.add_argument('--decode-threads', type=int, default=4, help='CPU decoder threads (default: 4)')
    p.add_argument('--exhaustive', action='store_true', help='decode the whole interval instead of shortlisting keyframe regions (automatic for <=120s)')
    p.add_argument('--window-stats', type=Path, help='write per-window diagnostic statistics to a new JSON-lines file')
    return p


def main(argv=None):
    p = parser()
    args = p.parse_args(argv)
    args.kinds = list(dict.fromkeys(args.kinds.split(',')))
    if (args.top < 1 or any(k not in KINDS for k in args.kinds) or
            not math.isfinite(args.timeout) or args.timeout <= 0 or
            not math.isfinite(args.start_seconds) or args.start_seconds < 0 or args.decode_threads < 1 or
            not math.isfinite(args.limit_seconds) or args.limit_seconds < 0 or
            (args.subtitle_track is not None and args.subtitle_track < 0)):
        p.error('use known kinds, --top/--decode-threads >=1, positive finite timeout, and nonnegative finite times/track')
    try:
        output = args.json.open('x', encoding='utf-8')
    except OSError as exc:
        p.error(str(exc))
    candidates, files = [], []
    failed = False
    with output:
        if args.window_stats:
            try:
                args.window_stats.open('x', encoding='utf-8').close()
            except OSError as exc:
                p.error(str(exc))
        sources = [source if re.match(r'^[a-zA-Z][a-zA-Z0-9+.-]*:', source)
                   else str(Path(source).resolve()) for source in args.inputs]
        for source in dict.fromkeys(sources):
            print(f'Analysing {source} (CPU only, {args.decode_threads} decoder threads)…', file=sys.stderr, flush=True)
            started = time.monotonic()
            entry = dict(file=source, warnings=[])
            try:
                metadata = probe(source, args.timeout)
                entry.update(duration=metadata['duration'], transfer=metadata['video'].get('color_transfer', 'unknown'))
                entry['brightness_units'] = 'relative weighted RGB code values, 0..1; not linear light or nits'
                if entry['transfer'] in ('smpte2084', 'arib-std-b67'):
                    entry['warnings'].append('HDR PQ/HLG: encoded relative brightness only; SDR thresholds and colour fractions are not comparable to SDR or physical light')
                if set(args.kinds) - {'dialogue'}:
                    found, seconds = visual_candidates(source, metadata, args)
                    candidates.extend(found)
                    entry['analysed_seconds'] = seconds
                    entry['scan_note'] = args.scan_note
                if 'dialogue' in args.kinds:
                    found, note = subtitle_candidates(source, metadata, args)
                    candidates.extend(found)
                    entry['subtitle_note'] = note
            except (RuntimeError, ValueError, OSError) as exc:
                entry['error'] = str(exc)
                failed = True
            entry['elapsed_seconds'] = round(time.monotonic() - started, 3)
            if entry.get('analysed_seconds'):
                entry['extrapolated_minutes_per_hour'] = round(entry['elapsed_seconds'] / entry['analysed_seconds'] * 60, 2)
            files.append(entry)
        selected = ranked(candidates, args.kinds, args.top)
        if args.cut:
            try:
                args.cut.mkdir(parents=True, exist_ok=True)
                for candidate in selected:
                    cut(candidate, args.cut, args.timeout)
                    failed |= 'error' in candidate['cut']
            except OSError as exc:
                files.append(dict(file=str(args.cut), error=str(exc)))
                failed = True
        json.dump(dict(schema_version=2, sampling=dict(width=WIDTH, height=HEIGHT, fps=FPS, window_seconds=WINDOW),
                       files=files, candidates=selected), output, indent=2, ensure_ascii=False, allow_nan=False)
        output.write('\n')
    print('KIND\tFILE\tTIME\tSTART(s)\tDURATION(s)\tSCORE\tNUMBERS (relative brightness 0..1; motion at half resolution)')
    table_metrics = {
        'dark-pan': ('mean', 'p95', 'peak', 'speed_pixels_s', 'direction', 'coverage', 'bright_fraction'),
        'dark-still': ('mean', 'p95', 'peak', 'difference', 'smooth'),
        'saturated-pan': ('speed_pixels_s', 'direction', 'saturated', 'orange', 'blue'),
        'bright-motion': ('mean', 'edges', 'speed_pixels_s', 'coverage'),
        'dialogue': ('gap_seconds', 'subtitle_track'),
    }
    for candidate in selected:
        if 'passage_start' in candidate:
            print(f'  Passage: {timestamp(candidate["passage_start"])}–{timestamp(candidate["passage_end"])} '
                  f'({candidate["passage_start"]:.3f}–{candidate["passage_end"]:.3f}s); best stretch below')
        metrics = ' '.join(f'{k}={candidate["metrics"][k]:g}' for k in table_metrics[candidate['kind']])
        print(f'{candidate["kind"]}\t{file_label(candidate["file"])}\t{timestamp(candidate["start"])}\t{candidate["start"]:.3f}\t{candidate["duration"]:.3f}\t{candidate["score"]:.4f}\t{metrics}')
        if 'seek_back' in candidate:
            print(f'  seek back: {timestamp(candidate["seek_back"])} ({candidate["seek_back"]:.3f}s); line: {candidate["text"]!r}')
        print('  From beamplay/: ' + candidate['command'])
        if 'cut' in candidate:
            print('  Clip: ' + candidate['cut']['file'] + ' (keyframe start may be early)')
            if 'error' in candidate['cut']:
                print('  CUT ERROR: ' + candidate['cut']['error'])
    for kind in args.kinds:
        if not any(c['kind'] == kind for c in selected):
            print(f'{kind}: no qualifying passage')
    for entry in files:
        for message in entry.get('warnings', []):
            print(f'{entry["file"]}: {message}')
        if entry.get('scan_note'):
            print(f'{file_label(entry["file"])}: {entry["scan_note"]}')
        if entry.get('subtitle_note'):
            print(f'{entry["file"]}: {entry["subtitle_note"]}')
        if entry.get('error'):
            print(f'{entry["file"]}: ERROR: {entry["error"]}')
        if 'extrapolated_minutes_per_hour' in entry:
            print(f'{entry["file"]}: {entry["elapsed_seconds"]:g}s elapsed; '
                  f'{entry["extrapolated_minutes_per_hour"]:g} min/hour extrapolated from this scan (startup dominates tiny clips)')
    print(f'JSON: {args.json}; scores rank candidates within each kind only.')
    return int(failed)


if __name__ == '__main__':
    sys.exit(main())
