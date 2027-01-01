#!/usr/bin/env python3
"""Run the offscreen interface suite as N isolated processes (shards).

Why: the suite is about 3.5 minutes in one process and its test modules do
not share state, so splitting the modules over a few processes cuts the
wait without dropping a test.

Each shard is its own Python process with its own temporary HOME and
TMPDIR. `tests/helpers.py` is imported first in every shard, so each shard
also gets its own throwaway XDG data/config/cache/state/runtime folders, a
private console-unit folder and a session-bus address that leads nowhere,
exactly as in the single-process run. Modules are assigned whole (class and
module fixtures stay together) by a fixed greedy split over WEIGHTS, so the
same tree always gives the same shards.

The run fails unless every shard exits 0, every shard reports, every test it
loaded also finished, and the union of shard modules is exactly the set of
`tests/test_*.py` files. `--ids FILE` writes "test-id<TAB>result" for every
test so a run can be compared with another.

usage (from beamplay/): python3 -I tools/ui_suite.py [--shards N] [--ids FILE]
                         [--logs DIR] [MODULE ...]
With MODULEs (e.g. test_bar), only those run (the scoped check uses this).
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import time

UI = Path(__file__).resolve().parents[1] / 'ui'
TESTS = UI / 'tests'

# Seconds per module from the host run of 2026-11-25 (sum of test durations
# plus a little start-up). Only balance depends on these; a stale or missing
# entry cannot drop or add a test. Unlisted modules count DEFAULT_WEIGHT.
WEIGHTS = {
    'test_qml_menus': 24, 'test_overlay_qml': 24, 'test_render_bar': 17,
    'test_layout': 12, 'test_screenshot': 12, 'test_bar': 11.5,
    'test_overlay': 10, 'test_shader_editor': 9, 'test_config': 7,
    'test_menu_scroll': 7, 'test_source_strength_status': 6.5,
    'test_overhead': 5.5, 'test_qml_focus': 5.5, 'test_features': 5,
    'test_beam_restore': 4.5, 'test_source': 4, 'test_shader_lists': 4,
    'test_hotkey_capture': 3.5, 'test_shaders': 3, 'test_qml_features': 3,
    'test_session': 3, 'test_menus': 3, 'test_qml_teardown': 3, 'test_qml_smoke': 3,
}
DEFAULT_WEIGHT = 1.0

# Runs inside each shard. helpers first: it sets the throwaway XDG folders
# and offscreen Qt for the whole process before any test module imports Qt.
SHARD = r'''
import json, sys, time, unittest
sys.path.insert(0, "tests")
import helpers  # noqa: F401  (process-wide isolation, see helpers.py)
out, names = sys.argv[1], sys.argv[2:]

class Recorder(unittest.TextTestResult):
    def __init__(self, *a, **k):
        super().__init__(*a, **k)
        self.record = {}
        self._t = {}
    def startTest(self, test):
        self._t[test.id()] = time.monotonic()
        super().startTest(test)
    def _mark(self, test, what):
        tid = test.id()
        prev = self.record.get(tid)
        # an error in tearDown after a pass must not hide behind "ok"
        if prev in (None, "ok") or what in ("FAIL", "ERROR"):
            self.record[tid] = what
        if tid in self._t:
            self.record.setdefault("__dur__" + tid, round(time.monotonic() - self._t[tid], 3))
    def addSuccess(self, t): super().addSuccess(t); self._mark(t, "ok")
    def addFailure(self, t, e): super().addFailure(t, e); self._mark(t, "FAIL")
    def addError(self, t, e): super().addError(t, e); self._mark(t, "ERROR")
    def addSkip(self, t, r): super().addSkip(t, r); self._mark(t, "skip")
    def addExpectedFailure(self, t, e): super().addExpectedFailure(t, e); self._mark(t, "xfail")
    def addUnexpectedSuccess(self, t): super().addUnexpectedSuccess(t); self._mark(t, "FAIL")
    def addSubTest(self, t, sub, e):
        super().addSubTest(t, sub, e)
        if e is not None:
            self._mark(t, "FAIL")

suite = unittest.TestLoader().loadTestsFromNames(names)
def ids(s):
    for t in s:
        if isinstance(t, unittest.TestSuite):
            yield from ids(t)
        else:
            yield t.id()
loaded = sorted(ids(suite))
result = unittest.TextTestRunner(verbosity=1, resultclass=Recorder).run(suite)
rec = {k: v for k, v in result.record.items() if not k.startswith("__dur__")}
dur = {k[7:]: v for k, v in result.record.items() if k.startswith("__dur__")}
with open(out, "w") as f:
    json.dump({"loaded": loaded, "results": rec, "durations": dur,
               "ok": result.wasSuccessful()}, f)
sys.exit(0 if result.wasSuccessful() else 1)
'''


def modules():
    return sorted(p.stem for p in TESTS.glob('test_*.py'))


def split(names, shards):
    """Greedy longest-first; ties broken by name so the split is fixed."""
    bins = [[0.0, i, []] for i in range(shards)]
    for name in sorted(names, key=lambda n: (-WEIGHTS.get(n, DEFAULT_WEIGHT), n)):
        target = min(bins, key=lambda b: (b[0], b[1]))
        target[0] += WEIGHTS.get(name, DEFAULT_WEIGHT)
        target[2].append(name)
    return [(w, sorted(names)) for w, _, names in bins if names]


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--shards', type=int, default=int(os.environ.get('BEAMPLAY_UI_SHARDS', '3')))
    parser.add_argument('--ids', help='write every test id and its result here')
    parser.add_argument('--logs', help='keep each shard log in this folder')
    parser.add_argument('names', nargs='*', help='test modules (default: all tests/test_*.py)')
    args = parser.parse_args()
    every = modules()
    names = args.names or every
    unknown = sorted(set(n.split('.')[0] for n in names) - set(every))
    if unknown:
        print('ui_suite: no such test module: ' + ', '.join(unknown), file=sys.stderr)
        return 2
    plan = split(names, max(1, args.shards))
    # A stopped gate stops its shards too (the finally below kills them).
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))
    started = time.monotonic()
    work = Path(tempfile.mkdtemp(prefix='bp-ui-suite-'))
    procs = []
    try:
        for i, (weight, mods) in enumerate(plan):
            shard = work / f'shard{i}'
            for sub in ('home', 'tmp'):
                (shard / sub).mkdir(parents=True)
            env = dict(os.environ, HOME=str(shard / 'home'), TMPDIR=str(shard / 'tmp'),
                       QT_QPA_PLATFORM='offscreen')
            log = open(shard / 'log.txt', 'wb')
            proc = subprocess.Popen([sys.executable, '-I', '-c', SHARD, str(shard / 'result.json'), *mods],
                                    cwd=UI, env=env, stdout=log, stderr=subprocess.STDOUT)
            procs.append((i, weight, mods, shard, proc, log, time.monotonic()))
        ended = {}
        while len(ended) < len(procs):
            for i, *_, proc, log, t0 in procs:
                if i not in ended and proc.poll() is not None:
                    ended[i] = time.monotonic() - t0
            time.sleep(0.2)
        failed = []
        ids = {}
        for i, weight, mods, shard, proc, log, t0 in procs:
            code = proc.wait()
            log.close()
            took = ended[i]
            report = shard / 'result.json'
            problem = ''
            if code:
                problem = f'exit {code}'
            if not report.exists():
                problem = (problem + '; ' if problem else '') + 'no result file'
                data = {'loaded': [], 'results': {}}
            else:
                data = json.loads(report.read_text())
                unfinished = sorted(set(data['loaded']) - set(data['results']))
                if unfinished:
                    problem = (problem + '; ' if problem else '') + f'{len(unfinished)} loaded tests never finished'
            for tid, res in data['results'].items():
                if tid in ids:
                    problem = (problem + '; ' if problem else '') + f'{tid} ran in two shards'
                ids[tid] = res
            counts = {}
            for res in data['results'].values():
                counts[res] = counts.get(res, 0) + 1
            print(f'interface shard {i}: {len(mods)} modules, planned {weight:.0f} s, took {took:.1f} s, '
                  + ', '.join(f'{n} {k}' for k, n in sorted(counts.items())) + (f'  FAILED: {problem}' if problem else ''),
                  flush=True)
            if problem:
                failed.append(i)
                sys.stdout.flush()
                sys.stdout.buffer.write(b'----- shard %d output -----\n' % i + (shard / 'log.txt').read_bytes())
                sys.stdout.flush()
        covered = set(m for _, mods in plan for m in mods)
        if covered != set(names):
            print('ui_suite: modules not assigned: ' + ', '.join(sorted(set(names) - covered)), file=sys.stderr)
            failed.append(-1)
        if args.ids:
            Path(args.ids).write_text(''.join(f'{t}\t{r}\n' for t, r in sorted(ids.items())))
        if args.logs:
            dest = Path(args.logs)
            dest.mkdir(parents=True, exist_ok=True)
            for i, *_ in procs:
                shutil.copy(work / f'shard{i}' / 'log.txt', dest / f'ui-shard{i}.log')
                if (work / f'shard{i}' / 'result.json').exists():
                    shutil.copy(work / f'shard{i}' / 'result.json', dest / f'ui-shard{i}.json')
        total = {}
        for res in ids.values():
            total[res] = total.get(res, 0) + 1
        print(f'Interface suite: {len(ids)} tests in {len(plan)} processes, '
              + ', '.join(f'{n} {k}' for k, n in sorted(total.items()))
              + f'; {time.monotonic() - started:.1f} s; ' + ('FAILED' if failed else 'OK'), flush=True)
        return 1 if failed else 0
    finally:
        for _, _, _, _, proc, log, _ in procs:
            if proc.poll() is None:
                proc.kill()
                proc.wait()
            log.close()
        shutil.rmtree(work, ignore_errors=True)


if __name__ == '__main__':
    sys.exit(main())
