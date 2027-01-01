"""Shaders (presets): the catalog from suggested.toml, the default for a fresh
user, the Shaders menu model (Suggested + All, check mark, `look` ok and
"needs restart"), the cycle/number keys; the right-hand tune panel (anchors,
margins, fade); still-frame triggers; and sqlite access only on the GUI
thread."""

import json
import os
import sys
import threading
import unittest

from helpers import FAKE_PLAYER, HERE, UI_DIR, qapp, spin, tmpdir, touch

from PySide6.QtCore import Qt

from beamplay_ui import keymap as K
from beamplay_ui import shaders as SH
from beamplay_ui import stills as ST
from beamplay_ui.backend import Backend
from beamplay_ui.config_client import ConfigController
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.overlay import FADE_MS, OverlayController
from beamplay_ui.session import PlayerSession
from test_overlay import FAST, StubSession

FAKE_CLI = [sys.executable, "-I", os.path.join(HERE, "fake_cli.py")]
REAL_PRESETS = os.path.join(os.path.dirname(UI_DIR), "presets")
# A still "grab" that only writes a few bytes to the output path (no ffmpeg).
FAKE_GRAB = lambda path, out, at: [sys.executable, "-I", "-c",  # noqa: E731
                                   "import sys; open(sys.argv[1], 'wb').write(b'jpg')", out]


def make_presets(d, n=11):
    """presets/ with suggested.toml: n listed files that exist, one that doesn't,
    plus folders look/ beam/ and the top level."""
    root = os.path.join(d, "presets")
    names = [f"top{i}.toml" for i in range(n - 3)] + ["look/a.toml", "look/b.toml", "beam/1-x.toml"]
    for nm in names + ["grille/fine.toml", "surprise/s.toml"]:
        touch(os.path.join(root, nm), b"")
    lines = []
    for i, nm in enumerate(names):
        lines += ["[[suggested]]", f'path = "{nm}"', f'title = "Shader {i + 1}"', f'why = "why {i + 1}"', ""]
        if i == 1:
            lines += ["[[suggested]]", 'path = "gone.toml"', 'title = "Missing"', 'why = "-"', ""]
    with open(os.path.join(root, "suggested.toml"), "w") as f:
        f.write("\n".join(lines))
    return root


class Catalog(unittest.TestCase):
    def test_fixture(self):
        root = make_presets(tmpdir())
        sug = SH.load_suggested(root)
        self.assertEqual(len(sug), 11, "the missing file is skipped")
        self.assertEqual([e["title"] for e in sug[:3]], ["Shader 1", "Shader 2", "Shader 3"])
        self.assertTrue(all(os.path.isabs(e["path"]) for e in sug))
        names = [e["name"] for e in SH.find_presets(root)]
        self.assertNotIn("suggested", names, "suggested.toml is not a preset")
        groups = SH.group_presets(SH.find_presets(root))
        self.assertEqual([g["label"] for g in groups], ["look/", "beam/", "grille/", "surprise/", "top level"])
        self.assertEqual([e["title"] for e in groups[0]["items"]], ["a", "b"])

    def test_broken_or_missing_file(self):
        d = tmpdir()
        self.assertEqual(SH.load_suggested(d), [])
        touch(os.path.join(d, "suggested.toml"), b"[[suggested]\nnope")
        self.assertEqual(SH.load_suggested(d), [])

    def test_user_override(self):
        """$XDG_CONFIG_HOME/beamplay/suggested.toml replaces the presets' list
        (relative to itself or absolute) while it exists."""
        root = make_presets(tmpdir())
        cfg = SH.suggested_override()
        self.assertTrue(str(cfg).startswith(os.environ["XDG_CONFIG_HOME"]))
        mine = os.path.join(os.path.dirname(cfg), "shaders", "t1.toml")
        touch(mine, b"")
        other = os.path.join(tmpdir(), "abs.toml")
        touch(other, b"")
        with open(cfg, "w") as f:
            f.write('[[suggested]]\npath = "shaders/t1.toml"\ntitle = "T1"\nwhy = "one"\n\n'
                    f'[[suggested]]\npath = "{other}"\ntitle = "Abs"\nwhy = "two"\n\n'
                    '[[suggested]]\npath = "shaders/gone.toml"\ntitle = "Gone"\nwhy = "-"\n')
        try:
            sug = SH.load_suggested(root)
            self.assertEqual([(e["title"], e["path"]) for e in sug],
                             [("T1", os.path.realpath(mine)), ("Abs", os.path.realpath(other))])
            self.assertEqual(SH.load_suggested(root, override=False)[0]["title"], "Shader 1")
        finally:
            os.remove(cfg)
        self.assertEqual(SH.load_suggested(root)[0]["title"], "Shader 1", "deleting it goes back")

    def test_real_suggested_toml(self):
        sug = SH.load_suggested(REAL_PRESETS)
        self.assertGreaterEqual(len(sug), 10, "the menu shows ten")
        self.assertTrue(all(os.path.isfile(e["path"]) and e["title"] and e["why"] for e in sug))


