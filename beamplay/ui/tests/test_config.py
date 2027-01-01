"""config_client: spelling, error parsing, ConfigClient + ConfigController against
fake_cli.py (config.toml only, user keys only, Save as my config), that nothing
ever writes a repo preset, and (when built) a read-only check
against the real binary."""

import json
import os
import subprocess
import sys
import unittest

from helpers import HERE, UI_DIR, qapp, tmpdir, touch

from beamplay_ui import config_client as C
from beamplay_ui.db import Library

FAKE_CLI = [sys.executable, "-I", os.path.join(HERE, "fake_cli.py")]
REAL = os.path.join(os.path.dirname(UI_DIR), "beamplay")
PRESETS = os.path.join(os.path.dirname(UI_DIR), "presets")


class Spelling(unittest.TestCase):
    def test_quote_round_trip(self):
        self.assertEqual(C.unquote('"jpn,ja"'), "jpn,ja")
        self.assertEqual(C.unquote("110"), "110")
        self.assertEqual(C.unquote('"a\\"b"'), 'a"b')
        self.assertTrue(C.is_quoted('""'))
        self.assertEqual(C.spell("eng", True), '"eng"')
        self.assertEqual(C.spell(' 96 ', False), "96")
        self.assertEqual(C.spell('a"b', True), '"a\\"b"')

    def test_parse_set_errors(self):
        err = ('white_nits: strconv.ParseFloat: parsing "abc": invalid syntax\n'
               'crt_hz: crt_hz must be 0 (auto) or a positive rate\n'
               'beamplay: config set: nothing written to /x\nsomething else\n')
        per, other = C.parse_set_errors(err, ["white_nits", "crt_hz"])
        self.assertEqual(set(per), {"white_nits", "crt_hz"})
        self.assertIn("invalid syntax", per["white_nits"])
        self.assertEqual(other, ["something else"])


class Client(unittest.TestCase):
    def setUp(self):
        self.d = tmpdir()
        self.cfg = os.path.join(self.d, "c.json")
        self.c = C.ConfigClient(FAKE_CLI)

    def test_get_set_and_errors(self):
        snap = self.c.get(self.cfg)
        self.assertFalse(snap.exists)
        self.assertEqual(snap.values["audio_lang"], '"jpn,ja"')
        r = self.c.set({"white_nits": "150", "audio_lang": '"eng"'}, self.cfg)
        self.assertTrue(r.ok)
        self.assertEqual(r.snapshot.values["white_nits"], "150")
        bad = self.c.set({"white_nits": "abc", "crt_hz": "-1"}, self.cfg)
        self.assertFalse(bad.ok)
        self.assertEqual(set(bad.errors), {"white_nits", "crt_hz"})
        self.assertEqual(self.c.get(self.cfg).values["white_nits"], "150", "nothing written on error")

    def test_missing_binary(self):
        with self.assertRaises(C.ConfigFailure):
            C.ConfigClient(os.path.join(self.d, "nope")).get()


