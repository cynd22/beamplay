#!/usr/bin/env python3
"""Live watcher: writes a plain log of beamplay misses, beam drops and KWin
DP-1 stalls while you watch, with desktop events that happened just before.

  python3 -I tools/miss_watch.py            # log to ~/.local/state/beamplay/miss-watch.log
  python3 -I tools/miss_watch.py --stdout   # also print

Start the UI with BEAMPLAY_TIMING_LOG=plain to get one exact line per miss
(the player then writes timing-*.jsonl, every present, next to its log).

Reads only: the newest player log (switches when a new one appears), KWin's
`BEAMPLAY_KWIN_CSV` (default: "~/kwin perf statistics DP-1.csv", the file KWin writes for output DP-1 when KWIN_LOG_PERFORMANCE_DATA is set), and `journalctl --user -f`. Stdlib only.
Run it at idle priority (see tools/systemd/beamplay-miss-watch.service).
"""
import collections, glob, json, os, re, subprocess, sys, threading, time

HOME = os.path.expanduser('~')
STATE = os.environ.get('XDG_STATE_HOME', os.path.join(HOME, '.local/state'))
LOGDIR = os.path.join(STATE, 'beamplay/logs')
OUT = os.path.join(STATE, 'beamplay/miss-watch.log')
KCSV = os.path.expanduser(os.environ.get('BEAMPLAY_KWIN_CSV', '~/kwin perf statistics DP-1.csv'))
INTERESTING = re.compile(r'plasmashell|kwin|spectacle|powerdevil|xdg-desktop-portal|notification|'
                         r'Started |Starting |Stopping |crash|segfault|drkonqi|baloo|discover|pipewire|wireplumber', re.I)
STDOUT = '--stdout' in sys.argv
lock = threading.Lock()
journal = collections.deque(maxlen=400)   # (wall, text)
kwin = collections.deque(maxlen=4000)     # (wall, gap_ms, render_ms)
flips = collections.deque(maxlen=20000)   # (flip_ns, gap_ms, render_ms, late_ms)


def out(line):
    stamp = time.strftime('%H:%M:%S')
    with lock, open(OUT, 'a') as f:
        f.write(f'{stamp}  {line}\n')
    if STDOUT:
        print(f'{stamp}  {line}', flush=True)


def follow(path, start_at_end=True):
    with open(path, errors='replace') as f:
        if start_at_end:
            f.seek(0, 2)
        while True:
            line = f.readline()
            if line:
                yield line
            else:
                yield None


def journal_thread():
    p = subprocess.Popen(['journalctl', '--user', '-f', '-n', '0', '-o', 'short-iso'],
                         stdout=subprocess.PIPE, text=True, errors='replace')
    for line in p.stdout:
        if INTERESTING.search(line):
            journal.append((time.time(), line.strip()[:200]))


def kwin_thread():
    while not os.path.exists(KCSV):
        time.sleep(5)
    prev = None
    for line in follow(KCSV):
        if line is None:
            time.sleep(0.25)
            continue
        r = line.split(',')
        if len(r) < 4 or not r[1].isdigit():
            continue
        flip, rs, re_ = int(r[1]), int(r[2]), int(r[3])
        if prev:
            kwin.append((time.time(), (flip - prev) / 1e6, (re_ - rs) / 1e6))
            target = int(r[0]) if r[0].isdigit() else flip
            flips.append((flip, (flip - prev) / 1e6, (re_ - rs) / 1e6, (flip - target) / 1e6))
        prev = flip


def context(now, secs=3):
    lines = [t for w, t in list(journal) if now - secs - 1 <= w <= now]
    k = [(g, rd) for w, g, rd in list(kwin) if now - 2 <= w <= now]
    skips = sum(1 for g, _ in k if g > 6.0)
    worst_gap = max((g for g, _ in k), default=0)
    worst_render = max((rd for _, rd in k), default=0)
    parts = []
    if k:
        parts.append(f'KWin DP-1 last 2 s: {skips} skipped/late flips, worst gap {worst_gap:.1f} ms, worst render {worst_render:.1f} ms')
    for t in lines[-5:]:
        parts.append('desktop: ' + t)
    return parts