class DefaultSelection(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.root = make_presets(self.d)
        self.lib = Library(os.path.join(self.d, "lib.db"))
        self.cfg = os.path.join(self.d, "config.toml")
        self._env = dict(os.environ)
        os.environ["FAKE_CONFIG"] = os.path.join(self.d, "fake.json")

    def tearDown(self):
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)

    def ctl(self):
        return ConfigController(lambda: FAKE_CLI, self.lib, presets_root=self.root, sync=True,
                                user_config=self.cfg)

    def test_fresh_user_gets_the_top_suggestion(self):
        c = self.ctl()
        first = SH.load_suggested(self.root)[0]["path"]
        self.assertEqual(c.active_preset(), first)
        self.assertEqual(c.config_path(), self.cfg, "Settings edits config.toml, never a shader")
        self.assertEqual(c.presetNames[0], "My config (config.toml), not created yet",
                         "My config is always offered")
        self.assertEqual(c.presetNames[1], "★ 1 · Shader 1")
        self.assertEqual(c.presetIndex, 1)
        self.assertEqual(c.presetWhy, "why 1")
        self.assertFalse(c.usingUserConfig)

    def test_with_config_toml_your_config_stays_the_default(self):
        touch(self.cfg, b"white_nits = 120\n")
        c = self.ctl()
        self.assertEqual(c.active_preset(), "")
        self.assertEqual(c.config_path(), self.cfg)
        self.assertEqual(c.presetNames[0], "My config (config.toml)")
        self.assertEqual(c.presetIndex, 0)
        c.setPresetIndex(2)                                    # ★ 2
        self.assertEqual(c.active_preset(), SH.load_suggested(self.root)[1]["path"])
        self.assertEqual(self.ctl().presetIndex, 2, "the choice is stored")

    def test_explicit_your_config_without_the_file(self):
        c = self.ctl()
        c.set_preset_path("")
        self.assertEqual(c.active_preset(), "")
        self.assertEqual(c.presetIndex, 0)

class RecordingStub(StubSession):
    def start(self, path, sock, start_at=0.0, extra_args=()):
        super().start(path, sock, start_at, extra_args)
        self.starts = getattr(self, "starts", []) + [(path, start_at, list(extra_args))]


class ShaderBase(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.root = make_presets(self.d)
        self.sug = [e["path"] for e in SH.load_suggested(self.root)]
        self.lib = Library(os.path.join(self.d, "library.db"))
        self.s = RecordingStub()
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: self.s)
        self.x = Extras(self.b, presets_root=self.root, config_sync=True,
                        user_config=os.path.join(self.d, "config.toml"), offset_flag=True,
                        stills_dir=os.path.join(self.d, "stills"), still_command=FAKE_GRAB,
                        restart_delay_ms=40, custom_root=os.path.join(self.d, "shaders"))
        self.sh = self.x.shaders
        self.ov = OverlayController(self.b, keymap=K.build(), shaders=self.sh, **FAST)
        self.ep = [touch(os.path.join(self.d, "Show", f"e{i}.mkv")) for i in (1, 2)]
        self.other = touch(os.path.join(self.d, "Other", "o1.mkv"))
        self.b.playlist.set_items(self.ep + [self.other], 0)
        self.s.path = self.ep[0]

    def tearDown(self):
        self.x.shutdown()
        self.b.shutdown()
        self.lib.close()

    def start(self):
        self.b.playCurrent()
        self.s.connect_()
        return self.s.starts[-1]

    def key(self, name, *mods):
        self.s.keyEvent.emit({"ev": "key", "key": name, "mods": list(mods), "repeat": False})

    def looks(self):
        return [c["path"] for c in self.s.cmds("look")]


