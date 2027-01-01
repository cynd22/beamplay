"""Check QML warnings through process exit, including helpers' atexit cleanup.

In-process smoke assertions run before Python/PySide teardown. They cannot
catch the null-context warning flood or native crashes that happened there.
Each child is offscreen and uses throwaway XDG directories.
"""

import subprocess
import sys
import unittest

from helpers import HERE, UI_DIR


class QmlTeardown(unittest.TestCase):
    def child(self, code):
        result = subprocess.run(
            [sys.executable, "-I", "-c",
             f"import sys; sys.path.insert(0, {HERE!r})\nimport helpers\n" + code],
            cwd=UI_DIR, capture_output=True, text=True, timeout=45)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return result

    def test_windows_exit_without_qml_warnings(self):
        result = self.child('''
import gc
import os
from PySide6.QtCore import QObject, QUrl
from helpers import HERE, executable, qapp, spin, tmpdir
from beamplay_ui.app import MAIN_QML, AsyncLoader, make_engine, set_context
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.overlay import OVERLAY_QML, OverlayController
from test_overlay import StubSession

qapp()
def load_windows():
    lib = Library(os.path.join(tmpdir(), "library.db"))
    cli = executable(os.path.join(tmpdir(), "beamplay"),
                     f"import sys; sys.path.insert(0, {HERE!r})\\n"
                     "import fake_cli; sys.exit(fake_cli.main(sys.argv[1:]))\\n")
    backend = Backend(lib, binary=cli, session_factory=lambda _: StubSession())
    extras = Extras(backend, system=False, config_sync=True)
    engine = make_engine(backend, extras)
    overlay = OverlayController(backend)
    set_context(engine, "beamOverlay", overlay)
    for path in (MAIN_QML, OVERLAY_QML):
        result = {}
        loader = AsyncLoader(engine, QUrl.fromLocalFile(str(path)),
                             lambda obj, errs: result.update(obj=obj, errs=errs))
        assert spin(lambda: "obj" in result), "QML load timed out"
        assert not result["errs"], result["errs"]
        assert result["obj"] is not None
        if path == MAIN_QML:
            win = result["obj"]
            win.setProperty("currentTab", win.property("settingsIndex"))
            win.findChild(QObject, "advancedToggle").setProperty("checked", True)
            extras.shaderEditor.open("")
            assert extras.shaderEditor.loaded, "fake config did not load"
            assert extras.shaderEditor.groups, "no shader fields to exercise"
    spin(lambda: False, timeout=0.2)
    # Stop background work, but leave roots to helpers' process-exit cleanup.
    engine._extras.shutdown()
    backend.shutdown()

load_windows()
# The engine must retain context objects after local Python references go.
gc.collect()
spin(lambda: False, timeout=0.1)
''')
        # A system without the Breeze icons says so; that is not ours.
        noise = [line for line in result.stderr.splitlines() if not line.startswith("kf.iconthemes: Icon theme")]
        self.assertEqual(noise, [], result.stderr)

    def test_the_library_opens_and_quits_cleanly(self):
        """The whole program, through its own main(): with PySide6 6.11 it
        crashed every time the window was closed."""
        result = self.child('''
import sys
from PySide6.QtCore import QCoreApplication, QTimer
from PySide6.QtWidgets import QApplication
real = QApplication.exec
def run(*_):
    QTimer.singleShot(1500, QCoreApplication.quit)
    return real()
QApplication.exec = staticmethod(run)
from beamplay_ui import app
code = app.main([])
print("left main", code, flush=True)
''')
        self.assertIn("left main 0", result.stdout, result.stderr)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_unexpected_qt_warning_still_reaches_stderr(self):
        result = self.child('''
from PySide6.QtCore import qWarning
qWarning("beamplay-test: unexpected warning remains visible")
''')
        self.assertEqual(result.stderr.strip(),
                         "beamplay-test: unexpected warning remains visible")


if __name__ == "__main__":
    unittest.main()
