"""Load qml/Main.qml the way the app does (async; see app.py) offscreen and
assert it creates without QML errors or warnings from our files."""

import os
import unittest

from helpers import FAKE_PLAYER, qapp, spin, tmpdir, touch

from PySide6.QtCore import QtMsgType, QUrl, qInstallMessageHandler

from beamplay_ui.app import MAIN_QML, QML_DIR, AsyncLoader, make_engine
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.session import PlayerSession


class QmlSmoke(unittest.TestCase):
    def test_main_loads_async_without_errors(self):
        self.assertEqual(os.environ.get("QT_QPA_PLATFORM"), "offscreen")
        app = qapp()
        d = tmpdir()
        root = os.path.join(d, "videos")
        for n in ("a1.mkv", "a2.mkv", "a10.mkv"):
            touch(os.path.join(root, "Show", n))
        lib = Library(os.path.join(d, "library.db"))
        backend = Backend(lib, binary=os.path.join(d, "no-beamplay"),
                          session_factory=lambda _b: PlayerSession(FAKE_PLAYER))
        messages = []

        def handler(mode, ctx, msg):
            if mode != QtMsgType.QtDebugMsg:
                messages.append(f"{msg} ({ctx.file}:{ctx.line})")
        prev = qInstallMessageHandler(handler)
        engine = make_engine(backend)
        warnings = []
        engine.warnings.connect(lambda errs: warnings.extend(e.toString() for e in errs))
        result = {}
        loader = AsyncLoader(engine, QUrl.fromLocalFile(str(MAIN_QML)),
                             lambda obj, errs: result.update(obj=obj, errs=errs))
        try:
            self.assertTrue(spin(lambda: "obj" in result, timeout=20), "async load never finished")
            self.assertEqual(result["errs"], [])
            win = result["obj"]
            self.assertIsNotNone(win)
            # Populate the browser and playlist so delegates are instantiated.
            engine._extras.browser.model.setFolder(os.path.join(root, "Show"))
            spin(lambda: engine._extras.browser.model.count == 3, timeout=10)
            backend.queue_autoload(os.path.join(root, "Show", "a2.mkv"))
            for tab in (win.property("settingsIndex"), 0):
                win.setProperty("currentTab", tab)
                spin(lambda: False, timeout=0.3)
            self.assertEqual(backend.playlist.count, 2)
            # View → Shaders: Custom (top level, then a submenu per subfolder),
            # Suggested #1-9 and "More suggested", My config, All (a menu per
            # folder), Edit Shader…, Rename / Delete; each section's items under
            # its heading.
            from PySide6.QtCore import QObject
            menu = win.findChild(QObject, "shadersMenu")
            self.assertIsNotNone(menu)
            sh = engine._extras.shaders
            os.makedirs(sh.custom_root, exist_ok=True)
            with open(os.path.join(sh.custom_root, "mine.toml"), "w") as f:
                f.write("# name: Mine\nbeam_sigma = 0.3\n")
            os.makedirs(os.path.join(sh.custom_root, "night"), exist_ok=True)
            with open(os.path.join(sh.custom_root, "night", "dim.toml"), "w") as f:
                f.write("# name: Dim\n# why: for the dark\nwhite_nits = 100\n")
            sh.refresh_custom()
            spin(lambda: False, timeout=0.2)
            n = int(menu.property("count"))
            self.assertGreater(len(sh.suggested), 9, "the real list has more than nine")
            self.assertEqual(n, 11 + 1 + 1 + 9 + 1 + len(sh.groups),
                             "Mine, the night/ submenu, #1-9, More suggested, the folders")
            texts_of = engine.evaluate("(function (m) { const o = []; for (let i = 0; i < m.count; i++) {"
                                       " const it = m.itemAt(i); o.push(it.subMenu ? it.subMenu.title : (it.text || '')) }"
                                       " return o })")
            texts = texts_of.call([engine.newQObject(menu)]).toVariant()
            self.assertEqual(texts[0], "Custom")
            self.assertEqual(texts[1], "Mine", "custom shaders above Suggested")
            i = texts.index("Suggested")
            self.assertTrue(1 < texts.index("night/") < i, "a custom subfolder after the top-level ones")
            self.assertTrue(texts[i + 1].startswith("1 · "))
            self.assertTrue(texts[i + 9].startswith("9 · "))
            self.assertEqual(texts[i + 10], "More suggested")
            more = win.findChild(QObject, "moreSuggestedMenu")
            self.assertEqual(int(more.property("count")), len(sh.suggested) - 9, "every suggestion is listed")
            last = win.findChild(QObject, "shaderItem:" + sh.suggested[-1]["path"])
            self.assertEqual(last.property("text"), sh.suggested[-1]["title"], "no number past 9")
            dim = win.findChild(QObject, "shaderItem:" + os.path.join(sh.custom_root, "night", "dim.toml"))
            self.assertEqual(dim.property("text"), "Dim")
            first_base = sh.groups[0]["items"][0]["path"]
            self.assertIsNotNone(win.findChild(QObject, "allShaderItem:" + first_base))
            self.assertNotEqual(sh.why_of(first_base), "", "base presets carry a description (tooltip)")
            self.assertLess(texts.index("My config (config.toml)"), texts.index("All"))
            self.assertEqual(texts[-3:], ["Edit Shader…", "Rename Custom Shader", "Delete Custom Shader"])
            first = win.findChild(QObject, "shaderItem:" + sh.suggested[0]["path"])
            self.assertIsNotNone(first)
            self.assertTrue(first.property("checked"), "a fresh user starts on the top suggestion")
        finally:
            qInstallMessageHandler(prev)
            engine._extras.shutdown()       # its timers must not outlive the db
            backend.shutdown()
            if result.get("obj") is not None:
                result["obj"].deleteLater()
            spin(lambda: False, timeout=0.1)
            lib.close()
        ours = QUrl.fromLocalFile(str(QML_DIR)).toString()
        if os.environ.get("SMOKE_VERBOSE"):
            print("\n".join(warnings + messages))
        bad = [w for w in warnings + messages if ours in w or "qml" in w.lower() and "beamplay_ui" in w]
        self.assertEqual(bad, [], "\n".join(bad))
        del loader


if __name__ == "__main__":
    unittest.main()
