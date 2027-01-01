"""Leaving a player and keeping a tuned look (saver.py), custom shaders
(custom_shaders.py, shaders.py), Beam on automatically (autobeam.py), and
`--look` on start, with a scripted session and through the fake player."""

import json
import os
import unittest

from helpers import FAKE_PLAYER, qapp, spin, tmpdir, touch

from beamplay_ui import custom_shaders as C
from beamplay_ui import keymap as K
from beamplay_ui.autobeam import SETTING as AUTO_BEAM
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.overlay import OverlayController
from beamplay_ui.session import PlayerSession
from test_overlay import FAST, StubSession
from test_shaders import FAKE_GRAB, RecordingStub, make_presets


class Base(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.root = make_presets(self.d)
        self.custom = os.path.join(self.d, "shaders")
        self.lib = Library(os.path.join(self.d, "library.db"))
        self.s = RecordingStub()
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: self.s)
        self.quits = []
        self.x = Extras(self.b, presets_root=self.root, config_sync=True,
                        user_config=os.path.join(self.d, "config.toml"), offset_flag=True,
                        stills_dir=os.path.join(self.d, "stills"), still_command=FAKE_GRAB,
                        restart_delay_ms=40, custom_root=self.custom,
                        quit_fn=lambda: self.quits.append(1))
        self.sh, self.sv = self.x.shaders, self.x.saver
        self.ov = OverlayController(self.b, keymap=K.build(), shaders=self.sh, saver=self.sv, **FAST)
        self.ep = [touch(os.path.join(self.d, "Show", f"e{i}.mkv")) for i in (1, 2)]
        self.b.playlist.set_items(self.ep, 0)
        self.s.path = self.ep[0]
        self.done = []
        self.sv.done.connect(self.done.append)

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

    def write_saved(self, cmd, body="beam_sigma = 0.36\n"):
        """What the player's `tune` save writes."""
        os.makedirs(os.path.dirname(cmd["path"]), exist_ok=True)
        with open(cmd["path"], "w") as f:
            if cmd.get("name"):
                f.write(f"# name: {cmd['name']}\n")
            f.write(body)

    def order(self):
        return [c["cmd"] for c in self.s.sent if c["cmd"] in ("tune", "quit", "load")]


