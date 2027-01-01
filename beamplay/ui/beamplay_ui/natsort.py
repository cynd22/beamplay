"""Natural ("human") sort: ep2 < ep10, case-insensitive."""

import os
import re

_CHUNK = re.compile(r"(\d+)")


def natural_key(s: str):
    """Sort key splitting digit runs out as integers.

    Each chunk becomes a (kind, value) pair so ints and strings never compare
    against each other directly (TypeError in Python 3). Zero padding ("02" vs
    "2") only breaks ties, via a final element of kind -1 that also keeps a
    prefix ("a") ahead of its extensions ("a1").
    """
    key, digits = [], []
    for part in _CHUNK.split(s.casefold()):
        if not part:
            continue
        if part.isdecimal():
            key.append((0, int(part)))
            digits.append(part)
        else:
            key.append((1, part))
    key.append((-1, tuple(digits), s))
    return key


def path_key(path: str):
    """Natural key over path components, so a folder's files stay together."""
    return [natural_key(p) for p in path.split(os.sep)]


def natsorted(items, key=None):
    if key is None:
        return sorted(items, key=natural_key)
    return sorted(items, key=lambda x: natural_key(key(x)))
