# Summarise probe-2 retinal line images (bar) from probe2_retina_*.csv.gz:
# span = time from first to last light above 5% of peak (ms of eye travel),
# dip = min/max of the image inside that span (0 = separate copies, 1 = flat smear),
# duty = share of the span where light is >= 50% of the peak.
# Run: python3 -I retina_summary.py probe2_retina_*.csv.gz
import csv, gzip, sys, collections
rows = collections.defaultdict(list)
for path in sys.argv[1:]:
    with (gzip.open(path, 'rt') if path.endswith('.gz') else open(path)) as f:
        for r in csv.DictReader(f):
            if r['kind'] != 'bar':
                continue
            rows[(float(r['speed_px_s']), float(r['level']), r['model'])].append((float(r['u_px']), float(r['R'])))
print(f"{'speed':>6} {'level':>5}  {'model':44} {'span ms':>8} {'dip':>5} {'duty':>5}")
for (v, l, m), pts in sorted(rows.items()):
    pts.sort()
    mx = max(r for _, r in pts)
    lit = [(u, r) for u, r in pts if r > .05 * mx]
    lo, hi = lit[0][0], lit[-1][0]
    inside = [r for u, r in pts if lo <= u <= hi]
    dip = min(inside) / mx
    duty = sum(1 for r in inside if r >= .5 * mx) / len(inside)
    print(f"{v:6.0f} {l:5.2f}  {m:44} {(hi-lo)/v*1e3:8.1f} {dip:5.2f} {duty:5.2f}")