class ShaderMenu(ShaderBase):
    def test_start_passes_the_chosen_preset(self):
        _p, _at, args = self.start()
        self.assertEqual(args[args.index("--look") + 1], self.sug[0], "fresh user: top suggestion")
        self.assertNotIn("--config", args, "the shader goes over config.toml, not instead of it")
        self.assertEqual(self.sh.active_path(), self.sug[0])
        self.assertEqual(self.ov._get_preset(), "1 · Shader 1", "the bar shows number · name")

    def test_menu_model_suggested_and_all(self):
        self.start()
        self.ov.openMenu(10, 10)
        row = next(i for i in self.ov.menuItems if i["id"] == "shaders")
        self.assertTrue(row["submenu"])
        self.assertEqual(row["detail"], "1 · Shader 1")
        self.ov.openSubmenu("shaders")
        items = self.ov.menuSubItems
        shaders = [i for i in items if i["id"].startswith("shader:") and i["id"] != "shader:"]
        self.assertEqual(len(shaders), 9, "suggested #1-9 inline")
        self.assertEqual(shaders[0]["sub"], "why 1", "the why as a second line")
        self.assertEqual([i["key"] for i in shaders], [str(n) for n in range(1, 10)])
        self.assertEqual([i["checked"] for i in shaders].count(True), 1)
        self.assertTrue(shaders[0]["checked"])
        # #10 on: "More suggested", with their why and no number key.
        more = next(i for i in items if i["id"] == "shaders:more")
        self.assertTrue(more["submenu"])
        self.assertEqual(more["detail"], "2")
        rows = self.ov._shader_items("shaders:more")
        self.assertEqual([r["id"] for r in rows[1:]], ["shader:" + p for p in self.sug[9:]])
        self.assertEqual([r["sub"] for r in rows[1:]], ["why 10", "why 11"])
        self.assertEqual([r["key"] for r in rows[1:]], ["", ""])
        keys = {i["id"]: i["key"] for i in items}
        self.assertEqual((keys["shader_next"], keys["shader_prev"], keys["shader_default"]), (".", ",", "0"))
        groups = [i["id"] for i in items if i["id"].startswith("shaders:") and i["id"] != "shaders:more"]
        self.assertEqual(groups, ["shaders:look", "shaders:beam", "shaders:grille", "shaders:surprise",
                                  "shaders:top"])
        self.assertTrue(next(i for i in items if i["id"] == "shaders:top")["checked"],
                        "the folder holding the active one is checked")
        # Keyboard: into the submenu, down to a folder, into it, back out.
        self.ov.menuHover(False, [i["id"] for i in self.ov.menuItems].index("shaders"))
        self.key("Right")
        self.assertTrue(self.ov.menuInSub)
        for _ in range(20):
            if self.ov.menuSubItems[self.ov.menuSubIndex]["id"] == "shaders:look":
                break
            self.key("Down")
        self.key("Return")
        self.assertEqual(self.ov.menuSub, "shaders:look")
        sub = self.ov.menuSubItems
        self.assertEqual(sub[0]["id"], "shaders_back")
        self.assertEqual(sub[self.ov.menuSubIndex]["id"], "shader:" + os.path.join(self.root, "look", "a.toml"))
        self.key("Left")
        self.assertEqual(self.ov.menuSub, "shaders")
        self.assertEqual(self.ov.menuSubItems[self.ov.menuSubIndex]["id"], "shaders:look")
        self.assertTrue(self.ov.menuShown)

    def test_look_ok_switches_and_remembers(self):
        self.start()
        self.ov.openMenu(10, 10)
        self.ov.openSubmenu("shaders")
        self.ov.menuActivate("shader:" + self.sug[1])
        self.assertEqual(self.looks(), [self.sug[1]], "look with the absolute path")
        self.assertTrue(self.ov.menuShown, "the menu stays open to show the check")
        checked = [i["id"] for i in self.ov.menuSubItems if i["checked"] and i["id"].startswith("shader:")]
        self.assertEqual(checked, ["shader:" + self.sug[1]])
        self.assertEqual(self.ov.toast, "2 · Shader 2")
        self.assertEqual(self.sh.memory.get(os.path.dirname(self.ep[0])), self.sug[1], "per folder")
        self.assertEqual(self.x.config.chosen_preset(), self.sug[1], "and the global default")
        # status `look` is authoritative once the player reports it.
        self.s.set_status(look=self.sug[3])
        self.assertEqual(self.sh.active_path(), self.sug[3])

    def test_needs_restart_marks_then_restarts_only_on_a_second_click(self):
        self.start()
        self.s.set_status(position=42.5)
        self.s.replies["look"] = (False, "needs restart: tube_lines, crt_hz")
        self.ov.openMenu(10, 10)
        self.ov.openSubmenu("shaders")
        self.ov.menuActivate("shader:" + self.sug[2])
        item = next(i for i in self.ov.menuSubItems if i["id"] == "shader:" + self.sug[2])
        self.assertEqual(item["detail"], "(restart)")
        self.assertIn("needs a restart (tube_lines, crt_hz)", self.ov.toast)
        self.assertEqual(self.sh.active_path(), self.sug[0], "the current look stays")
        spin(lambda: False, timeout=0.2)
        self.assertEqual(self.s.cmds("quit"), [], "never restarts by itself")
        self.assertEqual(len(self.s.starts), 1)
        # Library View menu shows the same mark.
        row = next(r for r in self.sh.suggestedItems if r["path"] == self.sug[2])
        self.assertTrue(row["restart"])
        # The explicit second click: toast first, then quit + start at the spot.
        self.ov.menuActivate("shader:" + self.sug[2])
        self.assertEqual(self.ov.toast, "this shader changes tube_lines, crt_hz; the screen will blink")
        self.assertFalse(self.ov.menuShown)
        self.assertEqual(self.s.cmds("quit"), [], "the toast shows before the blink")
        self.assertTrue(spin(lambda: self.s.cmds("quit"), timeout=5))
        self.s.end()
        self.assertTrue(spin(lambda: len(self.s.starts) == 2, timeout=5))
        path, at, args = self.s.starts[-1]
        self.assertEqual((path, at), (self.ep[0], 42.5), "same file, current position")
        self.assertEqual(args[args.index("--look") + 1], self.sug[2])

    def test_old_player_without_look(self):
        self.start()
        self.s.replies["look"] = (False, "unknown cmd 'look'")
        self.sh.choose(self.sug[4])
        self.assertTrue(self.sh.needsRestart(self.sug[4]))
        self.assertIn("can't switch live", self.ov.toast)

    def test_load_tries_the_folders_shader_but_never_restarts(self):
        self.start()
        self.sh.memory.set(os.path.dirname(self.other), self.sug[5])
        self.s.replies["look"] = (False, "needs restart: tube_lines")
        self.b.go_to(2)                                    # Other/o1.mkv via load
        self.assertEqual(self.looks(), [self.sug[5]])
        self.assertIn("This folder's shader", self.ov.toast)
        spin(lambda: False, timeout=0.2)
        self.assertEqual(self.s.cmds("quit"), [])

    def test_choice_without_a_player(self):
        self.sh.choose(self.sug[3])
        self.assertEqual(self.sh.active_path(), self.sug[3])
        self.assertEqual(self.sh.chosen_for(self.ep[1]), self.sug[3], "same folder")
        self.assertEqual(self.sh.chosen_for(self.other), self.sug[3], "global default for others")
        _p, _at, args = self.start()
        self.assertEqual(args[args.index("--look") + 1], self.sug[3])

