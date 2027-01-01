#!/usr/bin/env python3
"""Refresh the stable input manifest before using Go's picture test cache.

Go cannot see FFmpeg's native file reads or clips outside the module. Write
only when content changes, so unchanged runs can reuse the same Go result.
Native C library changes still require `go test -a -count=1` (Go's cgo cache).
"""
import hashlib
import json
import os
from pathlib import Path
import subprocess

MODULE = Path(__file__).resolve().parents[1]
MANIFEST = MODULE / '.cache' / 'picture-test-inputs.json'


def digest(path):
    with path.open('rb') as source:
        return hashlib.file_digest(source, 'sha256').hexdigest()


def refresh():
    clips = MODULE.parent / 'phase0' / 'clips'
    inputs = {
        'clips': {p.name: digest(p) for p in sorted(clips.glob('*')) if p.is_file()},
        'ffmpeg': subprocess.check_output(['ffmpeg', '-version'], text=True),
        'libraries': subprocess.check_output([
            'pkg-config', '--modversion', 'libavformat', 'libavcodec', 'libavutil',
            'libavfilter', 'libplacebo', 'sdl3', 'vulkan'], text=True),
        'native_environment': {k: v for k, v in sorted(os.environ.items())
                               if k.startswith(('VK_', 'MESA_', 'RADV_', 'AMD_', 'DRI_', 'LIBGL_', 'LD_', 'LIBPLACEBO_'))},
        'vulkan': {},
    }
    for path in sorted(Path('/usr/share/vulkan/icd.d').glob('*.json')):
        # A driver file that names no library, or a library that is not
        # installed, is recorded as such: it must not abort the check.
        entry = {'json': digest(path), 'library': 'unreadable'}
        try:
            library = Path(json.loads(path.read_text())['ICD']['library_path'])
            if not library.is_absolute():
                library = Path('/usr/lib') / library
            entry['library'] = digest(library)
        except (OSError, ValueError, KeyError, TypeError):
            pass
        inputs['vulkan'][path.name] = entry
    data = (json.dumps(inputs, indent=2, sort_keys=True) + '\n').encode()
    if not MANIFEST.exists() or MANIFEST.read_bytes() != data:
        MANIFEST.parent.mkdir(parents=True, exist_ok=True)
        temporary = MANIFEST.with_suffix('.tmp')
        temporary.write_bytes(data)
        temporary.replace(MANIFEST)
        print('picture inputs changed: next picture test must run')


if __name__ == '__main__':
    refresh()
