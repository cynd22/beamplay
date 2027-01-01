"""Application entry: builds the backend and loads the QML asynchronously.

IMPORTANT - why the QML is loaded with QQmlComponent.Asynchronous:
With PySide6 6.12 / Qt 6.12, a *synchronous* QML load that imports
org.kde.kirigami deadlocks on the GIL. The QQmlThread loads the Kirigami plugin
and calls back into a shiboken wrapper while the main thread sits in load()
holding the GIL, so QQmlApplicationEngine.load()/loadData() hang forever.

The working pattern (used below and in the smoke test):
  * a plain QQmlEngine,
  * QQmlComponent(engine, url, QQmlComponent.Asynchronous),
  * create() from statusChanged once Ready, while app.exec() runs the loop.
Every QML plugin the UI uses is imported in qml/Main.qml so nothing gets loaded
synchronously later. Don't use synchronous Qt.createComponent() or
`Loader { asynchronous: false }` on files that import plugins Main.qml doesn't.
"""

import argparse
import os
import signal
import sys
from pathlib import Path

import shiboken6
from PySide6.QtCore import QCoreApplication, QEvent, QObject, QTimer, QUrl
from PySide6.QtGui import QGuiApplication, QIcon
from PySide6.QtQuickControls2 import QQuickStyle
from PySide6.QtWidgets import QApplication
from PySide6.QtQml import QQmlComponent, QQmlEngine

from . import paths as P
from .backend import Backend
from .db import Library
from .overlay import OVERLAY_QML, OverlayController

QML_DIR = Path(__file__).resolve().parent / "qml"
MAIN_QML = QML_DIR / "Main.qml"


class AsyncLoader(QObject):
    """Loads a QML file asynchronously; calls on_done(obj, errors) once. The
    object it creates is recorded on the engine, so close_engine() deletes it
    before the engine and the Python objects its bindings read."""

    def __init__(self, engine, url, on_done, parent=None):
        super().__init__(parent)
        self.obj = None
        self._engine = engine
        self.errors = []
        self._done = on_done
        self.component = QQmlComponent(engine, url, QQmlComponent.CompilationMode.Asynchronous)
        self.component.statusChanged.connect(self._status)
        if self.component.status() != QQmlComponent.Status.Loading:
            QTimer.singleShot(0, lambda: self._status(self.component.status()))

    def _status(self, status):
        if self._done is None:
            return
        if status == QQmlComponent.Status.Ready:
            self.obj = self.component.create()
            if self.obj is not None:
                roots = getattr(self._engine, "_roots", None)
                if roots is not None:
                    roots.append(self.obj)
            else:
                self.errors = [e.toString() for e in self.component.errors()]
        elif status == QQmlComponent.Status.Error:
            self.errors = [e.toString() for e in self.component.errors()]
        else:
            return
        done, self._done = self._done, None
        done(self.obj, self.errors)


def make_app(argv0="beamplay-ui"):
    """QApplication (not QGuiApplication): the Breeze QQC2 style, org.kde.desktop,
    draws through QStyle and needs the widgets application."""
    if not os.environ.get("QT_QUICK_CONTROLS_STYLE"):
        QQuickStyle.setStyle("org.kde.desktop")
    app = QApplication.instance() or QApplication([argv0])
    app.setApplicationName("beamplay")
    app.setOrganizationName("beamplay")
    app.setDesktopFileName("beamplay-ui")
    app.setWindowIcon(QIcon.fromTheme("video-television", QIcon.fromTheme("video-x-generic")))
    return app


def make_engine(backend, extras=None):
    """extras: extras.Extras; without one (tests) a bus-free one is made."""
    if extras is None:
        from .extras import Extras
        extras = Extras(backend, system=False)
    engine = QQmlEngine()
    engine._roots = []        # QML root objects (AsyncLoader), deleted first by close_engine
    engine._context = {}      # the Python objects behind the context properties
    set_context(engine, "backend", backend)
    set_context(engine, "extras", extras)
    engine._extras = extras
    engine.quit.connect(QGuiApplication.quit)
    return engine


def set_context(engine, name, obj):
    """A root-context property that lives as long as the engine. Without the
    reference a Python-owned QObject (backend, extras, beamOverlay) can be
    freed while QML still binds to it; the property then turns null and every
    binding that reads it logs "Cannot read property 'x' of null"."""
    engine.rootContext().setContextProperty(name, obj)
    engine._context[name] = obj


