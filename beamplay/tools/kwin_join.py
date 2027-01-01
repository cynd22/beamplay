#!/usr/bin/env python3
"""Line up beamplay misses with KWin's own frame log.

  python3 -I tools/kwin_join.py logs/suite-.../RUN.jsonl [KWIN.csv]

BEAMPLAY_KWIN_CSV sets the default CSV path (otherwise "~/kwin perf statistics DP-1.csv", the file KWin writes for output DP-1 when KWIN_LOG_PERFORMANCE_DATA is set).
Needs KWin started with KWIN_LOG_PERFORMANCE_DATA=1. For each miss: did KWin
flip DP-1 at the missed vblank at all, and if not, did it target that vblank
and flip late ("late") or schedule its frame two vblanks out ("skipped")?
"""
import gzip
import bisect, csv, json, os, sys
run = sys.argv[1]
kpath = sys.argv[2] if len(sys.argv) > 2 else os.path.expanduser(os.environ.get('BEAMPLAY_KWIN_CSV', '~/kwin perf statistics DP-1.csv'))
opener = gzip.open if run.endswith('.gz') else open
rows = [json.loads(l) for l in opener(run, 'rt')]
rows = [r for r in rows if r.get('event') == 'present' and r['feedback']['TimestampNS'] > 0]
t0, t1 = rows[0]['feedback']['TimestampNS'], rows[-1]['feedback']['TimestampNS']
K = []
for x in csv.reader(open(kpath)):
    try:
        v = [int(a) for a in x]
    except ValueError:
        continue
    if len(v) == 9 and t0 - 1e9 <= v[1] <= t1 + 1e9:
        K.append(v)  # target flip, flip, render start, render end, safety, refresh, vrr, tearing, predicted
kt = [k[1] for k in K]
per = K[0][5] if K else 4166667
def flip_near(t):
    i = bisect.bisect_left(kt, t - per / 6)
    return i < len(kt) and abs(kt[i] - t) < per / 6
kinds = {}
last = rows[0]['Missed']
for r in rows:
    T, n = r['feedback']['TimestampNS'], r['Missed'] - last
    last = r['Missed']
    if n <= 0 or T - t0 < 2e9:
        continue
    i = bisect.bisect_left(kt, T - per / 6)
    if i == 0 or i >= len(K):
        continue
    prev, cur = K[i - 1], K[i]
    if any(flip_near(T - j * per) for j in range(1, n + 1)):
        kind = 'kwin flipped without our frame'
    elif cur[0] - prev[1] > 1.5 * per:
        kind = 'kwin skipped (scheduled 2+ vblanks out)'
    else:
        kind = 'kwin late (targeted it, flipped late)'
    kinds[kind] = kinds.get(kind, 0) + 1
    print(f"{(T - t0) / 1e9:8.2f} +{n:<3d} {kind:40s} render {(cur[3] - cur[2]) / 1e6:4.1f} ms, started {(cur[1] - cur[2]) / 1e6:4.1f} ms before flip, predicted {cur[8] / 1e6:4.1f}")
print(kinds)
