"""Settings for playback movement and placement (playback_settings.py):

  * step sizes: stored in the db, clamped, used by the keys and the menu, shown
    in the Hotkeys labels;
  * per-device audio offsets: devices from status and config.toml, save and
    remove through `config set/unset`, and the precedence rule (device's offset
    + the folder's correction) in the tracker, start flags and Reset;
  * the output picker: outputs from `probe --json`, writes config output and
    overlay_output together, HDR / not-connected warnings;
  * Hotkeys: unbind one key, stale keys.toml entries, `playlist` retired.
"""

import json
import os
import sys
import unittest

from helpers import HERE, qapp, spin, tmpdir, touch

from beamplay_ui import config_client as C
from beamplay_ui import keymap as K
from beamplay_ui import playback_settings as PS
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.hotkeys import HotkeysController
from beamplay_ui.overlay import OverlayController
from beamplay_ui.track_memory import SeriesMemory, SeriesTracker
from test_overlay import FAST, StubSession

FAKE_CLI = [sys.executable, "-I", os.path.join(HERE, "fake_cli.py")]
OUTPUTS = [{"name": "HDMI-A-1", "width": 2560, "height": 1440, "nominal_hz": 59.95, "hdr": "incapable"},
           {"name": "DP-1", "width": 3840, "height": 2160, "nominal_hz": 240, "hdr": "enabled"}]


class Base(unittest.TestCase):
    def setUp(self):
        qapp()
        self.dir = tmpdir()
        self._env = dict(os.environ)
        os.environ["FAKE_CONFIG"] = os.path.join(self.dir, "never-used.json")
        self.lib = Library(os.path.join(self.dir, "library.db"))
        self.s = StubSession()
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: self.s)
        self.cfg_path = os.path.join(self.dir, "config.toml")
        self.cfg = C.ConfigController(lambda: FAKE_CLI, self.lib, sync=True, user_config=self.cfg_path)
        self.cfg.reload()

    def tearDown(self):
        self.b.shutdown()
        spin(lambda: False, timeout=0.02)
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)


class Steps(Base):
    def test_defaults_store_clamp_reset(self):
        st = PS.StepsController(self.lib)
        self.assertEqual(st.values(), {"seek_small": 10.0, "seek_big": 60.0, "volume": 0.05,
                                       "offset": 0.01, "offset_big": 0.1})
        st.setValue("seek_small", 30)
        st.setValue("volume", 10)            # shown in %
        st.setValue("offset", 5)             # shown in ms
        st.setValue("offset_big", 99999)     # clamped to 2000 ms
        self.assertEqual(self.lib.setting("step_seek_small"), "30.0")
        v = st.values()
        self.assertEqual((v["seek_small"], v["volume"], v["offset"], v["offset_big"]), (30.0, 0.1, 0.005, 2.0))
        st.setValue("seek_big", 60)          # the default: no row
        self.assertIsNone(self.lib.setting("step_seek_big"))
        self.lib.set_setting("step_seek_big", "garbage")
        self.assertEqual(PS.steps(self.lib)["seek_big"], 60.0, "bad stored text -> default")
        row = next(r for r in st.rows if r["id"] == "volume")
        self.assertEqual((row["value"], row["unit"], row["isDefault"]), (10.0, "%", False))
        st.reset("volume")
        self.assertEqual(st.values()["volume"], 0.05)
        st.resetAll()
        self.assertEqual(st.values(), PS.STEP_DEFAULTS)

    def test_keys_and_menu_use_the_steps(self):
        st = PS.StepsController(self.lib)
        st.setValue("seek_small", 5)
        st.setValue("seek_big", 120)
        st.setValue("volume", 10)
        st.setValue("offset", 25)
        st.setValue("offset_big", 250)
        ov = OverlayController(self.b, keymap=K.build(), **FAST)
        self.s.connect_()
        self.s.set_status(audio_offset=-0.15, audio_offset_base=-0.2, audio_device="BT")
        for a in ("seek_forward", "seek_back_big", "volume_down", "audio_offset_up",
                  "audio_offset_down_big", "audio_offset_reset"):
            ov.run(a)
        self.assertEqual([c["by"] for c in self.s.cmds("audio_offset") if "by" in c], [0.025, -0.25])
        self.assertEqual(self.s.cmds("audio_offset")[-1], {"cmd": "audio_offset", "to": -0.2},
                         "Reset goes back to the device's own offset, not 0")
        seeks = [c for c in self.s.sent if c["cmd"] == "seek"]
        self.assertEqual([c.get("by") for c in seeks], [5.0, -120.0])
        self.assertAlmostEqual(self.s.cmds("volume")[-1]["level"], 0.9)
        ov.openMenu(640, 360)
        ov.menuActivate("timing")
        texts = [i["text"] for i in ov.menuSubItems if not i["separator"]]
        self.assertEqual(texts[:2], ["Current: −150 ms", "BT: −200 ms + folder +50 ms"],
                         "the precedence, spelled out")
        self.assertIn("+25 ms", texts)
        self.assertIn("−250 ms", texts)
        self.assertIn("Reset to the device's offset", texts)

    def test_hotkey_labels_show_the_steps(self):
        st = PS.StepsController(self.lib)
        hk = HotkeysController(os.path.join(self.dir, "keys.toml"), steps_fn=st.values)
        st.setValue("seek_small", 15)
        st.setValue("offset_big", 50)
        labels = {r["action"]: r["label"] for r in hk.rows}
        self.assertEqual(labels["seek_forward"], "Seek forward 15 s")
        self.assertEqual(labels["seek_back_big"], "Seek back 60 s")
        self.assertEqual(labels["volume_up"], "Volume up 5 %")
        self.assertEqual(labels["audio_offset_down_big"], "Audio offset −50 ms")
        self.assertEqual(labels["audio_offset_reset"], "Reset audio offset")
        self.assertEqual(labels["shader_next"], "Next shader")
        self.assertIn("custom, then suggested", next(r["section"] for r in hk.rows if r["action"] == "shader_next"))