def kwin_at(ns, window_ms=40):
    """KWin DP-1 flips within window_ms before ns (same CLOCK_MONOTONIC)."""
    rows = [f for f in list(flips) if ns - window_ms * 1e6 <= f[0] <= ns + 5e6]
    if not rows:
        return 'no KWin rows near it (CSV not caught up, or KWin did not flip)'
    bad = [f for f in rows if f[1] > 6.0 or f[2] > 4.0 or f[3] > 2.0]
    if not bad:
        return f'KWin flipped normally ({len(rows)} flips, max gap {max(f[1] for f in rows):.1f} ms): miss is ours or not visible to KWin'
    return '; '.join(f'KWin flip gap {f[1]:.1f} ms, render {f[2]:.1f} ms, late {f[3]:.1f} ms' for f in bad[:3])


def timing_thread():
    """Follow the newest timing-*.jsonl (UI started with BEAMPLAY_TIMING_LOG=plain):
    every present, so each miss gets an exact timestamp."""
    logs = glob.glob(os.path.join(LOGDIR, 'timing-*.jsonl'))
    current = max(logs, key=os.path.getmtime) if logs else None
    gen, missed = (follow(current) if current else None), None   # existing log: only new lines
    while True:
        logs = glob.glob(os.path.join(LOGDIR, 'timing-*.jsonl'))
        n = max(logs, key=os.path.getmtime) if logs else None
        if n and n != current:
            current, gen, missed = n, follow(n, start_at_end=False), None
            out(f'--- exact timing from {os.path.basename(n)}')
        if not gen:
            time.sleep(2)
            continue
        line = next(gen)
        if line is None:
            time.sleep(0.2)
            continue
        if not line.startswith('{'):
            continue
        try:
            d = json.loads(line)
        except ValueError:
            continue
        if d.get('event') != 'present':
            continue   # plan/display_state rows carry Missed=0 and would fake repeats
        m = d.get('Missed')
        if m is None:
            continue
        if missed is not None and m > missed:
            ns = (d.get('feedback') or {}).get('TimestampNS') or 0
            out(f'  exact: +{m - missed} missed at mono {ns / 1e9:.3f} beam {"on" if d.get("Beam") else "off"}; ' + (kwin_at(ns) if ns else 'no timestamp'))
        missed = m


def newest_log():
    logs = glob.glob(os.path.join(LOGDIR, 'player-*.log'))
    return max(logs, key=os.path.getmtime) if logs else None


def fmt_pos(s):
    return '--:--' if s is None else time.strftime('%H:%M:%S', time.gmtime(s))


def player_loop():
    current = newest_log()
    gen = follow(current) if current else None   # existing log: only new lines
    missed = beam = None
    media = None
    media_at = None
    title = ''
    while True:
        n = newest_log()
        if n and n != current:
            current = n
            gen = follow(n, start_at_end=False)
            missed = beam = None
            title = ''
            out(f'--- following {os.path.basename(n)}')
        if not gen:
            time.sleep(1)
            continue
        line = next(gen)
        if line is None:
            time.sleep(0.2)
            continue
        if line.startswith('# file:'):
            title = os.path.basename(line[7:].strip())
            out(f'file: {title}')
        elif line.startswith('# ui:') and 'beam off' in line:
            now = time.time()
            pos = media + (now - media_at) if media is not None else None
            out(f'BEAM OFF at {fmt_pos(pos)} in {title or "?"}: {line[5:].strip()}')
            for p in context(now):
                out('    ' + p)
        elif line.startswith('event=load') or line.startswith('event=media'):
            m = re.search(r'path="([^"]+)"', line)
            if m:
                title = os.path.basename(m.group(1))
        elif line.startswith('{'):
            try:
                d = json.loads(line)
            except ValueError:
                continue
            ev = d.get('event')
            if ev == 'av_sync' and d.get('media_s') is not None:
                media, media_at = d['media_s'], time.time()
            elif ev == 'present':
                m, b = d.get('Missed'), d.get('Beam')
                now = time.time()
                if missed is not None and m is not None and m > missed:
                    pos = media + (now - media_at) if media is not None else None
                    out(f'miss +{m - missed} (total {m}) beam {"on" if b else "off"} at {fmt_pos(pos)} in {title or "?"}')
                    for p in context(now):
                        out('    ' + p)
                if beam is True and b is False:
                    out('beam went off')
                elif beam is False and b is True:
                    out('beam on')
                missed, beam = m, b


def main():
    os.makedirs(os.path.dirname(OUT), exist_ok=True)
    out('=== miss_watch started (reads player log, KWin DP-1 CSV, user journal)')
    threading.Thread(target=journal_thread, daemon=True).start()
    threading.Thread(target=kwin_thread, daemon=True).start()
    threading.Thread(target=timing_thread, daemon=True).start()
    player_loop()


if __name__ == '__main__':
    main()