class CycleKeys(ShaderBase):
    def test_keys_parse(self):
        km = K.build()
        self.assertEqual(K.conflicts(km), [])
        for key, action in ((",", "shader_prev"), (".", "shader_next"), ("comma", "shader_prev"),
                            ("period", "shader_next"), ("1", "shader_1"), ("9", "shader_9"),
                            ("0", "shader_default")):
            self.assertEqual(km.lookup(key, []), action, key)
            self.assertEqual(km.lookup(key, [], tune_mode=True), action, f"{key} in tune mode")
        self.assertIsNone(km.lookup("V", []), "V stays unbound")
        self.assertEqual(km.lookup(",", ["ctrl"]), "settings")

    def test_cycle_wraps_numbers_and_default(self):
        self.start()
        self.key(".")
        self.assertEqual(self.looks()[-1], self.sug[1])
        self.assertEqual(self.ov.toast, "2 · Shader 2")
        self.key(",")
        self.assertEqual(self.looks()[-1], self.sug[0])
        self.key(",")
        self.assertEqual(self.looks()[-1], self.sug[-1], "wraps to the last suggestion (#11)")
        self.ov.qtKey(Qt.Key.Key_Period.value, 0, ".", False)
        self.assertEqual(self.looks()[-1], self.sug[0], "Qt's '.' routes too, wrapping forward")
        self.key("3")
        self.assertEqual(self.looks()[-1], self.sug[2])
        self.assertEqual(self.ov.toast, "3 · Shader 3")
        folder = os.path.dirname(self.ep[0])
        self.assertEqual(self.sh.memory.get(folder), self.sug[2], "a key pick is remembered per folder")
        self.assertIsNone(self.x.config.chosen_preset(), "but not as the global default")
        self.key("0")
        self.assertEqual(self.looks()[-1], self.sug[0], "0: back to the global default")
        self.assertIsNone(self.sh.memory.get(folder), "and the folder forgets its own")
        self.ov.set_tune(True)
        self.key(".")
        self.assertEqual(self.looks()[-1], self.sug[1], "works in tune mode")

    def test_cycle_marks_restart_without_restarting(self):
        self.start()
        self.s.replies["look"] = (False, "needs restart: scanline_fit")
        self.key(".")
        self.assertTrue(self.sh.needsRestart(self.sug[1]))
        self.key(".")
        self.assertEqual(self.looks()[-1], self.sug[2], "the next press moves on")
        spin(lambda: False, timeout=0.2)
        self.assertEqual(self.s.cmds("quit"), [])