class StepsRows(Base):
    def test_rows_are_constant_and_hints_follow_the_bindings(self):
        hk = HotkeysController(os.path.join(self.dir, "keys.toml"))
        st = PS.StepsController(self.lib, keys_for=hk.keys_for)
        specs = st.specs
        self.assertEqual([r["id"] for r in specs], list(PS.STEP_DEFAULTS))
        st.setValue("seek_small", 30)
        self.assertEqual(st.specs, specs, "constant: a change never rebuilds the spin boxes")
        self.assertEqual(st.shown["seek_small"], 30.0)
        self.assertFalse(st.isDefault["seek_small"])
        self.assertEqual(st.keyHints["seek_small"], "Left / Right")
        hk.unbind("seek_forward", "Right")
        self.assertEqual(st.keyHints["seek_small"], "Left / no key", "the key list's state, not a fixed string")
        self.assertEqual(PS.key_hint(("a", "b"), None), "")

    def test_setvalue_without_a_change_emits_nothing(self):
        st = PS.StepsController(self.lib)
        seen = []
        st.changed.connect(lambda: seen.append(1))
        st.setValue("seek_small", 10)       # already the default
        self.assertEqual(seen, [])
        st.setValue("seek_small", 11)
        self.assertEqual(seen, [1])

    def test_extras_wires_the_hints_to_the_hotkeys(self):
        x = Extras(self.b, system=False)
        try:
            seen = []
            x.steps.keysChanged.connect(lambda: seen.append(1))
            x.hotkeys.changed.emit()
            self.assertEqual(seen, [1])
            self.assertIn("/", x.steps.keyHints["volume"])
        finally:
            x.shutdown()


class DeviceKeys(unittest.TestCase):
    # strconv.Quote of each name, from Go 1.2x (config/store.go spells keys so).
    GO = [("Speakers", '"Speakers"'), ("a\x7fb", '"a\\x7fb"'), ("bell\a", '"bell\\a"'),
          ("tab\there", '"tab\\there"'), ("Ünïcødé 音", '"Ünïcødé 音"'), ('q"b\\s', '"q\\"b\\\\s"'),
          ("zw\u200bsp", '"zw\\u200bsp"'), ("nbsp\u00a0x", '"nbsp\\u00a0x"'), ("emoji 🎧", '"emoji 🎧"'),
          (b"bad\xffbyte".decode("utf-8", "surrogateescape"), '"bad\\xffbyte"'),
          ("line\u2028sep", '"line\\u2028sep"'), ("x\U000e0001y", '"x\\U000e0001y"')]

    def test_spelled_like_go(self):
        for name, go in self.GO:
            self.assertEqual(PS.go_quote(name), go, repr(name))
            self.assertEqual(PS.go_unquote(go), name, go)
            self.assertEqual(PS.device_of_key(PS.DEVICE_PREFIX + go), name)

    def test_unquote_rejects_what_go_rejects(self):
        for bad in ('"open', '"bad\\q"', '"\\x4"', '"\\ud800"', '"a"b"', 'plain', '"\\u12g4"', '"\\400"'):
            self.assertIsNone(PS.go_unquote(bad), bad)
        self.assertEqual(PS.go_unquote('"\\101\\u00e9"'), "Aé")
        self.assertEqual(PS.go_unquote("`raw\\x`"), "raw\\x")


