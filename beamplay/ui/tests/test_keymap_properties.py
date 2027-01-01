"""Saved bindings preserve chord meanings and the pinned Escape action."""
import random
import tempfile
import unittest
from pathlib import Path
import helpers
from beamplay_ui import keymap


class KeymapProperties(unittest.TestCase):
    def test_random_binding_round_trips(self):
        rng = random.Random(0xADC0)
        chords = ["Space", "Esc", "Ctrl+S", "Shift+[", "+", "Shift++",
                  "Alt+Return", "Ctrl+PageUp", "Q", "A"]
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "keys.toml"
            for _ in range(128):
                actions = rng.sample(list(keymap.ACTIONS), rng.randrange(1, 8))
                user = {a: rng.sample(chords, rng.randrange(4)) for a in actions}
                km = keymap.build(user)
                self.assertEqual(km.lookup("Escape"), "back")
                for bindings in km.bindings.values():
                    for chord in bindings:
                        self.assertEqual(keymap.parse_chord(keymap.chord_text(chord)), chord)
                saved = keymap.user_overrides(km.bindings)
                keymap.save_user(saved, path)
                loaded = keymap.load(path)
                self.assertEqual(loaded.bindings, km.bindings, (user, loaded.errors))
