"""Hotkey capture consumes library shortcuts before they can run (offscreen)."""

import unittest

from helpers import qapp, spin, tmpdir
from overlay_harness import Harness
from test_overlay import StubSession
from beamplay_ui.app import MAIN_QML

from PySide6.QtCore import QUrl, Qt
from PySide6.QtQuick import QQuickItem
from PySide6.QtTest import QTest


class CaptureShortcuts(unittest.TestCase):
    def setUp(self):
        qapp()
        self.h = Harness(StubSession(), tmpdir())
        self.win, errors = self.h.load(QUrl.fromLocalFile(str(MAIN_QML)))
        self.assertEqual(errors, [])
        self.win.setProperty("nativeDialogs", False)
        self.win.setProperty("currentTab", self.win.property("settingsIndex"))
        self.win.requestActivate()
        spin(lambda: False, timeout=0.1)
        self.catcher = self.win.findChild(QQuickItem, "hotkeyCatcher")
        self.page = self.catcher.parentItem()
        jp = self.h.engine.newQObject(self.page)
        jp.property("startCapture").callWithInstance(jp, [
            self.h.engine.toScriptValue("pause"), self.h.engine.toScriptValue(True)])
        self.assertTrue(self.catcher.hasActiveFocus())
        self.assertEqual(self.page.property("capturing"), "pause")

    def tearDown(self):
        self.win.hide()
        self.win.deleteLater()
        self.h.close()

    def test_capture_ctrl_o_does_not_open_the_file_dialog(self):
        QTest.keyClick(self.win, Qt.Key_O, Qt.ControlModifier)
        spin(lambda: False, timeout=0.1)
        self.assertEqual(self.win.property("lastDialog"), "",
                         "Ctrl+O ran Open File instead of entering hotkey capture")
        self.assertEqual(self.page.property("capturing"), "")
        self.assertTrue(self.h.engine._extras.hotkeys.pending,
                        "the existing binding should produce the Move it conflict prompt")

    def test_capture_ctrl_q_does_not_quit(self):
        quits = []
        self.h.engine._extras.saver._quit_fn = lambda: quits.append(True)
        QTest.keyClick(self.win, Qt.Key_Q, Qt.ControlModifier)
        spin(lambda: False, timeout=0.1)
        self.assertEqual(quits, [], "Ctrl+Q quit while the UI was asking to capture a key")
        self.assertEqual(self.page.property("capturing"), "")
        self.assertTrue(self.h.engine._extras.hotkeys.pending)


if __name__ == "__main__":
    unittest.main()
