#!/usr/bin/env python3
"""Conservative changed-file check. Paths in the plan are repository-relative.

The Go graph includes test imports. Non-imported file readers are recorded
below, with their source locations; unknown inputs widen the check.
"""
import argparse
import ast
import json
import os
import re
from pathlib import Path
import subprocess
import sys
import tempfile
import time

MODULE = Path(__file__).resolve().parents[1]
ROOT = MODULE.parent
UI = 'beamplay/ui/'
INSTALL_GUIDE = 'docs/install.md'
DOC_TESTS = {
    'docs/settings.md': ('internal/config', 'TestSettingsReferenceIsCurrent'),
    'docs/features.md': ('internal/crt', 'TestGeneratedArtifactsCurrent'),
    'docs/shader-features.md': ('internal/crt', 'TestGeneratedArtifactsCurrent'),
    'CHANGELOG.md': ('cmd/beamplay', 'TestReleaseVersionAgrees'),
}

# Prose fast path: Markdown that no test, generator or tool reads, by place.
# A change made only of these runs the documentation checks and nothing else,
# decided before the Go import graph loads. Not on it: generated documents
# (DOC_TESTS), anything under a testdata folder, presets/ (tests hash every
# file there), shaders/ (embedded) and any other folder. test_scoped_check.py
# fails if a code file names one of these files in a string literal, so a new
# reader cannot slip past the list.
PROSE_GLOBS = (
    '*.md',                     # repository root: README, AGENTS, TESTING, ...
    'docs/*.md', 'docs/media/*.md',
    'reviews/*.md', 'reviews/*/*.md',
    'beamplay/README.md', 'beamplay/ui/README.md', 'beamplay/ui/PROTOCOL.md',
    'beamplay/internal/player/control/README.md',
)


def prose_only(path):
    """True for a file on the prose fast path (see PROSE_GLOBS)."""
    p = Path(path)
    return (p.suffix == '.md' and path not in DOC_TESTS and path != INSTALL_GUIDE
            and 'testdata' not in p.parts
            and any(p.match(g) and len(p.parts) == len(Path(g).parts) for g in PROSE_GLOBS))


def doc_checks():
    """The documentation checks: every page can be found, links resolve and
    cited file:line exist."""
    command(['python3', '-I', 'tools/test_docs_map.py'])
    # Include newly written guides and omit deleted ones. Use NUL separators
    # so a space in a filename does not turn one guide into two.
    names = command(['git', 'ls-files', '-z', '--cached', '--others', '--exclude-standard', '*.md'],
                    cwd=ROOT, capture_output=True).stdout
    links = re.compile(r'\[[^\]]*\]\(([^)#\s]+)(?:#[^)]*)?\)')
    citations = re.compile(r'`([\w./-]+\.[a-zA-Z]\w*):(\d+)(?:-(\d+))?`')
    status = re.compile(r'^#{1,6}\s.*\b(status|progress|live)\b', re.I)
    lengths = {}
    problems = []
    for name in sorted(set(filter(None, names.split(b'\0')))):
        rel = Path(os.fsdecode(name))
        doc = ROOT / rel
        if not doc.is_file() or {'reviews', '.beads', 'node_modules'}.intersection(rel.parts):
            continue  # dated reviews can cite removed files and old line numbers
        for n, line in enumerate(doc.read_text(errors='replace').splitlines(), 1):
            where = f'{rel}:{n}'
            for link in links.findall(line):
                if re.match(r'^[a-z]+:', link, re.I):
                    continue
                if not (doc.parent / link).exists():
                    problems.append(f'{where}: link to missing {link}')
            for path, start, end in citations.findall(line):
                source = ROOT / path
                if not source.is_file():
                    source = doc.parent / path
                if not source.resolve().is_relative_to(ROOT) or not source.is_file():
                    problems.append(f'{where}: missing source {path}')
                    continue
                if source not in lengths:
                    with source.open('rb') as data:
                        lengths[source] = sum(1 for _ in data)
                if not 1 <= int(start) <= int(end or start) <= lengths[source]:
                    problems.append(f'{where}: cites {path}:{end or start} ({lengths[source]} lines)')
            if rel.name == 'README.md' and status.match(line):
                problems.append(f'{where}: move progress updates out of the README')
    if problems:
        raise RuntimeError('\n'.join(problems))
    print('Documentation links and source lines checked.')


def command(args, **kwargs):
    kwargs.setdefault('cwd', MODULE)
    return subprocess.run(args, check=True, **kwargs)


