"""Render the library window offscreen to PNGs, to judge the layout, menus,
selection, drag handles and prompts without a display:

    cd beamplay/ui && python3 -I tests/render_library.py OUTDIR [WIDTH HEIGHT]

At WIDTH x HEIGHT (default 1680 x 1250, a representative window size) it writes
library.png (the folder browser on top with Places and Continue watching,
the splitter, the 16:9 box with a 4:3 still pillarboxed, the playlist on the
right; two rows selected), library_wide.png (a 2.39:1 still letterboxed),
filemenu.png, itemmenu.png (a row's right-click menu), dragging.png (rows
dragged onto the playlist, insertion line),
viewshaders.png (View ▸ Shaders with a custom shader and a late/ subfolder),
viewshaders_more.png (its More suggested), saveprompt.png ("Save your shader
changes?"), settings_picture.png (Settings → Picture), settings_hotkeys.png
(Settings → Hotkeys, Keys for one shader with one bound), and
narrow.png (an 860 px wide window: the box stacked above the playlist).
Offscreen only; dialogs never open.
"""

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from helpers import spin, tmpdir  # noqa: E402  (forces QT_QPA_PLATFORM=offscreen)

from PySide6.QtCore import QObject, QPoint, QPointF, Qt, QUrl  # noqa: E402
from PySide6.QtGui import QColor, QImage, QLinearGradient, QMouseEvent, QPainter  # noqa: E402
from PySide6.QtTest import QTest  # noqa: E402

from beamplay_ui.app import MAIN_QML  # noqa: E402
from overlay_harness import Harness  # noqa: E402
from test_overlay import StubSession  # noqa: E402


def call(engine, obj, name, *args):
    fn = engine.newQObject(obj).property(name)
    res = fn.call([engine.toScriptValue(a) for a in args])
    return res.toVariant()


def fake_still(x, path, w, h, pos):
    """A stand-in frame where stills.py caches it: a gradient, a disc, a frame line."""
    img = QImage(w, h, QImage.Format.Format_RGB32)
    p = QPainter(img)
    g = QLinearGradient(0, 0, w, h)
    g.setColorAt(0, QColor("#2a3a55"))
    g.setColorAt(1, QColor("#5a3b22"))
    p.fillRect(img.rect(), g)
    p.setBrush(QColor("#8a7350"))
    p.setPen(Qt.PenStyle.NoPen)
    p.drawEllipse(QPointF(w * 0.62, h * 0.4), h * 0.18, h * 0.18)
    p.setPen(QColor("#c0c0c0"))
    p.setBrush(Qt.BrushStyle.NoBrush)
    p.drawRect(2, 2, w - 5, h - 5)
    p.end()
    os.makedirs(os.path.dirname(x.stills.out_path(path)), exist_ok=True)
    img.save(x.stills.out_path(path))
    x.stills._on_done(path, x.stills.out_path(path), pos)