class FakePlayerLook(unittest.TestCase):
    """`look` through PlayerSession and the fake player, both replies."""

    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.root = make_presets(self.d)
        self.sug = [e["path"] for e in SH.load_suggested(self.root)]
        self.lib = Library(os.path.join(self.d, "library.db"))
        self._env = dict(os.environ)
        self.argv = os.path.join(self.d, "argv.jsonl")
        os.environ.update({"FAKE_ARGV_LOG": self.argv, "FAKE_DURATION": "500"})
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: PlayerSession(FAKE_PLAYER, connect_timeout=30, retry_ms=20))
        self.x = Extras(self.b, presets_root=self.root, config_sync=True,
                        user_config=os.path.join(self.d, "config.toml"), offset_flag=True,
                        stills_dir=os.path.join(self.d, "stills"), still_command=FAKE_GRAB,
                        restart_delay_ms=40, custom_root=os.path.join(self.d, "shaders"))
        self.ep = touch(os.path.join(self.d, "Show", "e1.mkv"))
        self.b.playlist.set_items([self.ep], 0)

    def tearDown(self):
        self.x.shutdown()
        self.b.shutdown()
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)

    def argvs(self):
        with open(self.argv) as f:
            return [json.loads(line) for line in f]

    def test_look_ok(self):
        s = self.b.session
        self.b.playCurrent()
        self.assertTrue(spin(lambda: s.connected))
        self.x.shaders.choose(self.sug[1])
        self.assertTrue(spin(lambda: s.status.look == self.sug[1]))
        self.assertEqual(self.x.shaders.active_path(), self.sug[1])
        s.quit()
        self.assertTrue(spin(lambda: not s.running))

    def test_needs_restart_then_restart(self):
        os.environ["FAKE_LOOK_RESTART"] = "tube_lines, crt_hz"
        s = self.b.session
        self.b.playCurrent()
        self.assertTrue(spin(lambda: s.connected))
        s.seekTo(120.0)
        s.setPaused(True)
        self.assertTrue(spin(lambda: s.paused and s.position >= 120.0))
        self.x.shaders.choose(self.sug[2])
        self.assertTrue(spin(lambda: self.x.shaders.needsRestart(self.sug[2])))
        self.assertEqual(len(self.argvs()), 1)
        self.x.shaders.choose(self.sug[2])
        self.assertTrue(spin(lambda: len(self.argvs()) == 2 and s.connected, timeout=20))
        a = self.argvs()[-1]
        self.assertEqual(a[a.index("--look") + 1], self.sug[2])
        self.assertAlmostEqual(float(a[a.index("--start") + 1]), 120.0, delta=0.5)
        s.quit()
        self.assertTrue(spin(lambda: not s.running))


