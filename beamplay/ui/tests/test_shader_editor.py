"""The shader editor (shader_editor.py, ShaderEditor.qml): custom shaders
in subfolders, Duplicate as custom (never a base preset written), set/unset on
a shader file and on My config's look keys with the guard (no user keys in a
shader, no beam, the read-only cadence/tube-line keys, no base preset),
inherited values, inline errors, applying to the running player (and the tune
warning), the QML dialog (accessible names, Esc), and the real binary."""

import json
import os
import sys
import unittest

from helpers import HERE, UI_DIR, qapp, spin, tmpdir, touch

from beamplay_ui import custom_shaders as CS
from beamplay_ui import shader_editor as SE
from beamplay_ui.backend import Backend
from beamplay_ui.config_client import ConfigClient, ConfigFailure
from beamplay_ui.db import Library
from beamplay_ui.extras import Extras
from test_overlay import StubSession
from test_shaders import make_presets

FAKE_CLI = [sys.executable, "-I", os.path.join(HERE, "fake_cli.py")]
REAL = os.path.join(os.path.dirname(UI_DIR), "beamplay")


def read(p):
    with open(p) as f:
        return f.read()


class CustomFiles(unittest.TestCase):
    def test_subfolders_listed_hidden_skipped(self):
        d = tmpdir()
        touch(os.path.join(d, "a.toml"), b"# name: Zeta\n")
        touch(os.path.join(d, "night", "b.toml"), b"gain = 1\n")
        touch(os.path.join(d, "night", "deep", "c.toml"), b"# name: Alpha\n")
        touch(os.path.join(d, ".hidden", "d.toml"), b"")
        touch(os.path.join(d, "night", ".e.toml"), b"")
        touch(os.path.join(d, CS.PENDING), b"")
        os.symlink(os.path.join(d, "night"), os.path.join(d, "loop"))   # listed once more, no loop
        got = [(e["folder"], e["title"]) for e in CS.list_custom(d)]
        self.assertEqual(got[0], ("", "Zeta"), "the top level first")
        self.assertIn(("night", "b"), got)
        self.assertIn(("night/deep", "Alpha"), got)
        self.assertFalse(any("d" == t or ".e" in t for _f, t in got))
        self.assertTrue(CS.is_custom(os.path.join(d, "night", "deep", "c.toml"), d))
        self.assertFalse(CS.is_custom(d, d), "the dir itself isn't a shader")
        self.assertFalse(CS.is_custom(os.path.join(tmpdir(), "x.toml"), d))

    def test_duplicate_drops_user_keys_and_beam_and_reads_only(self):
        d = tmpdir()
        src = touch(os.path.join(d, "presets", "sd.toml"),
                    b'# name: Old\n# a comment\nwhite_nits = 230\noutput = "DP-9"\nbeam = true\n'
                    b'subtitle_style = "fansub90s"\nsubtitle_font = "Cantarell"\n'
                    b'volume = 0.5 # mine\naudio_device_offset."USB DAC" = 0.1\nmask_type = "rgb" # grille\n')
        before = read(src)
        root = os.path.join(d, "shaders")
        p = CS.duplicate(src, "SD night", root)
        self.assertEqual(p, os.path.join(root, "sd-night.toml"))
        self.assertEqual(read(p), '# name: SD night\n# a comment\nwhite_nits = 230\nmask_type = "rgb" # grille\n')
        self.assertEqual(read(src), before, "the source is only read")
        self.assertEqual(CS.duplicate(src, "SD night", root), os.path.join(root, "sd-night-2.toml"))
        with self.assertRaises(ValueError):
            CS.duplicate(src, "  ", root)


