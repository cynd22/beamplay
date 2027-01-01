"""`beamplay inspect --json` (PROTOCOL.md section 2).

Pure functions; the Qt side runs them in a thread pool.
"""

import functools
import json
import os
import shutil
import subprocess
from dataclasses import dataclass
from typing import Optional

PROBE_TIMEOUT = 60


@dataclass
class ProbeResult:
    duration: Optional[float] = None
    tracks: Optional[dict] = None   # the whole inspect object, kept for later pages
    error: Optional[str] = None
    # True when the result describes the file (success, or the contract's exit-1
    # {"error"}) and may be cached by size+mtime. A missing binary, a timeout or an
    # old binary without --json is not cached, so it retries next time.
    cacheable: bool = True

    @property
    def ok(self) -> bool:
        return self.error is None


def parse_inspect(returncode: int, stdout: str, stderr: str = "") -> ProbeResult:
    """Interpret one `inspect --json` run.

    Contract: exit 0 + object on stdout, or exit 1 + {"error": "..."}. Anything
    else (crash, old binary without --json printing usage) becomes an uncached error.
    """
    text = (stdout or "").strip()
    obj = None
    if text:
        try:
            obj = json.loads(text)
        except json.JSONDecodeError:
            # Tolerate stray lines before the object (log noise): try the last line.
            try:
                obj = json.loads(text.splitlines()[-1])
            except (json.JSONDecodeError, IndexError):
                obj = None
    if isinstance(obj, dict) and "error" in obj and returncode != 0:
        return ProbeResult(error=str(obj.get("error") or "inspect failed"),
                           cacheable=returncode == 1)
    if returncode != 0:
        detail = (stderr or "").strip().splitlines()
        msg = detail[-1] if detail else f"inspect exited {returncode}"
        return ProbeResult(error=msg, cacheable=False)
    if not isinstance(obj, dict):
        return ProbeResult(error="inspect printed no JSON object", cacheable=False)
    if "error" in obj:
        return ProbeResult(error=str(obj["error"]), cacheable=False)
    dur = obj.get("duration")
    try:
        dur = float(dur) if dur is not None else None
    except (TypeError, ValueError):
        dur = None
    if dur is not None and (dur != dur or dur <= 0):  # NaN or nonsense
        dur = None
    return ProbeResult(duration=dur, tracks=obj)


@functools.lru_cache(maxsize=1)
def _low_prio_prefix():
    """`nice -n 19` and `ionice -c 3` (idle I/O class) when they're installed."""
    out = []
    nice = shutil.which("nice")
    if nice:
        out += [nice, "-n", "19"]
    ionice = shutil.which("ionice")
    if ionice:
        out += [ionice, "-c", "3"]
    return tuple(out)


def low_priority(cmd, low=True):
    """cmd prefixed to run at idle CPU and I/O priority. The program is resolved
    first, so a missing binary still raises FileNotFoundError (not nice's 127)."""
    cmd = [str(a) for a in cmd]
    if not low:
        return cmd
    prog = cmd[0]
    found = shutil.which(prog) if os.sep not in prog else (prog if os.access(prog, os.X_OK) else None)
    if not found:
        raise FileNotFoundError(prog)
    return list(_low_prio_prefix()) + [found] + cmd[1:]


def run_inspect(binary: str, path: str, timeout: float = PROBE_TIMEOUT, low=True) -> ProbeResult:
    """low: a background probe, run at idle priority (README "Overhead")."""
    try:
        p = subprocess.run(low_priority([binary, "inspect", "--json", path], low), capture_output=True,
                           text=True, timeout=timeout, stdin=subprocess.DEVNULL)
    except FileNotFoundError:
        return ProbeResult(error=f"player binary not found: {binary}", cacheable=False)
    except subprocess.TimeoutExpired:
        return ProbeResult(error="inspect timed out", cacheable=False)
    except OSError as e:
        return ProbeResult(error=str(e), cacheable=False)
    return parse_inspect(p.returncode, p.stdout, p.stderr)

