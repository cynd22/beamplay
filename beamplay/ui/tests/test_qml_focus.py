"""Keyboard focus on the Settings pages whose rows are rebuilt (offscreen):

  * Steps: Up/Down on a spin box keeps moving it (the rows are constant, so
    the spin box is never rebuilt under the focus);
  * Hotkeys: Space on a key's × moves the focus to the next key's ×, then to
    the row's +; a captured key lands on the row's first key;
  * Audio offsets: Enter in a device's field keeps the focus there after the
    save rebuilds the rows; its delete button hands the focus to the field.
"""

import os
import unittest

from helpers import HERE, executable, qapp, spin, tmpdir, touch, visual_control

from PySide6.QtCore import QEvent, Qt, QUrl
from PySide6.QtGui import QKeyEvent
from PySide6.QtWidgets import QApplication

from beamplay_ui.app import MAIN_QML, AsyncLoader, make_engine
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from test_overlay import StubSession

_KEEP = []


class SettingsFocus(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        qapp()
        d = tmpdir()
        cls._env = dict(os.environ)
        os.environ["FAKE_CONFIG"] = os.path.join(d, "config.json")
        cli = executable(os.path.join(d, "beamplay"),
                         f"import sys; sys.path.insert(0, {HERE!r})\n"
                         "import fake_cli; sys.exit(fake_cli.main(sys.argv[1:]))\n")
        touch(os.path.join(os.environ["XDG_CONFIG_HOME"], "beamplay", "keys.toml"),
              b'context_menu = ["Menu", "C"]\n')
        cls.lib = Library(os.path.join(d, "library.db"))
        cls.lib.set_setting("audio_devices_seen", '["Speakers", "BT headphones"]')
        cls.s = StubSession()
        cls.backend = Backend(cls.lib, binary=cli, session_factory=lambda _b: cls.s)
        cls.x = Extras(cls.backend, system=False, config_sync=True)
        cls.x.config.reload()
        cls.x.audioDevices.setOffsetMs("BT headphones", 180)
        engine = make_engine(cls.backend, cls.x)
        cls.engine = engine
        res = {}
        loader = AsyncLoader(engine, QUrl.fromLocalFile(str(MAIN_QML)),
                             lambda o, e: res.update(obj=o, errs=e))
        assert spin(lambda: "obj" in res, timeout=20), "async load never finished"
        assert res["errs"] == [], res["errs"]
        _KEEP.extend([engine, loader])
        cls.win = res["obj"]
        cls.win.setProperty("width", 1300)
        cls.win.setProperty("height", 900)
        cls.win.setProperty("currentTab", cls.win.property("settingsIndex"))
        spin(lambda: False, timeout=0.5)
        cls.win.requestActivate()

    @classmethod
    def tearDownClass(cls):
        cls.x.shutdown()
        cls.backend.shutdown()
        spin(lambda: False, timeout=0.05)
        os.environ.clear()
        os.environ.update(cls._env)

    def focus(self, name, text=None):
        it = visual_control(self.engine, self.win.contentItem(), name, text)
        self.assertIsNotNone(it, name)
        it.forceActiveFocus()
        spin(lambda: False, timeout=0.1)
        return it

    def key(self, k, text=""):
        for t in (QEvent.KeyPress, QEvent.KeyRelease):
            QApplication.sendEvent(self.win, QKeyEvent(t, k, Qt.NoModifier, text))
        spin(lambda: False, timeout=0.2)

    def focused(self):
        """(objectName, text) of the focused control (a spin box's: its own)."""
        f = self.win.activeFocusItem()
        while f is not None and not f.objectName() and f.parentItem() is not None \
                and f.parentItem().objectName().startswith("step_"):
            f = f.parentItem()
        return (f.objectName(), str(f.property("text"))) if f is not None else (None, None)

    def test_steps_spinbox_keeps_the_focus(self):
        self.focus("step_seek_big")
        for want in (61.0, 62.0, 63.0):
            self.key(Qt.Key_Up)
            self.assertEqual(self.x.steps.values()["seek_big"], want, "each Up moves the step")
        self.assertEqual(self.focused()[0], "step_seek_big")
        self.x.steps.reset("seek_big")

    def test_unbind_moves_on_within_the_row(self):
        self.focus("hotkeyUnbind", "Remove Menu from Context menu")
        self.key(Qt.Key_Space, " ")
        self.assertEqual(self.x.hotkeys.keys_for("context_menu"), ["C"])
        self.assertEqual(self.focused(), ("hotkeyUnbind", "Remove C from Context menu"))
        self.key(Qt.Key_Space, " ")
        self.assertEqual(self.focused(), ("hotkeyAdd", "Add a key to Context menu"))
        self.key(Qt.Key_Space, " ")                       # + starts a capture
        self.key(Qt.Key_J, "j")
        self.assertEqual(self.x.hotkeys.keys_for("context_menu"), ["J"])
        self.assertEqual(self.focused(), ("hotkeyKey", "J"), "back on the row's new key")

    def test_device_field_keeps_the_focus_after_enter(self):
        field = self.focus("deviceOffset", "180")
        field.selectAll()
        for k, t in ((Qt.Key_2, "2"), (Qt.Key_5, "5"), (Qt.Key_0, "0")):
            self.key(k, t)
        self.key(Qt.Key_Return)
        self.assertTrue(spin(lambda: self.x.audioDevices.saved().get("BT headphones") == 0.25, timeout=5))
        spin(lambda: False, timeout=0.3)
        self.assertEqual(self.focused(), ("deviceOffset", "250"))
        self.key(Qt.Key_Tab)
        self.assertEqual(self.focused()[1], "Remove the offset for BT headphones")
        self.key(Qt.Key_Space, " ")
        self.assertTrue(spin(lambda: "BT headphones" not in self.x.audioDevices.saved(), timeout=5))
        spin(lambda: False, timeout=0.3)
        self.assertEqual(self.focused(), ("deviceOffset", ""), "the field of the same device")


if __name__ == "__main__":
    unittest.main()
