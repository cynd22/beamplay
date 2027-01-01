"""Pure text helpers for the overlay's bar and menus (no Qt): the AV offset
and clock readouts, the frame rate, and a cached integer key of a TOML file
(the active look's tube_lines)."""

import os


_TOML_CACHE = {}                 # path -> ((mtime_ns, size), {key: value})


def _toml_key(path, key):
    """An integer top-level key of a TOML file (None if unset, unreadable or
    not an integer), cached by mtime and size: status asks ~10 times a second."""
    try:
        st = os.stat(path)
    except (OSError, TypeError, ValueError):
        return None
    stamp = (st.st_mtime_ns, st.st_size)
    hit = _TOML_CACHE.get(path)
    if hit is None or hit[0] != stamp:
        try:
            import tomllib
            with open(path, "rb") as f:
                data = tomllib.load(f)
        except (OSError, ValueError):
            data = {}
        hit = (stamp, data)
        _TOML_CACHE[path] = hit
    v = hit[1].get(key)
    return v if isinstance(v, int) and not isinstance(v, bool) else None


def offset_ms_text(seconds):
    """0.04 -> "+40 ms", -0.1 -> "−100 ms", 0 -> "0 ms"."""
    try:
        ms = int(round(float(seconds or 0.0) * 1000))
    except (TypeError, ValueError):
        ms = 0
    if ms == 0:
        return "0 ms"
    return ("+" if ms > 0 else "−") + f"{abs(ms)} ms"


def clock(t):
    t = int(max(0.0, float(t)))
    h, rem = divmod(t, 3600)
    m, sec = divmod(rem, 60)
    return f"{h}:{m:02d}:{sec:02d}" if h else f"{m}:{sec:02d}"


def fps_text(rate):
    """ "24000/1001" -> "23.976 fps", "25/1" or "25" -> "25 fps"; "" stays ""."""
    r = str(rate or "").strip()
    if not r:
        return ""
    try:
        if "/" in r:
            n, d = r.split("/", 1)
            v = float(n) / float(d)
        else:
            v = float(r)
    except (ValueError, ZeroDivisionError):
        return r
    if v <= 0:
        return r
    t = f"{v:.3f}".rstrip("0").rstrip(".")
    return f"{t} fps"
