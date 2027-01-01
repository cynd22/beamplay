#!/usr/bin/env python3
"""Selection regressions: synthetic change lists, no GPU or Qt imports."""
import fnmatch
import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('scoped_check', Path(__file__).with_name('scoped_check.py'))
S = importlib.util.module_from_spec(spec)
spec.loader.exec_module(S)

GRAPH = {
    'internal/clock': set(),
    'internal/pipeline': {'internal/clock'},
    'internal/player/plan': {'internal/clock', 'internal/config'},
    'internal/player': {'internal/pipeline', 'internal/player/plan', 'internal/picture', 'internal/player/control'},
    'cmd/beamplay': {'internal/player'},
    'internal/config': set(),
    'internal/crt': {'shaders'},
    'internal/calibration': set(),
    'internal/gpu': {'shaders'},
    'internal/picture': {'internal/gpu'},
    'shaders': set(),
    'internal/player/control': set(),
    'internal/unrelated': set(),
}
PYGRAPH = {'beamplay_ui.leaf': set(), 'beamplay_ui.consumer': {'beamplay_ui.leaf'},
           'test_leaf': {'beamplay_ui.consumer'}, 'test_other': set(), 'helpers': set(),
           'beamplay_ui.player_client': set()}
PYFILES = {S.UI + 'beamplay_ui/leaf.py': 'beamplay_ui.leaf',
           S.UI + 'tests/test_leaf.py': 'test_leaf', S.UI + 'tests/helpers.py': 'helpers',
           S.UI + 'beamplay_ui/player_client.py': 'beamplay_ui.player_client'}


