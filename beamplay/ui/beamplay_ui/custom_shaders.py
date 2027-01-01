"""The user's own shaders: `$XDG_CONFIG_HOME/beamplay/shaders/*.toml`.

PROTOCOL.md section 4: the base shaders in `beamplay/presets/` are never
written by anything. Custom ones are what the player's `tune` save writes
(`{"cmd":"tune","action":"save","path":…,"name":…}`), a look-keys-only
preset whose first line is `# name: <name>` when a name was given.

  * Listed (Shaders ▸ Custom, above Suggested) by their `# name:` line, else
    the file stem; subfolders are listed too (their path relative to the
    shaders dir is the entry's `folder`; the menus group them by it); hidden
    files and folders (a leading dot) are not listed. A `# why:` line in the
    leading comments is the short description the menus show (base presets
    carry one too).
  * Duplicate (the shader editor's "Duplicate as custom…") copies any shader,
    base ones included, to a new `<slug>.toml` here with a `# name:` line,
    without user keys or `beam`; the source is only read.
  * Rename rewrites only the `# name:` line (the path stays, so folder
    memories pointing at it stay valid). Delete removes the file.
  * PENDING (`.unsaved.toml`, hidden) holds a tuned look saved on the way out
    of a player (Esc, a quit from fullscreen, moving to another file) before
    it has a name; the library window then asks for one and `finalize`
    moves it to `<slug>.toml`.

Plain Python; the QML-facing part is saver.ShaderSaver / shaders.py.
"""

import os
import re
import unicodedata
from pathlib import Path

from . import paths as P
from .config_metadata import FALLBACK
from .ui_config_policy import NEVER_COPIED

PENDING = ".unsaved.toml"
_NAME = re.compile(r"^\s*#\s*name:\s*(.*?)\s*$")
_WHY = re.compile(r"^\s*#\s*why:\s*(.*?)\s*$")
WHY_SCAN_LINES = 40         # how far into the leading comments read_why looks


def shaders_dir(root=None) -> Path:
    return Path(root) if root else P.custom_shaders_dir()


def read_name(path):
    """The `# name:` line (first comment lines only), or "" if none."""
    try:
        with open(path, encoding="utf-8", errors="replace") as f:
            for _ in range(5):
                line = f.readline()
                if not line:
                    break
                m = _NAME.match(line)
                if m:
                    return m.group(1)
                if line.strip() and not line.lstrip().startswith("#"):
                    break
    except OSError:
        pass
    return ""


def read_why(path):
    """The `# why:` line among the leading comment lines (a one-line
    description), or "" if none."""
    try:
        with open(path, encoding="utf-8", errors="replace") as f:
            for _ in range(WHY_SCAN_LINES):
                line = f.readline()
                if not line:
                    break
                m = _WHY.match(line)
                if m:
                    return m.group(1)
                if line.strip() and not line.lstrip().startswith("#"):
                    break
    except OSError:
        pass
    return ""


def title_of(path):
    return read_name(path) or Path(path).stem


def list_custom(root=None):
    """[{path, title, folder, why}] sorted by folder, then title (case-insensitive);
    folder is the subfolder relative to the shaders dir ("" at the top).
    Hidden files and folders are skipped; a symlinked folder is listed once."""
    d = shaders_dir(root)
    out = []
    seen = set()
    for dirpath, dirs, files in os.walk(d, followlinks=True):
        try:
            real = os.path.realpath(dirpath)
        except OSError:
            continue
        if real in seen:
            dirs[:] = []
            continue
        seen.add(real)
        # Real folders before symlinked ones, so a link to a folder inside
        # is the one skipped as already seen.
        dirs[:] = sorted((x for x in dirs if not x.startswith(".")),
                         key=lambda x: (os.path.islink(os.path.join(dirpath, x)), x))
        rel = os.path.relpath(dirpath, d)
        folder = "" if rel == "." else rel.replace(os.sep, "/")
        for n in files:
            if n.startswith(".") or not n.endswith(".toml"):
                continue
            p = Path(dirpath) / n
            if p.is_file():
                out.append({"path": str(p), "title": title_of(p), "folder": folder,
                            "why": read_why(p)})
    out.sort(key=lambda e: (e["folder"] != "", e["folder"].casefold(), e["title"].casefold(), e["path"]))
    return out


