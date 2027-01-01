"""Smoke-load the overlay QML offscreen, asynchronously (app.py's rule), with
the layer-shell import present, and drive the windows through their states."""

import os
import re
import unittest

from helpers import qapp, spin, tmpdir

from PySide6.QtCore import QObject, Qt, QUrl
from PySide6.QtQuick import QQuickItem
from PySide6.QtTest import QTest

from beamplay_ui.app import MAIN_QML
from overlay_harness import OVERLAY_DIR, Harness
from test_overlay import StubSession


class OverlayQml(unittest.TestCase):
    def setUp(self):
        qapp()
        self.assertEqual(os.environ.get("QT_QPA_PLATFORM"), "offscreen")
        self.s = StubSession()
        self.h = Harness(self.s, tmpdir())

    def tearDown(self):
        self.h.close()

    def test_overlay_root_with_layershell(self):
        h = self.h
        h.populate()
        root, errs = h.load_overlay()
        self.assertEqual(errs, [])
        self.assertIsNotNone(root)
        bar, panel = root.property("barWindow"), root.property("tuneWindow")
        self.assertIsNone(root.property("panelWindow"), "no pause panel")
        self.assertFalse(bar.isVisible() or panel.isVisible(), "windows start unmapped")
        h.overlay.attach(root)

        menu = root.property("menuWindow")

        def no_keyboard(state):
            for name, w in (("bar", bar), ("panel", panel), ("menu", menu)):
                self.assertEqual(w.property("keyboardMode"), 0,
                                 f"{name} must keep keyboard interactivity None ({state})")

        no_keyboard("unmapped")
        self.s.connect_()
        self.assertTrue(bar.isVisible())
        self.assertFalse(panel.isVisible())
        no_keyboard("bar")
        self.s.set_status(paused=True, fph="5/2", crt_hz=96.0, misses=3, chapters=[{"start": 600}])
        self.assertTrue(bar.isVisible())
        self.assertFalse(panel.isVisible() or menu.isVisible(), "pausing shows only the bar")
        no_keyboard("paused")
        self.s.mouseEvent.emit({"ev": "mouse", "kind": "down", "button": 3, "x": 100, "y": 100})
        self.assertTrue(menu.isVisible())
        no_keyboard("menu while paused")
        self.s.keyEvent.emit({"ev": "key", "key": "Escape", "mods": [], "repeat": False})
        self.assertFalse(h.overlay.menuShown)
        h.overlay.set_tune(True)
        self.assertTrue(panel.isVisible())
        no_keyboard("tune panel")
        self.assertGreater(panel.width(), 0)
        h.overlay.set_tune(False)
        self.assertTrue(spin(lambda: not panel.isVisible(), timeout=15), "closed tune panel is unmapped")
        self.assertEqual(bar.width(), round(bar.screen().size().width() / 2), "bar is half the screen")
        self.s.set_status(paused=False)
        self.s.end()
        self.assertFalse(bar.isVisible() or panel.isVisible())
        self.assertEqual(h.ours(), [], "\n".join(h.ours()))
        root.deleteLater()

    def test_content_items_without_layershell(self):
        """The guard path: content in a plain Window, no layer-shell anywhere."""
        h = self.h
        h.populate()
        self.s.connect_()
        self.s.set_status(paused=True, fph="5/2", crt_hz=96.0, misses=0)
        win, errs = h.load_preview(1280, 720)
        self.assertEqual(errs, [])
        win.show()
        spin(lambda: False, timeout=0.3)
        bar = win.property("bar")
        self.assertGreater(bar.property("implicitHeight"), 0)
        self.assertEqual(h.ours(), [], "\n".join(h.ours()))
        win.hide()
        win.deleteLater()

    def test_overlay_qml_never_takes_focus(self):
        """No overlay file asks for the keyboard, activates or raises a window."""
        for name in sorted(os.listdir(OVERLAY_DIR)):
            if not name.endswith(".qml"):
                continue
            with open(os.path.join(OVERLAY_DIR, name)) as f:
                text = f.read()
            code = re.sub(r"//.*", "", text)
            for bad in ("KeyboardInteractivityExclusive", "KeyboardInteractivityOnDemand",
                        "requestActivate", ".raise(", "forceActiveFocus", "Keys.on"):
                self.assertNotIn(bad, code, f"{name}: {bad}")
            if "keyboardInteractivity:" in code:
                self.assertIn("keyboardInteractivity: LayerShell.Window.KeyboardInteractivityNone", code, name)
                self.assertIn("activateOnShow: false", code, name)

    def test_library_not_raised_while_fullscreen(self):
        h = self.h
        win, errs = h.load(QUrl.fromLocalFile(str(MAIN_QML)))
        self.assertEqual(errs, [])
        win.hide()
        self.s.connect_()
        self.assertTrue(h.overlay.fullscreenActive)
        h.overlay.raiseLibrary.emit()
        h.engine._extras.raiseRequested.emit()          # a second launch handing files over
        spin(lambda: False, timeout=0.2)
        self.assertFalse(win.isVisible(), "nothing raises a window over the fullscreen player")
        # Esc: the player quits; only once it has exited does the library come up.
        self.s.keyEvent.emit({"ev": "key", "key": "Escape", "mods": [], "repeat": False})
        self.assertEqual(self.s.cmds("quit"), [{"cmd": "quit"}])
        spin(lambda: False, timeout=0.2)
        self.assertFalse(win.isVisible(), "not while the player is still up")
        self.s.end()
        self.assertFalse(h.overlay.fullscreenActive)
        self.assertTrue(spin(lambda: win.isVisible(), timeout=15), "the library comes up after the exit")
        win.deleteLater()

    def test_save_prompt_after_esc_names_the_tuned_shader(self):
        """Esc with a tuned look: `tune` save to the pending file before `quit`,
        then "Save your shader changes?" in the library window; Save names it."""
        h = self.h
        x = h.engine._extras
        h.populate()
        win, errs = h.load(QUrl.fromLocalFile(str(MAIN_QML)))
        self.assertEqual(errs, [])
        self.s.path = h.backend.playlist.current_path()
        self.s.connect_()
        self.s.set_status(tuned=True)
        self.s.held["tune"] = []
        self.s.keyEvent.emit({"ev": "key", "key": "Escape", "mods": [], "repeat": False})
        save = self.s.cmds("tune")[-1]
        self.assertEqual(save["action"], "save")
        self.assertTrue(save["path"].endswith("/.unsaved.toml"))
        self.assertEqual(self.s.cmds("quit"), [], "the player must stay up until the save is answered")
        with open(save["path"], "w") as f:              # what the player writes
            f.write(f"# name: {save['name']}\nbeam_sigma = 0.36\n")
        self.s.release("tune")
        self.assertEqual(self.s.cmds("quit"), [{"cmd": "quit"}])
        prompt = win.findChild(QObject, "savePrompt")
        self.assertFalse(prompt.property("opened"), "not while the player is still up")
        self.s.end()
        self.assertTrue(spin(lambda: prompt.property("opened"), timeout=15))
        field = win.findChild(QObject, "saveName")
        self.assertEqual(field.property("text"), save["name"])
        field.setProperty("text", "Harbour night")
        win.findChild(QObject, "saveSave").clicked.emit()
        self.assertTrue(spin(lambda: not prompt.property("visible"), timeout=15))
        titles = [e["title"] for e in x.shaders.custom]
        self.assertEqual(titles, ["Harbour night"])
        path = x.shaders.custom[0]["path"]
        self.assertTrue(path.endswith("/harbour-night.toml"))
        self.assertFalse(os.path.exists(save["path"]), "the pending file moved")
        self.assertEqual(x.shaders.chosen_for(self.s.path), path, "this folder's shader now")
        bad = [m for m in h.messages if "Main.qml" in m]
        self.assertEqual(bad, [], "\n".join(bad))
        win.deleteLater()

    def _main(self):
        h = self.h
        self.quits = []
        h.engine.quit.connect(lambda: self.quits.append(1))
        win, errs = h.load(QUrl.fromLocalFile(str(MAIN_QML)))
        self.assertEqual(errs, [])
        win.setProperty("nativeDialogs", False)
        win.requestActivate()
        spin(lambda: False, timeout=0.3)
        self.win = win
        # Quit runs saver's quit_fn (QGuiApplication.quit in the app): record it.
        h.engine._extras.saver._quit_fn = lambda: self.quits.append(1)
        return win, win.findChild(QObject, "quitPrompt")

    def _play(self):
        self.s.connect_()
        self.s.statusChanged.emit()               # the real session's runningChanged

    def _buttons(self, prompt):
        """The footer's buttons as Kirigami shows them (its visible custom
        actions + Cancel) and which one has focus."""
        jp = self.h.engine.newQObject(prompt)
        acts, find = jp.property("customFooterActions"), jp.property("customFooterButton")
        out = []
        for i in range(acts.property("length").toInt()):
            a = acts.property(i)
            b = find.callWithInstance(jp, [a]).toQObject()
            if b is not None and b.isVisible():
                out.append(b.property("text"))
        cancel = [b for b in prompt.findChildren(QQuickItem)
                  if "Button" in b.metaObject().className() and b.property("text") == "Cancel"]
        self.assertEqual(len(cancel), 1)
        out.append("Cancel")
        return out, "Cancel" if cancel[0].hasActiveFocus() else None

    def _esc_opens(self, prompt):
        QTest.keyClick(self.win, Qt.Key.Key_Escape)
        self.assertTrue(spin(lambda: prompt.property("opened"), timeout=15), "prompt didn't open")
        spin(lambda: False, timeout=0.15)

    def _done(self):
        self.assertEqual(self.quits, [])
        self.assertEqual(self.s.cmds("quit"), [])
        self.assertFalse(self.h.overlay.leaving)
        bad = [m for m in self.h.messages if "Main.qml" in m]
        self.assertEqual(bad, [], "\n".join(bad))
        self.win.deleteLater()

    def test_library_esc_asks_with_a_session(self):
        """Esc in the library window with a session: "Quit beamplay?" with
        "A player is running." and Stop playback / Quit / Cancel (focused);
        Esc on it cancels."""
        win, prompt = self._main()
        self._play()
        asked = []
        self.h.overlay.quitRequested.connect(lambda: asked.append(1))
        self._esc_opens(prompt)
        self.assertEqual(asked, [1], "Esc goes through the overlay's back")
        self.assertEqual(prompt.property("subtitle"), "A player is running.")
        self.assertEqual(self._buttons(prompt), (["Stop playback", "Quit", "Cancel"], "Cancel"))
        QTest.keyClick(win, Qt.Key.Key_Escape)     # Esc in the dialog = Cancel
        self.assertTrue(spin(lambda: not prompt.property("visible"), timeout=15))
        spin(lambda: False, timeout=0.2)
        self.assertEqual(asked, [1], "the prompt's Esc doesn't reopen it")
        self._done()

    def test_library_esc_asks_without_a_session_enter_cancels(self):
        win, prompt = self._main()
        self._esc_opens(prompt)
        self.assertEqual(prompt.property("subtitle"), "")
        self.assertEqual(self._buttons(prompt), (["Quit", "Cancel"], "Cancel"))
        QTest.keyClick(win, Qt.Key.Key_Return)     # Enter on Cancel (focused) = Cancel
        self.assertTrue(spin(lambda: not prompt.property("visible"), timeout=15))
        spin(lambda: False, timeout=0.2)
        self._done()

    def test_library_esc_closes_only_an_open_menu(self):
        win, prompt = self._main()
        menu = win.findChild(QObject, "fileContextMenu")
        win.metaObject().invokeMethod(win, "popupFileMenu")
        self.assertTrue(spin(lambda: menu.property("opened"), timeout=15), "menu didn't open")
        spin(lambda: False, timeout=0.15)
        QTest.keyClick(win, Qt.Key.Key_Escape)
        self.assertTrue(spin(lambda: not menu.property("visible"), timeout=15), "Esc didn't close the menu")
        spin(lambda: False, timeout=0.3)
        self.assertFalse(prompt.property("visible"), "Esc closed the menu only")
        self._esc_opens(prompt)                    # the next Esc asks
        QTest.keyClick(win, Qt.Key.Key_Escape)
        self.assertTrue(spin(lambda: not prompt.property("visible"), timeout=15))
        self._done()

    def test_esc_while_capturing_a_hotkey_cancels_the_capture_only(self):
        win, prompt = self._main()
        win.setProperty("currentTab", win.property("settingsIndex"))                       # Settings
        catcher = {}
        self.assertTrue(spin(lambda: catcher.setdefault("c", win.findChild(QQuickItem, "hotkeyCatcher"))
                             or catcher.pop("c"), timeout=15), "no Hotkeys page")
        page = catcher["c"].parentItem()
        jp = self.h.engine.newQObject(page)
        jp.property("startCapture").callWithInstance(jp, ["pause", True])
        self.assertTrue(spin(lambda: catcher["c"].hasActiveFocus(), timeout=15))
        self.assertEqual(page.property("capturing"), "pause")
        QTest.keyClick(win, Qt.Key.Key_Escape)
        spin(lambda: False, timeout=0.3)
        self.assertEqual(page.property("capturing"), "", "Esc cancels the capture")
        self.assertFalse(prompt.property("visible"), "and doesn't ask to quit")
        self._done()

    def test_esc_in_a_text_field_leaves_it_first(self):
        win, prompt = self._main()
        win.setProperty("currentTab", win.property("settingsIndex"))                       # Settings
        fields = []

        def field():
            fields[:] = [f for f in win.findChildren(QQuickItem)
                         if "TextField" in f.metaObject().className() and f.isVisible()]
            return fields
        self.assertTrue(spin(field, timeout=15), "no visible text field in Settings")
        fields[0].forceActiveFocus()
        self.assertTrue(spin(lambda: fields[0].hasActiveFocus(), timeout=15))
        QTest.keyClick(win, Qt.Key.Key_Escape)
        spin(lambda: False, timeout=0.3)
        self.assertFalse(fields[0].hasActiveFocus(), "Esc leaves the field")
        self.assertFalse(prompt.property("visible"), "and doesn't ask yet")
        self._esc_opens(prompt)                                # the next Esc asks
        QTest.keyClick(win, Qt.Key.Key_Escape)
        self.assertTrue(spin(lambda: not prompt.property("visible"), timeout=15))
        self._done()

    def test_save_prompt_esc_after_a_failed_save_cancels(self):
        """Quit with a tuned live player: Save is refused, the prompt stays;
        Esc then cancels it for real, so a later Quit asks again instead of
        being ignored (saver.requestQuit drops requests while a prompt is open)."""
        win, _quit = self._main()
        saver = self.h.engine._extras.saver
        self.h.populate()
        self.s.path = self.h.backend.playlist.current_path()
        self._play()
        self.s.set_status(tuned=True)
        prompt = win.findChild(QObject, "savePrompt")
        saver.requestQuit(True)
        self.assertTrue(spin(lambda: prompt.property("opened"), timeout=15))
        self.s.replies["tune"] = (False, "disk full")
        win.findChild(QObject, "saveSave").clicked.emit()
        spin(lambda: False, timeout=0.2)
        self.assertTrue(saver.promptOpen, "a refused save keeps the prompt")
        self.assertTrue(prompt.property("visible"))
        QTest.keyClick(win, Qt.Key.Key_Escape)      # Esc in the dialog = Cancel
        self.assertTrue(spin(lambda: not saver.promptOpen, timeout=5),
                        "Esc closed the dialog but left the saver's prompt open")
        self.assertTrue(spin(lambda: not prompt.property("visible"), timeout=15))
        saver.requestQuit(True)                     # asks again
        self.assertTrue(spin(lambda: prompt.property("opened"), timeout=15))
        # Esc while a save is in flight (the saver can't cancel yet): the
        # dialog comes back; the refusal leaves it up for another answer.
        self.s.held["tune"] = []
        win.findChild(QObject, "saveSave").clicked.emit()
        QTest.keyClick(win, Qt.Key.Key_Escape)
        spin(lambda: False, timeout=0.3)
        self.assertTrue(saver.promptOpen)
        self.assertTrue(spin(lambda: prompt.property("opened"), timeout=15), "dialog not back")
        self.s.release("tune")
        spin(lambda: False, timeout=0.2)
        self.assertTrue(prompt.property("visible") and saver.promptOpen)
        win.findChild(QObject, "saveCancel").clicked.emit()
        self.assertTrue(spin(lambda: not prompt.property("visible"), timeout=15))
        self.assertFalse(saver.promptOpen)
        self.assertEqual(self.quits, [])
        win.deleteLater()

    def test_ctrl_q_quits_without_the_prompt(self):
        win, prompt = self._main()
        self._play()
        QTest.keyClick(win, Qt.Key.Key_Q, Qt.KeyboardModifier.ControlModifier)
        self.assertTrue(spin(lambda: self.quits, timeout=15), "Ctrl+Q didn't quit")
        self.assertFalse(prompt.property("visible"), "no quit prompt for Ctrl+Q")
        bad = [m for m in self.h.messages if "Main.qml" in m]
        self.assertEqual(bad, [], "\n".join(bad))
        win.deleteLater()


if __name__ == "__main__":
    unittest.main()
