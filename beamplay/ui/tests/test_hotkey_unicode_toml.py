"""Hotkey strings use TOML-compatible Unicode and control escaping."""

import os
import tomllib
import unittest

from helpers import qapp, tmpdir
from beamplay_ui.hotkeys import HotkeysController
from beamplay_ui import keymap as K


class SupplementaryHotkeyPersistence(unittest.TestCase):
    def test_toml_string_values_round_trip_with_controls_quotes_and_unicode(self):
        path = os.path.join(tmpdir(), "keys.toml")
        # TOML forbids literal DEL, and JSON surrogate escapes for emoji.
        user = {"pause": ['Ctrl+😀', '"', "\\", "\x00", "\x1f", "\x7f", "é"]}
        K.save_user(user, path)
        with open(path, "rb") as saved:
            self.assertEqual(tomllib.load(saved), user)

    def test_accepted_unicode_key_keeps_existing_bindings_readable(self):
        qapp()
        path = os.path.join(tmpdir(), "keys.toml")
        controller = HotkeysController(path=path)
        self.assertTrue(controller.bind("mute", "F12"))
        self.assertEqual(K.load(path).lookup("F12"), "mute")
        self.assertEqual(K.build({"pause": ["😀"]}).lookup("😀"), "pause",
                         "control: the key is supported before serialization")
        # Qt key values can carry the Unicode character; QKeySequence returns
        # this as one character rather than a modifier or a multi-key chord.
        self.assertTrue(controller.capture("pause", 0x1F600, 0, "😀", True))
        loaded = K.load(path)
        self.assertEqual(loaded.lookup("F12"), "mute",
                         "saving an accepted Unicode key broke the whole key file, "
                         f"including an unrelated binding: {loaded.errors}")
        self.assertEqual(loaded.lookup("😀"), "pause")
        self.assertEqual(loaded.errors, [])


if __name__ == "__main__":
    unittest.main()