class CustomShaders(Base):
    def add(self, stem, name=None):
        os.makedirs(self.custom, exist_ok=True)
        p = os.path.join(self.custom, stem + ".toml")
        with open(p, "w") as f:
            f.write((f"# name: {name}\n" if name else "") + "mask_size = 3\n")
        return p

    def test_listed_by_name_or_stem_hidden_skipped(self):
        a = self.add("zeta", "Alpha night")
        b = self.add("plain")
        self.add(".unsaved")
        self.sh.refresh_custom()
        self.assertEqual([e["title"] for e in self.sh.custom], ["Alpha night", "plain"])
        self.assertEqual([r["path"] for r in self.sh.customItems], [a, b])
        self.assertEqual(self.sh.title_of(a), "Alpha night")
        self.assertIn("✎ Alpha night", self.x.config.presetNames, "Settings → Picture lists them")

    def test_custom_section_above_suggested_in_the_fullscreen_menu(self):
        a = self.add("mine", "Mine")
        self.sh.refresh_custom()
        self.start()
        self.ov.openMenu(10, 10)
        self.ov.openSubmenu("shaders")
        texts = [i["text"] for i in self.ov.menuSubItems]
        self.assertLess(texts.index("Custom"), texts.index("Mine"))
        self.assertLess(texts.index("Mine"), texts.index("Suggested"))
        self.assertIn("My config (config.toml)", texts)
        self.ov.menuActivate("shader:" + a)
        self.assertEqual(self.s.cmds("look")[-1]["path"], a)

    def test_rename_keeps_the_path_delete_forgets_it(self):
        a = self.add("mine", "Mine")
        self.sh.refresh_custom()
        self.sh.choose(a)                                   # folder + global default
        self.assertTrue(self.sh.renameCustom(a, "Mine, softer"))
        self.assertEqual(C.read_name(a), "Mine, softer")
        with open(a) as f:
            self.assertEqual(f.read().count("# name:"), 1)
        self.assertEqual(self.sh.custom[0]["title"], "Mine, softer")
        self.assertEqual(self.sh.chosen_for(self.ep[0]), a, "the folder still uses it")
        self.assertFalse(self.sh.renameCustom(a, "   "))
        self.assertFalse(self.sh.renameCustom(self.sh.suggested[0]["path"], "x"), "base shaders: never")
        self.assertTrue(self.sh.deleteCustom(a))
        self.assertFalse(os.path.exists(a))
        self.assertEqual(self.sh.custom, [])
        self.assertEqual(self.sh.chosen_for(self.ep[0]), self.sh.suggested[0]["path"],
                         "folder and global default fall back to the default")
        self.assertFalse(self.sh.deleteCustom(self.sh.suggested[0]["path"]))
        self.assertTrue(os.path.exists(self.sh.suggested[0]["path"]))

    def test_cycle_custom_then_suggested_digits_suggested_only(self):
        a, b = self.add("a", "A"), self.add("b", "B")
        self.sh.refresh_custom()
        self.start()                                        # on suggestion 1
        self.key(".")
        self.assertEqual(self.s.cmds("look")[-1]["path"], self.sh.suggested[1]["path"])
        self.key(",")
        self.assertEqual(self.s.cmds("look")[-1]["path"], self.sh.suggested[0]["path"])
        self.key(",")
        self.assertEqual(self.s.cmds("look")[-1]["path"], b, "back past the first suggestion: Custom")
        self.key(",")
        self.assertEqual(self.s.cmds("look")[-1]["path"], a)
        self.key(",")
        self.assertEqual(self.s.cmds("look")[-1]["path"], self.sh.suggested[-1]["path"], "wraps")
        self.key("1")
        self.assertEqual(self.s.cmds("look")[-1]["path"], self.sh.suggested[0]["path"], "1-9: Suggested")

    def test_a_player_without_look_gets_config(self):
        """Until the Go side ships --look, a player whose `play --help` lacks it
        gets the shader as --config (the old whole-file behaviour)."""
        self.x._look_flag = False
        _p, _at, args = self.start()
        self.assertNotIn("--look", args)
        self.assertEqual(args[args.index("--config") + 1], self.sh.suggested[0]["path"])
        from beamplay_ui.track_memory import play_has_flag
        import sys
        from helpers import HERE
        self.assertTrue(play_has_flag([sys.executable, "-I", os.path.join(HERE, "fake_player.py")], "look"))

    def test_my_config_means_no_look(self):
        self.sh.choose("")
        _p, _at, args = self.start()
        self.assertNotIn("--look", args)
        self.assertNotIn("--config", args)
        self.assertEqual(self.sh.active_path(), "")
        # Live: `look` with config.toml itself once it exists.
        self.sh.choose(self.sh.suggested[0]["path"])
        touch(self.x.config.user_config_path(), b"")
        self.sh.choose("")
        self.assertEqual(self.s.cmds("look")[-1]["path"], str(self.x.config.user_config_path()))
        self.s.set_status(look=str(self.x.config.user_config_path()))
        self.assertEqual(self.sh.active_path(), "", "config.toml as the look = My config")


