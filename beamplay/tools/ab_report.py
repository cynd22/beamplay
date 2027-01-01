#!/usr/bin/env python3
"""Pool an interleaved before/after run: python3 -I tools/ab_report.py logs/ab-.../

BEAMPLAY_KWIN_CSV sets the CSV path (default: "~/kwin perf statistics DP-1.csv", the file KWin writes for output DP-1 when KWIN_LOG_PERFORMANCE_DATA is set).

Per side: beam-on miss episodes per minute (misses within 100 ms = one) with
a 95% interval, CPU % of a core, GPU busy %, and from KWin's perf CSV (if
KWIN_LOG_PERFORMANCE_DATA=1 was on) its late flips, skipped vblanks and
render time during our runs. The before/after difference in episodes is
tested exactly: conditional on the total, after's share is binomial in its
share of the time.
"""
import bisect, csv, glob, json, math, os, statistics, sys

d = sys.argv[1]
KCSV = os.path.expanduser(os.environ.get('BEAMPLAY_KWIN_CSV', '~/kwin perf statistics DP-1.csv'))


def run_stats(jsonl):
    rows = []
    for line in open(jsonl):
        try:
            r = json.loads(line)
        except ValueError:
            continue
        if r.get('event') == 'present' and r['feedback']['TimestampNS'] > 0:
            rows.append(r)
    if len(rows) < 100:
        return None
    t0 = rows[0]['feedback']['TimestampNS'] + 10e9  # skip startup
    window = [r for r in rows if r['feedback']['TimestampNS'] >= t0]
    win = [r for r in window if r.get('Beam')]
    if len(win) < 2:
        return None
    miss_t, misses, last = [], 0, win[0]['Missed']
    for r in win:
        if r['Missed'] > last:
            misses += r['Missed'] - last
            miss_t.append(r['feedback']['TimestampNS'])
        last = r['Missed']
    episodes = sum(1 for i, x in enumerate(miss_t) if i == 0 or x - miss_t[i - 1] > 100e6)
    # A row's state applies until the next sample. Close each interval at
    # beam-off, rather than including the gap before a later re-arm.
    spans, active = [], None
    for r in window:
        ts = r['feedback']['TimestampNS']
        if r.get('Beam') and active is None:
            active = ts
        elif not r.get('Beam') and active is not None:
            spans.append((active, ts))
            active = None
    if active is not None:
        spans.append((active, window[-1]['feedback']['TimestampNS']))
    minutes = sum(b - a for a, b in spans) / 60e9
    if minutes <= 0:
        return None
    return dict(minutes=minutes, episodes=episodes, misses=misses, spans=spans)


def kwin_stats(spans):
    if not os.path.exists(KCSV):
        return None
    K = []
    for x in csv.reader(open(KCSV)):
        try:
            v = [int(a) for a in x]
        except ValueError:
            continue
        if len(v) == 9:
            K.append(v)
    K.sort(key=lambda k: k[1])
    kt = [k[1] for k in K]
    late = skipped = frames = 0
    render = []
    for a, b in spans:
        i, j = bisect.bisect_left(kt, a), bisect.bisect_right(kt, b)
        seg = K[i:j]
        frames += len(seg)
        for p, k in zip(seg, seg[1:]):
            per = k[5] or 4166667
            if k[1] - k[0] > per / 2:
                late += 1
            if k[0] - p[1] > 1.5 * per:
                skipped += 1
            render.append((k[3] - k[2]) / 1e6)
    if not frames:
        return None
    render.sort()
    return dict(frames=frames, late=late, skipped=skipped, r50=render[len(render) // 2], r99=render[int(.99 * len(render))])


def interval(k, minutes):
    # 95% interval for a Poisson rate (Wilson-Hilferty approximation).
    lo = 0 if k == 0 else k * (1 - 1 / (9 * k) - 1.96 / (3 * math.sqrt(k))) ** 3
    k1 = k + 1
    hi = k1 * (1 - 1 / (9 * k1) + 1.96 / (3 * math.sqrt(k1))) ** 3
    return lo / minutes, hi / minutes


def binom_two_sided(k, n, p):
    if n == 0:
        return 1.0
    pmf = [math.comb(n, i) * p ** i * (1 - p) ** (n - i) for i in range(n + 1)]
    return min(1.0, sum(x for x in pmf if x <= pmf[k] * (1 + 1e-9)))


sides = {}
for path in sorted(glob.glob(os.path.join(d, '*.jsonl'))):
    name = os.path.basename(path)[:-6]
    side = name.split('-')[0]
    s = run_stats(path)
    if s is None:
        print(f'{name}: no usable rows')
        continue
    try:
        s['cpu'] = float(open(path[:-6] + '.cpu').read())
    except (OSError, ValueError):
        s['cpu'] = float('nan')
    busy = []
    try:
        for line in open(path[:-6] + '.gpu.tsv').readlines()[1:]:
            f = line.split('\t')
            if len(f) > 4 and f[4].strip().isdigit():
                busy.append(int(f[4]))
    except OSError:
        pass
    s['gpu'] = statistics.mean(busy) if busy else float('nan')
    sides.setdefault(side, []).append((name, s))
    print(f"{name:10} {s['minutes']:5.1f} min  episodes {s['episodes']:3d} ({s['episodes'] / s['minutes']:.2f}/min)  misses {s['misses']:3d}  cpu {s['cpu']:5.1f}%  gpu busy {s['gpu']:4.0f}%")

print()
pooled = {}
for side in ('before', 'after'):
    runs = [s for _, s in sides.get(side, [])]
    if not runs:
        continue
    m = sum(r['minutes'] for r in runs)
    k = sum(r['episodes'] for r in runs)
    lo, hi = interval(k, m)
    kw = kwin_stats([span for r in runs for span in r['spans']])
    pooled[side] = (k, m)
    line = (f"{side:6}: {m:5.1f} min, {k} episodes = {k / m:.2f}/min (95% {lo:.2f}-{hi:.2f}), "
            f"cpu {statistics.mean(r['cpu'] for r in runs):.1f}%, gpu busy {statistics.mean(r['gpu'] for r in runs):.0f}%")
    if kw:
        line += (f"\n        KWin: {kw['late'] / m:.2f} late flips/min, {kw['skipped'] / m:.2f} skipped/min, "
                 f"render p50 {kw['r50']:.2f} ms p99 {kw['r99']:.2f} ms ({kw['frames']} frames)")
    print(line)
if len(pooled) == 2:
    (kb, mb), (ka, ma) = pooled['before'], pooled['after']
    p = binom_two_sided(ka, ka + kb, ma / (ma + mb))
    ratio = (ka / ma) / (kb / mb) if kb else float('inf')
    print(f"\nafter/before episode rate: {ratio:.2f}x   exact two-sided p = {p:.3f}"
          f"   ({'a real difference' if p < .05 else 'not distinguishable from chance'} at 5%)")