def changed_files(base):
    merge = command(['git', 'merge-base', '--', base, 'HEAD'], capture_output=True).stdout.strip().decode()
    # No rename folding: both the old owner and new owner must be checked.
    tracked = command(['git', 'diff', '--no-renames', '--name-only', '-z', merge, '--'],
                      capture_output=True).stdout
    untracked = command(['git', 'ls-files', '--others', '--exclude-standard', '-z'],
                        cwd=ROOT, capture_output=True).stdout
    # git diff paths are root-relative; ls-files is run from the root too.
    return sorted(set(os.fsdecode(p) for p in (tracked + untracked).split(b'\0') if p))


def go_graph():
    raw = command(['go', 'list', '-deps', '-json', './...'], capture_output=True).stdout.decode()
    decoder = json.JSONDecoder()
    packages = {}
    while raw.strip():
        item, end = decoder.raw_decode(raw.lstrip())
        raw = raw.lstrip()[end:]
        if item.get('Module', {}).get('Path') == 'beamplay':
            name = item['ImportPath'].removeprefix('beamplay/')
            packages[name] = {p.removeprefix('beamplay/') for key in
                              ('Imports', 'TestImports', 'XTestImports') for p in item.get(key, [])}
    return packages


def closure(seeds, graph):
    result = set(seeds)
    while True:
        added = {name for name, imports in graph.items() if imports & result} - result
        if not added:
            return result
        result |= added


def python_graph(ui_dir):
    """Scan imports without importing Qt or executing any application code."""
    graph = {}
    files = {}
    for path in sorted(ui_dir.rglob('*.py')):
        if '__pycache__' in path.parts:
            continue
        rel = path.relative_to(ui_dir)
        module = '.'.join(rel.with_suffix('').parts)
        if rel.parts[0] == 'tests':
            module = '.'.join(rel.with_suffix('').parts[1:])
        if module.endswith('.__init__'):
            module = module.removesuffix('.__init__')
        files[UI + rel.as_posix()] = module
        imports = set()
        for node in ast.walk(ast.parse(path.read_text(), filename=str(path))):
            if isinstance(node, ast.Import):
                imports.update(alias.name for alias in node.names)
            elif isinstance(node, ast.ImportFrom):
                prefix = node.module or ''
                if node.level:
                    parent = module.split('.')[:-node.level]
                    prefix = '.'.join(parent + ([prefix] if prefix else []))
                imports.add(prefix)
                imports.update(prefix + '.' + alias.name if prefix else alias.name for alias in node.names)
        # Importing a submodule executes its package initializer as well.
        imports |= {'.'.join(p.split('.')[:i]) for p in list(imports)
                    for i in range(1, len(p.split('.')))}
        graph[module] = imports
    # These tests read application source by path rather than importing it:
    # test_player_client.ProtocolBoundary scans every Python module;
    # test_protocol.ProtocolContract scans overlay*.py status attributes.
    for module in files.values():
        if module.startswith('beamplay_ui.'):
            graph.get('test_player_client', set()).add(module)
            if module.startswith('beamplay_ui.overlay'):
                graph.get('test_protocol', set()).add(module)
    return graph, files