def is_custom(path, root=None):
    """A file in the custom shaders dir or one of its subfolders."""
    try:
        if not path:
            return False
        p, d = Path(path).resolve(), shaders_dir(root).resolve()
        return p != d and p.is_relative_to(d)
    except OSError:
        return False


def slugify(name):
    """A file stem for a shader name: lowercase ASCII, digits, '-'."""
    s = unicodedata.normalize("NFKD", str(name or "")).encode("ascii", "ignore").decode()
    s = re.sub(r"[^a-zA-Z0-9]+", "-", s).strip("-").lower()
    return s[:60].strip("-") or "shader"


def unique_path(name, root=None, keep=None):
    """`<slug>.toml` in the shaders dir, `<slug>-2.toml`… if taken (keep: a
    path that may be reused, e.g. the file being renamed)."""
    d = shaders_dir(root)
    base = slugify(name)
    n = 1
    while True:
        p = d / (f"{base}.toml" if n == 1 else f"{base}-{n}.toml")
        if not p.exists() or (keep and str(p) == str(keep)):
            return str(p)
        n += 1


def pending_path(root=None):
    return str(shaders_dir(root) / PENDING)


def set_name(path, name):
    """Write `# name: <name>` as the first line (replacing an existing one)."""
    name = " ".join(str(name).split())
    with open(path, encoding="utf-8", errors="replace") as f:
        lines = f.read().splitlines(keepends=True)
    head = f"# name: {name}\n"
    for i, line in enumerate(lines[:5]):
        if _NAME.match(line):
            lines[i] = head
            break
    else:
        lines.insert(0, head)
    tmp = str(path) + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        f.writelines(lines)
    os.replace(tmp, path)


def rename(path, name):
    """New display name; the file keeps its path. Returns the path."""
    if not name or not str(name).strip():
        raise ValueError("a shader needs a name")
    if not os.path.isfile(path):
        raise FileNotFoundError(path)
    set_name(path, name)
    return str(path)


def delete(path, root=None):
    if not is_custom(path, root):
        raise ValueError(f"not a custom shader: {path}")
    os.unlink(path)


def finalize(src, name, root=None):
    """Name the pending (or any) saved look and move it to `<slug>.toml`."""
    dst = unique_path(name, root)
    os.makedirs(os.path.dirname(dst), exist_ok=True)
    set_name(src, name)
    os.replace(src, dst)
    return dst


def dropped_keys(metadata=FALLBACK):
    return tuple(k.removesuffix(".*") for k in metadata.class_keys("user")) + tuple(NEVER_COPIED)


DROPPED_KEYS = dropped_keys()


def _line_key(line):
    """The key a `key = value` line sets ("" for none), a comment outside
    quotes stripped (like the player's parser)."""
    code, quoted, esc = line, False, False
    for i, ch in enumerate(line):
        if esc:
            esc = False
            continue
        if quoted and ch == "\\":
            esc = True
            continue
        if ch == '"':
            quoted = not quoted
        if ch == "#" and not quoted:
            code = line[:i]
            break
    k, eq, _ = code.partition("=")
    return k.strip() if eq else ""


def shader_text(text, dropped=None, metadata=FALLBACK):
    """A shader file's text without `# name:` and `# why:` lines (a copy gets
    its own name; the source's description stops fitting once it is edited),
    user-key lines (dotted `audio_device_offset."x"` too) and `beam`; every
    other line is kept."""
    dropped = dropped_keys(metadata) if dropped is None else dropped
    out = []
    table = ""
    for line in text.splitlines(keepends=True):
        s = line.strip()
        if s.startswith("[") and not s.startswith("[["):
            table = s.strip("[] \t").split(".")[0].strip('"')
        if table in dropped:
            continue
        if _NAME.match(line) or _WHY.match(line):
            continue
        k = _line_key(line).split(".")[0].strip('"')
        if k and k in dropped:
            continue
        out.append(line)
    return "".join(out)


def duplicate(src, name, root=None, metadata=FALLBACK):
    """Copy shader src (any file; only read) to a new `<slug>.toml` in the
    custom shaders dir named `name`. Returns the new path."""
    if not name or not str(name).strip():
        raise ValueError("a shader needs a name")
    with open(src, encoding="utf-8", errors="replace") as f:
        text = shader_text(f.read(), metadata=metadata)
    dst = unique_path(name, root)
    os.makedirs(os.path.dirname(dst), exist_ok=True)
    tmp = dst + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        f.write(text)
    set_name(tmp, name)
    os.replace(tmp, dst)
    return dst