class Selection(unittest.TestCase):
    def plan(self, *paths):
        return S.select(paths, GRAPH, PYGRAPH, PYFILES)

    def test_table(self):
        clock = {'internal/clock', 'internal/pipeline', 'internal/player/plan',
                 'internal/player', 'cmd/beamplay'}
        cases = [
            ('clock', ['beamplay/internal/clock/rate.go'], clock, set(), False),
            ('deleted', ['beamplay/internal/clock/deleted.go'], clock, set(), False),
            ('testdata', ['beamplay/internal/clock/testdata/input.json'], clock, set(), False),
            ('UI leaf', [S.UI + 'beamplay_ui/leaf.py'], set(), {'test_leaf'}, False),
            ('UI test', [S.UI + 'tests/test_leaf.py'], set(), {'test_leaf'}, False),
            ('helper', [S.UI + 'tests/helpers.py'], set(), {'test_leaf', 'test_other'}, False),
            ('protocol', [S.UI + 'beamplay_ui/player_client.py'], set(), {'test_leaf', 'test_other'}, False),
            ('QML', [S.UI + 'beamplay_ui/qml/Leaf.qml'], set(), {'test_leaf', 'test_other'}, False),
            ('ordinary docs', ['README.md', 'docs/kms.md'], set(), set(), False),
            ('settings docs', ['docs/settings.md'], {'internal/config'}, set(), False),
            ('feature docs', ['docs/features.md'], {'internal/crt'}, set(), False),
            ('module', ['beamplay/go.mod'], set(GRAPH), {'test_leaf', 'test_other'}, True),
            ('script', ['beamplay/scripts/check.sh'], set(GRAPH), {'test_leaf', 'test_other'}, True),
            ('unknown', ['mystery.bin'], set(GRAPH), {'test_leaf', 'test_other'}, True),
            ('new package', ['beamplay/newpackage/new.go'], set(GRAPH), {'test_leaf', 'test_other'}, True),
            ('empty', [], set(), set(), False),
        ]
        for name, paths, packages, ui, fallback in cases:
            with self.subTest(name=name):
                result = self.plan(*paths)
                self.assertEqual(result['packages'], packages)
                self.assertEqual(result['ui'], ui)
                self.assertEqual(result['fallback'], fallback)

    def test_shader_readers(self):
        for path in ['beamplay/shaders/beam.glsl', 'beamplay/shaders/output.feature']:
            with self.subTest(path=path):
                result = self.plan(path)
                self.assertTrue({'shaders', 'internal/crt', 'internal/calibration', 'internal/gpu',
                                 'internal/picture', 'internal/player', 'cmd/beamplay'} <= result['packages'])
                self.assertNotIn('internal/unrelated', result['packages'])

    def test_presets_and_example(self):
        for path in ['beamplay/presets/sd480.toml', 'beamplay/config.example.toml']:
            result = self.plan(path)
            self.assertTrue({'internal/config', 'internal/player/plan', 'internal/picture',
                             'internal/player'} <= result['packages'])
            self.assertEqual(result['ui'], {'test_leaf', 'test_other'})

    def test_docs_filter_does_not_hide_code_tests(self):
        result = self.plan('docs/settings.md')
        self.assertEqual(result['filters']['internal/config'], {'TestSettingsReferenceIsCurrent'})
        for path in ['beamplay/internal/config/keys.go', 'beamplay/go.mod']:
            result = self.plan(path, 'docs/settings.md')
            self.assertFalse(result['filters'].get('internal/config'))

    def test_install_guide_runs_package_check(self):
        self.assertFalse(S.prose_only('docs/install.md'))
        self.assertTrue(self.plan('docs/install.md')['install'])

    def test_docs_use_checkout_only(self):
        from unittest.mock import patch
        with tempfile.TemporaryDirectory() as temp, patch.object(S, 'ROOT', Path(temp)):
            subprocess.run(['git', 'init', '-q'], cwd=temp, check=True)
            (S.ROOT / 'file.go').write_text('package demo\n')
            doc = S.ROOT / 'new guide.md'
            doc.write_text('[source](file.go#intro) `file.go:1`')
            with patch('shutil.which', return_value=None):
                S.doc_checks()
            doc.write_text('[missing](gone.md) `file.go:2`')
            with self.assertRaisesRegex(RuntimeError, 'gone.md') as problem:
                S.doc_checks()
            self.assertIn('file.go:2', str(problem.exception))

    def test_prose_fast_path_list(self):
        for path in ['README.md', 'TESTING.md', 'docs/kms.md', 'docs/media/bar-facts.md',
                     'reviews/2026-11-25-faster-check.md', 'reviews/2026-11-12-lottes-fade/notes.md',
                     'beamplay/README.md', 'beamplay/ui/PROTOCOL.md']:
            self.assertTrue(S.prose_only(path), path)
        for path in ['docs/settings.md', 'docs/features.md', 'docs/shader-features.md',
                     'beamplay/internal/crt/testdata/README.md', 'beamplay/internal/gpu/testdata/flash-shapes.md',
                     'beamplay/presets/README.md', 'beamplay/presets/SUGGESTED.md',
                     'beamplay/shaders/reference/README.md', 'beamplay/internal/new/README.md',
                     'docs/img/library.png', 'reviews/2026-11-12-lottes-fade/worked-example.out.txt',
                     'docs/sub/deeper/x.md', 'testclips/MANIFEST.md', 'README.txt', 'mystery.bin']:
            self.assertFalse(S.prose_only(path), path)

    def test_prose_path_is_decided_before_the_go_graph(self):
        """go list fails where modules or native libraries are missing; a
        prose-only change must not need it. A mixed change still does."""
        from unittest import mock
        import contextlib
        import io
        def no_graph():
            raise RuntimeError('go graph loaded')
        with mock.patch.object(S, 'go_graph', no_graph), mock.patch('sys.argv',
                ['scoped_check.py', '--plan', '--files', 'README.md', 'docs/kms.md']), \
                contextlib.redirect_stdout(io.StringIO()) as out:
            self.assertEqual(S.main(), 0)
        self.assertIn('Docs-only fast path', out.getvalue())
        with mock.patch.object(S, 'go_graph', no_graph), mock.patch('sys.argv',
                ['scoped_check.py', '--plan', '--files', 'README.md', 'beamplay/internal/clock/rate.go']), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(S.main(), 1)

    def test_no_code_reads_a_prose_file(self):
        """A string literal naming a fast-path file in code means something
        reads it: give it a DOC_TESTS entry or take it off PROSE_GLOBS."""
        import re
        literal = re.compile(r'"([^"\n]*\.md)"|\'([^\'\n]*\.md)\'|`([^`]*\.md)`')
        offenders = []
        for folder in (S.MODULE, S.ROOT / 'tools'):
            for path in folder.rglob('*'):
                if path.suffix not in {'.go', '.py', '.sh', '.qml', '.js'} or '.cache' in path.parts:
                    continue
                if path.name in {'test_scoped_check.py', 'scoped_check.py'}:
                    continue  # the list itself and its tests
                for m in literal.finditer(path.read_text(errors='replace')):
                    named = next(g for g in m.groups() if g)
                    # A glob ("../../docs/*.md") is compared part by part
                    # with the tail of each file; "../" and "./" never match.
                    tail = [part for part in named.split('/') if part not in ('', '.', '..')]
                    for full in self.prose_files():
                        parts = Path(full).parts
                        if (len(tail) <= len(parts) and S.prose_only(full) and
                                all(fnmatch.fnmatchcase(a, b) for a, b in zip(parts[-len(tail):], tail))):
                            offenders.append(f'{path.relative_to(S.ROOT)} names {full}')
                if path.suffix == '.go' and re.search(r'//go:embed[^\n]*\.md', path.read_text(errors='replace')):
                    offenders.append(f'{path.relative_to(S.ROOT)} embeds Markdown')
        self.assertEqual(offenders, [])

    def prose_files(self):
        return subprocess.run(['git', 'ls-files', '*.md'], cwd=S.ROOT, check=True,
                              capture_output=True, text=True).stdout.split()

    def test_protocol_go_and_config(self):
        for path in ['beamplay/internal/player/control/protocol.go', 'beamplay/internal/config/keys.go',
                     'beamplay/internal/player/control_loop.go']:
            self.assertEqual(self.plan(path)['ui'], {'test_leaf', 'test_other'})

    def test_file_readers_outside_import_graph(self):
        for path in ['beamplay/internal/calibration/pattern.go', 'beamplay/internal/gpu/shim.c',
                     'beamplay/internal/gpu/uniforms_gen.h']:
            self.assertIn('internal/crt', self.plan(path)['packages'])

    def test_test_imports_reverse_closure(self):
        self.assertEqual(S.closure({'dep'}, {'dep': set(), 'testconsumer': {'dep'}}),
                         {'dep', 'testconsumer'})

    def test_import_scan(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            (root / 'beamplay_ui').mkdir()
            (root / 'tests').mkdir()
            for name, text in {
                'beamplay_ui/__init__.py': '', 'beamplay_ui/leaf.py': '',
                'beamplay_ui/consumer.py': 'from . import leaf\nfrom .leaf import value\n',
                'tests/test_leaf.py': 'from beamplay_ui import consumer as C\n',
                'tests/test_other.py': 'import unittest\n',
                'tests/test_player_client.py': 'import unittest\n',
                'tests/test_protocol.py': 'import unittest\n',
            }.items():
                (root / name).write_text(text)
            graph, files = S.python_graph(root)
            result = S.select([S.UI + 'beamplay_ui/leaf.py'], {}, graph, files)
            self.assertEqual(result['ui'], {'test_leaf', 'test_player_client'})
            self.assertIn('beamplay_ui.leaf', graph['beamplay_ui.consumer'])

    def test_merge_base_dirty_and_untracked(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            def git(*args):
                return subprocess.run(['git', '-C', d, *args], check=True, capture_output=True)
            git('init', '-b', 'master')
            git('config', 'user.name', 'Test')
            git('config', 'user.email', 'test@example.invalid')
            (root / 'beamplay').mkdir()
            (root / 'beamplay/a.go').write_text('base')
            git('add', '.')
            git('commit', '-m', 'base')
            git('checkout', '-b', 'feature')
            (root / 'beamplay/a.go').write_text('committed')
            git('commit', '-am', 'feature')
            # Master advances independently: its new files must not be selected.
            git('checkout', 'master')
            (root / 'master-only').write_text('master')
            git('add', 'master-only')
            git('commit', '-m', 'advance')
            git('checkout', 'feature')
            (root / 'staged').write_text('staged')
            git('add', 'staged')
            (root / 'dirty').write_text('dirty')
            # Unstaged rename: diff must retain both owners, even with rename detection on.
            (root / 'beamplay/a.go').rename(root / 'beamplay/renamed.go')
            git('add', 'beamplay/renamed.go')
            old_module, old_root = S.MODULE, S.ROOT
            try:
                S.MODULE, S.ROOT = root / 'beamplay', root
                self.assertEqual(S.changed_files('master'), ['beamplay/a.go', 'beamplay/renamed.go', 'dirty', 'staged'])
            finally:
                S.MODULE, S.ROOT = old_module, old_root


if __name__ == '__main__':
    unittest.main()
