#!/usr/bin/env python3
"""Set (or show) one key in several shader files at once, keeping comments.

    tools/shader_set.py black_lift 0.2                 # all test480-* shaders
    tools/shader_set.py black_lift                     # just show current values
    tools/shader_set.py halation 0.15 --files '~/.config/beamplay/shaders/*.toml'
    tools/shader_set.py black_lift 0.2 --dry-run

Edits `key = value` in place (adds the line if missing). Base presets under
beamplay/presets/ are refused unless --allow-base. Each edited file is checked
with `beamplay config get --json --config FILE`. If the player rejects it, the
file is put back as it was. Shaders already on screen reload when you switch
to them again (another shader, then back).
"""
import argparse
import glob
import os
import re
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
BEAMPLAY = os.path.join(os.path.dirname(HERE), "beamplay")
PRESETS = os.path.join(os.path.dirname(HERE), "presets")
CFG = os.environ.get("XDG_CONFIG_HOME") or os.path.expanduser("~/.config")
DEFAULT_GLOB = os.path.join(CFG, "beamplay", "shaders", "test480-*.toml")


def line_re(key):
    return re.compile(r"^(\s*)" + re.escape(key) + r"(\s*)=(\s*)([^#\n]*?)(\s*(#.*)?)$")


def current(text, key):
    r = line_re(key)
    for ln in reversed(text.splitlines()):
        m = r.match(ln)
        if m:
            return m.group(4).strip()
    return None


def set_key(text, key, value):
    r = line_re(key)
    lines = text.splitlines()
    # The player uses the last assignment, including in hand-edited shaders.
    last = next((i for i in range(len(lines) - 1, -1, -1) if r.match(lines[i])), None)
    out = []
    for i, ln in enumerate(lines):
        m = r.match(ln)
        if i == last:
            ln = f"{m.group(1)}{key}{m.group(2)}={m.group(3)}{value}{m.group(5) or ''}"
        out.append(ln)
    if last is None:
        out.append(f"{key} = {value}")
    return "\n".join(out) + "\n"


def valid(path):
    if not os.access(BEAMPLAY, os.X_OK):
        return True, "player binary not built; not checked"
    p = subprocess.run([BEAMPLAY, "config", "get", "--json", "--config", path],
                       capture_output=True, text=True, timeout=30)
    return p.returncode == 0, p.stderr.strip()


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("key")
    ap.add_argument("value", nargs="?", help="omit to show current values")
    ap.add_argument("--files", default=DEFAULT_GLOB, help=f"glob (default {DEFAULT_GLOB})")
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--allow-base", action="store_true", help="also edit files under beamplay/presets/")
    if len(sys.argv) == 1:
        ap.print_usage()
        matches = sorted(glob.glob(DEFAULT_GLOB))
        print(f"Default shader search: {DEFAULT_GLOB} ({len(matches)} files found)")
        print("Pass a key and optionally a value; choose your own files with:")
        print("  shader_set.py black_lift --files '/path/to/shaders/*.toml'")
        return
    a = ap.parse_args()

    files = sorted(glob.glob(os.path.expanduser(a.files)))
    if not files:
        if a.files == DEFAULT_GLOB:
            ap.print_usage(sys.stderr)
            sys.exit(f"no files match {a.files}\nPass your own glob with --files '/path/to/shaders/*.toml'")
        sys.exit(f"no files match {a.files}")
    bad = 0
    for f in files:
        name = os.path.basename(f)
        text = open(f).read()
        old = current(text, a.key)
        if a.value is None:
            print(f"{name:40} {a.key} = {old if old is not None else '(unset)'}")
            continue
        if os.path.realpath(f).startswith(os.path.realpath(PRESETS) + os.sep) and not a.allow_base:
            print(f"{name:40} skipped: base preset (use --allow-base)")
            continue
        new = set_key(text, a.key, a.value)
        if new == text:
            print(f"{name:40} unchanged ({a.key} = {old})")
            continue
        if a.dry_run:
            print(f"{name:40} would set {a.key}: {old} -> {a.value}")
            continue
        with open(f, "w") as fh:
            fh.write(new)
        ok, msg = valid(f)
        if not ok:
            with open(f, "w") as fh:
                fh.write(text)
            print(f"{name:40} REJECTED, restored: {msg}")
            bad += 1
        else:
            print(f"{name:40} {a.key}: {old} -> {a.value}")
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    main()
