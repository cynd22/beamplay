"""Plain, immutable config metadata and a once-per-binary worker cache.

Only load() runs a command; callers invoke it in the config worker. Reads never
wait on that worker, touch Qt/sqlite, or start playback. The checked-in snapshot
preserves the library's previous controls with an older or broken binary.
"""

import json
import math
import subprocess
import threading
from dataclasses import dataclass
from pathlib import Path
from types import MappingProxyType

from .ui_config_policy import (CHOICE_ORDER, EDITOR_MINIMUMS, SOURCE_MINIMUMS,
                               NORMAL_DEFLICKER, DEBAND_PRESETS, DEFLICKER_PRESETS,
                               SOURCE_FIELDS)


def matches_key(key, pattern):
    return key == pattern or (pattern.endswith(".*") and
                             (key == pattern[:-2] or key.startswith(pattern[:-1])))


def _number(v):
    try:
        return type(v) in (int, float) and math.isfinite(v)
    except OverflowError:
        return False


@dataclass(frozen=True)
class Key:
    name: str
    kind: str
    default: object
    minimum: object
    maximum: object
    min_inclusive: bool
    max_inclusive: bool
    sentinels: tuple
    allowed: tuple
    user: bool
    look: bool
    source: bool
    live: bool
    # The owning feature file (`config keys --json` "feature"), or None for a
    # player too old to say: Feature(name, order, idea, settings, fallback).
    feature: object = None
    description: str = ""


@dataclass(frozen=True)
class Feature:
    """A picture feature as the player describes it: the shader editor's group."""
    name: str
    order: int
    idea: str
    settings: str
    fallback: bool


def _feature(f):
    if f is None:
        return None
    if (not isinstance(f, dict) or not isinstance(f.get("name"), str) or not f["name"]
            or type(f.get("order")) is not int or type(f.get("fallback")) is not bool
            or not all(isinstance(f.get(k), str) for k in ("idea", "settings"))):
        raise ValueError("invalid feature")
    return Feature(f["name"], f["order"], f["idea"], f["settings"], f["fallback"])