class AudioOffsets(Base):
    def test_devices_from_status_and_config(self):
        ad = PS.AudioDevices(self.b, self.cfg)
        self.assertEqual(ad.rows, [])
        self.s.connect_()
        self.s.set_status(audio_device="Speakers", audio_offset=0.0, audio_offset_base=0.0)
        self.assertEqual(ad.currentDevice, "Speakers")
        self.assertEqual(json.loads(self.lib.setting(PS.SEEN_SETTING)), ["Speakers"])
        ad.setOffsetMs("BT headphones", 200)
        self.assertEqual(self.cfg.text('audio_device_offset."BT headphones"'), "0.2")
        rows = {r["name"]: r for r in ad.rows}
        self.assertTrue(rows["BT headphones"]["saved"])
        self.assertEqual(rows["BT headphones"]["ms"], 200.0)
        self.assertFalse(rows["Speakers"]["saved"])
        self.assertTrue(rows["Speakers"]["current"])
        self.assertEqual(ad.rows[0]["name"], "Speakers", "the playing device first")
        self.s.set_status(audio_offset=0.03)
        self.assertEqual(ad.summary, "Playing on Speakers: device 0 ms + folder +30 ms = +30 ms")
        ad.removeOffset("BT headphones")
        self.assertNotIn('audio_device_offset."BT headphones"', self.cfg.snapshot.values)
        self.assertNotIn("BT headphones", [r["name"] for r in ad.rows], "never seen playing: gone")
        self.s.running = False
        self.s.runningChanged.emit()
        ad.forget("Speakers")
        self.assertEqual(ad.rows, [])

    def test_tracker_records_the_correction_not_the_total(self):
        mem = SeriesMemory(self.lib)
        tr = SeriesTracker(self.s, mem, lambda _p: None)
        self.s.path = "/show/ep1.mkv"
        self.s.connect_()
        self.s.set_status(audio_offset=-0.2, audio_offset_base=-0.2, audio_track=0, sub_track=0)  # baseline
        self.s.set_status(audio_offset=-0.15)
        self.assertEqual(mem.get("/show")["audio_offset"], 0.05)
        # A device change moves the base and the total together: nothing to record.
        self.s.set_status(audio_offset=0.05, audio_offset_base=0.0)
        self.assertEqual(mem.get("/show")["audio_offset"], 0.05)
        self.s.commandDone.emit("audio_offset", {"to": 0.12}, True, "")
        self.assertEqual(mem.get("/show")["audio_offset"], 0.12, "to= minus the device's base")
        del tr

    def test_start_flag_load_and_carry(self):
        x = Extras(self.b, system=False, offset_flag=True)
        try:
            folder = os.path.join(self.dir, "Show")
            ep1, ep2 = (touch(os.path.join(folder, n)) for n in ("ep1.mkv", "ep2.mkv"))
            x.memory.set_offset(folder, 0.05)
            args = x._start_args(ep1)
            self.assertEqual(args[args.index("--audio-offset-extra") + 1], "0.05")
            self.assertNotIn("--audio-offset-seconds", args)
            # In place: the open device's base + the correction, absolute.
            self.s.connect_()
            self.s.set_status(audio_offset=-0.2, audio_offset_base=-0.2)
            self.assertEqual(x._load_fields(ep2)["audio_offset"], -0.15)
            # The playlist carries the correction, not the old device's latency.
            self.b.queue_autoload(ep1)
            self.s.path = ep1
            self.s.set_status(audio_offset=-0.1, audio_offset_base=-0.2)
            self.b._mirror_offset()
            self.assertAlmostEqual(self.b.carried_offset(), 0.1)
        finally:
            x.shutdown()

    def test_old_player_status_one_base_everywhere(self):
        """A status without audio_offset_base: the carry, the tracker and Reset
        all take the base as audio_offset_seconds (not 0 in one place)."""
        self.cfg.setValue("audio_offset_seconds", "0.1")
        x = Extras(self.b, system=False, offset_flag=True)
        x._config = self.cfg
        try:
            self.assertEqual(self.b.offset_base(self.s.status.from_wire({"audio_offset": 0.3})), 0.1)
            folder = os.path.join(self.dir, "Show")
            ep1 = touch(os.path.join(folder, "ep1.mkv"))
            self.b.queue_autoload(ep1)
            self.s.connect_()
            self.s.path = ep1
            self.s.set_status(audio_offset=0.15)
            self.b._mirror_offset()
            self.assertAlmostEqual(self.b.carried_offset(), 0.05, msg="0.15 - the default 0.1")
            self.assertAlmostEqual(x._current_base(), 0.1)
        finally:
            x.shutdown()

    def test_menu_shortens_a_long_device_name(self):
        from beamplay_ui.overlay_menu_items import DEVICE_CHARS, _short_device
        long = "alsa_output.usb-Focusrite_Scarlett_2i2_USB_Y8ABCDEF123456-00.analog-stereo"
        short = _short_device(long)
        self.assertEqual(len(short), DEVICE_CHARS)
        self.assertTrue(short.startswith("alsa_output.usb") and short.endswith("analog-stereo"), short)
        self.assertEqual(_short_device("BT"), "BT")
        ov = OverlayController(self.b, keymap=K.build(), **FAST)
        self.s.connect_()
        self.s.set_status(audio_offset=-0.15, audio_offset_base=-0.2, audio_device=long)
        ov.openMenu(640, 360)
        ov.menuActivate("timing")
        items = [i for i in ov.menuSubItems if not i["separator"]]
        self.assertEqual(items[1]["text"], short + ": −200 ms + folder +50 ms")
        reset = next(i for i in items if i["id"] == "audio_offset_reset")
        self.assertEqual((reset["text"], reset["detail"]), ("Reset to the device's offset", "−200 ms"))

    def test_menu_saves_total_for_named_device_and_clears_correction(self):
        mem = SeriesMemory(self.lib)
        tr = SeriesTracker(self.s, mem, lambda _p: None)
        ad = PS.AudioDevices(self.b, self.cfg, memory=mem)
        ov = OverlayController(self.b, keymap=K.build(), audio_devices=ad, **FAST)
        notices = []
        self.b.notice.connect(notices.append)
        self.s.connect_()
        self.s.set_status(audio_device='USB DAC', audio_offset=-0.2, audio_offset_base=-0.2)
        self.s.set_status(audio_offset=-0.15)
        self.assertEqual(mem.get("/v")["audio_offset"], 0.05)
        self.b.set_carried_offset(0.05)
        ov.openMenu(640, 360)
        ov.menuActivate("timing")
        item = next(i for i in ov.menuSubItems if i["id"] == "audio_offset_save_device")
        self.assertIn('USB DAC', item["text"])
        self.assertTrue(item["enabled"])
        ov.menuActivate(item["id"])
        self.assertEqual(self.cfg.text(PS.device_key('USB DAC')), "-0.15")
        self.assertEqual(self.s.cmds("audio_offset_base")[-1],
                         {"cmd": "audio_offset_base", "name": 'USB DAC', "to": -0.15})
        self.assertEqual(mem.get("/v")["audio_offset"], 0)
        self.assertEqual(self.b.carried_offset(), 0)
        self.s.commandDone.emit("audio_offset_base", {"name": 'USB DAC', "to": -0.15}, True, "")
        self.s.set_status(audio_offset=-0.15, audio_offset_base=-0.15)
        self.assertEqual(mem.get("/v")["audio_offset"], 0)
        ov.run("audio_offset_reset")
        self.assertEqual(self.s.cmds("audio_offset")[-1]["to"], -0.15)
        self.assertIn('USB DAC', notices[-1])
        self.assertIn("folder correction reset", notices[-1])
        del tr

    def test_save_offset_without_device_is_unavailable(self):
        ad = PS.AudioDevices(self.b, self.cfg)
        ov = OverlayController(self.b, keymap=K.build(), audio_devices=ad, **FAST)
        self.s.connect_()
        self.s.set_status(audio_offset=0.2)
        item = next(i for i in ov._timing_items() if i["id"] == "audio_offset_save_device")
        self.assertFalse(item["enabled"])
        before = dict(self.cfg.snapshot.values)
        ad.saveCurrent()
        self.assertEqual(self.cfg.snapshot.values, before)
        self.assertEqual(self.s.cmds("audio_offset_base"), [])

    def test_failed_config_save_keeps_folder_and_live_offset(self):
        mem = SeriesMemory(self.lib)
        mem.set_offset("/v", 0.05)
        ad = PS.AudioDevices(self.b, self.cfg, memory=mem)
        self.s.connect_()
        self.s.set_status(audio_device="BT", audio_offset=0.15, audio_offset_base=0.1)
        notices = []
        self.b.notice.connect(notices.append)
        from unittest.mock import patch
        with patch.object(self.cfg, "set_spelled", side_effect=lambda _pairs, on_done: on_done(False)):
            ad.saveCurrent()
        self.assertEqual(mem.get("/v")["audio_offset"], 0.05)
        self.assertEqual(self.s.cmds("audio_offset_base"), [])
        self.assertIn("Could not save", notices[-1])

    def test_default_shown_in_both_units(self):
        ad = PS.AudioDevices(self.b, self.cfg)
        self.assertEqual(ad.defaultText, "0 s")
        self.cfg.setValue("audio_offset_seconds", "0.035")
        self.assertEqual(ad.defaultText, "0.035 s = +35 ms")

    def test_output_and_device_keys_left_out_of_advanced(self):
        self.cfg.setRaw('audio_device_offset."USB"', "0.04")
        self.assertNotIn('audio_device_offset."USB"', self.cfg.advancedKeys)
        self.assertNotIn("output", self.cfg.advancedKeys)