def select(paths, graph, pygraph, pyfiles):
    all_ui = {m for m in pygraph if m.startswith('test_')}
    plan = dict(packages=set(), ui=set(), filters={}, reasons=[], fallback=False,
                docs=any(p.endswith('.md') for p in paths), install=INSTALL_GUIDE in paths)

    def wider(reason):
        plan['fallback'] = True
        plan['packages'].update(graph)
        plan['ui'].update(all_ui)
        plan['reasons'].append(reason + ' -> all Go packages and interface tests (fallback)')

    for path in sorted(set(paths), key=lambda p: (p not in DOC_TESTS, p)):
        seeds = set()
        detail = ''
        if path in DOC_TESTS:
            package, test = DOC_TESTS[path]
            plan['packages'].add(package)
            plan['filters'].setdefault(package, set()).add(test)
            plan['reasons'].append(f'{path} -> {package}: {test} (reads this document)')
            continue
        if path == INSTALL_GUIDE:
            plan['reasons'].append(f'{path} -> scripts/test_check_deps.py (checks package commands)')
            continue
        if path.endswith('.md'):
            plan['reasons'].append(f'{path} -> no tests read this document')
            continue
        if path.startswith(UI):
            if path in pyfiles:
                module = pyfiles[path]
                affected = closure({module}, pygraph) & all_ui
                if (path.startswith(UI + 'tests/') and not module.startswith('test_') or
                        module in {'beamplay_ui.player_client', 'beamplay_ui.session',
                                   'beamplay_ui.config_metadata', 'beamplay_ui.paths',
                                   'beamplay_ui', 'beamplay_ui.__main__'}):
                    affected = all_ui
                    detail = 'shared helper or protocol boundary; '
                if not affected:
                    affected = all_ui
                    detail = 'no static consumers found; '
                plan['ui'].update(affected)
                plan['reasons'].append(f'{path} -> {detail}' + ', '.join(sorted(affected)))
            else:
                # QML types are loaded by engine URLs and context properties,
                # not Python imports. The import scan cannot prove isolation.
                plan['ui'].update(all_ui)
                plan['reasons'].append(f'{path} -> whole interface suite (QML/data/dynamic loading)')
            continue
        if path.startswith('beamplay/shaders/'):
            # shaders/embed.go; crt/shader_contract_test.go; calibration/decay_test.go.
            # gpu, picture and player tests render embedded shader outputs.
            seeds = {'shaders', 'internal/crt', 'internal/calibration',
                     'internal/gpu', 'internal/picture', 'internal/player'}
            detail = 'embedded shaders and file/render readers; '
        elif path.startswith('beamplay/presets/') or path == 'beamplay/config.example.toml':
            # config/{config,presets_snapshot}_test.go; player/{preset,wega_budget,
            # golden_render}_test.go; player/plan/plan_test.go; picture/pal_resample_test.go.
            seeds = {'internal/config', 'internal/player/plan', 'internal/player', 'internal/picture'}
            plan['ui'].update(all_ui)  # test_shaders.py REAL_PRESETS, shader list consumers.
            detail = 'preset/config readers (also whole interface suite); '
        elif path.startswith('beamplay/'):
            rel = Path(path.removeprefix('beamplay/'))
            if rel.parts[0] in {'scripts', 'tools'} or rel.name in {'go.mod', 'go.sum', 'go.work'}:
                wider(path)
                continue
            # Test data and native C/header inputs belong to their nearest Go package.
            for parent in rel.parents:
                if parent.as_posix() in graph:
                    seeds = {parent.as_posix()}
                    break
            if not seeds:
                wider(path)
                continue
            # crt/features_test.go also reads calibration source and gpu/shim.c.
            if path.startswith('beamplay/internal/calibration/') or path in {
                    'beamplay/internal/gpu/shim.c', 'beamplay/internal/gpu/uniforms_gen.h'}:
                seeds.add('internal/crt')
            # Conservative protocol coverage includes adapters that construct wire values.
            source = ROOT / path
            if ('internal/config' in seeds or 'internal/player/control' in seeds or
                    path.startswith('beamplay/internal/player/control') or
                    ('internal/player' in seeds and not source.exists()) or
                    (source.suffix == '.go' and source.exists() and 'control.' in source.read_text())):
                plan['ui'].update(all_ui)
                detail = 'config/protocol boundary (also whole interface suite); '
        else:
            wider(path)
            continue
        if seeds - graph.keys():
            wider(path + ' (owner absent from current Go graph)')
            continue
        affected = closure(seeds, graph)
        plan['packages'].update(affected)
        # An actual code/input change supersedes any docs-only test filter.
        for package in affected:
            plan['filters'][package] = set()
        plan['reasons'].append(path + ' -> ' + detail + ', '.join(sorted(affected)))
    if plan['fallback']:
        plan['filters'] = {}
    return plan