class SavePrompt(Base):
    def test_esc_saves_before_quitting_then_asks(self):
        self.start()
        self.s.set_status(tuned=True, position=300.0)
        self.s.held["tune"] = []
        raised = []
        self.x.raiseRequested.connect(lambda: raised.append(1))
        self.key("Escape")
        save = self.s.cmds("tune")[-1]
        self.assertEqual((save["action"], save["path"]), ("save", C.pending_path(self.custom)))
        self.assertEqual(save["name"], "Shader 1 (tuned)", "default: <base shader> (tuned)")
        self.assertEqual(self.s.cmds("quit"), [], "the player must still be alive to save")
        self.write_saved(save)
        self.s.release("tune")
        self.assertEqual(self.order(), ["tune", "quit"], "save request -> reply -> quit")
        self.assertFalse(self.sv.promptOpen, "not over the fullscreen player")
        self.s.end()
        self.assertTrue(raised)
        self.assertTrue(self.sv.promptOpen)
        self.assertEqual((self.sv.promptKind, self.sv.promptName), ("pending", "Shader 1 (tuned)"))
        self.sv.promptSave("Harbour  night")
        self.assertEqual(self.done, ["save"])
        p = os.path.join(self.custom, "harbour-night.toml")
        self.assertEqual(C.read_name(p), "Harbour night")
        self.assertFalse(os.path.exists(save["path"]))
        self.assertEqual(self.sh.chosen_for(self.ep[1]), p, "selected for this folder")
        self.assertEqual(self.quits, [])

    def test_esc_cancel_keeps_the_look_for_the_resume(self):
        self.start()
        self.s.set_status(tuned=True)
        self.s.held["tune"] = []
        self.key("Escape")
        self.write_saved(self.s.cmds("tune")[-1])
        self.s.release("tune")
        self.s.end()
        self.sv.promptCancel()
        self.assertEqual(self.done, ["cancel"])
        self.assertTrue(self.sv.pendingExists)
        _p, _at, args = self.start()                        # Play: resumes with it
        self.assertEqual(args[args.index("--look") + 1], C.pending_path(self.custom))
        self.assertEqual(self.sh.title_of(C.pending_path(self.custom)), "Unsaved tuned shader")
        self.s.end()                                        # the next exit asks again
        self.assertTrue(self.sv.promptOpen)
        self.sv.promptDiscard()
        self.assertFalse(os.path.exists(C.pending_path(self.custom)))
        self.assertFalse(self.sv.pendingExists)
        self.assertEqual(self.done, ["cancel", "discard"])

    def test_a_player_that_ignores_the_path_is_reported(self):
        notices = []
        self.b.notice.connect(notices.append)
        self.start()
        self.s.set_status(tuned=True)
        self.key("Escape")                                  # replies ok, writes nothing
        self.assertEqual(self.order(), ["tune", "quit"])
        self.assertIn("can't save to a path", notices[-1])
        self.s.end()
        self.assertFalse(self.sv.promptOpen or self.sv.pendingExists)

    def test_untuned_esc_just_quits(self):
        self.start()
        self.s.set_status(tuned=False)
        self.key("Escape")
        self.assertEqual(self.order(), ["quit"])
        self.s.end()
        self.assertFalse(self.sv.promptOpen)

    def test_quit_from_the_library_asks_first_and_cancel_aborts(self):
        self.start()
        self.s.set_status(tuned=True)
        self.x.requestQuit(True)                            # Ctrl+Q / Alt+F4 on the library
        self.assertTrue(self.sv.promptOpen)
        self.assertEqual(self.sv.promptKind, "app-live")
        self.assertEqual(self.s.cmds("tune"), [], "nothing sent before an answer")
        self.sv.promptCancel()
        self.assertEqual((self.quits, self.s.cmds("quit")), ([], []), "Cancel aborts the quit")
        self.assertTrue(self.s.running)
        # Save: `tune` save with the name's path, the reply, then the quit.
        self.x.requestQuit(True)
        self.s.held["tune"] = []
        self.sv.promptSave("Late show")
        save = self.s.cmds("tune")[-1]
        self.assertEqual(save, {"cmd": "tune", "action": "save", "path": os.path.join(self.custom, "late-show.toml"),
                                "name": "Late show"})
        self.assertEqual(self.quits, [], "waits for the reply")
        self.write_saved(save)
        self.s.release("tune")
        self.assertEqual(self.quits, [1])
        self.assertEqual(self.sh.chosen_for(self.ep[0]), save["path"])
        self.assertEqual(self.sh.custom[0]["title"], "Late show")

    def test_quit_from_fullscreen_stashes_then_asks_and_cancel_keeps_the_app(self):
        self.start()
        self.s.set_status(tuned=True)
        self.s.held["tune"] = []
        self.ov.closeMenu()
        self.key("Q", "ctrl")                               # Ctrl+Q in the player
        self.ov.quitApp.emit()                              # app.py: quitApp -> requestQuit(False)
        self.x.requestQuit(False)
        self.assertEqual(self.order(), ["tune"])
        self.write_saved(self.s.cmds("tune")[-1])
        self.s.release("tune")
        self.assertEqual(self.order(), ["tune", "quit"])
        self.s.end()
        self.assertEqual(self.sv.promptKind, "app-pending")
        self.sv.promptCancel()
        self.assertEqual(self.quits, [], "Cancel: the app stays")
        self.x.requestQuit(True)                            # quit again: asks about the pending look
        self.assertEqual(self.sv.promptKind, "app-pending")
        self.sv.promptDiscard()
        self.assertEqual(self.quits, [1])
        self.assertFalse(os.path.exists(C.pending_path(self.custom)))

    def test_mpris_quit_goes_through_the_prompt(self):
        self.start()
        self.s.set_status(tuned=True)
        self.x.adapter.quit()
        self.assertEqual(self.order(), ["tune", "quit"])

    def test_moving_to_another_file_stashes_first(self):
        self.start()
        self.s.set_status(tuned=True)
        self.s.held["tune"] = []
        self.b.go_to(1)
        self.assertEqual(self.order(), ["tune"], "the load waits for the save")
        self.write_saved(self.s.cmds("tune")[-1])
        self.s.release("tune")
        self.assertEqual(self.order(), ["tune", "load"])
        self.assertTrue(self.sv.pendingExists)
        self.assertFalse(self.sv.promptOpen, "asked when that player exits")
        self.s.end()
        self.assertTrue(self.sv.promptOpen)

    def test_tune_panel_save_as_shader_types_a_name(self):
        self.start()
        self.key("T")
        self.ov.tuneSaveAs()                                # the button (P does the same)
        self.assertTrue(self.ov.nameEditing)
        self.assertEqual(self.ov.nameText, "Shader 1 (tuned)")
        for _ in range(len("(tuned)")):
            self.key("Backspace")
        for k, mods in (("W", ["shift"]), ("a", []), ("r", []), ("m", []), ("Space", []), ("2", [])):
            self.key(k, *mods)
        self.assertEqual(self.ov.nameText, "Shader 1 Warm 2")
        self.assertEqual(self.s.cmds("tune"), [], "typing sends nothing")
        self.key("Return")
        self.assertFalse(self.ov.nameEditing)
        save = self.s.cmds("tune")[-1]
        self.assertEqual((save["path"], save["name"]),
                         (os.path.join(self.custom, "shader-1-warm-2.toml"), "Shader 1 Warm 2"))
        self.assertTrue(self.ov.tuneMode, "the tune panel stays")
        self.ov.tuneSaveAs()
        self.key("Escape")
        self.assertFalse(self.ov.nameEditing)
        self.assertTrue(self.ov.tuneMode, "Esc only closed the name field")
        self.assertEqual(self.s.cmds("quit"), [])


