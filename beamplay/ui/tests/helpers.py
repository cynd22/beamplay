"""Shared test setup: offscreen Qt, throwaway XDG dirs, an event-loop spinner."""

import atexit
import faulthandler
import os
import resource
import shutil
import sys
import tempfile
import time

# Never touch the real display or the real library/cache.
os.environ["QT_QPA_PLATFORM"] = "offscreen"
# Qt's warnings go to this process's stderr, in the test output, not to the
# user's journal (Qt picks the journal when stderr isn't a terminal).
os.environ["QT_FORCE_STDERR_LOGGING"] = "1"
# A crash prints its Python stack to stderr. Ask for no stored core (inherited
# by fake players); a piped handler such as systemd-coredump can still log it.
faulthandler.enable()
resource.setrlimit(resource.RLIMIT_CORE, (0, resource.getrlimit(resource.RLIMIT_CORE)[1]))
# Under /tmp whatever TMPDIR says: beamplay/scripts/env.sh sets a long TMPDIR,
# and the fake player's and dbus-daemon's AF_UNIX socket paths below must stay
# under sun_path's 108 bytes.
_TMP = tempfile.mkdtemp(prefix="bpui-", dir="/tmp" if os.path.isdir("/tmp") else None)
atexit.register(shutil.rmtree, _TMP, True)
for _var in ("XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME",
             "XDG_STATE_HOME"):
    os.environ[_var] = os.path.join(_TMP, _var.lower())
    os.makedirs(os.environ[_var], mode=0o700, exist_ok=True)
# The machine running the suite may have the console service installed; the
# tests decide for themselves whether one exists.
os.environ["BEAMPLAY_CONSOLE_UNIT_DIR"] = os.path.join(_TMP, "console-units")
os.makedirs(os.environ["BEAMPLAY_CONSOLE_UNIT_DIR"], exist_ok=True)

# The longest socket path the suite makes: control-PID-N.sock in the runtime dir.
_LONGEST_SOCK = os.path.join(os.environ["XDG_RUNTIME_DIR"], "beamplay",
                             "control-4194304-99999.sock")
assert len(_LONGEST_SOCK.encode()) < 108, f"test socket paths too long: {_LONGEST_SOCK}"

# Nothing in the tests may reach the user's session bus: D-Bus tests start a
# private dbus-daemon and pass its address explicitly.
os.environ["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=" + os.path.join(_TMP, "no-session-bus")

HERE = os.path.dirname(os.path.abspath(__file__))
UI_DIR = os.path.dirname(HERE)
if UI_DIR not in sys.path:
    sys.path.insert(0, UI_DIR)

FAKE_PLAYER = [sys.executable, "-I", os.path.join(HERE, "fake_player.py")]

# Every QQmlEngine a test makes stays alive until the process exits. A freed
# engine's address can be reused by the next one, and Kirigami then hands the
# new engine's Icons the old engine's (freed) Units: a segfault in
# Kirigami::Platform::Units::iconSizes while polishing (seen in the full suite,
# never in a single file). Hypothesis, but keeping them alive made it go away.
from beamplay_ui import app as _app_mod  # noqa: E402

_ENGINES = []
_make_engine = _app_mod.make_engine


def _keep_engine(*a, **kw):
    e = _make_engine(*a, **kw)
    _ENGINES.append(e)
    return e


_app_mod.make_engine = _keep_engine


def _close_engines():
    """At exit, before PySide's own teardown (atexit runs this first: it is
    registered after PySide's): every QML root object, then every engine,
    while the backends and extras they bind to still exist."""
    if not _ENGINES:
        return
    for e in reversed(_ENGINES):
        _app_mod.close_engine(e, delete_engine=False)
    for e in reversed(_ENGINES):
        _app_mod.close_engine(e)
    _ENGINES.clear()


atexit.register(_close_engines)

# Every Extras gets its own config.toml and custom shaders dir (a fresh temp
# dir per instance, so tests never share the user's files), and a quit that
# doesn't quit the test application.
from beamplay_ui import extras as _extras_mod  # noqa: E402

_extras_init = _extras_mod.Extras.__init__


def _isolated_extras_init(self, backend, *a, **kw):
    d = tempfile.mkdtemp(dir=_TMP)
    if kw.get("user_config") is None:
        kw["user_config"] = os.path.join(d, "config.toml")
    if kw.get("custom_root") is None:
        kw["custom_root"] = os.path.join(d, "shaders")
    if kw.get("look_flag") is None:
        kw["look_flag"] = True             # the fake player knows --look
    if kw.get("source_flag") is None:
        kw["source_flag"] = True           # and --source
    if kw.get("quit_fn") is None:
        kw["quit_fn"] = lambda: None
    if kw.get("browser_home") is None:     # never list the real home or drives
        kw["browser_home"] = os.path.join(d, "home")
        os.makedirs(kw["browser_home"], exist_ok=True)
    if kw.get("drive_bases") is None:
        kw["drive_bases"] = []
    _extras_init(self, backend, *a, **kw)


_extras_mod.Extras.__init__ = _isolated_extras_init

# Fail fast when the fake player dies of a Python exception (a test bug or a
# setup problem such as a long socket path): spin() raises with its stderr
# instead of waiting out its timeout. Simulated failures (FAKE_MODE=crash)
# return code 3 without a signal or traceback and are not affected.
from beamplay_ui import session as _session_mod  # noqa: E402

_FAKE_CRASHES = []
_session_finish = _session_mod.PlayerSession._finish


def _watched_finish(self, code):
    prog = self.binary if isinstance(self.binary, (list, tuple)) else [self.binary]
    tail = list(self._stderr)
    if (code != 0 and any("fake_player.py" in str(a) for a in prog)
            and any(l.startswith("Traceback") for l in tail)):
        _FAKE_CRASHES.append("\n".join(tail))
    _session_finish(self, code)


_session_mod.PlayerSession._finish = _watched_finish

_app = None


def qapp():
    global _app
    if _app is None:
        from beamplay_ui.app import make_app
        _app = make_app("beamplay-ui-test")
    return _app


def visual_control(engine, root, name, text=None):
    """Find repeater delegates without creating Python wrappers for private style items."""
    find = engine.evaluate("""
        (function find(item, name, text) {
            if (item.objectName === name && (text === undefined || item.text === text)) return item;
            for (const child of item.children || []) {
                const found = find(child, name, text);
                if (found) return found;
            }
            return null;
        })
    """)
    return find.call([engine.newQObject(root), engine.toScriptValue(name),
                      engine.toScriptValue(text)]).toQObject()


def spin(cond, timeout=15.0):
    """Run the Qt loop until cond() is true; returns cond()'s last value.
    Raises at once if a fake player crashed with a Python traceback."""
    app = qapp()
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        app.processEvents()
        if _FAKE_CRASHES:
            raise AssertionError("fake player crashed:\n" + _FAKE_CRASHES.pop())
        v = cond()
        if v:
            return v
        time.sleep(0.005)
    app.processEvents()
    return cond()


def tmpdir():
    return tempfile.mkdtemp(dir=_TMP)


def touch(path, data=b"x"):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "wb") as f:
        f.write(data)
    return path


def executable(path, body):
    """Write a Python script runnable as a program (fake `beamplay` binaries)."""
    with open(path, "w") as f:
        f.write(f"#!{sys.executable} -I\n{body}")
    os.chmod(path, 0o755)
    return path
