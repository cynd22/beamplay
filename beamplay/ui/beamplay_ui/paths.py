"""XDG locations, the player binary and control-socket paths."""

import itertools
import os
import shutil
import tempfile
from pathlib import Path

UI_DIR = Path(__file__).resolve().parent.parent          # beamplay/ui
MODULE_DIR = UI_DIR.parent                                # beamplay/ (Go module)


def _xdg(var: str, fallback: str) -> Path:
    v = os.environ.get(var, "")
    # The spec says relative values are invalid and must be ignored.
    if v and os.path.isabs(v):
        return Path(v)
    return Path.home() / fallback


def data_dir() -> Path:
    return _xdg("XDG_DATA_HOME", ".local/share") / "beamplay"


def cache_dir() -> Path:
    return _xdg("XDG_CACHE_HOME", ".cache") / "beamplay"


def db_path() -> Path:
    return data_dir() / "library.db"


def runtime_dir() -> Path:
    v = os.environ.get("XDG_RUNTIME_DIR", "")
    if v and os.path.isabs(v) and os.path.isdir(v):
        return Path(v) / "beamplay"
    return Path(tempfile.gettempdir()) / f"beamplay-{os.getuid()}"


_sock_counter = itertools.count(1)


def new_socket_path() -> str:
    d = runtime_dir()
    d.mkdir(mode=0o700, parents=True, exist_ok=True)
    while True:
        p = d / f"control-{os.getpid()}-{next(_sock_counter)}.sock"
        if not p.exists():
            return str(p)


def kms_host_socket() -> str:
    """`beamplay kms-host`'s socket (internal/kmshost SocketPath: same rule)."""
    return str(runtime_dir() / "kms-host.sock")


def default_binary() -> str:
    """`beamplay` built in the Go module next to ui/, else whatever is on PATH."""
    local = MODULE_DIR / "beamplay"
    if local.is_file() and os.access(local, os.X_OK):
        return str(local)
    found = shutil.which("beamplay")
    return found or str(local)


def resolve_binary(setting: str) -> str:
    """Setting value (may be empty, a bare name or a path) to a runnable path."""
    s = (setting or "").strip()
    if not s:
        return default_binary()
    s = os.path.expanduser(s)
    if os.sep in s:
        return s
    return shutil.which(s) or s


def config_dir() -> Path:
    return _xdg("XDG_CONFIG_HOME", ".config") / "beamplay"


def user_config_path() -> Path:
    """The player's default config (`play` without --config reads it)."""
    return config_dir() / "config.toml"


def stills_dir() -> Path:
    return cache_dir() / "stills"


def custom_shaders_dir() -> Path:
    """The user's own shaders (`tune` save path; PROTOCOL.md section 4)."""
    return config_dir() / "shaders"


def state_dir() -> Path:
    return _xdg("XDG_STATE_HOME", ".local/state") / "beamplay"


def player_logs_dir() -> Path:
    """Every player run's stderr (session.py; View → Open player log)."""
    return state_dir() / "logs"


def console_service_installed() -> bool:
    # BEAMPLAY_CONSOLE_UNIT_DIR lets the test suite look somewhere empty, so a
    # service installed on the machine running the tests cannot change them.
    units = os.environ.get("BEAMPLAY_CONSOLE_UNIT_DIR") or "/etc/systemd/system"
    return (Path(units) / f"beamplay-console-{os.getuid()}.service").is_file()
