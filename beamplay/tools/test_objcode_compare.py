#!/usr/bin/env python3
"""Checkout selection regressions: python3 -I tools/test_objcode_compare.py."""
import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch


SPEC = importlib.util.spec_from_file_location('objcode_compare', Path(__file__).with_name('objcode_compare.py'))
compare = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(compare)


class CheckoutSelection(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name) / 'script-checkout'
        self.other = Path(self.temp.name) / 'caller-checkout'
        for root in (self.root, self.other):
            root.mkdir()
            self.git(root, 'init', '-q')
            (root / 'source.c').write_text('before\n')
            self.git(root, 'add', 'source.c')
            self.git(root, '-c', 'user.name=Test Author', '-c', 'user.email=test@example.invalid',
                     'commit', '-qm', 'fixture')
        self.script = self.root / 'beamplay/tools/objcode_compare.py'
        self.script.parent.mkdir(parents=True)
        self.script.write_text(Path(compare.__file__).read_text())

    @staticmethod
    def git(root, *args):
        return subprocess.check_output(['git', '-C', str(root), *args], text=True).strip()

    def test_after_comes_from_script_when_caller_is_another_checkout(self):
        (self.root / 'source.c').write_text('after\n')
        # Patch only the caller's cwd; all git commands must override it.
        original_run = compare.run
        with patch.object(compare, '__file__', str(self.script)), patch.object(
                compare, 'run', side_effect=lambda argv, **kw: original_run(argv, cwd=self.other, **kw)):
            self.assertEqual(compare.comparison_root('HEAD'), self.root)

    def test_identical_commit_and_tree_ids_are_rejected(self):
        for revision in ('HEAD', self.git(self.root, 'rev-parse', 'HEAD^{tree}')):
            with self.subTest(revision=revision), patch.object(compare, '__file__', str(self.script)):
                with self.assertRaisesRegex(ValueError, 'same tracked tree'):
                    compare.comparison_root(revision)

    def test_staged_change_at_head_is_a_distinct_tree(self):
        (self.root / 'source.c').write_text('after\n')
        self.git(self.root, 'add', 'source.c')
        with patch.object(compare, '__file__', str(self.script)):
            self.assertEqual(compare.comparison_root('HEAD'), self.root)

    def test_cli_rejects_self_comparison_before_reading_log_or_creating_output(self):
        out = Path(self.temp.name) / 'proof'
        result = subprocess.run(['python3', '-I', str(self.script), 'HEAD',
                                 '--log', 'missing.log', '--out', str(out)],
                                cwd=self.other, text=True, capture_output=True)
        self.assertEqual(result.returncode, 2)
        self.assertIn('same tracked tree', result.stderr)
        self.assertFalse(out.exists())


if __name__ == '__main__':
    unittest.main()
