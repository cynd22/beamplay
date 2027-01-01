"""Offscreen async load of Main.qml with the new pages populated: Settings
(config loaded from fake_cli, Advanced expanded, an inline error shown), the
Continue watching row, remembered folders. Fails on any QML warning from our
files. SMOKE_PNG_DIR=dir also saves each tab as a PNG (offscreen only)."""

import os
import time
import unittest

from helpers import FAKE_PLAYER, HERE, executable, qapp, spin, tmpdir, touch

from PySide6.QtCore import QObject, QtMsgType, QUrl, qInstallMessageHandler

from beamplay_ui.app import MAIN_QML, QML_DIR, AsyncLoader, make_engine
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.session import PlayerSession


_KEEP = []


class QmlFeatures(unittest.TestCase):
    def test_pages_load_and_render(self):
        self.assertEqual(os.environ.get("QT_QPA_PLATFORM"), "offscreen")
        app = qapp()
        d = tmpdir()
        env = dict(os.environ)
        os.environ["FAKE_CONFIG"] = os.path.join(d, "config.json")
        cli = executable(os.path.join(d, "beamplay"),
                         f"import sys; sys.path.insert(0, {HERE!r})\n"
                         "import fake_cli; sys.exit(fake_cli.main(sys.argv[1:]))\n")
        root = os.path.join(d, "videos")
        for n in ("e1.mkv", "e2.mkv", "e3.mkv"):
            touch(os.path.join(root, "Show", n))
        lib = Library(os.path.join(d, "library.db"))
        lib.set_setting("audio_devices_seen", '["Fake speakers", "BT headphones"]')
        backend = Backend(lib, binary=cli, session_factory=lambda _b: PlayerSession(FAKE_PLAYER))
        extras = Extras(backend, system=False, config_sync=True)
        messages = []

        def handler(mode, ctx, msg):
            if mode != QtMsgType.QtDebugMsg:
                messages.append(f"{msg} ({ctx.file}:{ctx.line})")
        prev = qInstallMessageHandler(handler)
        engine = make_engine(backend, extras)
        warnings = []
        engine.warnings.connect(lambda errs: warnings.extend(e.toString() for e in errs))
        result = {}
        loader = AsyncLoader(engine, QUrl.fromLocalFile(str(MAIN_QML)),
                             lambda obj, errs: result.update(obj=obj, errs=errs))
        png_dir = os.environ.get("SMOKE_PNG_DIR")
        try:
            self.assertTrue(spin(lambda: "obj" in result, timeout=20), "async load never finished")
            self.assertEqual(result["errs"], [])
            win = result["obj"]
            e2 = os.path.join(root, "Show", "e2.mkv")
            lib.ensure_file(e2, 1, 1.0)
            lib.set_position(e2, 30.0, played_at=time.time())
            extras._rebuild_continue()
            extras.memory.set_offset(os.path.join(root, "Show"), 0.2)
            extras.memoryChanged.emit()
            extras.config.reload()
            extras.config.setValue("present_queue", "9")    # inline error from the player
            self.assertTrue(extras.config.errorFor("present_queue"))
            extras.audioDevices.setOffsetMs("BT headphones", 180)
            self.assertTrue(spin(lambda: extras.outputs.loaded, timeout=10), "probe --json never answered")
            self.assertEqual(extras.outputs.names, ["HDMI-A-1", "DP-1"])
            self.assertEqual(len(extras.continueItems), 1)
            win.setProperty("width", 1400)
            win.setProperty("height", int(os.environ.get("SMOKE_PNG_HEIGHT", "1000")))
            for tab in (win.property("settingsIndex"), 0):
                win.setProperty("currentTab", tab)
                if tab == win.property("settingsIndex"):
                    toggle = win.findChild(QObject, "advancedToggle")
                    self.assertIsNotNone(toggle)
                    toggle.setProperty("checked", True)
                spin(lambda: False, timeout=0.5)
                if tab == win.property("settingsIndex"):
                    # The new Settings pages: present, with names a screen reader can read.
                    for name in ("outputBox", "offsetPrecedence", "hotkeyStale", "outputWarning"):
                        self.assertIsNotNone(win.findChild(QObject, name), name)
                    box = win.findChild(QObject, "outputBox")
                    self.assertEqual(box.property("currentIndex"), 1, "DP-1, the default")
                    hold = win.findChild(QObject, "holdNotifications")
                    self.assertIsNotNone(hold)
                    self.assertTrue(hold.property("checked"), "notification hold defaults on")
                    hold.setProperty("checked", False)
                    hold.toggled.emit()
                    self.assertEqual(lib.setting("hold_notifications"), "0")
                    extras.notifications.setEnabled(True)
                    self.assertTrue(spin(lambda: hold.property("checked")))
                    # Repeater delegates aren't QObject children: count them.
                    self.assertEqual(win.findChild(QObject, "stepRows").property("count"), 5)
                    self.assertEqual(win.findChild(QObject, "deviceRows").property("count"), 2)
                if png_dir:
                    os.makedirs(png_dir, exist_ok=True)
                    win.grabWindow().save(os.path.join(png_dir, f"tab{tab}.png"))
        finally:
            qInstallMessageHandler(prev)
            extras.shutdown()
            backend.shutdown()
            # Hide, but keep the window and engine alive until the process exits:
            # tearing a Kirigami window down mid-suite crashed a later window's
            # polish (libKirigamiPrimitives) in the next test.
            if result.get("obj") is not None:
                result["obj"].setProperty("visible", False)
            _KEEP.append((engine, result.get("obj"), loader, extras, backend))
            spin(lambda: False, timeout=0.2)
            lib.close()
            os.environ.clear()
            os.environ.update(env)
        ours = QUrl.fromLocalFile(str(QML_DIR)).toString()
        if os.environ.get("SMOKE_VERBOSE"):
            print("\n".join(warnings + messages))
        bad = [w for w in warnings + messages if ours in w or "qml" in w.lower() and "beamplay_ui" in w]
        self.assertEqual(bad, [], "\n".join(bad))
        del loader


if __name__ == "__main__":
    unittest.main()
