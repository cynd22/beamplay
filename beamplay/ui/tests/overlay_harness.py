"""Loads the overlay QML offscreen (async, see app.py) for the smoke test and
for render_overlay.py. Never shows anything on a real display: helpers forces
QT_QPA_PLATFORM=offscreen before Qt is imported."""

import os
import tempfile

from helpers import qapp, spin, touch

from PySide6.QtCore import QtMsgType, QUrl, qInstallMessageHandler

from beamplay_ui import keymap as K
from beamplay_ui.app import AsyncLoader, make_engine, set_context
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.overlay import OVERLAY_QML, OverlayController

OVERLAY_DIR = OVERLAY_QML.parent
# layer-shell on a non-Wayland platform: expected, harmless.
EXPECTED = ("is not a wayland window",)

# Content items in a plain Window over a dark stand-in "picture", without any
# layer-shell import: the guard path, and what the renders show.
PREVIEW_QML = """
import QtQuick
import QtQuick.Window
import QtQuick.Layouts
import QtQuick.Shapes
import QtQuick.Templates as T
import org.kde.kirigami as Kirigami
import "%(dir)s" as Ov

Window {
    width: %(w)d; height: %(h)d; visible: false; color: "#000000"
    property Item bar: bar
    property Item tune: tune
    property Item menu: menu
    Rectangle {          // a dim, low-contrast stand-in for a film frame
        anchors.fill: parent
        visible: "%(picture)s" === ""
        gradient: Gradient {
            GradientStop { position: 0.0; color: "#1d2430" }
            GradientStop { position: 0.55; color: "#3a2e26" }
            GradientStop { position: 1.0; color: "#14110f" }
        }
        Rectangle { x: parent.width * 0.62; y: parent.height * 0.18; width: parent.height * 0.3; height: width
                    radius: width / 2; color: "#6b5a44"; opacity: 0.6 }
    }
    Image { anchors.fill: parent; visible: source != ""; source: "%(picture)s"; fillMode: Image.PreserveAspectCrop }
    // Where the layer-shell surfaces sit: the tune panel on the right edge
    // (28%%, full height minus margins and the floating bar: tune_margins'
    // bottom is gap + bar height + float margin), the bar bottom centre,
    // floating. There is no pause panel.
    Ov.TuneContent { id: tune; visible: %(tune)s
                      anchors.right: parent.right; anchors.top: parent.top; anchors.bottom: bar.top
                      anchors.margins: Kirigami.Units.gridUnit
                      width: Math.round(parent.width * 0.28) }
    Ov.BarContent { id: bar; anchors.horizontalCenter: parent.horizontalCenter; anchors.bottom: parent.bottom
                    anchors.bottomMargin: bar.st.floatMargin
                    width: Math.round(parent.width * bar.st.widthShare); height: implicitHeight }
    Ov.DetailsContent { visible: beamOverlay.detailsShown
                        anchors.right: parent.right; anchors.top: parent.top; anchors.margins: st.floatMargin
                        width: widthFor(parent.width)
                        height: Math.min(implicitHeight, parent.height - 2 * st.floatMargin) }
    // The right-click menu where its layer-shell surface would be.
    Ov.MenuContent { id: menu; visible: %(menu)s
                     x: beamOverlay.menuGeometry.left || 0; y: beamOverlay.menuGeometry.top || 0
                     width: beamOverlay.menuGeometry.width || implicitWidth
                     height: beamOverlay.menuGeometry.height || implicitHeight }
}
"""


class Harness:
    def __init__(self, session, d, shaders=False, fade_ms=20):
        qapp()
        self.dir = d
        self.messages = []
        self._prev = qInstallMessageHandler(self._handler)
        self.lib = Library(os.path.join(d, "library.db"))
        self.session = session
        self.backend = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: session)
        self.engine = make_engine(self.backend)
        self.overlay = OverlayController(self.backend, keymap=K.build(), fade_ms=fade_ms,
                                         shaders=self.engine._extras.shaders if shaders else None,
                                         saver=self.engine._extras.saver,
                                         autobeam=self.engine._extras.autobeam,
                                         fixes=self.engine._extras.source)
        set_context(self.engine, "beamOverlay", self.overlay)
        self.engine.warnings.connect(lambda errs: self.messages.extend(e.toString() for e in errs))
        self._loaders = []

    def _handler(self, mode, ctx, msg):
        if mode != QtMsgType.QtDebugMsg:
            self.messages.append(f"{msg} ({ctx.file}:{ctx.line})")

    def load(self, url, timeout=20):
        res = {}
        self._loaders.append(AsyncLoader(self.engine, url, lambda o, e: res.update(obj=o, errs=e)))
        if not spin(lambda: "obj" in res, timeout=timeout):
            raise TimeoutError(f"async load of {url.toString()} never finished")
        return res["obj"], res["errs"]

    def load_overlay(self):
        return self.load(QUrl.fromLocalFile(str(OVERLAY_QML)))

    def load_preview(self, w=1920, h=1080, tune=False, menu=False, picture=""):
        path = os.path.join(tempfile.mkdtemp(dir=self.dir), "Preview.qml")
        with open(path, "w") as f:
            f.write(PREVIEW_QML % {"dir": QUrl.fromLocalFile(str(OVERLAY_DIR)).toString(),
                                   "w": w, "h": h, "tune": "true" if tune else "false",
                                   "menu": "true" if menu else "false",
                                   "picture": QUrl.fromLocalFile(picture).toString() if picture else ""})
        return self.load(QUrl.fromLocalFile(path))

    def populate(self):
        root = os.path.join(self.dir, "videos")
        names = ["Harbour Lights - 0%d - %s.mkv" % (i, t) for i, t in
                 enumerate(["Lantern Shores", "Quiet Bay Walks", "Silver Tide Song",
                            "Evening Markets", "Return to Lantern Roads", "Footsteps by the Water"], 1)]
        for n in names:
            touch(os.path.join(root, "Harbour Lights", n))
        for n in ("Signals Across the Bay - 01.mkv", "Signals Across the Bay - 02.mkv"):
            touch(os.path.join(root, "Mira", n))
        first = os.path.join(root, "Harbour Lights", names[0])
        self.backend.queue_autoload(first)
        for i, p in enumerate(self.backend.playlist.paths()):
            st = os.stat(p)
            self.lib.set_probe(p, st.st_size, st.st_mtime, 1440.0 + 7 * i, {})
            if i == 0:
                self.lib.set_position(p, 0.0, watched=True)
            if i == 1:
                self.lib.set_position(p, 610.0)
        self.backend.playlist.refresh()
        self.backend.playlist.current = 1
        return root

    def ours(self):
        """Warnings that mention our overlay QML, minus the expected layer-shell one."""
        mark = QUrl.fromLocalFile(str(OVERLAY_DIR)).toString()
        return [m for m in self.messages
                if (mark in m or str(OVERLAY_DIR) in m or "Preview.qml" in m)
                and not any(x in m for x in EXPECTED)]

    def close(self):
        qInstallMessageHandler(self._prev)
        # make_engine made an Extras; stop its timers before the db closes, or a
        # pending continue-watching refresh fires in a later test on a closed db.
        self.engine._extras.shutdown()
        self.backend.shutdown()
        spin(lambda: False, timeout=0.05)
        self.lib.close()