class AutoBeamStub(Base):
    def test_on_when_beam_ready_once_per_start(self):
        self.start()
        self.s.set_status(beam_ready=False, beam=False)
        self.assertEqual(self.s.cmds("beam"), [])
        self.s.set_status(beam_ready=True, beam=False)
        self.assertEqual(self.s.cmds("beam"), [{"cmd": "beam", "on": True, "auto": True}])
        self.s.set_status(beam_ready=False, beam=False)     # the player's safety cut it
        self.s.set_status(beam_ready=True, beam=False)
        self.assertEqual(len(self.s.cmds("beam")), 1, "never switched back on by the shell")
        self.s.end()
        self.start()                                        # a restart: on again
        self.s.set_status(beam_ready=True, beam=False)
        self.assertEqual(len(self.s.cmds("beam")), 2)

    def test_user_off_and_the_setting(self):
        self.start()
        self.s.set_status(beam_ready=True, beam=True)       # already on: nothing
        self.assertEqual(self.s.cmds("beam"), [])
        self.key("B")                                       # the user turns it off
        self.assertEqual(self.s.cmds("beam"), [{"cmd": "beam"}])
        self.s.end()
        self.start()
        self.s.set_status(beam_ready=True, beam=False)
        self.assertEqual(self.s.cmds("beam"), [{"cmd": "beam"}], "the user's off stands this session")
        self.s.end()
        ab = self.x.autobeam
        self.assertTrue(ab.enabled, "default on")
        ab.setEnabled(False)
        self.assertEqual(self.lib.setting(AUTO_BEAM), "0")
        ab._user_off = False
        self.start()
        self.s.set_status(beam_ready=True, beam=False)
        self.assertEqual(len(self.s.cmds("beam")), 1, "setting off: never")