class Outputs(Base):
    def picker(self, outs=OUTPUTS, fail=None):
        def probe():
            if fail:
                raise RuntimeError(fail)
            return outs
        p = PS.OutputPicker(self.b, self.cfg, probe_fn=probe, sync=True)
        p.refresh()
        return p

    def test_lists_outputs_default_dp1(self):
        p = self.picker()
        self.assertEqual(p.names, ["HDMI-A-1", "DP-1"])
        self.assertEqual(p.currentName, "DP-1")
        self.assertEqual(p.currentIndex, 1)
        self.assertEqual(p.labels[1], "DP-1 · 3840×2160 @ 240 Hz · HDR on (default)")
        self.assertEqual(p.warning, "")
        self.assertIn("only monitor with HDR on", p.note)

    def test_choose_writes_config_and_overlay_and_warns_without_hdr(self):
        p = self.picker()
        p.choose(0)
        self.assertEqual(self.cfg.text("output"), "HDMI-A-1")
        self.assertEqual(self.b.setting("overlay_output"), "HDMI-A-1", "overlay on the same screen")
        self.assertEqual(p.currentName, "HDMI-A-1")
        self.assertEqual(p.warning, "HDMI-A-1 can't do HDR, and the player needs HDR on its output. DP-1 has it on.")
        p.choose(1)
        self.assertEqual((self.cfg.text("output"), p.warning), ("DP-1", ""))

    def test_first_film_goes_to_the_only_monitor_with_hdr_on(self):
        notices = []
        self.b.notice.connect(notices.append)
        tv = [dict(OUTPUTS[0], name="DP-1", hdr="incapable"), dict(OUTPUTS[1], name="HDMI-A-2")]
        self.assertEqual(self.picker(tv).for_start(), "HDMI-A-2")
        self.assertEqual(self.b.setting("overlay_output"), "HDMI-A-2", "the overlay goes there too")
        self.assertIn("HDMI-A-2", notices[-1])
        # Remembered: a later start asks nobody, and a choice of one's own wins.
        self.assertEqual(self.picker(fail="asked again").for_start(), "HDMI-A-2")
        self.cfg.setValue("output", "DP-3")
        self.assertEqual(self.picker(tv).for_start(), "DP-3")

    def test_overlay_follows_config_when_no_overlay_screen_was_chosen(self):
        self.cfg.setValue("output", "DP-3")
        ov = OverlayController(self.b, keymap=K.build(), config_text=self.cfg.text, **FAST)
        self.assertEqual(ov._output(), "DP-3")
        self.b.setSetting("overlay_output", "DP-2")
        self.assertEqual(ov._output(), "DP-2")

    def test_without_plasma_the_one_monitor_that_can_do_hdr_is_used(self):
        bare = [dict(OUTPUTS[0], name="DP-2", hdr="incapable"), dict(OUTPUTS[1], name="DP-5", hdr="capable")]
        p = self.picker(bare)
        self.assertEqual(p.for_start(), "DP-5")
        self.cfg.setValue("output", "DP-5")
        self.assertIn("Direct display needs no desktop", p.warning)

    def test_an_unclear_first_monitor_is_not_remembered(self):
        notices = []
        self.b.notice.connect(notices.append)
        on = dict(OUTPUTS[1])
        for outs, said in (([on, dict(on, name="DP-2")], "More than one"), ([dict(on, hdr="disabled")], "No monitor")):
            self.assertEqual(self.picker(outs).for_start(), "DP-1")
            self.assertIn(said, notices[-1])
            self.assertIn("Settings", notices[-1])
        self.picker(fail="no kscreen-doctor").for_start()
        self.assertIn("no kscreen-doctor", notices[-1])
        self.assertFalse(self.b.setting("overlay_output"))

    def test_opening_a_film_before_config_load_respects_the_saved_monitor(self):
        with open(self.cfg_path, "w") as f:
            f.write('output = "DP-3"\n')
        x = Extras(self.b, user_config=self.cfg_path, look_flag=True)
        self.addCleanup(x.shutdown)
        x.outputs._probe_fn = lambda: [dict(OUTPUTS[1], name="DP-2")]
        self.assertFalse(x.config.loaded)
        self.assertNotIn("--output", x._start_args("film.mkv"))
        self.assertFalse(self.b.setting("overlay_output"))
        with open(self.cfg_path, "w") as f:
            f.write("volume = 0.5\n")
        args = x._start_args("film.mkv")
        self.assertEqual(args[args.index("--output") + 1], "DP-2")

    def test_choosing_a_monitor_does_not_change_the_look(self):
        from beamplay_ui.config_client import describes_look
        from beamplay_ui.shaders import default_preset
        cfg = os.path.join(tmpdir(), "fresh.toml")
        before = default_preset(config_file=cfg)
        self.assertTrue(before.endswith("sd480.toml"), before)
        with open(cfg, "w") as f:
            f.write('output = "HDMI-A-1"\nvolume = 0.5\naudio_device_offset."USB" = 0.04\n')
        self.assertFalse(describes_look(cfg))
        self.assertEqual(default_preset(config_file=cfg), before)
        # A file that does describe a picture is still the default.
        with open(cfg, "a") as f:
            f.write("white_nits = 120\n")
        self.assertEqual(default_preset(config_file=cfg), "")
        with open(cfg, "w") as f:
            f.write("not toml")
        self.assertEqual(default_preset(config_file=cfg), "", "unreadable: nothing is played over it")

    def test_user_only_config_honours_explicit_choice_and_read_errors(self):
        with open(self.cfg_path, "wb") as f:
            f.write(b'volume = 0.5\n')
        self.assertTrue(self.cfg.active_preset().endswith("sd480.toml"))
        self.lib.set_setting(self.cfg.PRESET_SETTING, "")
        self.assertEqual(self.cfg.active_preset(), "")
        self.lib.del_setting(self.cfg.PRESET_SETTING)
        with open(self.cfg_path, "wb") as f:
            f.write(b'\xff')
        self.assertEqual(self.cfg.active_preset(), "")

    def test_hdr_off_warning(self):
        p = self.picker([dict(OUTPUTS[1], hdr="disabled")])
        self.assertIn("HDR is disabled on DP-1", p.warning)
        self.assertIn("System Settings → Display", p.warning)

    def test_missing_output_and_probe_error(self):
        self.cfg.setValue("output", "DP-3")
        p = self.picker()
        self.assertEqual(p.names[-1], "DP-3")
        self.assertIn("not connected", p.labels[-1])
        self.assertIn("isn't connected", p.warning)
        self.b.setSetting("overlay_output", "DP-1")
        self.assertIn("pick an output to put both on one screen", p.note)
        bad = self.picker(fail="no kscreen-doctor")
        self.assertEqual(bad.error, "no kscreen-doctor")
        self.assertEqual(bad.warning, "", "no guess without a list")
        self.assertEqual(bad.labels, ["DP-3", "DP-1 (default)"],
                         "a failed probe says nothing about what is connected")

    def test_probe_json_through_the_fake_cli(self):
        self.assertEqual([o["name"] for o in PS.probe_outputs(FAKE_CLI)], ["HDMI-A-1", "DP-1"])
        os.environ["FAKE_PROBE_FAIL"] = "boom"
        with self.assertRaises(RuntimeError):
            PS.probe_outputs(FAKE_CLI)


