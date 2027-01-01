"""Source fixes (source_fixes.py): deband and deflicker as the player's source
layer, remembered per folder over a global default.

  * the mapping to the player's keys (strengths, Custom, null = the shader's);
  * per-folder memory and the default's precedence, "Use default for this
    folder", Remembered per folder / Forget;
  * starting (`--source`), the `source` command on a change and on a `load`
    into another folder, a retry while a load is in flight, an old player;
  * the fullscreen menu's Source submenu, the bar's db / df marks, toasts and
    a deband failure from status;
  * Settings → Source (offscreen QML) and the fake player end to end.
"""

import json
import os
import unittest

from helpers import FAKE_PLAYER, qapp, spin, tmpdir, touch, visual_control

from PySide6.QtCore import Q_ARG, QMetaObject, QUrl

from beamplay_ui import keymap as K
from beamplay_ui import source_fixes as SF
from beamplay_ui.app import MAIN_QML, AsyncLoader, make_engine
from beamplay_ui.backend import Backend
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from beamplay_ui.overlay import OverlayController
from beamplay_ui.session import PlayerSession
from test_overlay import FAST, StubSession

NULLS = dict.fromkeys(SF.KEYS)


_KEEP = []


class Mapping(unittest.TestCase):
    def test_nothing_set_sends_nulls(self):
        self.assertEqual(SF.player_fields({}, {}), NULLS)
        self.assertEqual(SF.flag_text(NULLS), "")

    def test_strengths_and_custom(self):
        f = SF.player_fields({"deband": True}, {})
        self.assertEqual((f["deband"], f["deband_threshold"], f["deband_iterations"]), (True, 48, 2),
                         "on without a strength: Normal")
        self.assertIsNone(f["deflicker"], "deflicker not set: the shader's")
        f = SF.player_fields({"deband": True, "deband_strength": "strong",
                              "deflicker": True, "deflicker_strength": "light"}, {})
        self.assertEqual(f["deband_threshold"], 96)
        self.assertEqual((f["deflicker"], f["deflicker_window"]), (0.5, 0.5))
        f = SF.player_fields({"deband": False, "deflicker": False}, {})
        self.assertEqual((f["deband"], f["deflicker"], f["deband_threshold"]), (False, 0.0, None))
        custom = {"deband_threshold": 128, "deflicker": 0.3}
        f = SF.player_fields({"deband": True, "deband_strength": "custom",
                              "deflicker": True, "deflicker_strength": "custom"}, custom)
        self.assertEqual((f["deband_threshold"], f["deband_grain"], f["deflicker"], f["deflicker_window"]),
                         (128, 32, 0.3, 0.5), "Custom: Settings' numbers, Normal for the rest")
        self.assertEqual(SF.flag_text(SF.player_fields({"deband": True}, {})),
                         "deband=true,deband_iterations=2,deband_threshold=48,deband_radius=16,deband_grain=32")

    def test_strength_of_status_numbers(self):
        st = dict(SF.DEBAND_PRESETS["strong"], deflicker=0.8, deflicker_window=0.5)
        self.assertEqual(SF.strength_of("deband", st, {}), "strong")
        self.assertEqual(SF.strength_of("deflicker", st, {}), "normal")
        st["deband_grain"] = 7
        self.assertEqual(SF.strength_of("deband", st, {}), "", "a shader's own numbers: none checked")