class Controller(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.lib = Library(os.path.join(self.d, "lib.db"))
        self._env = dict(os.environ)
        self.log = os.path.join(self.d, "cli.jsonl")
        os.environ["FAKE_CLI_LOG"] = self.log
        os.environ["FAKE_CONFIG"] = os.path.join(self.d, "never-used.json")
        self.presets = presets = os.path.join(self.d, "presets")
        touch(os.path.join(presets, "sd480.toml"), b"white_nits = 150\nmask_size = 3\noutput = \"DP-9\"\n"
                                                  b"beam = true\nvolume = 0.5\n")
        touch(os.path.join(presets, "look", "mask-rgb.toml"), b"mask_type = \"rgb\"\n")
        touch(os.path.join(presets, "hd.toml"), b"")
        self.cfg = os.path.join(self.d, "config.toml")
        self.c = C.ConfigController(lambda: FAKE_CLI, self.lib, presets_root=presets, sync=True,
                                    user_config=self.cfg)
        self.c.reload()

    def tearDown(self):
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)

    def cli_calls(self):
        if not os.path.exists(self.log):
            return []
        with open(self.log) as f:
            return [json.loads(l) for l in f]

    def test_sections_only_user_keys(self):
        self.assertEqual([f["key"] for f in self.c.fields("playback")], ["present_queue"],
                         "look keys (crt_hz, pulldown, beam) belong to the shader")
        self.assertEqual(self.c.fields("picture"), [], "Picture is read-only")
        self.assertIn("volume", [f["key"] for f in self.c.fields("audio")])
        self.assertEqual([f["key"] for f in self.c.fields("display")],
                         ["reference_nits", "peak_nits", "nominal_hz"], "output has its own picker")
        self.assertEqual([f["key"] for f in self.c.fields("window")], ["fullscreen", "width", "height"],
                         "plain `beamplay play` only")
        self.assertNotIn("output", self.c.advancedKeys, "placed by OutputPage")
        adv = self.c.advancedKeys
        for k in ("mask_type", "halation", "white_nits", "beam_sigma"):
            self.assertNotIn(k, adv)
        self.assertEqual([f["key"] for f in self.c.fields("subtitles")],
                         ["subtitle_style", "subtitle_font"])
        self.c.setRaw('audio_device_offset."USB DAC"', "0.04")
        self.assertEqual(self.c.text('audio_device_offset."USB DAC"'), "0.04")
        self.assertNotIn('audio_device_offset."USB DAC"', self.c.advancedKeys,
                         "device offsets are on Settings → Audio")

    def test_subtitle_preferences_save_and_reset(self):
        fields = self.c.fields("subtitles")
        self.assertEqual(fields[0]["options"], ["file", "fansub90s"])
        self.c.setValue("subtitle_style", "fansub90s")
        self.c.setValue("subtitle_font", "Missing face,DejaVu Sans")
        self.c.reload()
        self.assertEqual(self.c.text("subtitle_style"), "fansub90s")
        self.assertEqual(self.c.text("subtitle_font"), "Missing face,DejaVu Sans")
        self.c.unset_keys(["subtitle_style", "subtitle_font"])
        self.assertEqual(self.c.text("subtitle_style"), "file")
        self.assertEqual(self.c.text("subtitle_font"), "Cantarell,DejaVu Sans,sans-serif")

    def test_user_keys_from_the_player_or_the_fallback(self):
        self.assertEqual(list(self.c.snapshot.user_keys), list(C.USER_KEYS))
        for key, default in (("pacing", "off"), ("gpu_priority", "default")):
            self.assertEqual(self.c.text(key), default)
            self.assertIn(key, self.c.advancedKeys)
        self.assertTrue(C.is_user_key('audio_device_offset."x"'))
        self.assertFalse(C.is_user_key("white_nits"))
        os.environ["FAKE_NO_USER_KEYS"] = "1"
        self.c.reload()
        self.assertEqual(self.c.snapshot.user_keys, C.USER_KEYS, "an older player: the PROTOCOL list")
        snap = C.Snapshot.from_json({"values": {}, "user_keys": ["output"]})
        self.assertTrue(snap.is_user("output") and not snap.is_user("volume"))

    def test_set_quotes_strings_and_shows_errors_inline(self):
        self.c.setValue("audio_lang", "eng")
        self.assertEqual(self.c.raw("audio_lang"), '"eng"')
        self.assertEqual(self.c.text("audio_lang"), "eng")
        self.c.setValue("present_queue", "9")
        self.assertIn("1-6", self.c.errorFor("present_queue"))
        self.assertEqual(self.c.text("present_queue"), "3")
        self.c.setValue("present_queue", "4")
        self.assertEqual(self.c.errorFor("present_queue"), "")
        self.c.setValues({"fullscreen": True})
        self.assertTrue(self.c.flag("fullscreen"))
        self.c.setRaw("bogus", "1")
        self.assertIn("look key", self.c.errorFor("bogus"), "not a user key: refused before running")
        n = len(self.cli_calls())
        self.c.setValue("white_nits", "140")
        self.assertIn("belongs to the shader", self.c.errorFor("white_nits"))
        self.assertEqual(len(self.cli_calls()), n, "nothing ran for a look key")
        self.c.resetKey("present_queue")
        self.assertTrue(self.c.isDefault("present_queue"))
        import tomllib
        with open(self.cfg, "rb") as f:
            self.assertEqual(tomllib.load(f)["audio_lang"], "eng")
        self.assertTrue(all(call[1] == self.cfg for call in self.cli_calls() if call[0] != "keys"),
                        "every get/set names config.toml")

    def test_preset_choice_never_changes_the_edited_file(self):
        names = self.c.presetNames
        self.assertEqual(names[0], "My config (config.toml), not created yet")
        self.assertEqual(names[1:], ["hd", "look/mask-rgb", "sd480"])
        self.c.setPresetIndex(3)
        self.assertTrue(self.c.active_preset().endswith("sd480.toml"))
        self.assertEqual(self.c.presetIndex, 3)
        self.assertEqual(self.c.config_path(), self.cfg)
        self.assertEqual(self.c.path, self.cfg)
        self.c.setValue("volume", "0.8")
        self.assertEqual(self.c.path, self.cfg)
        self.c.setPresetIndex(0)
        self.assertEqual(self.c.active_preset(), "")

    def test_save_as_my_config_copies_only_the_shaders_look_keys(self):
        shader = os.path.join(self.presets, "sd480.toml")
        # Scheduling belongs to the user, even if a shader file names it.
        with open(shader, "ab") as f:
            f.write(b'pacing = "compositor"\ngpu_priority = "high"\n')
        with open(shader, "rb") as f:
            before = f.read()
        notes = []
        self.c.notice.connect(notes.append)
        self.c.setValue("output", "DP-1")
        self.c.saveAsMyConfig(shader, "SD 480")
        self.assertEqual(self.c.error, "")
        import tomllib
        with open(self.cfg, "rb") as f:
            got = tomllib.load(f)
        self.assertEqual((got["white_nits"], got["mask_size"]), (150, 3))
        self.assertEqual(got["output"], "DP-1", "user keys stay the user's")
        self.assertNotIn("volume", got)
        self.assertNotIn("beam", got, "never saved on")
        self.assertNotIn("pacing", got)
        self.assertNotIn("gpu_priority", got)
        with open(shader, "rb") as f:
            self.assertEqual(f.read(), before, "the shader is only read")
        self.assertIn("Copied 2 look keys of SD 480", notes[-1])
        self.c.saveAsMyConfig("", "")
        self.assertIn("My config", self.c.error)

    def test_real_presets_found(self):
        names = [p["name"] for p in C.find_presets()]
        self.assertIn("sd480", names)
        self.assertIn("look/mask-rgb", names)


