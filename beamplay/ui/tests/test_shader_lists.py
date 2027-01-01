"""Shader lists: every suggestion in the menus, descriptions for the base
presets, custom shaders in subfolders grouped by folder, and hotkeys
that point at one shader ("Shader: <name>")."""

import os
import tomllib
import unittest

from helpers import qapp, spin, tmpdir, touch

from PySide6.QtCore import Qt, QUrl
from PySide6.QtQuick import QQuickItem
from PySide6.QtTest import QTest

from beamplay_ui import custom_shaders as C
from beamplay_ui import keymap as K
from beamplay_ui import shaders as SH
from beamplay_ui.hotkeys import HotkeysController
from test_shaders import REAL_PRESETS, ShaderBase
from test_overlay import StubSession


def write(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        f.write(text)
    return path


class Descriptions(unittest.TestCase):
    def test_every_base_preset_has_a_why_line(self):
        """Each presets/**.toml carries `# why:` (one line, short enough
        for a menu row)."""
        missing, long_ = [], []
        for e in SH.find_presets(REAL_PRESETS):
            why = C.read_why(e["path"])
            if not why:
                missing.append(e["name"])
            elif len(why) > 100:
                long_.append(e["name"])
        self.assertEqual(missing, [])
        self.assertEqual(long_, [])

    def test_read_why_only_in_the_leading_comments(self):
        d = tmpdir()
        a = write(os.path.join(d, "a.toml"), "# name: A\n# some words\n#   why:  Soft and dim.  \nx = 1\n")
        b = write(os.path.join(d, "b.toml"), "x = 1\n# why: too late\n")
        self.assertEqual(C.read_why(a), "Soft and dim.")
        self.assertEqual(C.read_why(b), "", "a why after the first key doesn't count")
        self.assertEqual(C.read_why(os.path.join(d, "gone.toml")), "")

    def test_duplicate_drops_the_source_why(self):
        d = tmpdir()
        src = write(os.path.join(d, "src.toml"), "# why: the base's words\nwhite_nits = 200\n")
        dst = C.duplicate(src, "Copy", os.path.join(d, "shaders"))
        with open(dst) as f:
            text = f.read()
        self.assertNotIn("why:", text)
        self.assertIn("white_nits = 200", text)

    def test_real_suggested_entries_all_listed(self):
        sug = SH.load_suggested(REAL_PRESETS, override=False)
        self.assertGreater(len(sug), 10, "presets/suggested.toml lists more than ten")


class SuggestedList(ShaderBase):
    """The fixture has 11 suggestions (ShaderBase / make_presets)."""

    def test_every_suggestion_numbers_only_one_to_nine(self):
        self.assertEqual([e["path"] for e in self.sh.suggested], self.sug)
        self.assertEqual(len(self.sug), 11)
        self.assertEqual(self.sh.number_of(self.sug[8]), 9)
        self.assertEqual(self.sh.number_of(self.sug[9]), 0, "#10 has no key, so no number")
        self.assertEqual(self.sh.label_of(self.sug[9]), "Shader 10")
        self.assertEqual(len(self.sh.suggestedItems), 9)
        self.assertEqual([r["path"] for r in self.sh.moreSuggestedItems], self.sug[9:])
        self.assertEqual(self.sh.moreSuggestedItems[0]["why"], "why 10")

    def test_number_keys_stop_at_nine(self):
        self.start()
        self.sh.pick_number(9)
        self.assertEqual(self.looks()[-1], self.sug[8])
        self.sh.pick_number(10)
        self.assertEqual(self.looks()[-1], self.sug[8], "no key reaches #10")

    def test_cycle_walks_every_suggestion(self):
        """`,` / `.` walk Custom then all suggestions: #10 and #11 too."""
        self.start()
        self.key("9")
        self.key(".")
        self.assertEqual(self.looks()[-1], self.sug[9])
        self.key(".")
        self.assertEqual(self.looks()[-1], self.sug[10])
        self.key(".")
        self.assertEqual(self.looks()[-1], self.sug[0], "wraps")

    def test_cycle_lists_a_shader_once(self):
        """A suggestion that is also a custom shader (a test list) comes once."""
        mine = write(os.path.join(self.sh.custom_root, "mine.toml"), "# name: Mine\n")
        self.sh.refresh_custom()
        self.sh.suggested = self.sh.suggested + [{"path": mine, "rel": "mine", "title": "M", "why": ""}]
        lst = self.sh.cycle_list()
        self.assertEqual(lst.count(mine), 1)
        self.assertEqual(lst[0], mine, "at its Custom place")

    def test_settings_picker_lists_every_suggestion(self):
        names = self.x.config.presetNames
        self.assertIn("★ 9 · Shader 9", names)
        self.assertIn("★ Shader 10", names, "no number past 9")
        self.assertIn("★ Shader 11", names)
        self.assertEqual(sum(n.startswith("★") for n in names), 11)

    def test_settings_why_for_a_base_preset(self):
        p = os.path.join(self.root, "grille", "fine.toml")
        write(p, "# why: A fine grille.\nmask_size = 1\n")
        self.x.config._presets = [dict(e, why=C.read_why(e["path"])) for e in SH.find_presets(self.root)]
        self.x.config.set_preset_path(p)
        self.assertEqual(self.x.config.presetWhy, "A fine grille.")
        self.x.config.set_preset_path(self.sug[9])
        self.assertEqual(self.x.config.presetWhy, "why 10", "the suggested list's why first")

    def test_shader_editor_targets(self):
        labels = [t["label"] for t in self.x.shaderEditor._targets()]
        self.assertIn("★ 9 · Shader 9 (base, read-only)", labels)
        self.assertIn("★ Shader 10 (base, read-only)", labels)


class BaseDescriptionsInMenus(ShaderBase):
    def setUp(self):
        super().setUp()
        write(os.path.join(self.root, "look", "a.toml"), "# why: Look A, softer.\nx = 1\n")
        write(os.path.join(self.root, "grille", "fine.toml"), "# why: A fine grille.\nmask_size = 1\n")
        self.sh.groups = SH.group_presets(SH.find_presets(self.root))
        self.sh._base_whys = {e["path"]: e["why"] for g in self.sh.groups for e in g["items"] if e["why"]}

    def test_fullscreen_folder_rows_have_a_second_line(self):
        self.start()
        rows = self.ov._shader_items("shaders:grille")
        self.assertEqual([(r["text"], r["sub"]) for r in rows[1:]], [("fine", "A fine grille.")])
        rows = self.ov._shader_items("shaders:look")
        self.assertEqual(rows[1]["sub"], "why 9", "a suggested one keeps the list's why")

    def test_view_menu_rows_carry_the_why(self):
        grille = next(g for g in self.sh.groupItems if g["id"] == "grille")
        self.assertEqual(grille["items"][0]["why"], "A fine grille.")
        self.assertEqual(self.sh.why_of(os.path.join(self.root, "grille", "fine.toml")), "A fine grille.")


class CustomFolders(ShaderBase):
    def setUp(self):
        super().setUp()
        cr = self.sh.custom_root
        self.top = write(os.path.join(cr, "mine.toml"), "# name: Mine\n")
        self.dim = write(os.path.join(cr, "night", "dim.toml"), "# name: Dim\n# why: for the dark\n")
        self.deep = write(os.path.join(cr, "night", "old", "older.toml"), "# name: Older\n")
        self.sh.refresh_custom()

    def test_grouped_by_folder(self):
        self.assertEqual([r["path"] for r in self.sh.customTopItems], [self.top])
        groups = self.sh.customFolderItems
        self.assertEqual([(g["id"], g["label"]) for g in groups],
                         [("custom/night", "night/"), ("custom/night/old", "night/old/")])
        self.assertEqual([(i["label"], i["why"]) for i in groups[0]["items"]], [("Dim", "for the dark")])
        self.assertEqual(self.sh.customItems[1]["label"], "night/ Dim", "the flat list names the folder")

    def test_fullscreen_menu_and_keyboard(self):
        self.start()
        self.ov.openMenu(10, 10)
        self.ov.openSubmenu("shaders")
        items = self.ov.menuSubItems
        ids = [i["id"] for i in items]
        h = ids.index("")                         # separator after the cycle keys
        self.assertEqual(items[h + 1]["text"], "Custom")
        self.assertEqual(ids[h + 2:h + 5], ["shader:" + self.top, "shaders:custom/night",
                                            "shaders:custom/night/old"])
        # Keyboard: into Shaders, down to night/, Enter opens it, Enter picks Dim.
        self.ov.menuHover(False, [i["id"] for i in self.ov.menuItems].index("shaders"))
        self.key("Right")
        for _ in range(20):
            if self.ov.menuSubItems[self.ov.menuSubIndex]["id"] == "shaders:custom/night":
                break
            self.key("Down")
        self.key("Return")
        self.assertEqual(self.ov.menuSub, "shaders:custom/night")
        sub = self.ov.menuSubItems
        self.assertEqual(sub[0]["text"], "‹  night/")
        self.assertEqual((sub[1]["text"], sub[1]["sub"]), ("Dim", "for the dark"))
        self.key("Return")
        self.assertEqual(self.looks()[-1], self.dim)
        self.assertTrue(next(i for i in self.ov.menuSubItems if i["id"] == "shader:" + self.dim)["checked"])
        self.key("Left")
        self.assertEqual(self.ov.menuSub, "shaders")
        self.assertTrue(next(i for i in self.ov.menuSubItems if i["id"] == "shaders:custom/night")["checked"],
                        "the folder holding the active one is checked")

    def test_cycle_includes_subfolders(self):
        self.assertEqual(self.sh.cycle_list()[:3], [self.top, self.dim, self.deep])
        self.start()
        self.key(",")                             # from suggested #1 back into Custom
        self.key(",")
        self.assertEqual(self.looks()[-2:], [self.deep, self.dim])
        self.sh.select(self.top, "menu")
        self.key(".")
        self.assertEqual(self.looks()[-1], self.dim)
        self.key(".")
        self.assertEqual(self.looks()[-1], self.deep)
        self.key(".")
        self.assertEqual(self.looks()[-1], self.sug[0])

    def test_settings_picker_names_the_folder(self):
        names = self.x.config.presetNames
        self.assertIn("✎ night/ Dim", names)
        self.x.config.set_preset_path(self.dim)
        self.assertEqual(self.x.config.presetWhy, "for the dark")

    def test_editor_and_menus_share_the_custom_catalog(self):
        targets = {t["path"] for t in self.x.shaderEditor._targets() if t["kind"] == "custom"}
        menus = {i["path"] for i in self.sh.customTopItems}
        menus.update(i["path"] for g in self.sh.customFolderItems for i in g["items"])
        self.assertEqual(targets, menus)
        self.assertEqual(targets, {self.top, self.dim, self.deep})

    def test_cycle_after_a_refused_number_starts_at_that_suggestion(self):
        self.start()
        self.s.replies["look"] = (False, "needs restart: color_profile")
        self.key("9")
        self.s.replies["look"] = (True, "")
        self.key(".")
        self.assertEqual(self.looks()[-1], self.sug[9])
        self.assertEqual(self.s.cmds("quit"), [])


class ShaderHotkeys(ShaderBase):
    def setUp(self):
        super().setUp()
        cr = self.sh.custom_root
        self.mine = write(os.path.join(cr, "anime", "soft.toml"), "# name: Soft\nwhite_nits = 150\n")
        self.sh.refresh_custom()
        self.keys = os.path.join(self.d, "keys.toml")
        self.hk = HotkeysController(self.keys, shaders=self.sh)

    def reload_overlay(self):
        self.ov.keymap = K.load(self.keys)

    def test_refs_round_trip(self):
        sh = self.sh
        self.assertEqual(sh.ref_of(self.mine), "custom/anime/soft")
        self.assertEqual(sh.ref_of(self.sug[0]), "base/top0")
        self.assertEqual(sh.ref_of(os.path.join(self.root, "look", "a.toml")), "base/look/a")
        self.assertEqual(sh.ref_of(""), "config")
        self.assertIsNone(sh.ref_of(touch(os.path.join(tmpdir(), "x.toml"))), "elsewhere: not bindable")
        for p in (self.mine, self.sug[0], ""):
            self.assertEqual(sh.path_of_ref(sh.ref_of(p)), p)
        self.assertIsNone(sh.path_of_ref("custom/gone"))
        self.assertIsNone(sh.path_of_ref("base/../presets/top0"), "no way out of the folder")
        self.assertIsNone(sh.path_of_ref("other/top0"))

    def test_keymap_parses_and_writes_shader_actions(self):
        self.assertTrue(K.is_shader_action("shader:custom/anime/soft"))
        self.assertTrue(K.is_shader_action("shader:config"))
        for bad in ("shader:", "shader:custom", "shader:custom/../x", "shader:base/a.toml",
                    "shader:elsewhere/x", "shader:base//x", "shader_1"):
            self.assertFalse(K.is_shader_action(bad), bad)
        with open(self.keys, "w") as f:
            f.write('"shader:custom/anime/soft" = ["Ctrl+1"]\n"shader:../x" = ["F2"]\n')
        km = K.load(self.keys)
        self.assertEqual(km.lookup("1", ["ctrl"]), "shader:custom/anime/soft")
        self.assertEqual(km.lookup("1", []), "shader_1", "the plain digit stays suggested #1")
        self.assertTrue(any("shader:../x" in e for e in km.errors))
        out = K.user_overrides(km.bindings)
        self.assertEqual(out, {"shader:custom/anime/soft": ["Ctrl+1"]})
        K.save_user(out, self.keys)
        with open(self.keys, "rb") as f:
            self.assertEqual(tomllib.load(f), {"shader:custom/anime/soft": ["Ctrl+1"]})

    def test_unbound_by_default(self):
        km = K.build()
        self.assertFalse([a for a in km.bindings if K.is_shader_action(a)])
        rows = self.hk.shaderRows
        self.assertEqual(rows, [], "no shader row until one is bound")
        self.assertIn("✎ anime/ Soft", self.hk.shaderChoices)
        self.assertEqual(self.hk.shaderChoices[0], "My config (config.toml)")
        self.assertEqual(len(self.hk.shaderChoices), len(set(self.hk.shaderChoices)), "each shader once")

    def test_unicode_folder_binding_preserves_saved_keys_on_reload(self):
        # Supplementary characters need Unicode scalars in TOML, not JSON's
        # ASCII surrogate pairs. Also preserve quoting and DEL escaping.
        self.assertTrue(self.hk.bind("pause", "F8"))
        for folder in ("🌙", '🌙 quote" slash\\ tab\t del\x7f'):
            with self.subTest(folder=folder):
                path = write(os.path.join(self.sh.custom_root, folder, "soft.toml"), "# name: Soft\n")
                self.sh.refresh_custom()
                action = "shader:" + self.sh.ref_of(path)
                choices = [self.hk.shaderAction(i) for i in range(len(self.hk.shaderChoices))]
                self.assertIn(action, choices)
                self.assertTrue(self.hk.bind(action, "F5", replace=False))
                with open(self.keys, "rb") as f:
                    saved = tomllib.load(f)
                self.assertEqual(saved["pause"], ["F8"])
                self.assertEqual(saved[action], ["F5"])
                self.hk.reload()
                self.assertEqual(self.hk.errors, [])
                km = K.load(self.keys)
                self.assertEqual(km.lookup("F5"), action)
                self.assertEqual(km.lookup("F8"), "pause")
                self.hk.unbind(action, "F5")

    def test_bind_press_rename_delete(self):
        i = self.hk.shaderChoices.index("✎ anime/ Soft")
        action = self.hk.shaderAction(i)
        self.assertEqual(action, "shader:custom/anime/soft")
        self.assertTrue(self.hk.bind(action, "F5", (), replace=False))
        row = next(r for r in self.hk.shaderRows if r["action"] == action)
        self.assertEqual((row["section"], row["label"], row["keys"]), ("Keys for one shader", "Shader: anime/ Soft", ["F5"]))
        self.assertFalse(row["missing"])
        self.assertIn("F5 → Shader: anime/ Soft", self.hk.message)
        # The key switches to it (remembered for the folder only, like 1-9).
        self.reload_overlay()
        self.start()
        self.key("F5")
        self.assertEqual(self.looks()[-1], self.mine)
        self.assertEqual(self.sh.memory.get(os.path.dirname(self.ep[0])), self.mine)
        self.assertIsNone(self.x.config.chosen_preset())
        # The fullscreen menu shows the key on that shader's row.
        rows = self.ov._shader_items("shaders:custom/anime")
        self.assertEqual(next(r for r in rows if r["id"] == "shader:" + self.mine)["key"], "F5")
        # A rename keeps the key (the file stays) and the page shows the new name.
        self.assertTrue(self.sh.renameCustom(self.mine, "Softer"))
        self.assertEqual(next(r for r in self.hk.shaderRows if r["action"] == action)["label"], "Shader: anime/ Softer")
        self.key(".")
        self.key("F5")
        self.assertEqual(self.looks()[-1], self.mine)
        # Deleted: "(not found)" on the page, a toast for the key, nothing sent.
        self.assertTrue(self.sh.deleteCustom(self.mine))
        row = next(r for r in self.hk.shaderRows if r["action"] == action)
        self.assertTrue(row["missing"])
        self.assertEqual(row["label"], "Shader: custom/anime/soft (not found)")
        n = len(self.looks())
        self.key("F5")
        self.assertEqual(len(self.looks()), n)
        self.assertEqual(self.ov.toast, "Shader not found: custom/anime/soft")
        # Remove takes its keys away.
        self.hk.resetAction(action)
        self.assertEqual(self.hk.shaderRows, [])
        self.assertFalse([r for r in self.hk.rows if r["shader"]], "the fixed sections never list them")
        self.assertEqual(K.load(self.keys).bindings.get(action, []), [])

    def test_shader_rows_rebuild_only_on_a_real_change(self):
        """ShaderController.changed fires on every look switch; the page's
        shader rows (and its big picker) only rebuild when names change."""
        self.hk.bind("shader:custom/anime/soft", "F5", (), replace=False)
        fired = []
        self.hk.shaderListChanged.connect(lambda: fired.append(1))
        self.start()
        self.sh.choose(self.sug[1])
        self.sh.choose(self.sug[2])
        self.assertEqual(fired, [], "a look switch changes no name")
        self.sh.renameCustom(self.mine, "Softer")
        self.assertEqual(len(fired), 1)

    def test_conflict_with_a_fixed_action_asks(self):
        action = K.SHADER_PREFIX + self.sh.ref_of(self.sug[2])
        self.assertFalse(self.hk.bind(action, "1", (), replace=False), "1 belongs to suggested #1")
        self.assertIn("Suggested shader 1", self.hk.pending)
        self.assertTrue(self.hk.confirm())
        self.reload_overlay()
        self.start()
        self.key("1")
        self.assertEqual(self.looks()[-1], self.sug[2])
        self.assertEqual(self.ov.toast, "3 · Shader 3")

    def test_my_config_hotkey(self):
        write(self.x.config.user_config_path(), "white_nits = 100\n")
        self.assertTrue(self.hk.bind("shader:config", "F6", (), replace=False))
        self.assertEqual(self.hk.shaderRows[0]["label"], "Shader: My config")
        self.reload_overlay()
        self.start()
        self.key("2")
        self.key("F6")
        self.assertEqual(self.looks()[-1], str(self.x.config.user_config_path()),
                         "My config switches live with config.toml itself")

    def test_unbind_and_cleanup_preserve_other_shader_keys(self):
        action = "shader:custom/anime/soft"
        self.hk.bind(action, "F5", (), replace=False)
        self.hk.bind(action, "F6", (), replace=False)
        with open(self.keys, "a") as f:
            f.write('playlist = ["P"]\n')
        self.hk.reload()
        self.assertEqual(self.hk.stale, ["playlist"])
        self.assertTrue(self.hk.cleanUp())
        self.hk.unbind(action, "F5")
        self.assertEqual(K.load(self.keys).keys_for(action), ["F6"])
        self.hk.unbind(action, "F6")
        self.assertEqual(self.hk.shaderRows, [])
        self.assertIsNone(K.load(self.keys).lookup("F6"))

    def test_external_rename_move_and_delete_while_bound(self):
        action = "shader:custom/anime/soft"
        self.hk.bind(action, "F5", (), replace=False)
        self.reload_overlay()
        self.start()
        C.rename(self.mine, "Renamed outside the UI")
        self.key("F5")
        self.assertEqual(self.hk.shaderRows[0]["label"], "Shader: anime/ Renamed outside the UI")
        moved = os.path.join(self.sh.custom_root, "anime", "moved.toml")
        os.rename(self.mine, moved)
        before = len(self.looks())
        self.key("F5")
        self.assertEqual(len(self.looks()), before)
        self.assertTrue(self.hk.shaderRows[0]["missing"])
        self.assertEqual(K.load(self.keys).keys_for(action), ["F5"])
        os.remove(moved)
        self.key("F5")
        self.assertEqual(len(self.looks()), before)

    def test_picker_updates_when_a_move_keeps_the_same_display_name(self):
        labels = self.hk.shaderChoices
        fired = []
        self.hk.shaderListChanged.connect(lambda: fired.append(1))
        os.rename(self.mine, os.path.join(self.sh.custom_root, "anime", "moved.toml"))
        self.sh.refresh_custom()
        self.assertEqual(self.hk.shaderChoices, labels)
        self.assertEqual(fired, [1], "the choices' refs changed even though the labels did not")
        i = self.hk.shaderChoices.index("✎ anime/ Soft")
        self.assertEqual(self.hk.shaderAction(i), "shader:custom/anime/moved")


class HotkeysPageQml(unittest.TestCase):
    """Settings → Hotkeys: the shader picker binds with the keyboard alone."""

    def test_pick_and_bind_by_keyboard(self):
        from beamplay_ui.app import MAIN_QML
        from overlay_harness import Harness
        qapp()
        h = Harness(StubSession(), tmpdir())
        try:
            hk = h.engine._extras.hotkeys
            hk._path = os.path.join(h.dir, "keys.toml")       # not the shared XDG one
            hk.reload()
            win, errs = h.load(QUrl.fromLocalFile(str(MAIN_QML)))
            self.assertEqual(errs, [])
            win.setProperty("currentTab", win.property("settingsIndex"))
            found = {}

            def find():
                found["pick"] = win.findChild(QQuickItem, "hotkeyShaderPick")
                found["bind"] = win.findChild(QQuickItem, "hotkeyShaderBind")
                return found["pick"] is not None and found["bind"] is not None
            self.assertTrue(spin(find, timeout=15), "no shader picker on the Hotkeys page")
            pick, bind = found["pick"], found["bind"]
            self.assertTrue(pick.isVisible() and bind.isVisible())
            self.assertEqual(int(pick.property("count")), len(hk.shaderChoices))
            self.assertEqual(bind.property("text"), "Bind a key…")
            pick.setProperty("currentIndex", 1)
            want = hk.shaderAction(1)
            from PySide6.QtGui import QAccessible
            for obj, name in ((pick, "Shader to give a key"),
                              (bind, "Bind a key to " + pick.property("currentText"))):
                iface = QAccessible.queryAccessibleInterface(obj)
                self.assertIsNotNone(iface)
                self.assertEqual(iface.text(QAccessible.Text.Name), name)
            pick.forceActiveFocus()
            QTest.keyClick(win, Qt.Key.Key_Tab)
            self.assertTrue(spin(lambda: bind.hasActiveFocus(), timeout=10))
            QTest.keyClick(win, Qt.Key.Key_Return)
            catcher = win.findChild(QQuickItem, "hotkeyCatcher")
            page = catcher.parentItem()
            self.assertTrue(spin(lambda: page.property("capturing") == want, timeout=10))
            QTest.keyClick(win, Qt.Key.Key_F7)
            self.assertTrue(spin(lambda: any(r["action"] == want and r["keys"] == ["F7"] for r in hk.shaderRows),
                                 timeout=10))
            self.assertEqual(K.load(hk.path).lookup("F7", []), want)
            self.assertEqual(page.property("capturing"), "")
            # Escape returns focus to the binding button so Tab keeps working.
            bind.forceActiveFocus()
            QTest.keyClick(win, Qt.Key.Key_Return)
            QTest.keyClick(win, Qt.Key.Key_Escape)
            self.assertTrue(spin(bind.hasActiveFocus))
            # A shader row disappears after its last key is unbound. Focus
            # returns to the picker controls, including when using Space alone.
            hk.bind(want, "F8", (), replace=False)
            spin(lambda: False, timeout=0.1)
            find_button = h.engine.evaluate("""
                (function find(item, text) {
                    if (item.objectName === "hotkeyUnbind" && item.text === text) return item;
                    for (const child of item.children) {
                        const hit = find(child, text);
                        if (hit) return hit;
                    }
                    return null;
                })
            """)
            def remove_button(key):
                # childItems() traverses private Qt Quick/style objects whose
                # Shiboken type discovery can abort after the editor test.
                # Walk in QML and wrap only the named button (Repeater
                # delegates are absent from findChildren's QObject tree).
                text = "Remove " + key + " from " + hk.label(want)
                button = find_button.call([h.engine.newQObject(page), h.engine.toScriptValue(text)]).toQObject()
                self.assertIsNotNone(button, text)
                return button
            remove_button("F7").forceActiveFocus()
            QTest.keyClick(win, Qt.Key.Key_Space)
            self.assertTrue(spin(lambda: hk.keys_for(want) == ["F8"]))
            self.assertTrue(spin(lambda: win.activeFocusItem() == remove_button("F8")))
            QTest.keyClick(win, Qt.Key.Key_Space)
            self.assertTrue(spin(lambda: hk.keys_for(want) == []))
            self.assertTrue(spin(bind.hasActiveFocus), "last key removed: focus returns to Bind")
            # A new shader has no row until a conflicting key is confirmed.
            # Keep focus out of the invisible catcher while the question waits.
            QTest.keyClick(win, Qt.Key.Key_Return)
            QTest.keyClick(win, Qt.Key.Key_1)
            self.assertTrue(hk.pending)
            self.assertTrue(spin(bind.hasActiveFocus), "pending binding has no row to focus yet")
            hk.cancel()
            bad = [m for m in h.messages if "HotkeysPage.qml" in m or "ShaderMenuItem.qml" in m]
            self.assertEqual(bad, [], "\n".join(bad))
            win.deleteLater()
        finally:
            h.close()


if __name__ == "__main__":
    unittest.main()