class Hotkeys(unittest.TestCase):
    def setUp(self):
        self.dir = tmpdir()
        self.path = os.path.join(self.dir, "keys.toml")

    def test_unbind_one_key(self):
        hk = HotkeysController(self.path)
        hk.unbind("show_bar", "Tab")
        km = K.load(self.path)
        self.assertEqual(km.keys_for("show_bar"), ["F"])
        self.assertIsNone(km.lookup("Tab"))
        hk.unbind("back", "Esc")
        self.assertIn("always means", hk.message)
        self.assertEqual(K.load(self.path).keys_for("back"), ["Esc"])

    def test_stale_entries_and_retired_playlist(self):
        touch(self.path, b'playlist = ["P"]\nbogus = ["X"]\npause = ["K"]\n')
        hk = HotkeysController(self.path)
        self.assertEqual(hk.stale, ["bogus", "playlist"])
        self.assertNotIn("playlist", [r["action"] for r in hk.rows])
        self.assertTrue(hk.cleanUp())
        self.assertEqual(hk.stale, [])
        with open(self.path) as f:
            text = f.read()
        self.assertNotIn("playlist", text)
        self.assertNotIn("bogus", text)
        self.assertIn('pause = ["K"]', text, "real bindings stay")
        self.assertIn("playlist", K.RETIRED)

    def test_keys_for_is_the_live_table(self):
        hk = HotkeysController(self.path)
        self.assertEqual(hk.keys_for("seek_forward"), ["Right"])
        hk.unbind("seek_forward", "Right")
        self.assertEqual(hk.keys_for("seek_forward"), [])
        self.assertNotIn("playlist", K.ACTIONS)