class RepoPresetsUntouched(unittest.TestCase):
    """Nothing in Settings (or the custom-shader tools) ever writes a
    file under beamplay/presets/, whatever is chosen or edited."""

    def snapshot(self):
        import hashlib
        out = {}
        for dirpath, _dirs, files in os.walk(PRESETS):
            for n in files:
                p = os.path.join(dirpath, n)
                with open(p, "rb") as f:
                    out[p] = (hashlib.sha1(f.read()).hexdigest(), os.stat(p).st_mtime_ns)
        return out

    def test_no_repo_preset_file_changes(self):
        qapp()
        d = tmpdir()
        env = dict(os.environ)
        log = os.path.join(d, "cli.jsonl")
        os.environ["FAKE_CLI_LOG"] = log
        lib = Library(os.path.join(d, "lib.db"))
        before = self.snapshot()
        self.assertGreater(len(before), 5)
        from beamplay_ui import shaders as SH
        from beamplay_ui.backend import Backend
        from beamplay_ui.extras import Extras
        b = Backend(lib, binary=FAKE_CLI)
        x = Extras(b, config_sync=True, user_config=os.path.join(d, "config.toml"),
                   custom_root=os.path.join(d, "shaders"), stills_dir=os.path.join(d, "s"),
                   quit_fn=lambda: None)
        try:
            c = x.config
            c.reload()
            for i in range(len(c.presetNames)):
                c.setPresetIndex(i)
                c.setValue("audio_lang", "eng")
                c.setValue("volume", "0.9")
                c.setValue("white_nits", "150")          # a look key: refused
                c.setRaw("mask_type", '"rgb"')
                c.resetKey("volume")
            for e in SH.load_suggested()[:3]:
                c.saveAsMyConfig(e["path"], e["title"])
                self.assertFalse(x.shaders.renameCustom(e["path"], "mine"), "base shaders aren't custom")
                self.assertFalse(x.shaders.deleteCustom(e["path"]))
            self.assertEqual(self.snapshot(), before)
            with open(log) as f:
                calls = [json.loads(l) for l in f]
            self.assertTrue(calls)
            self.assertEqual([cl for cl in calls if cl[0] == "set" and not cl[1].endswith("config.toml")], [])
            self.assertFalse(any(os.path.abspath(cl[1]).startswith(PRESETS) for cl in calls if cl[0] == "set"))
        finally:
            x.shutdown()
            b.shutdown()
            lib.close()
            os.environ.clear()
            os.environ.update(env)


@unittest.skipUnless(os.access(REAL, os.X_OK), "beamplay not built")
class RealBinary(unittest.TestCase):
    """Read-only plus a set into a throwaway file: never the user's config."""

    def test_get_and_rejected_set(self):
        d = tmpdir()
        cfg = os.path.join(d, "config.toml")
        c = C.ConfigClient(REAL)
        try:
            snap = c.get(cfg)
        except C.ConfigFailure as e:
            self.skipTest(f"binary without config get: {e}")
        self.assertIn("white_nits", snap.values)
        self.assertTrue(C.is_quoted(snap.values["audio_lang"]))
        bad = c.set({"white_nits": "abc", "crt_hz": "-4"}, cfg)
        self.assertFalse(bad.ok)
        self.assertEqual(set(bad.errors), {"white_nits", "crt_hz"})
        self.assertFalse(os.path.exists(cfg))
        ok = c.set({"audio_lang": C.spell("eng", True), "white_nits": "130"}, cfg)
        self.assertTrue(ok.ok, ok.other)
        self.assertEqual(ok.snapshot.values["audio_lang"], '"eng"')
        # Every section key the pages show is one the player knows (catches renames).
        for sid, _t, fields in C.SECTIONS:
            for key, *_ in fields:
                if key != "volume":
                    self.assertIn(key, snap.values, f"{sid}: {key}")


if __name__ == "__main__":
    unittest.main()
