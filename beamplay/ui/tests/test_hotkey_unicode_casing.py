"""Unicode key identities survive display casing and saved overrides."""

import os
import unittest

from helpers import qapp, tmpdir
from PySide6.QtCore import Qt
from beamplay_ui.hotkeys import HotkeysController
from beamplay_ui import keymap as K


class UnicodeHotkeyPersistence(unittest.TestCase):
    def test_display_casing_round_trips_without_key_expansion_or_substitution(self):
        for key in ("ß", "ς", "ı", "ﬃ", "a", "é", "PageUp"):
            for mods in ((), ("ctrl", "shift")):
                with self.subTest(key=key, mods=mods):
                    original = K.canon_chord(mods, key)
                    self.assertEqual(K.parse_chord(K.chord_text(original)), original)
                    km = K.build({"pause": [K.chord_text(original)]})
                    self.assertEqual(K.build(K.user_overrides(km.bindings)).bindings, km.bindings)

    def test_captured_sharp_s_keeps_its_identity_after_save(self):
        qapp()
        self.assertEqual(K.build({"pause": ["ß"]}).lookup("ß"), "pause",
                         "control: this is a supported key before serialization")
        path = os.path.join(tmpdir(), "keys.toml")
        controller = HotkeysController(path=path)
        self.assertTrue(controller.capture("pause", int(Qt.Key_ssharp), 0, "ß", True))
        loaded = K.load(path)
        with open(path, encoding="utf-8") as saved:
            text = saved.read()
        self.assertEqual(loaded.lookup("ß"), "pause",
                         f"Qt's ß event was accepted, but saving changed its key identity: {text!r}")


if __name__ == "__main__":
    unittest.main()
