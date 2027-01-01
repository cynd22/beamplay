#!/usr/bin/env python3
"""The full check's quiet stage: which marked tests to rerun, and proof they ran.

A test that calls testenv.QuietMachine skips itself in the gate's busy stage
(BEAMPLAY_QUIET_LATER=1) with testenv.QuietReason. This reads those skips
from `go test -json` logs, so nothing is selected by searching source text.

  quiet_tests.py list LOG...                 one line per package: PKG REGEX
  quiet_tests.py check BUSY... -- QUIET...   fail unless every deferred test
                                             ran in the quiet logs
"""
import json
import re
import sys

REASON = 'BEAMPLAY_QUIET_LATER=1'


def events(paths):
    for path in paths:
        with open(path, encoding='utf-8', errors='replace') as source:
            for line in source:
                if line.startswith('{'):
                    try:
                        yield json.loads(line)
                    except ValueError:
                        pass


def deferred(paths):
    """(package, top-level test) pairs that skipped themselves for later."""
    output, skipped = {}, set()
    for e in events(paths):
        key = (e.get('Package', ''), e.get('Test'))
        if e.get('Action') == 'output' and key[1]:
            output.setdefault(key, []).append(e.get('Output', ''))
        if e.get('Action') == 'skip' and key[1]:
            skipped.add(key)
    return {(pkg, test.split('/')[0]) for pkg, test in skipped
            if REASON in ''.join(output.get((pkg, test), []))}


def main(argv):
    if len(argv) >= 2 and argv[0] == 'list':
        byPkg = {}
        for pkg, test in sorted(deferred(argv[1:])):
            byPkg.setdefault(pkg, []).append(re.escape(test))
        for pkg, tests in sorted(byPkg.items()):
            print('./' + pkg.removeprefix('beamplay/'), '^(' + '|'.join(tests) + ')$')
        return 0
    if len(argv) >= 3 and argv[0] == 'check' and '--' in argv:
        cut = argv.index('--')
        wanted = deferred(argv[1:cut])
        ran = {}
        for e in events(argv[cut + 1:]):
            if e.get('Test') and '/' not in e['Test'] and e.get('Action') in ('pass', 'fail', 'skip'):
                ran[(e['Package'], e['Test'])] = e['Action']
        still = deferred(argv[cut + 1:])
        missing = sorted(k for k in wanted if k not in ran or k in still)
        for pkg, test in missing:
            print(f'quiet stage: {pkg} {test} was deferred but never ran', file=sys.stderr)
        print(f'quiet stage: {len(wanted)} marked tests deferred from the busy stage, '
              f'{len(wanted) - len(missing)} ran alone')
        return 1 if missing else 0
    print(__doc__, file=sys.stderr)
    return 2


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
