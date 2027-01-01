"""Render the shader editor offscreen to PNGs (no display, dialogs drawn in the
window):

    cd beamplay/ui && python3 -I tests/render_editor.py OUTDIR [WIDTH HEIGHT]

Uses the built player (beamplay/beamplay) for `config get/set` when it exists,
else tests/fake_cli.py (fewer keys). Writes editor_custom.png (a custom shader
in a subfolder, some keys set, one refused value inline), editor_period.png
(scrolled to the bottom, the collapsed period groups open), editor_base.png (a base
shader, read-only, with the duplicate row open), editor_mine.png (My config)
and editor_apply.png (the edited shader on screen, tuned: the apply warning).
Everything lives in temp dirs; ~/.config/beamplay is never read or written.
"""

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from helpers import HERE, UI_DIR, spin, tmpdir  # noqa: E402  (offscreen)

from PySide6.QtCore import QObject, QUrl  # noqa: E402

from beamplay_ui.app import MAIN_QML  # noqa: E402
from overlay_harness import Harness  # noqa: E402
from test_overlay import StubSession  # noqa: E402

REAL = os.path.join(os.path.dirname(UI_DIR), "beamplay")
FAKE_CLI = [sys.executable, "-I", os.path.join(HERE, "fake_cli.py")]


def main(argv):
    out = os.path.abspath(argv[0] if argv else ".")
    W = int(argv[1]) if len(argv) > 2 else 1680
    H = int(argv[2]) if len(argv) > 2 else 1250
    os.makedirs(out, exist_ok=True)
    binary = REAL if os.access(REAL, os.X_OK) else FAKE_CLI
    s = StubSession()
    hs = Harness(s, tmpdir())
    try:
        hs.populate()
        x = hs.engine._extras
        ed = x.shaderEditor
        ed._binary_fn = lambda: binary
        x.config._binary_fn = lambda: binary
        with open(x.config.user_config_path(), "w") as f:
            f.write("output = \"DP-1\"\nwhite_nits = 180\nhalation = 0.02\n")
        sub = os.path.join(x.shaders.custom_root, "night")
        os.makedirs(sub, exist_ok=True)
        custom = os.path.join(sub, "harbour-night.toml")
        with open(custom, "w") as f:
            f.write("# name: Harbour night\nbeam_sigma = 0.34\nmask_type = \"rgb\"\nhalation = 0.025\n"
                    "halation_kernel = \"ring\"\nblack_lift = 0.2\n")
        x.shaders.refresh_custom()
        win, errs = hs.load(QUrl.fromLocalFile(str(MAIN_QML)))
        if errs:
            raise SystemExit("\n".join(errs))
        win.setProperty("nativeDialogs", False)
        win.resize(W, H)
        spin(lambda: False, timeout=0.4)
        dlg = win.findChild(QObject, "shaderEditor")

        def save(name):
            spin(lambda: False, timeout=0.5)
            path = os.path.join(out, name)
            win.grabWindow().save(path)
            print(path)

        from PySide6.QtCore import Q_ARG, QMetaObject
        def open_on(path):
            QMetaObject.invokeMethod(dlg, "edit", Q_ARG("QVariant", path))
            spin(lambda: ed.loaded and not ed.loading, timeout=15)

        open_on(custom)
        ed.setValue("gain", "1.5")               # refused by the player: inline error
        spin(lambda: not ed.loading, timeout=15)
        save("editor_custom.png")

        from PySide6.QtQuick import QQuickItem
        flick = None
        for g in ed.groups:                       # the period options: collapsed groups
            if g["collapsed"]:
                QMetaObject.invokeMethod(dlg, "toggleGroup", Q_ARG("QVariant", g["id"]))
        spin(lambda: False, timeout=0.3)
        for o in dlg.findChildren(QQuickItem) + win.contentItem().findChildren(QQuickItem):
            if o.metaObject().className().startswith("QQuickFlickable") and (
                    flick is None or o.property("contentHeight") > flick.property("contentHeight")):
                flick = o
        spin(lambda: False, timeout=0.3)
        if flick is not None:
            flick.setProperty("contentY", max(0.0, flick.property("contentHeight") - flick.property("height")))
        save("editor_period.png")
        if flick is not None:
            flick.setProperty("contentY", 0)

        base = os.path.join(os.path.dirname(UI_DIR), "presets", "sd480.toml")
        open_on(base)
        win.findChild(QObject, "duplicateRow").setProperty("visible", True)
        win.findChild(QObject, "duplicateName").setProperty("text", ed.suggestedCopyName())
        save("editor_base.png")

        open_on("")
        save("editor_mine.png")

        # The custom shader on screen, tuned, after an edit.
        s.connected = True
        s.status = s.status.from_wire({"look": custom, "tuned": True})
        s.connectedChanged.emit()
        s.statusChanged.emit()
        open_on(custom)
        ed.setValue("diffusion", "0.05")
        spin(lambda: not ed.loading, timeout=15)
        save("editor_apply.png")
        bad = [m for m in hs.messages if ".qml" in m and "beamplay_ui" in m]
        if bad:
            print("\n".join(bad), file=sys.stderr)
        win.deleteLater()
    finally:
        hs.close()


if __name__ == "__main__":
    main(sys.argv[1:])
