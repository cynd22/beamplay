#!/usr/bin/env python3
"""Compare frame-suite runs: python3 -I tools/frame_suite_report.py logs/suite-.../

Per run (startup excluded: from 2 s after the beam first came on, else 10 s):
misses, miss episodes (misses within 100 ms = one), discarded presents,
per-minute rates, beam pass GPU time, GPU-lock wait, wake latency, and what
the GPU clock and our GPU time looked like just before each miss.
"""
import bisect, glob, json, os, statistics, sys

d = sys.argv[1]


def pct(v, p):
    if not v:
        return float('nan')
    v = sorted(v)
    return v[min(len(v) - 1, int(p / 100 * len(v)))]


def load_sampler(path):
    t, sclk = [], []
    try:
        for line in open(path).readlines()[1:]:
            f = line.rstrip('\n').split('\t')
            if len(f) > 1 and f[1].isdigit():
                t.append(int(f[0]))
                sclk.append(int(f[1]))
    except OSError:
        pass
    return t, sclk


def analyse(jsonl):
    rows, discarded_at = [], []
    last_ts = 0
    for line in open(jsonl):
        try:
            r = json.loads(line)
        except ValueError:
            continue
        if r.get('event') != 'present':
            continue
        ts = r['feedback']['TimestampNS']
        if ts > 0:
            rows.append(r)
            last_ts = ts
        if r['feedback'].get('Discarded'):
            # Discards have no scanout timestamp. Place them after the last
            # timed record in log order, without treating it as a scanout.
            discarded_at.append(ts or last_ts)
    if not rows:
        return None
    t0 = rows[0]['feedback']['TimestampNS']
    beam_on = next((r['feedback']['TimestampNS'] for r in rows if r.get('Beam')), None)
    start = beam_on + 2e9 if beam_on else t0 + 10e9
    win = [r for r in rows if r['feedback']['TimestampNS'] >= start]
    if len(win) < 2:
        return None
    secs = (win[-1]['feedback']['TimestampNS'] - win[0]['feedback']['TimestampNS']) / 1e9
    miss_t, misses, last = [], 0, win[0]['Missed']
    gpu, lock, wake, before_gpu, before_lock = [], [], [], [], []
    for i, r in enumerate(win):
        ts = r['feedback']['TimestampNS']
        rt = r.get('RefreshTiming') or {}
        if rt.get('GPUMaxNS'):
            gpu.append(rt['GPUMaxNS'] / 1e6)
        if 'LockWaitMaxNS' in rt:
            lock.append(rt['LockWaitMaxNS'] / 1e6)
        if r.get('WakeLatencyAvailable'):
            wake.append(r['WakeToBeginNS'] / 1e6)
        if r['Missed'] > last:
            misses += r['Missed'] - last
            miss_t.append(ts)
            prev = win[max(0, i - 8):i + 1]
            before_gpu.append(max(((p.get('RefreshTiming') or {}).get('GPUMaxNS', 0) for p in prev), default=0) / 1e6)
            before_lock.append(max(((p.get('RefreshTiming') or {}).get('LockWaitMaxNS', 0) for p in prev), default=0) / 1e6)
        last = r['Missed']
    episodes = sum(1 for i, t in enumerate(miss_t) if i == 0 or t - miss_t[i - 1] > 100e6)
    discards = sum(1 for ts in discarded_at if ts >= start)
    beam_frac = sum(1 for r in win if r.get('Beam')) / len(win)
    st, sc = load_sampler(jsonl[:-len('.jsonl')] + '.gpu.tsv')
    sc_win = [c for t, c in zip(st, sc) if t >= start]
    at_miss = []
    for t in miss_t:
        i = bisect.bisect_right(st, t) - 1
        if i >= 0 and t - st[i] < 200e6:
            at_miss.append(min(sc[max(0, i - 2):i + 1]))  # lowest clock in the ~150 ms before
    return dict(secs=secs, misses=misses, episodes=episodes, discards=discards, beam=beam_frac,
                gpu50=pct(gpu, 50), gpu99=pct(gpu, 99), gpumax=max(gpu, default=float('nan')),
                lock99=pct(lock, 99), lockmax=max(lock, default=float('nan')),
                wake50=pct(wake, 50), wake99=pct(wake, 99),
                bgpu=statistics.median(before_gpu) if before_gpu else float('nan'),
                block=statistics.median(before_lock) if before_lock else float('nan'),
                sclk=statistics.median(sc_win) if sc_win else float('nan'),
                sclk_low=(sum(1 for c in sc_win if c < 500) / len(sc_win)) if sc_win else float('nan'),
                sclk_miss=statistics.median(at_miss) if at_miss else float('nan'),
                sclk_miss_low=(sum(1 for c in at_miss if c < 500) / len(at_miss)) if at_miss else float('nan'))


runs = sorted(glob.glob(os.path.join(d, '*.jsonl')), key=os.path.getmtime)
hdr = f"{'run':12} {'secs':>5} {'miss':>5} {'epis':>5} {'disc':>5} {'ep/min':>7} {'beam':>5} | {'gpu p50/p99/max ms':>18} {'lock p99/max':>12} {'wake p50/p99':>12} | {'pre-miss gpu/lock':>17} | {'sclk med <500':>13} {'@miss med <500':>14}"
print(hdr)
print('-' * len(hdr))
for path in runs:
    name = os.path.basename(path)[:-6]
    a = analyse(path)
    if a is None:
        print(f'{name:12} (no usable rows)')
        continue
    print(f"{name:12} {a['secs']:5.0f} {a['misses']:5d} {a['episodes']:5d} {a['discards']:5d} {a['episodes'] / a['secs'] * 60:7.2f} {a['beam']:5.0%} | "
          f"{a['gpu50']:5.2f}/{a['gpu99']:5.2f}/{a['gpumax']:5.2f} {a['lock99']:5.2f}/{a['lockmax']:5.2f} {a['wake50']:5.2f}/{a['wake99']:5.2f} | "
          f"{a['bgpu']:8.2f}/{a['block']:7.2f} | {a['sclk']:6.0f} {a['sclk_low']:5.0%} {a['sclk_miss']:7.0f} {a['sclk_miss_low']:5.0%}")
print("\nepis = miss episodes (misses within 100 ms count once); ep/min is the number to compare.")
print("With --auto-beam, beam-on minutes now end at the first missed-present burst: the beam stays off until B.")
print("Older suites automatically re-armed after a burst, so their beam-on exposure is not comparable.")
print("secs and ep/min above cover the whole post-startup window, including time after the beam turns off; beam is its beam-on row share.")
print("pre-miss gpu/lock: median over misses of the worst beam-pass GPU ms / GPU-lock wait ms in the 8 refreshes before.")
print("sclk: GPU clock MHz over the run (median, share of samples under 500) vs. the lowest clock in the ~150 ms before each miss.")