class EditorBase(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        self._env = dict(os.environ)
        self.log = os.path.join(self.d, "cli.jsonl")
        os.environ["FAKE_CLI_LOG"] = self.log
        os.environ["FAKE_CONFIG"] = os.path.join(self.d, "never-used.json")
        self.presets = make_presets(self.d)
        self.base = os.path.join(self.presets, "top0.toml")
        with open(self.base, "w") as f:
            f.write("# base\nwhite_nits = 230\nhalation = 0.025\n")
        self.cfg = os.path.join(self.d, "config.toml")
        with open(self.cfg, "w") as f:
            f.write("# local settings\noutput = \"DP-1\"\nwhite_nits = 180\n")
        self.root = os.path.join(self.d, "shaders")
        self.custom = touch(os.path.join(self.root, "night", "mine.toml"),
                            b"# name: Mine\nmask_type = \"rgb\"\nhalation = 0.025\n")
        self.lib = Library(os.path.join(self.d, "library.db"))
        self.s = StubSession()
        self.b = Backend(self.lib, binary=FAKE_CLI, session_factory=lambda _b: self.s)
        self.x = Extras(self.b, presets_root=self.presets, config_sync=True, user_config=self.cfg,
                        custom_root=self.root, restart_delay_ms=40)
        self.ed = self.x.shaderEditor

    def tearDown(self):
        self.x.shutdown()
        self.b.shutdown()
        self.lib.close()
        os.environ.clear()
        os.environ.update(self._env)

    def calls(self, sub=None):
        if not os.path.exists(self.log):
            return []
        with open(self.log) as f:
            out = [json.loads(l) for l in f]
        return [c for c in out if sub is None or c[0] == sub]


class Editing(EditorBase):
    def test_custom_shader_values_inherit_and_write_in_place(self):
        self.ed.open(self.custom)
        self.assertTrue(self.ed.loaded)
        self.assertEqual(self.ed.targetKind, "custom")
        self.assertTrue(self.ed.editable)
        self.assertTrue(self.ed.isSet("mask_type"))
        self.assertEqual(self.ed.text("mask_type"), "rgb")
        # Not in the shader: My config's value, not the default (PROTOCOL.md section 4).
        self.assertFalse(self.ed.isSet("white_nits"))
        self.assertEqual(self.ed.text("white_nits"), "180")
        self.assertEqual(self.ed.sourceText("white_nits"), "from My config")
        self.assertEqual(self.ed.sourceText("mask_type"), "set in this shader")
        self.ed.setValue("white_nits", "200")
        self.assertEqual(self.ed.errorFor("white_nits"), "")
        self.assertTrue(self.ed.isSet("white_nits"))
        self.assertEqual(self.ed.text("white_nits"), "200")
        text = read(self.custom)
        self.assertTrue(text.startswith("# name: Mine\n"), "the name line stays")
        self.assertIn("white_nits = 200", text)
        self.assertEqual(read(self.cfg).count("white_nits = 180"), 1, "config.toml untouched")
        self.assertEqual({c[1] for c in self.calls("set")}, {self.custom})
        # Use My config's value again: `config unset`.
        self.ed.unsetKey("white_nits")
        self.assertFalse(self.ed.isSet("white_nits"))
        self.assertEqual(self.ed.text("white_nits"), "180")
        self.assertNotIn("white_nits", read(self.custom))
        self.assertEqual(self.calls("unset")[-1], ["unset", self.custom, "white_nits"])

    def test_inline_error_from_the_player(self):
        self.ed.open(self.custom)
        self.ed.setValue("gain", "1.5")
        self.assertIn("gain must be <=1", self.ed.errorFor("gain"))
        self.assertNotIn("gain", read(self.custom), "nothing written")

    def test_guard_user_keys_beam_readonly(self):
        self.ed.open(self.custom)
        before = read(self.custom)
        n = len(self.calls("set"))
        for k, v in (("output", "DP-2"), ("volume", "0.3"), ("beam", "true"), ("crt_hz", "72"),
                     ("pulldown", "true"), ("tube_lines", "576"), ("scanline_fit", "fill")):
            self.ed.setValue(k, v)
            self.assertTrue(self.ed.errorFor(k), k)
        self.ed.unsetKey("crt_hz")
        self.assertEqual(read(self.custom), before)
        self.assertEqual(len(self.calls("set")), n, "refused before anything ran")
        self.assertEqual(self.calls("unset"), [])
        self.assertIn("Settings", self.ed.errorFor("output"))
        self.assertIn("read-only", self.ed.errorFor("crt_hz"))
        self.assertEqual(SE.READONLY, {"crt_hz", "pulldown", "fph_slew", "min_flash", "seam_soften",
                                       "tube_lines", "tube_samples", "scanline_fit", "gamut"})

    def test_source_fixes_are_the_source_menus(self):
        """Deband and deflicker left the editor for the Source menu: the
        group is a note; a file that still sets them shows them read-only."""
        self.ed.open(self.custom)
        deband = "feature:" + SE.FALLBACK.key("deband").feature.name
        for key in ("deband", "deflicker"):
            g = next(g for g in self.ed.groups if g["id"] == "feature:" + SE.FALLBACK.key(key).feature.name)
            self.assertIn("Source menu", g["note"])
            self.assertEqual(g["fields"], [], "nothing set here: no fields")
        self.assertNotIn("other", [g["id"] for g in self.ed.groups], "not listed as unknown keys")
        self.ed.setValue("deband", "true")
        self.assertIn("Source menu", self.ed.errorFor("deband"))
        self.assertNotIn("deband", read(self.custom))
        with open(self.custom, "a") as f:
            f.write("deband = true\n")
        self.ed.open(self.custom)
        g = next(g for g in self.ed.groups if g["id"] == deband)
        self.assertEqual([(f["key"], f["readonly"]) for f in g["fields"]], [("deband", True)])
        self.assertNotIn("source", g["fields"][0], "the internal marker stays out of QML")

    def test_base_shader_is_read_only_and_duplicates(self):
        before = read(self.base)
        self.ed.open(self.base)
        self.assertEqual(self.ed.targetKind, "base")
        self.assertFalse(self.ed.editable)
        self.assertEqual(self.ed.text("white_nits"), "230")
        self.ed.setValue("white_nits", "100")
        self.ed.unsetKey("halation")
        self.assertIn("duplicate", self.ed.errorFor("white_nits"))
        self.assertEqual(read(self.base), before)
        self.assertEqual([c for c in self.calls() if c[0] not in ("get", "keys")], [])
        self.assertEqual(self.ed.suggestedCopyName(), "Shader 1 (copy)")
        p = self.ed.duplicate("Bright SD")
        self.assertEqual(os.path.dirname(p), self.root)
        self.assertEqual(read(p), "# name: Bright SD\n# base\nwhite_nits = 230\nhalation = 0.025\n")
        self.assertEqual(self.ed.targetPath, p, "the copy opens")
        self.assertEqual(self.ed.targetKind, "custom")
        self.assertIn(p, [e["path"] for e in self.x.shaders.custom], "Shaders ▸ Custom lists it")
        self.ed.setValue("white_nits", "150")
        self.assertIn("white_nits = 150", read(p))
        self.assertEqual(read(self.base), before)

    def test_my_config_look_keys_only(self):
        self.ed.open("")
        self.assertEqual(self.ed.targetKind, "mine")
        self.assertEqual(self.ed.targetFile, self.cfg)
        self.assertEqual(self.ed.sourceText("white_nits"), "set in config.toml")
        self.assertEqual(self.ed.sourceText("halation"), "default")
        self.ed.setValue("halation", "0.02")
        self.ed.setValue("output", "DP-3")
        text = read(self.cfg)
        self.assertIn("halation = 0.02", text)
        self.assertIn('output = "DP-1"', text, "user keys stay Settings'")
        self.assertTrue(text.startswith("# local settings\n"))
        self.ed.resetKey("halation")
        self.assertNotIn("halation", read(self.cfg))
        self.assertEqual(self.ed.text("halation"), "0")

    def test_groups_restart_marks_and_period_collapsed(self):
        self.ed.open(self.custom)
        groups = {g["id"]: g for g in self.ed.groups}
        rows = {f["key"]: f for g in self.ed.groups for f in g["fields"]}

        def group_of(key):
            return groups["feature:" + SE.FALLBACK.key(key).feature.name]
        for key in ("damper_wires", "video_link"):
            self.assertTrue(group_of(key)["collapsed"], "period options start collapsed")
            self.assertIn("base shaders keep the damper wires off", group_of(key)["note"])
        self.assertFalse(group_of("gain")["collapsed"])
        self.assertTrue(rows["color_profile"]["restart"], "not a live key: (restart)")
        self.assertIn("(restart)", group_of("color_profile")["note"])
        for key in sorted((SE.READONLY - {"gamut"}) & set(rows)):   # the fake player lacks a few
            self.assertTrue(rows[key]["readonly"], key)
            self.assertIn("Read-only here", group_of(key)["note"], key)
        # Editable groups first, then collapsed read-only groups, each in
        # feature order. A mixed group (such as source colour) stays editable.
        orders = [(all(f["readonly"] for f in g["fields"]),
                   SE.FALLBACK.key(g["fields"][0]["key"]).feature.order)
                  for g in self.ed.groups if g["fields"]]
        self.assertEqual(orders, sorted(orders))
        self.assertFalse(self.ed.groups[0]["fields"][0]["readonly"])
        for g in self.ed.groups:
            if all(f["readonly"] for f in g["fields"]):
                self.assertTrue(g["collapsed"], g["title"])
        self.assertFalse(group_of("color_profile")["collapsed"])
        mask = SE.FALLBACK.key("mask").feature
        self.assertEqual(group_of("mask")["title"], mask.name)
        self.assertTrue(group_of("mask")["note"].startswith(mask.idea), "the feature's Idea line first")
        self.assertNotIn("`", group_of("mask")["note"])
        self.assertFalse(any(f["key"] in ("beam", "output", "volume") for g in self.ed.groups
                             for f in g["fields"]))
        labels = self.ed.targetLabels
        self.assertEqual(labels[0], "My config (config.toml)")
        self.assertEqual(labels[1], "✎ night/ Mine")
        self.assertTrue(all("read-only" in l for l in labels[2:]))
        self.assertEqual(self.ed.targetIndex, 1)


class Applying(EditorBase):
    def start_on(self, look):
        self.s.connect_()
        self.s.set_status(look=look)

    def test_apply_sends_look_and_warns_when_tuned(self):
        self.start_on(self.custom)
        self.ed.open(self.custom)
        self.assertTrue(self.ed.active)
        self.assertFalse(self.ed.dirty)
        self.ed.setValue("halation", "0.03")
        self.assertTrue(self.ed.dirty, "an edit to the shader on screen offers Apply")
        self.assertFalse(self.ed.tuned)
        self.s.set_status(look=self.custom, tuned=True)
        self.assertTrue(self.ed.tuned)
        self.assertEqual(self.s.cmds("look"), [], "nothing is sent by itself")
        self.assertTrue(self.ed.apply())
        self.assertEqual([c["path"] for c in self.s.cmds("look")], [self.custom])
        self.assertEqual(self.ed.applyState, "applied")
        self.assertFalse(self.ed.dirty)
        self.assertIsNone(self.x.shaders.memory.get(os.path.dirname(self.s.path)),
                          "an apply isn't a pick: nothing remembered")

    def test_needs_restart_then_explicit_restart(self):
        self.start_on(self.custom)
        self.ed.open(self.custom)
        self.ed.setValue("color_profile", "pal")
        self.s.replies["look"] = (False, "needs restart: color_profile")
        self.ed.apply()
        self.assertEqual(self.ed.applyState, "restart")
        self.assertIn("color_profile", self.ed.applyMessage)
        spin(lambda: False, timeout=0.1)
        self.assertEqual(self.s.cmds("quit"), [], "never restarts by itself")
        self.assertTrue(self.ed.restartPlayer())
        self.assertTrue(spin(lambda: self.s.cmds("quit"), timeout=5))

    def test_my_config_applies_with_config_toml(self):
        self.start_on(self.cfg)
        self.ed.open("")
        self.assertTrue(self.ed.active)
        self.ed.setValue("halation", "0.02")
        self.ed.apply()
        self.assertEqual([c["path"] for c in self.s.cmds("look")], [self.cfg])

    def test_not_active_no_apply(self):
        self.start_on(self.base)
        self.ed.open(self.custom)
        self.ed.setValue("halation", "0.03")
        self.assertFalse(self.ed.active)
        self.assertFalse(self.ed.apply())
        self.assertEqual(self.s.cmds("look"), [])


class ReviewFixes(EditorBase):
    """Review round 2: config reload, late writes, the pending look,
    unknown keys read-only, source words, folder labels in the overlay menu."""

    def start_on(self, look):
        self.s.connect_()
        self.s.set_status(look=look)

    def disconnect(self):
        self.s.connected = False
        self.s.connectedChanged.emit()

    def test_my_config_reset_reports_applied(self):
        # A live apply now re-reads the config, including removed keys.
        with open(self.cfg, "a") as f:
            f.write("halation = 0.05\n")
        self.start_on(self.cfg)
        self.ed.open("")
        self.ed.setValue("gain", "0.8")
        self.ed.apply()
        self.assertEqual(self.ed.applyState, "applied", "a set key layers fine")
        self.ed.resetKey("halation")
        self.assertNotIn("halation", read(self.cfg))
        self.ed.apply()
        self.assertEqual(self.ed.applyState, "applied")
        self.assertIn("Applied: the player shows", self.ed.applyMessage)
        self.ed.setValue("halation", "0.01")
        self.ed.resetKey("halation")
        self.disconnect()

    def test_custom_shader_applies_after_my_config_changes(self):
        self.start_on(self.custom)
        self.ed.open("")
        self.ed.setValue("gain", "0.7")          # config.toml, while the player runs
        self.ed.setValue("halation", "0.04")     # the shader sets halation itself
        self.ed.open(self.custom)
        self.ed.setValue("mask_strength", "0.5")
        self.ed.apply()
        self.assertEqual(self.ed.applyState, "applied")

    def test_my_config_written_before_start_applies(self):
        self.ed.open("")
        self.ed.setValue("gain", "0.7")
        self.ed.resetKey("gain")
        self.start_on(self.cfg)
        self.ed.open("")
        self.assertTrue(self.ed.apply())
        self.assertEqual(self.ed.applyState, "applied")

    def test_settings_config_write_does_not_request_restart(self):
        self.start_on(self.custom)
        self.x.config.saved.emit("diffusion,output")
        self.ed.open(self.custom)
        self.assertTrue(self.ed.apply())
        self.assertEqual(self.ed.applyState, "applied")

    def test_write_finishing_after_a_target_switch_is_not_adopted(self):
        from beamplay_ui.config_client import SetResult
        other = touch(os.path.join(self.root, "b.toml"), b"# name: B\ngain = 0.5\n")
        self.x.shaders.refresh_custom()
        self.start_on(other)
        self.ed.open(self.custom)
        late = self.ed._write_handler(["gain"], self.custom, "set")
        self.ed.open(other)
        late(SetResult(ok=False, errors={"gain": "gain must be <=1"}))
        self.assertEqual(self.ed.errorFor("gain"), "", "A's error never shows on B")
        self.assertFalse(self.ed.dirty, "B wasn't edited")
        self.assertEqual(self.ed.text("gain"), "0.5")

    def test_unsaved_tuned_look_opens_read_only(self):
        pend = touch(CS.pending_path(self.root), b"gain = 0.6\n")
        self.x.shaders.pending = (os.path.dirname(self.s.path), pend)
        self.ed.open(pend)
        self.assertEqual(self.ed.targetKind, "unsaved")
        self.assertFalse(self.ed.editable)
        self.assertEqual(self.ed.targetTitle, "Unsaved tuned shader")
        self.assertGreaterEqual(self.ed.targetIndex, 0, "the Shader box names it")
        self.assertIn("Unsaved tuned shader", self.ed.targetLabels[self.ed.targetIndex])
        before = read(pend)
        self.ed.setValue("gain", "0.9")
        self.assertIn("name it first", self.ed.errorFor("gain"))
        self.assertEqual(read(pend), before)
        hid = touch(os.path.join(self.root, ".old", "x.toml"), b"")
        self.assertEqual(self.ed.target_kind(hid), "unsaved")

    def test_unknown_look_keys_are_read_only(self):
        self.ed.open(self.custom)
        self.ed._snap.values["future_cadence"] = "2"
        other = next(g for g in self.ed.groups if g["id"] == "other")
        self.assertTrue(all(f["readonly"] for f in other["fields"]))
        self.ed.setValue("future_cadence", "3")
        self.assertIn("read-only", self.ed.errorFor("future_cadence"))
        self.assertNotIn("future_cadence", read(self.custom))

    def test_read_only_rows_not_marked_restart_and_source_words(self):
        self.ed.open(self.custom)
        rows = {f["key"]: f for g in self.ed.groups for f in g["fields"]}
        self.assertFalse(rows["gamut"]["restart"], "can't be changed here: no (restart)")
        self.assertTrue(rows["pq_mapping"]["restart"])
        self.assertEqual(self.ed.sourceText("white_nits"), "from My config")
        self.assertEqual(self.ed.sourceText("gain"), "default", "config.toml doesn't set it either")

    def test_overlay_menu_names_the_folder(self):
        from beamplay_ui.overlay_menu_items import MenuItemsMixin

        class Keys:
            def key_text(self, _a):
                return ""

        class M(MenuItemsMixin):
            pass
        m = M()
        m.shaders, m.keymap = self.x.shaders, Keys()
        items = m._shader_items("shaders")
        row = next(i for i in items if i["text"] == "night/")
        self.assertTrue(row["submenu"], "a custom subfolder opens as its own group")
        self.assertEqual(row["id"], "shaders:custom/night")
        self.assertIn("Mine", [i["text"] for i in m._shader_items(row["id"])])


class Dialog(EditorBase):
    def test_qml_dialog_names_keys_and_esc(self):
        from PySide6.QtCore import QObject, Qt, QUrl
        from PySide6.QtTest import QTest
        from beamplay_ui.app import MAIN_QML
        from overlay_harness import Harness
        hs = Harness(StubSession(), tmpdir())
        try:
            x = hs.engine._extras
            x.shaderEditor._binary_fn = lambda: FAKE_CLI
            with open(x.config.user_config_path(), "w") as f:
                f.write("white_nits = 150\n")
            p = touch(os.path.join(x.shaders.custom_root, "a.toml"), b"# name: A\ngain = 0.8\n")
            x.shaders.refresh_custom()
            win, errs = hs.load(QUrl.fromLocalFile(str(MAIN_QML)))
            self.assertEqual(errs, [])
            win.setProperty("nativeDialogs", False)
            win.resize(1400, 1000)
            win.requestActivate()
            spin(lambda: False, timeout=0.3)
            dlg = win.findChild(QObject, "shaderEditor")

            def find(name):
                return dlg.findChild(QObject, name) or win.findChild(QObject, name)

            def field(key):      # Repeater delegates: through the dialog's own lookup
                fn = hs.engine.newQObject(dlg).property("field")
                return fn.call([hs.engine.toScriptValue(key)]).toQObject()
            from PySide6.QtCore import Q_ARG, QMetaObject
            QMetaObject.invokeMethod(dlg, "edit", Q_ARG("QVariant", p))
            self.assertTrue(spin(lambda: dlg.property("opened") and x.shaderEditor.loaded, timeout=10))
            spin(lambda: False, timeout=0.3)
            gf = field("gain")
            self.assertIsNotNone(gf)
            gain = gf.property("control")
            self.assertEqual(gain.property("text"), "0.8")
            self.assertEqual(gain.property("visible"), True)
            for name in ("editorTarget", "duplicateButton"):
                self.assertIsNotNone(find(name), name)
            self.assertEqual(gf.property("unsetButton").property("visible"), True, "gain is set here")
            # Accessible names on the new controls.
            from PySide6.QtGui import QAccessible
            for obj, want in ((gain, "Gain"), (find("editorTarget"), "Shader to edit"),
                              (gf.property("unsetButton"), "Use My config's value for Gain")):
                iface = QAccessible.queryAccessibleInterface(obj)
                self.assertIsNotNone(iface)
                self.assertEqual(iface.text(QAccessible.Text.Name), want)
            # Tab order: the shader box, Duplicate, then the fields in order.
            win.requestActivate()
            find("editorTarget").forceActiveFocus()
            seq = []
            for _ in range(3):
                seq.append(win.activeFocusItem().objectName())
                QTest.keyClick(win, Qt.Key.Key_Tab)
            self.assertFalse(self.ed.groups[0]["fields"][0]["readonly"])
            self.assertEqual(seq, ["editorTarget", "duplicateButton", "edit:gain"])
            # Tabbing on keeps the focused field in view (the content is taller
            # than the dialog; the Flickable scrolls to follow focus).
            fl = dlg.property("contentItem").property("contentItem")
            self.assertGreater(fl.property("contentHeight"), fl.property("height"), "the test needs a scroll")
            scrolled = False
            from PySide6.QtCore import QPointF

            def inside(it):
                while it is not None and it != fl:
                    it = it.parentItem()
                return it is not None
            for _ in range(40):
                QTest.keyClick(win, Qt.Key.Key_Tab)
                spin(lambda: False, timeout=0.02)
                it = win.activeFocusItem()
                if not inside(it):
                    continue                # the footer's Close button
                y = it.mapToItem(fl, QPointF(0, 0)).y()
                self.assertGreaterEqual(y, -1, it.objectName())
                self.assertLessEqual(y + it.height(), fl.property("height") + 1, it.objectName())
                scrolled = scrolled or fl.property("contentY") > 0
            self.assertTrue(scrolled)
            # Shift+Tab back to the top scrolls back.
            find("editorTarget").forceActiveFocus()
            spin(lambda: False, timeout=0.05)
            self.assertEqual(fl.property("contentY"), 0)
            # A field's description carries its source and its help (range).
            iface = QAccessible.queryAccessibleInterface(gain)
            desc = iface.text(QAccessible.Text.Description)
            self.assertIn("set in this shader", desc)
            self.assertIn("up to 1", desc)
            wf = field("white_nits")
            self.assertEqual(wf.property("control").property("text"), "150", "inherited from My config")
            self.assertEqual(wf.property("unsetButton").property("visible"), False)
            # Edit a field from the keyboard: Enter writes it.
            gain.forceActiveFocus()
            gain.setProperty("text", "0.9")
            QTest.keyClick(win, Qt.Key.Key_Return)
            self.assertTrue(spin(lambda: "gain = 0.9" in read(p), timeout=5))
            # Esc in a field leaves the field; the next Esc closes the editor,
            # never the Quit prompt.
            gain.forceActiveFocus()
            QTest.keyClick(win, Qt.Key.Key_Escape)
            spin(lambda: False, timeout=0.2)
            self.assertTrue(dlg.property("visible"), "the first Esc only leaves the field")
            self.assertFalse(gain.property("activeFocus"))
            QTest.keyClick(win, Qt.Key.Key_Escape)
            self.assertTrue(spin(lambda: not dlg.property("visible"), timeout=5))
            self.assertFalse(win.findChild(QObject, "quitPrompt").property("visible"))
            bad = [m for m in hs.messages if "beamplay_ui/qml" in m]
            self.assertEqual(bad, [], "\n".join(bad))
            win.setProperty("visible", False)
        finally:
            hs.close()


class RepoPresetsUntouched(EditorBase):
    """The editor never writes a file under beamplay/presets/."""

    def test_every_real_base_shader_refused(self):
        import hashlib
        from beamplay_ui import shaders as SH
        real = os.path.join(os.path.dirname(UI_DIR), "presets")

        def snap():
            out = {}
            for dirpath, _dirs, files in os.walk(real):
                for n in files:
                    p = os.path.join(dirpath, n)
                    with open(p, "rb") as f:
                        out[p] = (hashlib.sha1(f.read()).hexdigest(), os.stat(p).st_mtime_ns)
            return out
        before = snap()
        for e in SH.find_presets(real):
            self.ed.open(e["path"])
            self.assertEqual(self.ed.targetKind, "base", e["path"])
            self.ed.setValue("white_nits", "111")
            self.ed.unsetKey("gain")
            self.assertTrue(self.ed.errorFor("white_nits"))
        self.assertEqual(snap(), before)
        self.assertEqual([c for c in self.calls() if c[0] not in ("get", "keys")], [])


class GeneratedFromMetadata(EditorBase):
    """The form comes from the player's `config keys --json`: a feature file
    the editor has never heard of, owning a key it has never heard of, gets an
    editable field under that feature's name, with its help and range, and no
    UI code change."""

    def test_a_new_feature_and_key_appear_editable_under_the_feature(self):
        import copy
        from beamplay_ui import config_metadata as M
        rows = copy.deepcopy(M._FALLBACK_ROWS)
        feature = {"name": "Made-up glow", "order": 99, "idea": "Add a made-up glow for this test.",
                   "settings": "`madeup_glow` sets how much.", "fallback": False}
        rows.append({"name": "madeup_glow", "kind": "float", "range": "[0,0.75]", "min": 0, "max": 0.75,
                     "min_inclusive": True, "max_inclusive": True, "default": 0, "user": False,
                     "look": True, "source": False, "live": True,
                     "description": "How much made-up glow to add.", "feature": feature})
        meta = M.Metadata(rows)
        self.ed.metadata._loaded[tuple(FAKE_CLI)] = (meta, True)
        self.ed.metadata._current = (meta, True)
        self.ed.open(self.custom)
        self.assertTrue(self.ed.loaded)
        self.ed._snap.values["madeup_glow"] = "0"   # the fake player's `get` doesn't know it
        group = next(g for g in self.ed.groups if g["title"] == "Made-up glow")
        self.assertEqual(group["note"], "Add a made-up glow for this test. madeup_glow sets how much.")
        editable = [g for g in self.ed.groups if any(not f["readonly"] for f in g["fields"])]
        self.assertEqual(editable[-1]["title"], "Made-up glow", "order 99 sorts after other editable features")
        self.assertLess(self.ed.groups.index(group), len(self.ed.groups) - 1,
                        "even a new late feature comes before the read-only groups")
        self.assertEqual(len(group["fields"]), 1)
        f = group["fields"][0]
        self.assertEqual((f["key"], f["kind"], f["readonly"]), ("madeup_glow", "float", False))
        self.assertEqual((f["min"], f["max"]), (0, 0.75))
        self.assertEqual(f["help"], "How much made-up glow to add.")
        self.assertEqual(f["label"], "Madeup glow")
        self.assertNotIn("other", [g["id"] for g in self.ed.groups], "not parked under Other look keys")
        # Saving goes to the player one field at a time; only it can refuse.
        self.ed.setValue("madeup_glow", "0.5")
        self.assertTrue(any("madeup_glow=0.5" in c for c in self.calls("set")), self.calls("set"))
        self.assertNotIn("read-only", self.ed.errorFor("madeup_glow"))


@unittest.skipUnless(os.access(REAL, os.X_OK), "beamplay not built")
class RealBinary(unittest.TestCase):
    """Throwaway files only: never the user's config or a repo preset."""

    def test_spec_matches_the_player_and_unset_round_trips(self):
        d = tmpdir()
        c = ConfigClient(REAL)
        shader = os.path.join(d, "s.toml")
        with open(shader, "w") as f:
            f.write("# name: S\nhalation = 0.025 # glow\ngain = 0.8\n")
        try:
            snap = c.get(shader)
        except ConfigFailure as e:
            self.skipTest(f"binary without config get: {e}")
        look = {k for k in snap.values if not snap.is_user(k) and k not in SE.NEVER}
        self.assertEqual(SE.SPEC_KEYS - set(snap.values), set(), "every editor key is one the player knows")
        meta = c.metadata
        self.assertTrue(meta.remote, "the built player answers config keys --json")
        self.assertEqual({k for k in look if meta.key(k).feature is None}, set(),
                         "every look key has a feature group (else 'Other look keys')")
        for k in ("color_profile", "pq_mapping", "gamut"):
            self.assertNotIn(k, snap.live_keys, f"{k} is marked (restart)")
        r = c.unset(["gain"], shader)
        self.assertTrue(r.ok, r.other)
        self.assertEqual(read(shader), "# name: S\nhalation = 0.025 # glow\n")
        bad = c.unset(["no_such_key"], shader)
        self.assertFalse(bad.ok)
        self.assertIn("no_such_key", bad.errors)


if __name__ == "__main__":
    unittest.main()