class Metadata:
    def __init__(self, rows):
        if not isinstance(rows, list) or not rows:
            raise ValueError("expected config key list")
        keys = {}
        for r in rows:
            if not isinstance(r, dict):
                raise ValueError("expected config key object")
            name, kind = r.get("name"), r.get("kind")
            if not isinstance(name, str) or not name or name in keys:
                raise ValueError("invalid/duplicate config key")
            if kind not in ("bool", "int", "float", "string", "enum", "device-offset"):
                raise ValueError("invalid key kind")
            for flag in ("user", "look", "source", "live", "min_inclusive", "max_inclusive"):
                if type(r.get(flag)) is not bool:
                    raise ValueError("invalid key class/bound")
            if r["source"] and not (r["look"] and r["live"]):
                raise ValueError("invalid source class")
            if r["user"] and r["look"]:
                raise ValueError("conflicting classes")
            lo, hi = r.get("min"), r.get("max")
            if any(v is not None and not _number(v) for v in (lo, hi)):
                raise ValueError("invalid bounds")
            if lo is not None and hi is not None and lo > hi:
                raise ValueError("reversed bounds")
            if r["source"] and name in {k for k, _l, _u in SOURCE_FIELDS}:
                if kind not in ("int", "float") or lo is None or hi is None:
                    raise ValueError("incomplete source number")
            sentinels, allowed = r.get("sentinels", []), r.get("allowed", [])
            if not isinstance(sentinels, list) or not all(_number(v) for v in sentinels):
                raise ValueError("invalid sentinels")
            if not isinstance(allowed, list) or not all(isinstance(v, str) for v in allowed):
                raise ValueError("invalid choices")
            if kind == "enum" and not allowed:
                raise ValueError("missing choices")
            if "default" not in r:
                raise ValueError("missing default")
            default = r["default"]
            if default is None and (r["source"] or (kind != "device-offset" and not r.get("legacy"))):
                raise ValueError("missing stored default")
            if default is not None:
                valid = (type(default) is bool if kind == "bool" else
                         isinstance(default, str) if kind in ("string", "enum") else
                         type(default) is int if kind == "int" else _number(default))
                if not valid or (kind == "enum" and default not in allowed):
                    raise ValueError("invalid default")
            keys[name] = Key(name, kind, default, lo, hi, r["min_inclusive"], r["max_inclusive"],
                             tuple(sentinels), tuple(allowed),
                             r["user"], r["look"], r["source"], r["live"], _feature(r.get("feature")),
                             r.get("description") if isinstance(r.get("description"), str) else "")
        self.keys = MappingProxyType(keys)

    def key(self, name):
        if name in self.keys:
            return self.keys[name]
        return next((k for k in self.keys.values() if matches_key(name, k.name)), None)

    def class_keys(self, cls):
        return tuple(k.name for k in self.keys.values() if getattr(k, cls))

    def is_class(self, name, cls):
        key = self.key(name)
        return bool(key and getattr(key, cls))

    def defaults(self, names):
        out = {}
        for name in names:
            key = self.key(name)
            if key and key.default is not None:
                v = key.default
                out[name] = (json.dumps(v, ensure_ascii=False) if type(v) in (bool, str)
                             else repr(v).removesuffix(".0"))
        return out

    def field(self, name, kind, extra):
        """Schema constraints + explicit presentation policy; always a fresh dict."""
        out = dict(extra)
        key = self.key(name)
        if key is None:
            return out
        if kind == "enum":
            options = list(key.allowed)
            if key.kind == "int" and key.minimum is not None and key.maximum is not None:
                options = [str(v) for v in range(int(key.minimum), int(key.maximum) + 1)]
            order = CHOICE_ORDER.get(name, ())
            out["options"] = [v for v in order if v in options] + [v for v in options if v not in order]
        # Read-only rows historically display no numeric limits.
        if not extra.get("readonly") and kind in ("int", "float"):
            low = [v for v in (key.minimum, *key.sentinels) if v is not None]
            high = [v for v in (key.maximum, *key.sentinels) if v is not None]
            if key.minimum is not None and low:
                out["min"] = min(low)
            if key.maximum is not None and high:
                out["max"] = max(high)
            if name in EDITOR_MINIMUMS:
                out["min"] = EDITOR_MINIMUMS[name]
        return out

    def source_ranges(self):
        out = {}
        for name, _label, _unit in SOURCE_FIELDS:
            key = self.key(name)
            if not key or not key.source:
                continue
            out[name] = (SOURCE_MINIMUMS.get(name, key.minimum), key.maximum, key.kind == "int")
        return out

    def source_numbers(self, kind, strength):
        keys = [name for name, _l, _u in SOURCE_FIELDS
                if name.startswith("deband") == (kind == "deband") and self.is_class(name, "source")]
        if strength == "normal":
            out = {name: self.key(name).default for name in keys}
            if kind == "deflicker":
                out.update({k: v for k, v in NORMAL_DEFLICKER.items() if k in out})
            return out
        recipes = DEBAND_PRESETS if kind == "deband" else DEFLICKER_PRESETS
        recipe = recipes.get(strength)
        return ({k: v for k, v in recipe.items() if k in keys} if recipe is not None
                else self.source_numbers(kind, "normal"))


_FALLBACK_ROWS = json.loads(Path(__file__).with_name("config_keys_fallback.json").read_text())
FALLBACK = Metadata(_FALLBACK_ROWS)


class MetadataCache:
    def __init__(self):
        self._loaded = {}
        self._lock = threading.Lock()
        self._current = (FALLBACK, False)

    @property
    def remote(self):
        return self._current[1]

    def __getattr__(self, name):
        return getattr(self._current[0], name)

    def load(self, binary, timeout=15):
        """Worker only. Fail once per binary, then keep the historical fallback."""
        prog = tuple(str(a) for a in binary) if isinstance(binary, (list, tuple)) else (str(binary),)
        with self._lock:
            if prog not in self._loaded:
                result = (FALLBACK, False)
                try:
                    p = subprocess.run([*prog, "config", "keys", "--json"], capture_output=True,
                                       text=True, timeout=timeout, stdin=subprocess.DEVNULL)
                    if p.returncode == 0:
                        rows = json.loads(p.stdout)
                        Metadata(rows)  # Reject the whole response before merging any fields.
                        # A partial table can come from an older player. Keep missing
                        # controls' fallback definitions, but use its classes for known keys.
                        merged = {r["name"]: r for r in _FALLBACK_ROWS}
                        # A player too old to name features keeps the snapshot's.
                        merged.update({r["name"]: ({"feature": merged[r["name"]]["feature"], **r}
                                                   if "feature" not in r and merged.get(r["name"], {}).get("feature")
                                                   else r) for r in rows})
                        result = (Metadata(list(merged.values())), True)
                except (OSError, subprocess.TimeoutExpired, ValueError, TypeError):
                    pass
                self._loaded[prog] = result
            self._current = self._loaded[prog]