class Base(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self.lib = Library(os.path.join(self.d, "library.db"))
        self.s = StubSession()
        self.starts = []
        orig = self.s.start

        def start(path, sock, start_at=0.0, extra_args=()):
            self.starts.append(list(extra_args))
            orig(path, sock, start_at, extra_args)
        self.s.start = start
        self.b = Backend(self.lib, binary="/nonexistent", session_factory=lambda _b: self.s)
        self.x = Extras(self.b, config_sync=True, offset_flag=True)
        self.src = self.x.source
        self.ov = OverlayController(self.b, keymap=K.build(), shaders=self.x.shaders, fixes=self.src, **FAST)
        self.show = [touch(os.path.join(self.d, "Show", f"e{i}.mkv")) for i in (1, 2)]
        self.other = touch(os.path.join(self.d, "Other", "o1.mkv"))
        self.b.playlist.set_items(self.show + [self.other], 0)
        self.s.path = self.show[0]
        self.toasts = []
        self.src.toast.connect(self.toasts.append)

    def tearDown(self):
        self.x.shutdown()
        self.b.shutdown()
        spin(lambda: False, timeout=0.02)
        self.lib.close()

    def start(self):
        self.b.playCurrent()
        self.s.connect_()
        return self.starts[-1]

    def sources(self):
        return [{k: v for k, v in c.items() if k != "cmd"} for c in self.s.cmds("source")]

    def status_source(self, **kw):
        st = {"deband": False, "deband_iterations": 2, "deband_threshold": 48.0, "deband_radius": 16.0,
              "deband_grain": 32.0, "deflicker": 0.0, "deflicker_window": 0.5, "set": [], "deband_error": ""}
        st.update(kw)
        self.s.set_status(source=st)


class FolderMemory(Base):
    def test_start_flag_and_menu_toggle_remembered_per_folder(self):
        args = self.start()
        self.assertNotIn("--source", args, "nothing set: the shader decides, no flag")
        self.assertEqual(self.sources(), [], "nothing to send")
        self.src.setDeband(True)
        self.assertEqual(self.sources()[-1], dict(NULLS, deband=True, **SF.DEBAND_PRESETS["normal"]),
                         "every key, null for the unset ones")
        self.assertEqual(self.toasts[-1], "Deband on · normal")
        self.assertEqual(self.src.memory.get(os.path.join(self.d, "Show")), {"deband": True})
        self.src.setDeflickerStrength("strong")
        self.assertEqual(self.sources()[-1]["deflicker"], 1.0, "a strength turns the fix on")
        self.assertEqual(self.toasts[-1], "Deflicker on · strong")
        # The next start in this folder passes them as the flag.
        self.s.running = self.s.connected = False
        self.s.connectedChanged.emit()
        n = len(self.sources())
        args = self.start()
        flag = args[args.index("--source") + 1]
        self.assertIn("deband=true", flag)
        self.assertIn("deflicker=1", flag)
        self.assertEqual(len(self.sources()), n, "started with the flag: nothing to send after hello")

    def test_default_precedence_and_use_default(self):
        self.start()
        self.src.setDefault("deband", True)
        self.src.setDefault("deband_strength", "light")
        self.assertEqual(self.sources()[-1]["deband_threshold"], 32, "the default applies at once")
        self.src.setDeband(False)                        # this folder: off
        self.assertIs(self.sources()[-1]["deband"], False, "the folder wins over the default")
        self.assertTrue(self.src.state()["own"])
        self.src.useDefault()
        self.assertEqual(self.src.memory.get(os.path.join(self.d, "Show")), {})
        self.assertIs(self.sources()[-1]["deband"], True, "back to the default")
        self.assertEqual(self.toasts[-1], "Source fixes: the default for this folder")
        self.src.clearDefault()
        self.assertEqual(self.sources()[-1], NULLS, "no default: the shader decides again")

    def test_default_state_not_set_off_on(self):
        """Settings' per-fix default: Not set is not Off. Off sends false / 0
        (over a shader that turns it on); Not set sends null."""
        self.start()
        self.assertEqual(self.src.defaultSettings["deband_state"], "unset")
        self.src.setDefaultState("deband", "off")
        self.assertEqual(self.src.defaultSettings["deband_state"], "off")
        self.assertIs(self.sources()[-1]["deband"], False, "an explicit off is sent")
        self.src.setDefaultState("deflicker", "on")
        self.assertEqual(self.sources()[-1]["deflicker"], 0.8)
        self.src.setDefaultState("deband", "unset")
        self.assertEqual(self.src.defaultSettings["deband_state"], "unset")
        self.assertIsNone(self.sources()[-1]["deband"], "not set: the shader decides")
        self.assertEqual(self.src.defaults(), {"deflicker": True})
        self.src.setDefaultState("deflicker", "unset")
        self.assertIsNone(self.lib.setting(SF.DEFAULT_SETTING, None), "nothing left: no default stored")
        self.assertEqual(self.sources()[-1], NULLS)

    def test_reconnect_drops_a_layer_cleared_while_disconnected(self):
        """A reconnect to the same player: the folder's choice was cleared
        while disconnected, so the player's layer (status source.set) is
        stale and is dropped; a player whose layer matches gets nothing."""
        self.start()
        self.status_source(set=[])
        self.assertEqual(self.sources(), [], "fresh player, nothing set: nothing to send")
        self.src.setDeband(True)
        self.status_source(deband=True, set=["deband", "deband_iterations", "deband_threshold",
                                              "deband_radius", "deband_grain"])
        n = len(self.sources())
        self.s.connected = False                     # the socket drops; the player runs on
        self.s.connectedChanged.emit()
        self.src.useDefault()                        # cleared while disconnected: not sent
        self.assertEqual(len(self.sources()), n)
        self.s.connect_()                            # same player, hello again
        self.assertEqual(len(self.sources()), n, "the stale layer is not known yet")
        self.s.statusChanged.emit()                  # its status: the old layer
        self.assertEqual(len(self.sources()), n + 1)
        self.assertEqual(self.sources()[-1], NULLS, "the stale layer dropped")
        self.status_source(set=[])
        self.s.connected = False
        self.s.connectedChanged.emit()
        self.s.connect_()
        self.s.statusChanged.emit()
        self.assertEqual(len(self.sources()), n + 1, "layer as we left it: nothing to send")

    def test_load_into_another_folder_sends_its_settings(self):
        self.start()
        self.src.setDeband(True)
        n = len(self.sources())
        self.b.go_to(1)                                  # same folder
        self.assertEqual(len(self.sources()), n, "same folder: nothing to send")
        self.b.go_to(2)                                  # Other: nothing remembered
        self.assertEqual(self.sources()[-1], NULLS)
        self.src.setDeflicker(True)
        self.b.go_to(0)
        self.assertEqual(self.sources()[-1]["deband"], True, "Show's deband back")
        self.assertIsNone(self.sources()[-1]["deflicker"], "Other's deflicker stays there")

    def test_retry_while_a_load_is_in_flight_and_old_player(self):
        self.start()
        self.s.replies["source"] = (False, "source: a load is in progress")
        self.src._retry.setInterval(10)
        self.src.setDeband(True)
        spin(lambda: len(self.sources()) >= 3, timeout=3)
        self.s.replies["source"] = (True, "")
        spin(lambda: self.src._applied and self.src._applied.get("deband") is True, timeout=3)
        self.assertTrue(self.src._applied["deband"], "landed once the load was done")
        self.s.replies["source"] = (False, "unknown cmd source")
        self.src.setDeflicker(True)
        self.assertIn("This player has no Source fixes: rebuild beamplay", self.toasts)
        n = len(self.sources())
        self.src.setDeflicker(False)
        self.assertEqual(len(self.sources()), n, "an old player is not asked again")

    def test_remembered_summary_and_forget(self):
        self.start()
        self.src.setDebandStrength("strong")
        self.src.setDeflicker(False)
        folder = os.path.join(self.d, "Show")
        self.assertIn("deband on (strong), deflicker off", self.x.memorySummary(folder))
        self.assertIn(folder, [r["folder"] for r in self.x.rememberedFolders])
        self.x.forgetFolder(folder)
        self.assertEqual(self.src.memory.get(folder), {})
        self.assertEqual(self.sources()[-1], NULLS)


class MenuAndBar(Base):
    def test_deflicker_strength_uses_status_until_saved_choice_lands(self):
        self.start()
        self.status_source(deflicker=0.8)
        self.src.setDeflickerStrength("strong")
        self.assertEqual(self.src.state()["deflicker_strength"], "normal")
        self.status_source(deflicker=1.0, deflicker_window=1.0)
        self.assertEqual(self.src.state()["deflicker_strength"], "strong")
        self.s.connected = False
        self.s.connectedChanged.emit()
        self.assertEqual(self.src.state()["deflicker_strength"], "strong",
                         "without a player, the saved preference is shown")

    def test_source_submenu_items_and_actions(self):
        self.start()
        self.status_source()
        self.ov.openMenu(10, 10)
        row = next(i for i in self.ov.menuItems if i["id"] == "source")
        self.assertTrue(row["submenu"])
        self.assertEqual(row["detail"], "off")
        self.ov.openSubmenu("source")
        items = {i["id"]: i for i in self.ov.menuSubItems}
        self.assertFalse(items["source:deband"]["checked"])
        self.assertFalse(items["source:default"]["enabled"], "nothing of its own yet")
        self.ov.menuActivate("source:deband")
        self.assertTrue(self.ov.menuShown, "a Source row keeps the menu open")
        self.assertIs(self.sources()[-1]["deband"], True)
        self.status_source(deband=True, set=["deband"])  # the player reports it on
        items = {i["id"]: i for i in self.ov.menuSubItems}
        self.assertTrue(items["source:deband"]["checked"])
        self.assertTrue(items["source:deband_strength:normal"]["checked"])
        self.assertTrue(items["source:default"]["enabled"])
        self.assertEqual(self.ov.sourceMarks, "db")
        self.assertEqual(next(i for i in self.ov.menuItems if i["id"] == "source")["detail"], "db")
        self.ov.menuActivate("source:deflicker_strength:custom")
        self.assertEqual(self.sources()[-1]["deflicker"], 0.8, "Custom without numbers: Normal's")
        self.status_source(deband=True, deflicker=0.8)
        self.assertEqual(self.ov.sourceMarks, "db df")
        self.assertEqual(self.ov.toast, "Deflicker on · custom", "the bar shows the toast")
        self.ov.menuActivate("source:default")
        self.assertEqual(self.sources()[-1], NULLS)
        # The shader's own deband (nothing set here) still shows as on.
        self.status_source(deband=True)
        self.assertTrue({i["id"]: i for i in self.ov.menuSubItems}["source:deband"]["checked"])
        self.ov.menuActivate("source:deband")             # toggles what plays: off
        self.assertIs(self.sources()[-1]["deband"], False)

    def test_deband_failure_shows(self):
        self.start()
        self.status_source(deband=True, deband_error="shader")
        self.assertEqual(self.toasts[-1], "Deband failed (shader): the picture is shown without it")
        self.assertEqual(self.ov.sourceMarks, "db!", "a mark, not only a colour")
        self.ov.openMenu(10, 10)
        self.ov.openSubmenu("source")
        self.assertEqual({i["id"]: i for i in self.ov.menuSubItems}["source:deband"]["detail"], "failed: shader")
        n = len(self.toasts)
        self.status_source(deband=True, deband_error="shader")
        self.assertEqual(len(self.toasts), n, "said once")


class Settings(Base):
    def test_nonfinite_custom_text_is_refused_without_exception(self):
        self.assertEqual(self.src.setCustom("deband_iterations", "3"), "")
        saved = self.src.custom()
        for key in self.src.metadata.source_ranges():
            for text in ("1e309", "nan", "-inf"):
                with self.subTest(key=key, text=text):
                    error = self.src.setCustom(key, text)
                    self.assertIsInstance(error, str)
                    self.assertTrue(error, "invalid text must have an inline validation error")
                    self.assertEqual(self.src.custom(), saved)

    def test_custom_numbers_validated(self):
        self.assertEqual(self.src.setCustom("deband_threshold", "300"), "0 to 256")
        self.assertEqual(self.src.setCustom("deband_iterations", "2.5"), "a whole number")
        self.assertEqual(self.src.setCustom("deband_grain", "x"), "a number, please")
        self.assertEqual(self.src.setCustom("deband_threshold", "80"), "")
        self.assertEqual(self.src.customNumbers["deband_threshold"], "80")
        self.assertEqual(self.src.customNumbers["deband_grain"], "32", "unset: Normal's")
        self.lib.set_setting(SF.CUSTOM_SETTING, '{"deband_threshold": 999, "deflicker": 0.4}')
        self.assertEqual(self.src.custom(), {"deflicker": 0.4}, "bad stored values are dropped")

    def test_settings_page_offscreen(self):
        """Settings → Source in the real Main.qml: the default's Not set / Off /
        On box and strength write the default; a render goes to $BEAMPLAY_RENDER_DIR."""
        engine = make_engine(self.b, self.x)
        res = {}
        loader = AsyncLoader(engine, QUrl.fromLocalFile(str(MAIN_QML)), lambda o, e: res.update(obj=o, errs=e))
        self.assertTrue(spin(lambda: "obj" in res, timeout=20))
        self.assertEqual(res["errs"], [])
        _KEEP.extend([engine, loader])
        win = res["obj"]
        win.setProperty("width", 1300)
        win.setProperty("height", 1000)
        win.setProperty("currentTab", win.property("settingsIndex"))
        spin(lambda: False, timeout=0.5)
        def find(name):
            item = visual_control(engine, win.contentItem(), name)
            self.assertIsNotNone(item, name)
            return item
        page = find("sourcePage")
        box = find("sourceDefault_deband")
        flick = find("sourceDefault_deflicker")
        self.assertEqual((box.property("currentIndex"), box.property("currentText")),
                         (0, "Not set (the shader decides)"), "unset is shown as unset, not as off")
        self.src.setDefault("deband", True)
        self.src.setDefault("deflicker_strength", "strong")
        spin(lambda: False, timeout=0.1)
        self.assertEqual(box.property("currentIndex"), 2)
        self.assertEqual(find("sourceStrength_deflicker").property("currentIndex"), 2)
        self.assertEqual(flick.property("currentIndex"), 0, "a strength alone: still not set")
        # Picking Off in the box (its activated signal, as a click does).
        self.assertTrue(QMetaObject.invokeMethod(flick, "activated", Q_ARG(int, 1)))
        spin(lambda: False, timeout=0.1)
        self.assertIs(self.src.defaults().get("deflicker"), False)
        self.assertEqual(flick.property("currentIndex"), 1)
        self.assertFalse(find("sourceStrength_deflicker").property("enabled"), "off: no strength")
        self.assertTrue(QMetaObject.invokeMethod(flick, "activated", Q_ARG(int, 0)))
        spin(lambda: False, timeout=0.1)
        self.assertNotIn("deflicker", self.src.defaults())
        self.assertEqual(flick.property("currentIndex"), 0)
        self.assertEqual(find("sourceCustom_deband_threshold").property("text"), "48")
        self.assertTrue(find("sourceClearDefault").property("enabled"))
        out = os.environ.get("BEAMPLAY_RENDER_DIR")
        if out:
            # Scroll Settings so the Source section is at the top, then grab.
            scroll = page
            while scroll is not None and not scroll.inherits("QQuickScrollView"):
                scroll = scroll.parentItem()
            flick = scroll.property("contentItem") if scroll is not None else None
            if flick is not None:
                y = page.mapToItem(flick.property("contentItem"), 0, 0).y()
                flick.setProperty("contentY", max(0, y - 80))
            spin(lambda: False, timeout=0.5)
            win.grabWindow().save(os.path.join(out, "settings_source.png"))


class MenuRender(unittest.TestCase):
    """The fullscreen menu with Source open and the bar's marks, drawn
    offscreen (overlay_harness preview); a render goes to $BEAMPLAY_RENDER_DIR."""

    def test_source_menu_and_bar_marks_render(self):
        from overlay_harness import Harness
        s = StubSession()
        hs = Harness(s, tmpdir(), shaders=True)
        try:
            hs.populate()
            s.path = hs.backend.playlist.currentPath
            s.connect_({"presets": [], "preset": 0})
            s.duration = 1447.0
            s.set_status(position=611.0, fph="5/2", crt_hz=96.0, misses=0, volume=0.85)
            src = hs.engine._extras.source
            src.setDebandStrength("strong")
            st = dict(SF.DEBAND_PRESETS["strong"], deband=True, deflicker=0.0, deflicker_window=0.5,
                      set=list(SF.DEBAND_NUMBERS) + ["deband"], deband_error="")
            s.set_status(source=st)
            w, h = 1920, 1080
            hs.overlay._screen_size = lambda: (w, h)
            hs.overlay.openMenu(w * 0.45, h * 0.12)
            hs.overlay.openSubmenu("source")
            hs.overlay.holdBar(True)
            win, errs = hs.load_preview(w, h, menu=True)
            self.assertEqual(errs, [])
            win.show()
            spin(lambda: False, timeout=0.4)
            self.assertEqual(hs.ours(), [])
            # Walk the visual tree in QML, not with childItems() from Python:
            # wrapping private Qt Quick types aborts in Shiboken after some
            # earlier tests (test_qml_smoke first reproduces it; the same
            # workaround as test_qml_menus and test_shader_lists).
            found = hs.engine.evaluate("""(function (root) {
                const texts = []; let slot = null;
                (function walk(item) {
                    if (item.text) texts.push(String(item.text));
                    if (slot === null && item.objectName === "slotSource") slot = String(item.name);
                    for (const child of item.children) walk(child);
                })(root);
                return [texts, slot];
            })""").call([hs.engine.newQObject(win.contentItem())]).toVariant()
            texts, slot_name = found
            for want in ("Source", "Deband", "Deflicker", "Use default for this folder"):
                self.assertIn(want, [t.strip() for t in texts], want)
            self.assertIsNotNone(slot_name, "slotSource")
            self.assertEqual(slot_name, "db")
            out = os.environ.get("BEAMPLAY_RENDER_DIR")
            if out:
                win.grabWindow().save(os.path.join(out, "menu_source.png"))
            win.hide()
        finally:
            hs.close()


class EndToEnd(unittest.TestCase):
    """The fake player over a real socket: --source at start, the command,
    status `source`."""

    def setUp(self):
        qapp()
        self.d = tmpdir()
        self._env = dict(os.environ)
        os.environ["FAKE_ARGV_LOG"] = os.path.join(self.d, "argv.jsonl")
        os.environ["FAKE_SHADER_SOURCE"] = json.dumps({"deflicker": 0.3})
        self.lib = Library(os.path.join(self.d, "library.db"))
        self.b = Backend(self.lib, binary=FAKE_PLAYER,
                         session_factory=lambda b: PlayerSession(FAKE_PLAYER))
        self.x = Extras(self.b, config_sync=True, offset_flag=True)
        self.ep = touch(os.path.join(self.d, "Show", "e1.mkv"))
        self.b.playlist.set_items([self.ep], 0)
        self.x.source.memory.set(os.path.dirname(self.ep), {"deband": True, "deband_strength": "strong"})

    def tearDown(self):
        s = self.b.session
        if s.running:
            s.quit()
            spin(lambda: not s.running, timeout=5)
        self.x.shutdown()
        self.b.shutdown()
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)

    def test_start_flag_command_and_status(self):
        s = self.b.session
        self.b.playCurrent()
        self.assertTrue(spin(lambda: s.connected and s.status.source is not None, timeout=10))
        with open(os.environ["FAKE_ARGV_LOG"]) as f:
            argv = json.loads(f.readline())
        self.assertIn("--source", argv)
        st = s.status.source
        self.assertEqual((st["deband"], st["deband_threshold"], st["deflicker"]), (True, 96.0, 0.3),
                         "the layer over the shader's own deflicker")
        self.assertEqual(self.x.source.marks(), "db df")
        self.x.source.setDeflicker(False)
        self.assertTrue(spin(lambda: s.status.source["deflicker"] == 0, timeout=5))
        self.x.source.useDefault()
        self.assertTrue(spin(lambda: s.status.source["set"] == [], timeout=5))
        self.assertEqual(s.status.source["deflicker"], 0.3, "null: back to the shader's value")


if __name__ == "__main__":
    unittest.main()