class ThroughFakePlayer(unittest.TestCase):
    """The real session and the fake player: auto-beam, tuning, Esc with a
    tuned look (file written by the player before it quits), then resume."""

    def test_tune_esc_save_and_resume(self):
        qapp()
        d = tmpdir()
        env = dict(os.environ)
        log, argv = os.path.join(d, "cmds.jsonl"), os.path.join(d, "argv.jsonl")
        os.environ.update({"FAKE_LOG": log, "FAKE_ARGV_LOG": argv, "FAKE_DURATION": "500",
                           "FAKE_BEAM_READY": "0.3", "FAKE_SAVE_DELAY": "0.2"})
        lib = Library(os.path.join(d, "library.db"))
        b = Backend(lib, binary="/nonexistent", session_factory=lambda _b: PlayerSession(FAKE_PLAYER, connect_timeout=30, retry_ms=20))
        custom = os.path.join(d, "shaders")
        x = Extras(b, presets_root=make_presets(d), config_sync=True, user_config=os.path.join(d, "config.toml"),
                   stills_dir=os.path.join(d, "stills"), still_command=FAKE_GRAB, custom_root=custom,
                   offset_flag=True)
        ov = OverlayController(b, keymap=K.build(), shaders=x.shaders, saver=x.saver, **FAST)
        try:
            video = touch(os.path.join(d, "Show", "e1.mkv"))
            b.open(video)
            s = b.session
            self.assertTrue(spin(lambda: s.connected, timeout=15))
            self.assertTrue(spin(lambda: s.status.beam is True, timeout=15),
                            "Beam on automatically once beam_ready")
            for k in ("T", "Q", "Q"):                       # tune: beam width up twice
                s.keyEvent.emit({"ev": "key", "key": k, "mods": [], "repeat": False})
            # Both steps, not just the first one's "tuned" (a race under load).
            self.assertTrue(spin(lambda: s.status.tuned is True and abs(
                (s.status.tune or {}).get("beam_sigma", 0) - 0.34) < 1e-9, timeout=15))
            self.assertAlmostEqual(s.status.tune["beam_sigma"], 0.34)
            rows = {r["key"]: r for r in ov.tuneRows}
            self.assertEqual(rows["beam_sigma"]["text"], "0.34", "exact from status tune")
            s.seekTo(200.0)
            self.assertTrue(spin(lambda: s.position >= 200.0, timeout=15))
            s.keyEvent.emit({"ev": "key", "key": "Escape", "mods": [], "repeat": False})
            self.assertTrue(spin(lambda: not s.running, timeout=20))
            with open(log) as f:
                cmds = [json.loads(l) for l in f]
            names = [c["cmd"] for c in cmds]
            i_save = max(i for i, c in enumerate(cmds) if c["cmd"] == "tune" and c.get("action") == "save")
            self.assertLess(i_save, names.index("quit"), "saved while the player was alive")
            self.assertNotIn("fullscreen", names)
            pending = C.pending_path(custom)
            self.assertTrue(os.path.isfile(pending))
            self.assertTrue(x.saver.promptOpen)
            spot = lib.file(video).last_position
            self.assertGreaterEqual(spot, 199.0)
            self.assertTrue(spin(lambda: os.path.isfile(x.stills.out_path(video)), timeout=10),
                            "the still of that spot")
            x.saver.promptSave("Sharper")
            saved = os.path.join(custom, "sharper.toml")
            with open(saved) as f:
                text = f.read()
            self.assertTrue(text.startswith("# name: Sharper\n"))
            self.assertIn("beam_sigma = 0.34", text)
            # Play: resumes at the spot with the new custom shader.
            ov.playPause()
            self.assertTrue(spin(lambda: s.connected, timeout=15))
            with open(argv) as f:
                a = [json.loads(l) for l in f][-1]
            self.assertAlmostEqual(float(a[a.index("--start") + 1]), spot, delta=0.5)
            self.assertEqual(a[a.index("--look") + 1], saved)
            self.assertTrue(spin(lambda: s.status.look == saved, timeout=15))
            s.quit()
            self.assertTrue(spin(lambda: not s.running, timeout=15))
        finally:
            x.shutdown()
            b.shutdown()
            lib.close()
            os.environ.clear()
            os.environ.update(env)


if __name__ == "__main__":
    unittest.main()
