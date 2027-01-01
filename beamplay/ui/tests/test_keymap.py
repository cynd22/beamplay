"""keymap.py: defaults, keys.toml parsing, conflicts and tune-mode gating."""

import os
import unittest

from helpers import tmpdir

from beamplay_ui import keymap as K


def write(path, text):
    with open(path, "w") as f:
        f.write(text)
    return path


class Defaults(unittest.TestCase):
    def setUp(self):
        self.km = K.build()

    def test_no_conflicts_or_errors(self):
        self.assertEqual(K.conflicts(self.km), [])
        self.assertEqual(self.km.errors, [])

    def test_requested_defaults(self):
        look = self.km.lookup
        self.assertEqual(look("Space"), "pause")
        self.assertEqual(look("Left"), "seek_back")
        self.assertEqual(look("Right", ["shift"]), "seek_forward_big")
        self.assertEqual(look("Up"), "volume_up")
        self.assertEqual(look("M"), "mute")
        self.assertEqual(look("["), "audio_offset_down")
        self.assertEqual(look("]"), "audio_offset_up")
        self.assertEqual(look("A"), "audio_track_next")
        self.assertEqual(look("S"), "sub_track_next")
        self.assertIsNone(look("P"), "playlist is retired (no fullscreen playlist)")
        self.assertEqual(look("B"), "beam")
        self.assertEqual(look("F"), "show_bar")
        self.assertEqual(look("Tab"), "show_bar")
        self.assertEqual(look("PageUp"), "chapter_prev")
        self.assertEqual(look("PageDown"), "chapter_next")
        self.assertEqual(look("Return"), "next_item")          # SDL's name
        self.assertEqual(look("Escape"), "back")
        self.assertEqual(look("T"), "tune_mode")

    def test_exact_modifiers(self):
        self.assertIsNone(self.km.lookup("Space", ["ctrl"]))
        self.assertEqual(self.km.lookup("Left", ["shift"]), "seek_back_big")
        # Lock-ish modifiers the player may report are ignored.
        self.assertEqual(self.km.lookup("Left", ["caps", "num"]), "seek_back")

    def test_name_aliases(self):
        for name in ("Return", "Enter", "Keypad Enter", "return"):
            self.assertEqual(self.km.lookup(name), "next_item", name)
        for name in ("PgUp", "Page Up", "PageUp"):
            self.assertEqual(self.km.lookup(name), "chapter_prev", name)
        self.assertEqual(self.km.lookup("a"), "audio_track_next")


class TuneGating(unittest.TestCase):
    def setUp(self):
        self.km = K.build()

    def test_tune_keys_only_in_tune_mode(self):
        self.assertIsNone(self.km.lookup("Q"))
        self.assertIsNone(self.km.lookup("Backspace"))
        self.assertEqual(self.km.lookup("Q", tune_mode=True), "tune_beam_width_up")
        # A/S/P mean tune in tune mode, not tracks/playlist.
        self.assertEqual(self.km.lookup("A", tune_mode=True), "tune_beam_width_down")
        self.assertEqual(self.km.lookup("S", tune_mode=True), "tune_beam_bloom_down")
        self.assertEqual(self.km.lookup("P", tune_mode=True), "tune_save")
        self.assertEqual(self.km.lookup("Backspace", tune_mode=True), "tune_reset")
        # T leaves tune mode; other keys keep working.
        self.assertEqual(self.km.lookup("T", tune_mode=True), "tune_mode")
        self.assertEqual(self.km.lookup("Space", tune_mode=True), "pause")
        self.assertEqual(self.km.lookup("B", tune_mode=True), "beam")

    def test_codes_match_tune_go(self):
        # native.c: Q=1 A=2 W=3 S=4 E=5 D=6 (T/R)=7 G=8 Y=9 H=10 U=11 J=12 I=13 K=14 O=15 L=16 X=17 Z=18 P=19 BS=20
        keys = {"Q": 1, "A": 2, "W": 3, "S": 4, "E": 5, "D": 6, "R": 7, "G": 8, "Y": 9, "H": 10,
                "U": 11, "J": 12, "I": 13, "K": 14, "O": 15, "L": 16, "X": 17, "Z": 18,
                "P": 19, "Backspace": 20}
        for key, code in keys.items():
            self.assertEqual(K.tune_code(self.km.lookup(key, tune_mode=True)), code, key)
        self.assertIsNone(K.tune_code("pause"))


