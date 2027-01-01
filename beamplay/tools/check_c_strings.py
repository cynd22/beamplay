#!/usr/bin/env python3
"""Keep the formatted native C strings searchable; no build or display needed."""
from pathlib import Path
import re


ROOT = Path(__file__).resolve().parents[1]
KMS_FIXTURES = 'internal/present/native_kms_fixtures.h'
FILES = ('internal/present/native.c', 'internal/present/native_drm.c',
         'internal/present/native_fixtures.h', 'internal/present/native_kms.h',
         KMS_FIXTURES, 'internal/present/native_kms_lifetime.c',
         'internal/present/native_private.h', 'internal/present/native_window.c',
         'internal/gpu/shim.c')
TOKEN = re.compile(r'//[^\n]*|/\*[\s\S]*?\*/|\'(?:\\.|[^\'\\])*\'|"(?:\\.|[^"\\])*"|\S')


def check(root=ROOT):
    errors = []
    escape_pairs = 0
    for name in FILES:
        source = (root / name).read_text()
        previous = None
        for token in TOKEN.finditer(source):
            if token[0].startswith(('//', '/*')):
                continue
            if token[0].startswith('"'):
                if previous is not None and '\n' in source[previous.end():token.start()]:
                    # One named exception: Escape followed by lowercase b in
                    # the TTY decoder fixture. Joining the C hex escape would
                    # swallow the b, changing the bytes from 0x1b, 'b' to 0xbb.
                    if (name == KMS_FIXTURES
                            and previous[0] == r'"\x1b"' and token[0] == '"b"'):
                        escape_pairs += 1
                    else:
                        line = source.count('\n', 0, previous.start()) + 1
                        errors.append(f'{name}:{line}: string literal split across lines')
                previous = token
            else:
                previous = None
    # Do not let the exception silently cover a different or additional pair.
    if escape_pairs != 1:
        errors.append(f'TTY Escape-plus-b pair: expected exactly one, found {escape_pairs}')
    return errors


if __name__ == '__main__':
    errors = check()
    if errors:
        raise SystemExit('\n'.join(errors))
