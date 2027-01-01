"""Invalid key overrides retain defaults; an empty list deliberately unbinds."""

import os
import unittest

from helpers import tmpdir
from beamplay_ui import keymap as K


class InvalidBindingFallback(unittest.TestCase):
    def test_bad_chord_keeps_the_actions_default_keys(self):
        path = os.path.join(tmpdir(), "keys.toml")
        with open(path, "w") as f:
            f.write('pause = ["Ctr+Space"]\n')
        km = K.load(path)
        self.assertTrue(any("unknown modifier" in e for e in km.errors))
        self.assertEqual(km.lookup("Space"), "pause",
                         "an ignored malformed override must leave the default usable")

    def test_empty_list_still_unbinds(self):
        km = K.build({"pause": []})
        self.assertEqual(km.errors, [])
        self.assertIsNone(km.lookup("Space"))

    def test_valid_chord_in_a_mixed_override_is_used(self):
        km = K.build({"pause": ["Ctr+Space", "Ctrl+Space"]})
        self.assertTrue(km.errors)
        self.assertEqual(km.lookup("Space", ["ctrl"]), "pause")
        self.assertIsNone(km.lookup("Space"))

    def test_all_conflicting_keys_keep_the_remaining_defaults(self):
        km = K.build({"mute": ["X"], "pause": ["X", "Escape"]})
        self.assertEqual(len(km.errors), 2)
        self.assertEqual(km.lookup("Space"), "pause")
        self.assertEqual(km.lookup("X"), "mute")
        self.assertEqual(km.lookup("Escape"), "back")


if __name__ == "__main__":
    unittest.main()