class UserFile(unittest.TestCase):
    def test_missing_file_is_defaults(self):
        km = K.load(os.path.join(tmpdir(), "nope.toml"))
        self.assertEqual(km.errors, [])
        self.assertEqual(km.lookup("Space"), "pause")

    def test_override_steals_default_chord(self):
        p = write(os.path.join(tmpdir(), "keys.toml"),
                  'beam = ["P", "Shift+B"]\npause = "K"\n')
        km = K.load(p)
        self.assertEqual(km.errors, [])
        self.assertEqual(km.lookup("P"), "beam")
        self.assertEqual(km.lookup("B", ["shift"]), "beam")
        self.assertIsNone(km.lookup("B"))                        # beam's defaults replaced
        self.assertEqual(km.lookup("K"), "pause")                # bare string accepted
        self.assertIsNone(km.lookup("Space"))
        # Tune table untouched: P still saves in tune mode.
        self.assertEqual(km.lookup("P", tune_mode=True), "tune_save")
        self.assertEqual(K.conflicts(km), [])

    def test_retired_action_is_ignored_quietly(self):
        """Add Folder to Library went with the library; a
        keys.toml that still binds it is no error and frees nothing."""
        km = K.build({"add_library_folder": ["Ctrl+Shift+O"]})
        self.assertEqual(km.errors, [])
        self.assertIsNone(km.lookup("O", ["ctrl", "shift"]))
        self.assertNotIn("add_library_folder", K.DEFAULTS)

    def test_user_duplicates_and_bad_entries_are_reported(self):
        p = write(os.path.join(tmpdir(), "keys.toml"),
                  'mute = ["X"]\nbeam = ["X", "Hyper+Q"]\nfly = ["Z"]\npause = 3\n')
        km = K.load(p)
        joined = "\n".join(km.errors)
        self.assertIn("already bound to mute", joined)
        self.assertIn("unknown modifier", joined)
        self.assertIn("unknown action 'fly'", joined)
        self.assertIn("pause: expected a list", joined)
        self.assertEqual(km.lookup("X"), "mute")
        self.assertEqual(km.lookup("Space"), "pause")            # bad entry keeps defaults
        self.assertEqual(K.conflicts(km), [])

    def test_esc_is_pinned_to_back(self):
        """Esc always means back, whatever keys.toml says."""
        p = write(os.path.join(tmpdir(), "keys.toml"),
                  'back = ["Q"]\nmute = ["Esc", "X"]\ntune_reset = ["Escape"]\n')
        km = K.load(p)
        joined = "\n".join(km.errors)
        self.assertIn("mute: Esc always means back; ignored", joined)
        self.assertIn("tune_reset: Escape always means back; ignored", joined)
        self.assertEqual(km.lookup("Esc"), "back")
        self.assertEqual(km.lookup("Esc", tune_mode=True), "back")
        self.assertEqual(km.lookup("Q"), "back", "other keys can be added to back")
        self.assertEqual(km.keys_for("back"), ["Esc", "Q"])
        self.assertEqual(km.lookup("X"), "mute")
        self.assertEqual(K.conflicts(km), [])
        km = K.build({"back": []})
        self.assertEqual(km.keys_for("back"), ["Esc"], "back can't be emptied")
        self.assertEqual(K.user_overrides(km.bindings), {})

    def test_tune_override_only_touches_tune_table(self):
        p = write(os.path.join(tmpdir(), "keys.toml"), 'tune_white_nits_up = ["M"]\n')
        km = K.load(p)
        self.assertEqual(km.lookup("M"), "mute")
        self.assertEqual(km.lookup("M", tune_mode=True), "tune_white_nits_up")
        self.assertIsNone(km.lookup("O", tune_mode=True))

    def test_broken_toml_falls_back(self):
        p = write(os.path.join(tmpdir(), "keys.toml"), 'pause = ["Space"\n')
        km = K.load(p)
        self.assertTrue(km.errors and "keys.toml" in km.errors[0])
        self.assertEqual(km.lookup("Space"), "pause")

    def test_config_path_follows_xdg(self):
        self.assertEqual(str(K.config_path()),
                         os.path.join(os.environ["XDG_CONFIG_HOME"], "beamplay", "keys.toml"))

    def test_chord_parsing(self):
        self.assertEqual(K.parse_chord("Shift+Left"), (frozenset({"shift"}), "left"))
        self.assertEqual(K.parse_chord("ctrl+shift++"), (frozenset({"ctrl", "shift"}), "+"))
        self.assertEqual(K.chord_text(K.parse_chord("shift+pgup")), "Shift+PageUp")
        with self.assertRaises(K.BindingError):
            K.parse_chord("")


if __name__ == "__main__":
    unittest.main()