def close_engine(engine, delete_engine=True):
    """Shut the QML down in a fixed order: the root objects first (newest
    first), then the engine, while everything they bind to still exists.
    Left to Python's and PySide's exit, the order is arbitrary: the context
    objects went first, every live binding re-evaluated against null and
    flooded the journal. Safe to call twice."""
    roots = getattr(engine, "_roots", [])
    while roots:
        obj = roots.pop()
        if shiboken6.isValid(obj):
            # Through Qt, not shiboken6.delete: with PySide6 6.11 that left
            # the process to crash at exit. The flush deletes it here and now,
            # with anything the deletion hands on in turn.
            obj.deleteLater()
            QCoreApplication.sendPostedEvents(None, QEvent.Type.DeferredDelete)
    QCoreApplication.sendPostedEvents(None, QEvent.Type.DeferredDelete)
    if delete_engine and shiboken6.isValid(engine):
        shiboken6.delete(engine)


SHELL_NICE = 5


def lower_own_priority(target=SHELL_NICE):
    """The shell runs at nice 5 so it never competes with the player (README
    "Overhead"). Children it starts inherit it; `play` is forked at nice 0
    by spawn.py's launcher thread, background ffmpeg/inspect run at 19 (probe.py)."""
    try:
        cur = os.nice(0)
        if cur < target:
            os.nice(target - cur)
    except OSError:
        pass
    return os.nice(0)


def parse_args(argv):
    ap = argparse.ArgumentParser(prog="python -m beamplay_ui",
                                 description="beamplay folder browser, playlist and launcher")
    ap.add_argument("files", nargs="*",
                    help="one video: queued with its later folder siblings; several: those, in natural order")
    ap.add_argument("--no-play", action="store_true",
                    help="queue a command-line file without starting the player")
    ap.add_argument("--db", help="database (default $XDG_DATA_HOME/beamplay/library.db)")
    ap.add_argument("--beamplay", help="player binary for this run (overrides the setting)")
    ap.add_argument("--new-instance", action="store_true",
                    help="don't hand the files to an already running window")
    return ap.parse_args(argv)


def main(argv=None):
    args = parse_args(sys.argv[1:] if argv is None else argv)
    files = [os.path.abspath(f) for f in args.files]
    from . import single_instance
    if not args.new_instance and single_instance.hand_off(files, args.no_play):
        return 0
    from . import spawn
    spawn.start_launcher()           # before renicing: it forks the player at nice 0
    lower_own_priority()
    app = make_app()
    signal.signal(signal.SIGINT, lambda *_: app.quit())
    # Let Python see SIGINT now and then while Qt's loop runs.
    tick = QTimer(interval=250)
    tick.timeout.connect(lambda: None)
    tick.start()

    library = Library(args.db or P.db_path())
    from .console_playlist import import_saved_lists
    for warning in import_saved_lists(library):
        print(warning, file=sys.stderr)
    backend = Backend(library, binary=args.beamplay)
    from .extras import Extras
    extras = Extras(backend, system=True)
    extras.config.reload()
    try:
        extras.attach_instance_server(single_instance.InstanceServer())
    except OSError as e:
        print(f"beamplay-ui: single instance: {e}", file=sys.stderr)
    engine = make_engine(backend, extras)
    overlay = OverlayController(backend, config_text=extras.config.text, shaders=extras.shaders,
                                saver=extras.saver, autobeam=extras.autobeam, fixes=extras.source, audio_devices=extras.audioDevices)
    # Ctrl+Q / the menu's Quit in fullscreen: a tuned look is saved first (saver.py).
    overlay.quitApp.connect(lambda: extras.requestQuit(False))
    set_context(engine, "beamOverlay", overlay)
    loaders = []

    def ready(obj, errors):
        if obj is None:
            for e in errors:
                print(e, file=sys.stderr)
            app.exit(1)
            return
        # The fullscreen overlay loads after the main window, also asynchronously.
        loaders.append(AsyncLoader(engine, QUrl.fromLocalFile(str(OVERLAY_QML)), overlay.loaded))
        if files:
            extras.openPaths(files, play=not args.no_play)

    loader = AsyncLoader(engine, QUrl.fromLocalFile(str(MAIN_QML)), ready)
    app.aboutToQuit.connect(extras.shutdown)
    app.aboutToQuit.connect(backend.shutdown)
    code = app.exec()
    close_engine(engine)             # the windows go before what they bind to
    del loader, loaders
    library.close()
    return code
