#!/usr/bin/env python3
"""Small string/format gate fixtures: python3 -I tools/test_c_format.py."""
import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SPEC = importlib.util.spec_from_file_location('check_c_strings', Path(__file__).with_name('check_c_strings.py'))
strings = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(strings)
ESCAPE_PAIR = '"\\x1b"\n"b"'


class SearchableStrings(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        for name in strings.FILES:
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text('')
        self.kms = self.root / strings.KMS_FIXTURES
        self.kms.write_text(ESCAPE_PAIR)

    def test_required_escape_pair_is_the_only_exception(self):
        self.assertEqual(strings.check(self.root), [])
        self.kms.write_text('"\\x1bb"')
        self.assertIn('expected exactly one, found 0', '\n'.join(strings.check(self.root)))
        self.kms.write_text(ESCAPE_PAIR + ', ' + ESCAPE_PAIR)
        self.assertIn('expected exactly one, found 2', '\n'.join(strings.check(self.root)))

    def test_unrelated_split_and_same_pair_in_another_file_fail(self):
        native = self.root / strings.FILES[0]
        for source in ('"restart_required=true "\n"reason="', ESCAPE_PAIR):
            with self.subTest(source=source):
                native.write_text(source)
                self.assertIn('string literal split across lines', '\n'.join(strings.check(self.root)))

    def test_comments_escapes_and_characters_do_not_confuse_the_check(self):
        native = self.root / strings.FILES[0]
        native.write_text('/* "fake"\n"split" */\nchar c = \'"\';\n'
                          '// "also"\n// "fake"\nconst char *s = "a\\\"b" "c";')
        self.assertEqual(strings.check(self.root), [])
        native.write_text('"real" /* comment */\n"split"')
        self.assertEqual(len(strings.check(self.root)), 1)


class FormatterVersion(unittest.TestCase):
    def test_mismatched_major_warns_once_and_skips_formatter(self):
        with tempfile.TemporaryDirectory() as temp:
            formatter = Path(temp) / 'clang-format'
            formatter.write_text('#!/bin/sh\nif [ "$1" = --version ]; then\n'
                                 ' echo "clang-format version 22.0.0"\nelse\n exit 99\nfi\n')
            formatter.chmod(0o755)
            result = subprocess.run(['sh', str(strings.ROOT / 'scripts/check-c-format.sh')],
                                    env=dict(os.environ, PATH=temp + os.pathsep + os.environ['PATH']),
                                    text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stderr.splitlines(), [
                'warning: clang-format major 22 differs from 23; skipping C format check'])


if __name__ == '__main__':
    unittest.main()