def main(argv):
    out = os.path.abspath(argv[0] if argv else ".")
    W = int(argv[1]) if len(argv) > 2 else 1680
    H = int(argv[2]) if len(argv) > 2 else 1250
    os.makedirs(out, exist_ok=True)
    s = StubSession()
    hs = Harness(s, tmpdir())
    try:
        root = hs.populate()
        x = hs.engine._extras
        hs.lib.set_position(hs.backend.playlist.paths()[1], 610.0, played_at=1000.0)
        x._rebuild_continue()
        x.browser.model.setFolder(os.path.join(root, "Harbour Lights"))
        spin(lambda: x.browser.model.count == 6, timeout=10)
        os.makedirs(x.shaders.custom_root, exist_ok=True)
        with open(os.path.join(x.shaders.custom_root, "harbour-night.toml"), "w") as f:
            f.write("# name: Harbour night\nbeam_sigma = 0.34\n")
        os.makedirs(os.path.join(x.shaders.custom_root, "late"), exist_ok=True)
        with open(os.path.join(x.shaders.custom_root, "late", "dim.toml"), "w") as f:
            f.write("# name: Dim\n# why: For the dark: 100 nits, more lift.\nwhite_nits = 100\n")
        x.shaders.refresh_custom()
        # One "Shader: <name>" hotkey, in a keys.toml of its own.
        x.hotkeys._path = os.path.join(hs.dir, "keys.toml")
        x.hotkeys.reload()
        x.hotkeys.bind("shader:custom/late/dim", "F5", (), replace=False)
        win, errs = hs.load(QUrl.fromLocalFile(str(MAIN_QML)))
        if errs:
            raise SystemExit("\n".join(errs))
        win.setProperty("nativeDialogs", False)
        win.resize(W, H)
        win.requestActivate()
        spin(lambda: False, timeout=0.6)
        lv = win.findChild(QObject, "folderView")
        pv = win.findChild(QObject, "playlistView")
        cur = hs.backend.playlist.currentPath
        fake_still(x, cur, 960, 720, 610.0)              # a 4:3 DVD frame

        def card(i):
            p = call(hs.engine, lv, "rowScenePos", i)
            return QPoint(round(p.x()), round(p.y()))

        def save(name):
            spin(lambda: False, timeout=0.4)
            path = os.path.join(out, name)
            win.grabWindow().save(path)
            print(path)

        QTest.mouseClick(win, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.NoModifier, card(1))
        QTest.mouseClick(win, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.ControlModifier, card(3))
        QTest.mouseMove(win, card(3))
        save("library.png")

        fake_still(x, cur, 960, 402, 610.0)              # 2.39:1 scope
        save("library_wide.png")
        fake_still(x, cur, 960, 720, 610.0)

        fm = win.findChild(QObject, "fileMenu")
        fm.setProperty("x", 0)
        call(hs.engine, fm, "open")
        save("filemenu.png")
        call(hs.engine, fm, "close")

        QTest.mouseClick(win, Qt.MouseButton.RightButton, Qt.KeyboardModifier.NoModifier, card(3))
        save("itemmenu.png")
        call(hs.engine, win.findChild(QObject, "itemMenu"), "close")
        spin(lambda: False, timeout=0.2)

        def mouse(kind, pos, buttons=Qt.MouseButton.LeftButton):
            t = {"press": QMouseEvent.Type.MouseButtonPress, "move": QMouseEvent.Type.MouseMove}[kind]
            ev = QMouseEvent(t, QPointF(pos), QPointF(pos), QPointF(pos),
                             Qt.MouseButton.NoButton if kind == "move" else Qt.MouseButton.LeftButton,
                             buttons, Qt.KeyboardModifier.NoModifier)
            from PySide6.QtWidgets import QApplication
            QApplication.sendEvent(win, ev)
            spin(lambda: False, timeout=0.02)

        # Drag the two selected rows onto playlist row 2.
        start = card(3)
        mouse("press", start)
        target = call(hs.engine, pv, "rowScenePos", 2, 0.3)
        steps = 12
        for k in range(1, steps + 1):
            mouse("move", QPointF(start.x() + (target.x() - start.x()) * k / steps,
                                  start.y() + (target.y() - start.y()) * k / steps))
        save("dragging.png")
        QTest.mouseRelease(win, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.NoModifier,
                           QPoint(round(target.x()), round(target.y())))
        spin(lambda: False, timeout=0.2)

        # View → Shaders.
        vm = win.findChild(QObject, "viewMenu")
        sm = win.findChild(QObject, "shadersMenu")
        call(hs.engine, vm, "open")
        spin(lambda: False, timeout=0.2)
        call(hs.engine, sm, "open")
        save("viewshaders.png")
        more = win.findChild(QObject, "moreSuggestedMenu")
        if more is not None:
            call(hs.engine, more, "open")
            save("viewshaders_more.png")
            call(hs.engine, more, "close")
        call(hs.engine, sm, "close")
        call(hs.engine, vm, "close")

        # "Save your shader changes?" after Esc with a tuned look.
        with open(os.path.join(x.shaders.custom_root, ".unsaved.toml"), "w") as f:
            f.write("# name: Shader 2 (tuned)\nbeam_sigma = 0.36\n")
        x.saver._set_pending({"folder": os.path.dirname(cur),
                              "path": os.path.join(x.shaders.custom_root, ".unsaved.toml"),
                              "name": "Comfort SD (tuned)"})
        x.saver._open("pending")
        save("saveprompt.png")
        x.saver.promptCancel()
        spin(lambda: False, timeout=0.2)

        # Settings → Picture.
        win.setProperty("currentTab", win.property("settingsIndex"))
        sv = win.findChild(QObject, "activeShader")
        spin(lambda: False, timeout=0.3)
        flick = None
        if sv is not None:
            from PySide6.QtQuick import QQuickItem
            for o in win.findChildren(QQuickItem):
                if o.metaObject().className().startswith("QQuickFlickable"):
                    flick = o
                    break
            if flick is not None:
                y = sv.mapToItem(flick.property("contentItem"), QPointF(0, 0)).y()
                flick.setProperty("contentY", max(0.0, y - 120))
        save("settings_picture.png")
        from PySide6.QtQuick import QQuickItem
        pick = win.findChild(QQuickItem, "hotkeyShaderPick")
        page = pick
        while page is not None and not page.metaObject().className().startswith("QQuickFlickable"):
            page = page.parentItem()            # the Settings page's own Flickable
        if pick is not None and page is not None:
            y = pick.mapToItem(page.property("contentItem"), QPointF(0, 0)).y()
            page.setProperty("contentY", max(0.0, y - page.height() + 120))
            save("settings_hotkeys.png")
        win.setProperty("currentTab", 0)

        # A narrow window: the box above the playlist.
        win.resize(860, H)
        save("narrow.png")
        bad = [m for m in hs.messages if ".qml" in m and "beamplay_ui" in m]
        if bad:
            print("\n".join(bad), file=sys.stderr)
        win.deleteLater()
    finally:
        hs.close()


if __name__ == "__main__":
    main(sys.argv[1:])
