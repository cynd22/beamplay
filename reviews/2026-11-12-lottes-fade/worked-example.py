# Worked example for reviews/2026-11-12-lottes-fade.md. Run: python3 -I worked-example.py
# Time is in panel refreshes. A pixel's flash starts at tube time t (row
# position x fph) and carries energy e = b x fph x gain (gain 1 here), in
# "slot-refreshes" (one refresh at full strength). Refresh s shows the part
# of the flash that falls in [s, s+1]. All shapes keep the energy e.
import math

def ov(a, b, s):
    return max(0.0, min(b, s + 1) - max(a, s))

def upstream(t, e, s):              # crt-simulator.glsl: full strength on [t, t+e]
    return ov(t, t + e, s)

def tail(A, t1, tau, s):            # A*exp(-(x-t1)/tau) for x >= t1
    lo, hi = max(s, t1), s + 1
    return 0.0 if hi <= lo else A * tau * (math.exp(-(lo - t1) / tau) - math.exp(-(hi - t1) / tau))

def rise(A, t1, tau, s):            # A*exp((x-t1)/tau) for x <= t1 (mirror of tail)
    lo, hi = s, min(s + 1, t1)
    return 0.0 if hi <= lo else A * tau * (math.exp((hi - t1) / tau) - math.exp((lo - t1) / tau))

def decay(t, e, s, tau=0.25):       # this player's phosphor_decay (shaders/beam.glsl:38-48)
    if e >= tau:
        return ov(t, t + e - tau, s) + tail(1, t + e - tau, tau, s)
    return tail(e / tau, t, tau, s)

def lead(t, e, s, tau=0.25):        # RECONSTRUCTION: exact mirror, fade in before the beam hit
    if e >= tau:
        return rise(1, t, tau, s) + ov(t, t + e - tau, s)
    return rise(e / tau, t, tau, s)

def both(t, e, s, tau=0.25):        # half of tau on each side
    h = tau / 2
    if e >= tau:
        return rise(1, t, h, s) + ov(t, t + e - tau, s) + tail(1, t + e - tau, h, s)
    return 0.5 * rise(e / h, t, h, s) + 0.5 * tail(e / h, t, h, s)

SHAPES = (("upstream", upstream), ("decay", decay), ("lead", lead), ("lead+decay", both))

def show(fph, b, rows, wins):
    e = b * fph
    print(f"\nfph {fph}, b={b}, e={e:.3g}; refreshes start at {wins}")
    print("cells: % of the pixel's light in [previous | this | next] refresh")
    print("t     row%   " + "   ".join(f"{n:>11}" for n, _ in SHAPES))
    for t in rows:
        cells = []
        for _, f in SHAPES:
            cells.append("%3.0f|%3.0f|%3.0f" % tuple(f(t, e, s) / e * 100 for s in wins))
        print(f"{t:4.2f}  {t / fph * 100:5.1f}  " + "   ".join(cells))
    dt = fph / 2160                  # one row of a 2160-row panel, in refreshes
    for name, f in SHAPES:
        best, x = 0.0, wins[1] - 0.6
        while x < wins[1] + 1.6:
            best = max(best, abs(f(x + dt, e, wins[1]) - f(x, e, wins[1])) / e)
            x += dt
        print(f"  steepest row-to-row change of the 'this refresh' share ({name}): {best * 100:.2f}% per row")

rows = [0.5, 0.75, 0.9, 0.95, 0.98, 1.0, 1.02, 1.05, 1.1, 1.25, 1.5]
show(2, 0.02, rows, [-1, 0, 1])                            # 240 Hz panel, 120 Hz tube
show(2.5, 0.02, rows, [-1, 0, 1])                          # 96 Hz tube, cycle starting on a refresh
show(2.5, 0.02, [r + 0.5 for r in rows], [-0.5, 0.5, 1.5])  # 96 Hz tube, next cycle (half-refresh offset)