class RealBinary(unittest.TestCase):
    """Read-only checks against the built player, when there is one."""
    BIN = os.path.join(os.path.dirname(os.path.dirname(HERE)), "beamplay")

    def setUp(self):
        if not os.access(self.BIN, os.X_OK):
            self.skipTest("player not built")

    def test_play_help_lists_the_extra_flag(self):
        from beamplay_ui.track_memory import play_has_flag
        self.assertTrue(play_has_flag(self.BIN, "audio-offset-extra"))

    def test_unset_round_trip(self):
        d = tmpdir()
        cfg = os.path.join(d, "config.toml")
        c = C.ConfigClient(self.BIN)
        r = c.set({'audio_device_offset."BT x"': "0.2", "volume": "0.5"}, cfg)
        self.assertTrue(r.ok, r.other)
        self.assertEqual(r.snapshot.values['audio_device_offset."BT x"'], "0.2")
        key = PS.device_key("BT x")
        self.assertEqual(key, 'audio_device_offset."BT x"', "our spelling matches the player's")
        r = c.unset([key], cfg)
        self.assertTrue(r.ok, r.other)
        self.assertNotIn(key, r.snapshot.values)
        self.assertEqual(r.snapshot.values["volume"], "0.5")

    def test_control_characters_round_trip(self):
        """A name the player spells with \\x7f / \\a (strconv.Quote) still
        comes back as the same device."""
        d = tmpdir()
        cfg = os.path.join(d, "config.toml")
        c = C.ConfigClient(self.BIN)
        name = "odd\x7fdev\a 音"
        key = PS.device_key(name)
        r = c.set({key: "0.1"}, cfg)
        self.assertTrue(r.ok, r.other)
        self.assertIn(key, r.snapshot.values, "same spelling as the player's")
        self.assertIn(name, [PS.device_of_key(k) for k in r.snapshot.values])


if __name__ == "__main__":
    unittest.main()