def run_plan(plan, graph, all_ui, cpu):
    for reason in plan['reasons']:
        print(reason, flush=True)
    if not plan['reasons']:
        print('No changed files.', flush=True)
    packages = sorted(plan['packages'])
    print('Selected Go packages: ' + (', '.join(packages) or 'none'), flush=True)
    print('Selected interface modules: ' + (', '.join(sorted(plan['ui'])) or 'none'), flush=True)
    try:
        # Selector regressions always run, even for an empty/docs-only selection.
        command(['python3', '-I', 'tools/test_scoped_check.py'])
        if plan['install']:
            command(['python3', '-I', 'scripts/test_check_deps.py',
                     'Dependencies.test_install_page_lists_the_same_packages'])
        if plan.get('docs'):
            doc_checks()
        if packages:
            command(['sh', 'scripts/check-deps.sh'])
            fixtures = ['t1_pq_steps.mkv', 't2_checker_1px.png', 't4_temporal_linearity_240.mkv',
                        't6_scanlines_480p.mkv', 'm_scroll_5994p.mkv', 'm_scroll_23976p.mkv',
                        'm_480i.mkv', 'm10_pq_nearblack.mkv']
            if not cpu:
                fixtures += ['grey_flat_160.mkv', 'a3_smpte_bars.mkv']
            if any(not (ROOT / 'phase0/clips' / f).exists() for f in fixtures):
                command(['sh', '../tools/phase0/make_patterns.sh', '../phase0/clips'])
            command(['python3', '-I', 'scripts/picture-test-inputs.py'])
            # Match the gate's format checks, including non-selected tracked Go files.
            tracked = command(['git', 'ls-files', '-z', '*.go'], capture_output=True).stdout
            files = [os.fsdecode(f) for f in tracked.split(b'\0') if f]
            if files:
                bad = command(['gofmt', '-l', *files], capture_output=True).stdout.decode()
                if bad:
                    raise RuntimeError('gofmt needed:\n' + bad)
            command(['sh', 'scripts/check-c-format.sh'])
            command(['python3', '-I', 'tools/test_objcode_compare.py'])
            command(['python3', '-I', 'tools/test_c_format.py'])
            args = ['./' + p for p in packages]
            command(['go', 'build', *args])
            command(['go', 'vet', *args])
            # Group packages by -run so docs-only selections run only their readers.
            groups = {}
            for p in packages:
                tests = plan['filters'].get(p, set())
                pattern = '^(' + '|'.join(sorted(tests)) + ')$' if tests else ''
                groups.setdefault(pattern, []).append('./' + p)
            if cpu:
                command(['python3', '-I', 'scripts/test_summarize_tests.py'])
            result = 0
            with tempfile.TemporaryDirectory(prefix='scoped-check-') as tmp:
                logs = []
                for race in (False, True):
                    log = Path(tmp) / ('race.jsonl' if race else 'plain.jsonl')
                    logs.append(str(log))
                    with log.open('wb') as output:
                        for pattern, selected in groups.items():
                            cmd = ['go', 'test', '-count=1', '-json'] + (['-race'] if race else [])
                            cmd += (['-run', pattern] if pattern else []) + selected
                            if subprocess.run(cmd, cwd=MODULE, stdout=output, stderr=subprocess.STDOUT).returncode:
                                result = 1
                if subprocess.run(['python3', '-I', 'scripts/summarize-tests.py', *logs], cwd=MODULE).returncode:
                    result = 1
            if result:
                raise RuntimeError('selected Go tests failed')
        if plan['ui'] and not cpu:
            command(['go', 'build', '-o', 'beamplay', './cmd/beamplay'])
            # The same isolated, sharded runner the full gate uses.
            command(['python3', '-I', 'tools/ui_suite.py', *sorted(plan['ui'])])
    finally:
        print('NOT run: Go packages: ' + (', '.join(sorted(set(graph) - set(packages))) or 'none'), flush=True)
        omitted_ui = all_ui if cpu else all_ui - plan['ui']
        print('NOT run: interface modules: ' + (', '.join(sorted(omitted_ui)) or 'none'), flush=True)
        if cpu:
            print('NOT run: GPU-device and local-socket Go tests; interface suite (--cpu-only).', flush=True)
        print('Scoped check only; --full is still required before merge.', flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--base', default='master')
    parser.add_argument('--cpu-only', action='store_true')
    parser.add_argument('--plan', action='store_true', help='print selection without running checks')
    parser.add_argument('--files', nargs='+', metavar='PATH',
                        help='select for these repository-relative paths instead of the git diff')
    args = parser.parse_args()
    started = time.monotonic()
    prose = False
    os.environ['SDL_AUDIO_DRIVER'] = 'dummy'
    os.environ['QT_QPA_PLATFORM'] = 'offscreen'
    if args.cpu_only:
        os.environ['BEAMPLAY_NO_GPU'] = '1'
    else:
        os.environ.pop('BEAMPLAY_NO_GPU', None)
    try:
        paths = sorted(set(args.files)) if args.files else changed_files(args.base)
        # Decide the prose fast path first: it must not need the Go graph
        # (go list fails when modules or native libraries are missing).
        if paths and all(prose_only(p) for p in paths):
            prose = True
            for path in paths:
                print(f'{path} -> prose: no test, generator or tool reads it', flush=True)
            print('Docs-only fast path: every changed file is on the prose list '
                  '(tools/scoped_check.py PROSE_GLOBS); running the documentation checks only.', flush=True)
            if not args.plan:
                command(['python3', '-I', 'tools/test_scoped_check.py'])
                doc_checks()
                print('NOT run: Go build, vet and tests; interface suite (no code or test input changed).', flush=True)
            return 0
        graph = go_graph()
        pygraph, pyfiles = python_graph(MODULE / 'ui')
        plan = select(paths, graph, pygraph, pyfiles)
        if args.plan:
            for reason in plan['reasons']:
                print(reason)
        else:
            run_plan(plan, graph, {m for m in pygraph if m.startswith('test_')}, args.cpu_only)
        return 0
    except (subprocess.CalledProcessError, RuntimeError, ValueError, OSError, SyntaxError) as error:
        print('Scoped check failed: ' + str(error), file=sys.stderr)
        return 1
    finally:
        what = ('docs-only fast path: the whole pre-merge check for a prose-only change' if prose
                else 'never a full check')
        print(f'Scoped check elapsed: {time.monotonic() - started:.1f} s ({what})', flush=True)


if __name__ == '__main__':
    sys.exit(main())