class TunePanel(unittest.TestCase):
    def setUp(self):
        qapp()
        from overlay_harness import Harness
        self.s = StubSession()
        self.h = Harness(self.s, tmpdir(), shaders=True, fade_ms=FADE_MS)

    def tearDown(self):
        self.h.close()

    def test_anchors_margins_and_fade(self):
        self.assertLessEqual(FADE_MS, 150)
        h = self.h
        h.populate()
        root, errs = h.load_overlay()
        self.assertEqual(errs, [])
        h.overlay.attach(root)
        panel, bar = root.property("tuneWindow"), root.property("barWindow")
        self.assertEqual(panel.property("anchorMask"), 1 | 2 | 8, "right + top + bottom")
        self.assertEqual(panel.property("keyboardMode"), 0)
        sw = panel.screen().size().width()
        self.assertEqual(panel.width(), round(sw * 0.28))
        self.s.connect_()
        self.s.set_status(paused=True)
        self.assertFalse(panel.isVisible(), "pausing opens no panel")
        h.overlay.set_tune(True)
        self.assertTrue(panel.isVisible())
        m = h.overlay.layer_props(panel).property("margins")
        gap = panel.property("edgeMargin")
        self.assertGreater(gap, 0)
        float_m = bar.property("bottomMargin")
        self.assertEqual(float_m, 32)
        self.assertEqual((m.left(), m.top(), m.right(), m.bottom()), (0, gap, gap, gap + bar.height() + float_m),
                         "a gap from the edges, clear of the floating bar")
        bm = h.overlay.layer_props(bar).property("margins")
        self.assertEqual((bm.left(), bm.top(), bm.right(), bm.bottom()), (0, 0, 0, 32), "the bar floats 32 px up")
        self.assertTrue(spin(lambda: panel.property("contentOpacity") >= 1.0, timeout=5), "faded in")
        h.overlay.set_tune(False)
        self.assertTrue(panel.isVisible(), "still mapped while it fades out")
        self.assertTrue(spin(lambda: not panel.isVisible(), timeout=5), "unmapped after the fade")
        self.assertLess(panel.property("contentOpacity"), 1.0)
        # P outside tune mode opens nothing (no fullscreen playlist).
        self.s.set_status(paused=False)
        self.s.keyEvent.emit({"ev": "key", "key": "P", "mods": [], "repeat": False})
        self.assertFalse(panel.isVisible())
        self.assertEqual(h.ours(), [], "\n".join(h.ours()))
        self.s.end()
        root.deleteLater()


class Stills(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.s = StubSession()
        self.s.path = touch(os.path.join(self.d, "v", "a.mkv"))
        self.g = ST.StillGrabber(self.s, os.path.join(self.d, "stills"), delay_ms=40, command=FAKE_GRAB)

    def tearDown(self):
        self.g.shutdown()

    def test_command(self):
        cmd = ST.grab_command("/v/a.mkv", "/o.jpg", 61.25)
        self.assertEqual(cmd[cmd.index("-ss") + 1], "61.250")
        self.assertEqual(cmd[cmd.index("-frames:v") + 1], "1")
        vf = cmd[cmd.index("-vf") + 1]
        self.assertTrue(vf.startswith("scale=trunc(iw*sar/2)*2:ih,setsar=1"),
                        "square pixels first: a 4:3 or anamorphic DVD isn't stretched")
        self.assertTrue(vf.endswith(f"scale={ST.WIDTH}:-2"))

    def test_triggers_never_while_playing(self):
        s, g = self.s, self.g
        s.connect_()
        s.set_status(paused=False, position=10.0)
        self.assertFalse(g.request(s.path, 10.0), "never while it plays unpaused")
        spin(lambda: False, timeout=0.15)
        self.assertEqual(g.grabs, [])
        # Pause then resume before the delay: nothing.
        s.set_status(paused=True)
        s.set_status(paused=False)
        spin(lambda: False, timeout=0.15)
        self.assertEqual(g.grabs, [])
        # Pause and stay paused: one grab at the position.
        s.set_status(position=12.0)
        s.set_status(paused=True)
        self.assertTrue(spin(lambda: g.grabs == [(s.path, 12.0)], timeout=5))
        self.assertTrue(spin(lambda: g.revision >= 1, timeout=5), "the result reached the GUI thread")
        self.assertIn("?v=1", g.stillFor(s.path))
        # Exit (Esc back to the library, stop, quit, Alt+F4): at the last position, at once.
        s.set_status(paused=False, position=20.0)
        s.position = 33.0
        s.end()
        self.assertEqual(g.grabs[-1], (s.path, 33.0))
        self.assertTrue(spin(lambda: g.revision >= 2, timeout=5))
        self.assertTrue(os.path.isfile(g.out_path(s.path)))
        self.assertFalse(os.path.exists(g.out_path(s.path) + ".part.jpg"))

class _GuardedConn:
    """Forwards to a sqlite connection and records every use off its thread."""

    def __init__(self, conn, owner, bad):
        self._c, self._owner, self._bad = conn, owner, bad

    def _check(self, what):
        if threading.get_ident() != self._owner:
            self._bad.append((what, threading.current_thread().name))

    def __getattr__(self, name):
        self._check(name)
        return getattr(self._c, name)

    def __enter__(self):
        self._check("__enter__")
        return self._c.__enter__()

    def __exit__(self, *a):
        self._check("__exit__")
        return self._c.__exit__(*a)


class SqliteThreads(unittest.TestCase):
    """The error "SQLite objects created in a thread can only be used in that
    same thread" on the Settings page. The config worker called the binary
    lookup (a db read) inside the job."""

    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.lib = Library(os.path.join(self.d, "library.db"))
        self._env = dict(os.environ)
        os.environ["FAKE_CONFIG"] = os.path.join(self.d, "fake.json")

    def tearDown(self):
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)

    def test_config_reload_in_a_worker_reads_no_db(self):
        self.lib.set_setting("beamplay_bin", json.dumps(FAKE_CLI))
        touch(os.path.join(self.d, "config.toml"), b"")       # config.toml exists: no preset file
        c = ConfigController(lambda: json.loads(self.lib.setting("beamplay_bin")), self.lib,
                             presets_root=make_presets(self.d), sync=False,
                             user_config=os.path.join(self.d, "config.toml"))
        try:
            c.reload()
            self.assertTrue(spin(lambda: c.loaded or c.error, timeout=20))
            self.assertEqual(c.error, "")
            self.assertTrue(c.loaded)
            c.setValue("present_queue", "4")
            self.assertTrue(spin(lambda: c.text("present_queue") == "4" or c.error, timeout=20))
            self.assertEqual(c.error, "")
        finally:
            c.shutdown()

    def test_worker_paths_never_touch_the_connection(self):
        bad = []
        self.lib.conn = _GuardedConn(self.lib.conn, threading.get_ident(), bad)
        root = os.path.join(self.d, "videos")
        paths = [os.path.join(root, "Show", n) for n in ("e1.mkv", "e2.mkv")]
        for path in paths:
            touch(path)
        inspect = os.path.join(self.d, "inspect")
        with open(inspect, "w") as f:
            f.write(f"#!{sys.executable} -I\nimport json, sys\n"
                    "print(json.dumps({'path': sys.argv[-1], 'duration': 100.0, 'audio_tracks': []}))\n")
        os.chmod(inspect, 0o755)
        s = StubSession()
        b = Backend(self.lib, binary=inspect, session_factory=lambda _b: s)
        x = Extras(b, presets_root=make_presets(self.d), config_sync=False,
                   user_config=os.path.join(self.d, "config.toml"),
                   stills_dir=os.path.join(self.d, "stills"), still_command=FAKE_GRAB)
        ov = OverlayController(b, keymap=K.build(), shaders=x.shaders, **FAST)
        try:
            b.queue_autoload(paths[0])                              # probe workers
            x.browser.model.setFolder(os.path.join(root, "Show"))      # listing worker
            # Probe jobs run independently: e2 finishing does not imply e1
            # has finished. Wait for both before checking e1's duration.
            def ready():
                rows = [self.lib.file(path) for path in paths]
                return all(r is not None and r.probe_fresh for r in rows) and x.browser.model.count == 2
            self.assertTrue(spin(ready, timeout=20))
            row = self.lib.file(paths[0])
            self.assertEqual(row.duration, 100.0)
            b.setBinarySetting(inspect)                   # config reload on the worker
            self.assertTrue(spin(lambda: x.config.loaded or x.config.error, timeout=20))
            s.path = row.path
            x.stills.request(row.path, 5.0)               # still grab worker
            x.stills.wait_idle()
            s.connect_()
            ov._probe_tracks()                            # the A/S track probe thread
            spin(lambda: not ov._tracks_inflight, timeout=10)
            spin(lambda: False, timeout=0.2)
            self.assertEqual(bad, [], f"sqlite used off the GUI thread: {bad[:5]}")
        finally:
            x.shutdown()
            b.shutdown()


if __name__ == "__main__":
    unittest.main()
