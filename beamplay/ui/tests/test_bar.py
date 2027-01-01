"""The floating fullscreen bar: its figures (split in overlay_bar.py,
never in the player), the title-slot priority, the slot highlight, long
strings, colours, and the tune panel clearing it. Offscreen only."""

import os
import time
import unittest

from helpers import qapp, spin, tmpdir

import shiboken6
from PySide6.QtCore import QObject, QPoint, QPointF, Qt
from PySide6.QtGui import QColor
from PySide6.QtQuick import QQuickItem, QQuickWindow
from PySide6.QtTest import QTest

from overlay_harness import Harness
from test_overlay import StubSession

BURST = "missed present burst: beam disabled"
LONG = ("x" * 20 + " 日本語の字幕 🎞 an extremely long string that runs well past anything real, so the bar has to "
        "elide it and nothing else may move, wrap or overflow because of it at all ") * 2

DIM, ALARM, PRIMARY, FAINT = "#74695a", "#ff5a3c", "#f2e6d2", "#4d463c"


def tracks(ov, a_title="Japanese QAAC q0.91", s_title="English secondary", a_idx=0):
    ov._tracks = {"audio_tracks": [{"index": 0, "lang": "jpn", "title": a_title, "codec": "aac"},
                                   {"index": 1, "lang": "eng", "title": "", "codec": "eac3"},
                                   {"index": 2, "lang": "jpn", "title": "Commentary"}],
                  "subtitle_tracks": [{"index": i, "lang": "eng", "title": s_title if i == 5 else f"T{i}"}
                                      for i in range(14)],
                  "frame_rate": "24000/1001"}
    ov._audio_idx, ov._sub_idx = a_idx, 5
    ov.tracksChanged.emit()


class BarFigures(unittest.TestCase):
    """overlay_bar.py's split of the player's figures (no QML)."""

    def setUp(self):
        qapp()
        self.s = StubSession()
        self.h = Harness(self.s, tmpdir())
        self.ov = self.h.overlay
        self.s.connect_()

    def tearDown(self):
        self.h.close()

    def test_timing_from_status_and_plan_message(self):
        self.s.set_status(fph="5/2", crt_hz=95.9992, panel_hz=239.997, audio_offset=0.0,
                          message="software 24000/1001 FPH 5/2 CRT 96")
        t = self.ov.timing
        # The first slot shows the frame rate instead of "software";
        # the exact fraction stays.
        self.assertEqual((t["decode"], t["source"], t["fph"], t["crt"]),
                         ("23.976 fps", "24000/1001", "5/2", "96"))
        self.assertNotIn("measured", t, "no measured rate")
        self.assertEqual((t["av"], t["avZero"]), ("0 ms", True))
        self.assertEqual(self.ov.titleEvent, "", "the plan message has its own slot")
        self.s.set_status(audio_offset=0.04, message="")
        self.assertEqual((self.ov.timing["av"], self.ov.timing["avZero"]), ("+40 ms", False))
        self.assertEqual(self.ov.timing["source"], "24000/1001", "kept after the message goes")

    def test_source_rate_falls_back_to_the_probe(self):
        tracks(self.ov)
        self.s.set_status(fph="2", crt_hz=120.0)
        self.assertEqual((self.ov.timing["decode"], self.ov.timing["source"]), ("23.976 fps", "24000/1001"))

    def test_timing_without_plan_message_and_status_wins_over_fallbacks(self):
        tracks(self.ov)
        self.s.set_status(decode="hardware", source_rate="25", fph="12/5", crt_hz=100)
        self.assertEqual((self.ov.timing["decode"], self.ov.timing["source"]), ("hardware 25 fps", "25"))
        self.s.set_status(message="software 24000/1001 FPH 5/2 CRT 96")
        self.assertEqual((self.ov.timing["decode"], self.ov.timing["source"]), ("hardware 25 fps", "25"))
        self.s.set_status(decode="software", source_rate="30000/1001", message="")
        self.assertEqual((self.ov.timing["decode"], self.ov.timing["source"]), ("29.97 fps", "30000/1001"))
        # A new player's explicit empty values must not resurrect an old plan.
        self.s.set_status(decode="", source_rate="")
        self.assertEqual((self.ov.timing["decode"], self.ov.timing["source"]), ("", ""))

    def test_hardware_decode_still_shown(self):
        self.s.set_status(fph="5/2", crt_hz=96.0, message="hardware 24000/1001 FPH 5/2 CRT 96")
        self.assertEqual(self.ov.timing["decode"], "hardware 23.976 fps")

    def test_sd_suffix_from_the_look_file(self):
        # Any SD shader says its line count, whatever the source.
        d = tmpdir()
        look = os.path.join(d, "sd480.toml")
        with open(look, "w") as f:
            f.write("tube_lines = 480\nscanlines = true\n")
        tracks(self.ov)
        self.ov._tracks["height"] = 1080
        self.s.set_status(look=look)
        self.assertEqual(self.ov.timing["lines"], "480p", "HD source, 480 tube lines")
        self.ov._tracks["height"] = 480
        self.assertEqual(self.ov.timing["lines"], "480p", "480 source, 480 tube lines: still shown")
        with open(look, "w") as f:
            f.write("tube_lines = 576\n")
        self.assertEqual(self.ov.timing["lines"], "576p", "PAL tube on a 480 source")
        self.ov._tracks["height"] = 0
        self.assertEqual(self.ov.timing["lines"], "576p", "no probed height: still shown")
        with open(look, "w") as f:
            f.write("tube_lines = 0\n# auto\n")
        self.assertEqual(self.ov.timing["lines"], "", "tube_lines 0 (HD): nothing")
        with open(look, "w") as f:
            f.write("mask = 1\n")
        self.assertEqual(self.ov.timing["lines"], "", "unset: nothing")

    def test_track_slots_split_language_name_index(self):
        tracks(self.ov)
        self.assertEqual(self.ov.audioSlot, {"lang": "jpn", "name": "Japanese QAAC q0.91", "index": "1/3"})
        self.assertEqual(self.ov.subSlot, {"lang": "eng", "name": "English secondary", "index": "6/14"})
        tracks(self.ov, a_idx=1)
        self.assertEqual(self.ov.audioSlot["name"], "eac3", "untitled: the codec")
        self.ov._sub_idx = None
        self.assertEqual(self.ov.subSlot["name"], "off")

    def test_events(self):
        self.s.set_status(message="fullscreen failed: x; still windowed")
        self.assertEqual(self.ov.titleEvent, "fullscreen failed: x; still windowed")
        self.s.set_status(message="BEAM WIDTH 0.26")
        self.assertEqual(self.ov.titleEvent, "fullscreen failed: x; still windowed",
                         "a tune step has the tune panel")
        h = Harness(StubSession(), tmpdir(), fade_ms=20)
        try:
            ov = h.overlay
            ov._event_timer.setInterval(100)
            h.session.connect_()
            ov._set_toast("Queued x")
            self.assertEqual(ov.titleEvent, "Queued x")
            self.assertTrue(spin(lambda: ov.titleEvent == "", timeout=5), "gone after EVENT_MS")
            ov._set_toast("Audio jpn 1/2", event=False)
            self.assertEqual((ov.toast, ov.titleEvent), ("Audio jpn 1/2", ""), "a slot change is no event")
        finally:
            h.close()


class BarQml(unittest.TestCase):
    W, H = 2649, 1490          # DP-1's logical size

    def setUp(self):
        qapp()
        self.s = StubSession()
        self.h = Harness(self.s, tmpdir(), shaders=True)
        self.h.populate()
        self.ov = self.h.overlay
        self.s.path = self.h.backend.playlist.currentPath
        self.ov.shaders.start_look(self.s.path)
        self.s.connect_({"presets": ["sd480"], "preset": 0,
                         "chapters": [{"start": 90, "title": "OP"}, {"start": 700, "title": "B"}]})
        self.s.running = True
        self.s.duration = 1447.0
        self.s.set_status(position=611.0, fph="5/2", crt_hz=95.9992, panel_hz=239.998, misses=0,
                          beam_ready=True, beam=True, message="software 24000/1001 FPH 5/2 CRT 96")
        self.s.set_status(message="")
        tracks(self.ov)
        self.win, errs = self.h.load_preview(self.W, self.H)
        self.assertEqual(errs, [])
        self.win.show()
        spin(lambda: False, timeout=0.2)
        self.bar = self.win.property("bar")

    def tearDown(self):
        self.assertEqual(self.h.ours(), [], "\n".join(self.h.ours()))
        self.win.hide()
        self.win.deleteLater()
        self.h.close()

    def item(self, name):
        """By objectName through the visual tree too (Repeater delegates
        aren't QObject children)."""
        it = self.win.findChild(QQuickItem, name)
        todo = [self.win.contentItem()]
        while it is None and todo:
            cur = todo.pop()
            if cur.objectName() == name:
                it = cur
            todo.extend(cur.childItems())
        self.assertIsNotNone(it, name)
        return it

    def color(self, name):
        return QColor(self.item(name).property("color")).name()

    def beam_off(self, reason):
        self.s.set_status(beam=False, beam_reason=reason)
        spin(lambda: False, timeout=0.05)

    def test_bar_floats_and_has_its_own_palette(self):
        self.assertEqual(round(self.bar.width()), int(self.W / 2 + 0.5))
        self.assertEqual(round(self.H - (self.bar.y() + self.bar.height())), 32)
        panel = self.item("barPanel")
        self.assertEqual(panel.property("radius"), 10)
        c = QColor(panel.property("color"))
        self.assertEqual((c.name(), round(c.alphaF(), 2)), ("#0d0b08", 0.86))
        self.assertEqual(self.color("elapsed"), PRIMARY)
        self.assertEqual(self.color("total"), DIM)
        fam = self.item("barTitle").findChild(QQuickItem, "marqueeText").property("font").family()
        self.assertIn(fam, ("Monaspace Argon", "monospace"))

    def test_timing_line_order_and_colours(self):
        hd = os.path.join(tmpdir(), "hd.toml")
        with open(hd, "w") as f:
            f.write("tube_lines = 0\n")
        self.s.set_status(look=hd)   # an HD shader: no line-count suffix
        names = [c.objectName() for c in self.item("timingLine").childItems() if c.objectName()]
        self.assertEqual(names, ["timing:decode", "timing:source", "timing:fph", "timing:crt",
                                 "timing:tune", "timing:av", "timing:miss"])
        self.assertEqual(self.item("timing:crt").property("text"), "crt 96")
        # A shader drawing 480 lines of a 1080-line source: " · 480p" after miss, dim.
        look = os.path.join(tmpdir(), "sd.toml")
        with open(look, "w") as f:
            f.write("tube_lines = 480\n")
        self.ov._tracks["height"] = 1080
        self.s.set_status(look=look)
        names = [c.objectName() for c in self.item("timingLine").childItems() if c.objectName()]
        self.assertEqual(names[-2:], ["timing:miss", "timing:lines"])
        self.assertEqual(self.item("timing:lines").property("text"), "480p")
        self.assertEqual(self.color("timing:lines"), DIM)
        self.assertEqual(self.color("timing:tune"), DIM)
        self.assertEqual(self.color("timing:av"), DIM)
        self.ov.set_tune(True)
        self.s.set_status(audio_offset=-0.1)
        self.assertEqual(self.color("timing:tune"), PRIMARY)
        self.assertEqual(self.color("timing:av"), PRIMARY)
        self.assertEqual(self.item("timing:av").property("text"), "av −100 ms")
        self.ov.set_tune(False)

    def test_miss_colour_alarm_only_above_zero(self):
        self.assertEqual(self.item("timing:miss").property("text"), "miss 0")
        self.assertEqual(self.color("timing:miss"), DIM)
        self.s.set_status(misses=9)
        self.assertEqual(self.item("timing:miss").property("text"), "miss 9")
        self.assertEqual(self.color("timing:miss"), ALARM)

    def test_beam_off_outranks_transient_events(self):
        title, head = self.item("barTitle"), self.item("beamOff")
        self.ov._set_toast("Queued something")
        self.assertEqual(title.property("text"), "Queued something")
        self.beam_off(BURST)
        self.assertTrue(head.property("visible"))
        self.assertFalse(title.property("visible"), "beam off hides the event")
        self.assertEqual(self.color("beamOff"), ALARM)
        self.ov._set_toast("Another event")
        self.assertFalse(title.property("visible"), "still beam off")
        self.s.set_status(beam=True, beam_reason="")
        self.assertTrue(title.property("visible"))
        self.assertFalse(head.property("visible"))

    def test_beam_off_is_never_elided(self):
        self.ov.holdBar(True)
        self.beam_off(LONG)
        head, reason = self.item("beamOff"), self.item("beamOffReason")
        self.fast(reason)
        self.assertFalse(head.property("truncated"))
        self.assertGreaterEqual(head.width() + 0.5, head.property("implicitWidth"))
        x0 = head.x()
        self.assertTrue(reason.property("overflowing"), "the reason overflows")
        self.assertTrue(spin(lambda: reason.property("offset") < -5, timeout=3), "and scrolls")
        self.assertEqual(head.x(), x0, '"beam off ·" stays still')
        slot = self.item("titleSlot")
        self.assertLessEqual(slot.width(), self.bar.width() * 0.5 + 0.5)

    def fast(self, mq):
        mq.setProperty("pauseMs", 60)
        mq.setProperty("speed", 400)

    def test_slot_highlight_restarts_on_a_new_change(self):
        a = self.item("slotAudio")
        a.setProperty("highlightMs", 400)
        self.assertFalse(a.property("highlighted"), "the bar coming up is no change")
        self.assertEqual(QColor(a.findChild(QQuickItem, "slotName").property("color")).name(), "#b8ac9a")
        tracks(self.ov, a_idx=1)
        self.assertTrue(a.property("highlighted"))
        self.assertEqual(QColor(a.findChild(QQuickItem, "slotName").property("color")).name(), PRIMARY)
        spin(lambda: False, timeout=0.3)
        tracks(self.ov, a_idx=2)                  # a new change at 300 ms restarts the 400 ms
        t0 = time.monotonic()
        spin(lambda: False, timeout=0.25)
        self.assertTrue(a.property("highlighted"), "restarted, not the first timer")
        self.assertTrue(spin(lambda: not a.property("highlighted"), timeout=3))
        self.assertGreater(time.monotonic() - t0, 0.3)
        v = self.item("slotVolume")
        w0 = v.width()
        self.s.set_status(volume=0.95)
        self.assertTrue(v.property("highlighted"), "a volume change highlights vol")
        self.assertEqual(v.width(), w0, "and shifts nothing")

    # ---- transport buttons and the beam control ----
    def pointer(self, name, click=False):
        """Move the pointer to the centre of an item (and click it)."""
        it = self.item(name)
        c = it.mapToScene(QPointF(it.width() / 2, it.height() / 2))
        qw = shiboken6.wrapInstance(shiboken6.getCppPointer(self.win)[0], QQuickWindow)
        p = QPoint(round(c.x()), round(c.y()))
        QTest.mouseMove(qw, p)
        if click:
            QTest.mouseClick(qw, Qt.MouseButton.LeftButton, Qt.KeyboardModifier.NoModifier, p)
        spin(lambda: False, timeout=0.05)

    def away(self):
        qw = shiboken6.wrapInstance(shiboken6.getCppPointer(self.win)[0], QQuickWindow)
        QTest.mouseMove(qw, QPoint(5, 5))
        spin(lambda: False, timeout=0.05)

    def test_bar_clicks_break_picture_double_clicks(self):
        # Actual Qt presses must cancel the pending SDL picture press, even
        # on the seek line, track slots and the bar's inert background.
        self.ov.bar.attach(self.win)
        self.ov._click_timer.setInterval(1000)
        for name in ("buttonPlay", "seek", "slotAudio", "slotSub", "slotShader", "barPanel"):
            with self.subTest(control=name):
                if self.ov.menuShown:
                    self.ov.closeMenu()
                self.s.sent.clear()
                picture = {"kind": "down", "button": 1, "x": 1, "y": 1}
                self.s.mouseEvent.emit(picture)
                self.assertTrue(self.ov._click_timer.isActive())
                self.pointer(name, click=True)
                self.assertFalse(self.ov._click_timer.isActive(), name)
                if self.ov.menuShown:
                    self.ov.closeMenu()
                self.s.mouseEvent.emit(picture)
                self.assertTrue(self.ov._click_timer.isActive(), "starts a fresh picture gesture")
                self.assertFalse(self.ov.leaving)
                self.assertEqual(self.s.cmds("quit"), [])
                self.ov._click_timer.stop()
                self.away()

    def test_transport_buttons_sit_right_of_the_total(self):
        total = self.item("total")
        right = total.mapToItem(self.bar, total.boundingRect().topRight()).x()
        xs = []
        for name in ("buttonPrev", "buttonPlay", "buttonNext"):
            b = self.item(name)
            r = b.mapToItem(self.bar, b.boundingRect())
            self.assertGreater(r.x(), right, name)
            self.assertLessEqual(r.x() + r.width(), self.bar.width(), name)
            self.assertGreaterEqual(r.width(), 24, name + " is a usable target")
            xs.append(r.x())
        self.assertEqual(xs, sorted(xs), "previous, play/pause, next")
        self.assertEqual([self.item(n).property("name") for n in ("buttonPrev", "buttonPlay", "buttonNext")],
                         ["Back to the start", "Pause", "Next item"], "accessible names")

    def test_play_pause_icon_shows_the_action(self):
        play = self.item("buttonPlay")
        self.assertEqual((play.property("kind"), play.property("name")), ("pause", "Pause"), "playing")
        self.s.set_status(paused=True)
        self.assertEqual((play.property("kind"), play.property("name")), ("play", "Play"), "paused")
        self.s.set_status(paused=False, eof=True)
        self.assertEqual((play.property("kind"), play.property("name")), ("play", "Play from the start"),
                         "at the end")
        # At the end the player isn't paused: play means from the start, not
        # a flip of the hidden pause flag (which a later restart would inherit).
        self.s.sent.clear()
        self.pointer("buttonPlay", click=True)
        self.assertEqual(self.s.sent, [{"cmd": "pause", "paused": False}, {"cmd": "seek", "to": 0.0}])
        self.assertEqual(self.item("barTitle").property("text"), "play from the start · Space")
        self.s.set_status(eof=False)
        self.s.sent.clear()
        self.pointer("buttonPlay", click=True)
        self.assertEqual(self.s.sent, [{"cmd": "pause"}], "otherwise a click is Space")

    def test_previous_and_next_clicks(self):
        self.s.sent.clear()
        self.pointer("buttonPrev", click=True)      # 611 s in: back to the start
        self.assertEqual(self.s.cmds("seek"), [{"cmd": "seek", "to": 0.0}])
        self.assertEqual(self.s.cmds("load"), [])
        self.pointer("buttonPrev", click=True)      # right after: the previous item
        pl = self.h.backend.playlist
        self.assertEqual(pl.current, 0)
        self.assertEqual(self.s.cmds("load")[-1]["path"], pl.paths()[0])
        self.pointer("buttonNext", click=True)
        self.assertEqual(pl.current, 1)
        self.assertEqual(self.s.cmds("load")[-1]["path"], pl.paths()[1])

    def test_hover_plate_and_tip(self):
        prev = self.item("buttonPrev")
        plate = prev.findChild(QQuickItem, "buttonPlate")
        self.assertEqual(QColor(plate.property("color")).alpha(), 0, "no plate at rest")
        self.pointer("buttonPrev")
        self.assertTrue(prev.property("hovered"))
        self.assertGreater(QColor(plate.property("color")).alpha(), 0, "a plate, not only a colour")
        self.assertEqual(self.item("barTitle").property("text"), "back to the start · Shift+N")
        self.assertTrue(self.ov.barShown, "the pointer on the bar holds it")
        self.away()
        self.assertFalse(prev.property("hovered"))
        self.assertEqual(QColor(plate.property("color")).alpha(), 0)
        self.assertNotIn("Shift+N", self.item("barTitle").property("text"))
        # The tip outranks the beam-off alarm while the pointer is on a button.
        self.beam_off(BURST)
        self.assertTrue(self.item("beamOff").property("visible"))
        self.pointer("buttonNext")
        self.assertFalse(self.item("beamOff").property("visible"))
        self.assertEqual(self.item("barTitle").property("text"), "next item · N")  # drawn lowercase
        self.away()
        self.assertTrue(self.item("beamOff").property("visible"), "back to the alarm")

    def test_next_is_disabled_on_the_last_item(self):
        nxt = self.item("buttonNext")
        pl = self.h.backend.playlist
        self.assertTrue(nxt.property("enabled"))
        pl.current = pl.count - 1
        self.s.path = pl.currentPath
        spin(lambda: False, timeout=0.02)
        self.assertFalse(nxt.property("enabled"), "nothing after the last item (as the menu)")
        self.s.sent.clear()
        self.pointer("buttonNext", click=True)
        self.assertFalse(nxt.property("hovered"), "no hover plate when disabled")
        self.assertEqual(self.s.cmds("load"), [], "a click does nothing")
        self.assertNotIn("next item", self.item("barTitle").property("text"), "no tip")
        pl.current = 0
        spin(lambda: False, timeout=0.02)
        self.assertTrue(nxt.property("enabled"))

    def test_only_the_beam_control_is_an_accessible_button(self):
        from PySide6.QtGui import QAccessible
        QAccessible.setActive(True)
        try:
            def buttons():
                out = []

                def walk(i, d=0):
                    if i is None or d > 40:
                        return
                    if i.role() == QAccessible.Role.Button and not i.state().invisible:
                        out.append(i.text(QAccessible.Text.Name))
                    for k in range(i.childCount()):
                        walk(i.child(k), d + 1)
                walk(QAccessible.queryAccessibleInterface(self.win))
                return out
            on = buttons()
            self.assertEqual(sorted(on), sorted(["Back to the start", "Pause", "Next item"]),
                             "beam on: the transport only (timing parts are text)")
            self.beam_off("")
            spin(lambda: False, timeout=0.05)
            self.assertEqual(sorted(buttons()), sorted(on + ["Beam off: turn the beam on"]),
                             "beam off: one beam button")
        finally:
            QAccessible.setActive(False)

    def timing_names(self):
        return [c.objectName() for c in self.item("timingLine").childItems() if c.objectName()]

    def test_beam_control_replaces_miss_only_while_off(self):
        self.s.set_status(misses=3)
        self.assertIn("timing:miss", self.timing_names())
        self.assertNotIn("timing:beam", self.timing_names())
        self.beam_off("")
        names = self.timing_names()
        self.assertNotIn("timing:miss", names)
        self.assertEqual(names[names.index("timing:av") + 1], "timing:beam", "where miss was")
        beam = self.item("timing:beam")
        self.assertEqual(beam.property("text"), "turn beam on", "says what a click does")
        self.assertTrue(beam.findChild(QQuickItem, "chip").property("visible"), "outlined as a control")
        self.s.sent.clear()
        self.pointer("chipArea")
        self.assertEqual(self.item("barTitle").property("text"), "turn the beam on · B")
        self.ov._set_toast("Something happened")      # a `changed` doesn't rebuild the control
        self.s.set_status(audio_offset=0.02)
        self.assertTrue(self.item("timing:beam").property("hovered"), "still under the pointer")
        self.assertEqual(self.item("barTitle").property("text"), "turn the beam on · B")
        self.pointer("chipArea", click=True)
        self.assertEqual(self.s.cmds("beam"), [{"cmd": "beam", "on": True}], "asks; the player decides")
        self.s.set_status(beam=True)
        self.assertIn("timing:miss", self.timing_names(), "on again: miss N is back")
        self.assertEqual(self.item("timing:miss").property("text"), "miss 3")
        self.assertNotIn("turn the beam on", self.item("barTitle").property("text"), "no stale tip")

    def geometry(self):
        names = ("slotAudio", "slotSub", "slotShader", "slotVolume", "seek", "elapsed", "total")
        g = {n: (round(self.item(n).mapToScene(self.item(n).boundingRect().topLeft()).x()),
                 round(self.item(n).width())) for n in names}
        g["height"] = round(self.bar.height())
        g["timing"] = round(self.item("timingLine").width())
        return g

    def test_long_strings_never_overflow_wrap_or_shift(self):
        before = self.geometry()
        self.assertGreater(len(LONG), 150)
        self.s.set_status(path="/v/" + LONG + ".mkv")
        tracks(self.ov, a_title=LONG, s_title=LONG)
        sh = self.ov.shaders
        p = sh.active_path()
        self.assertTrue(p)
        sh._custom_titles[p] = LONG
        sh.changed.emit()
        spin(lambda: False, timeout=0.1)
        self.assertEqual(self.ov.shaderSlot["name"], LONG)
        self.assertEqual(self.geometry(), before, "nothing moved")
        right = self.bar.width()
        for name in ("barTitle", "titleSlot"):
            it = self.item(name)
            x = it.mapToItem(self.bar, it.boundingRect().topLeft()).x()
            self.assertLessEqual(x + it.width(), right + 0.5, name)
        self.assertLessEqual(self.item("titleSlot").width(), right * 0.5 + 0.5)
        # The free text scrolls inside its fixed, clipped box: same font size,
        # one line, never past the box, and the box (slot) never moves.
        self.ov.holdBar(True)
        boxes = [self.item("barTitle")] + [self.item(n).findChild(QQuickItem, "slotName")
                                           for n in ("slotAudio", "slotSub", "slotShader")]
        sizes = {}
        for mq in boxes:
            self.fast(mq)
            self.assertTrue(mq.property("overflowing"), mq.parentItem().objectName())
            self.assertTrue(mq.property("clip"))
            t = mq.findChild(QQuickItem, "marqueeText")
            self.assertFalse(t.property("truncated"), "no elision")
            self.assertEqual(t.property("lineCount"), 1)
            sizes[mq] = (mq.width(), t.property("font").pixelSize())
        self.assertEqual(sizes[boxes[0]][1], 18, "the title keeps its size")
        self.assertTrue(spin(lambda: all(mq.property("offset") < -5 for mq in boxes), timeout=5), "all scroll")
        for mq in boxes:
            t = mq.findChild(QQuickItem, "marqueeText")
            self.assertGreaterEqual(t.x() + t.width() + 0.5, mq.width(), "never scrolls past its end")
            self.assertLessEqual(-t.x(), mq.property("overflow") + 0.5)
            self.assertEqual((mq.width(), t.property("font").pixelSize()), sizes[mq], "box and font unchanged")
        self.assertEqual(self.geometry(), before, "nothing moved while scrolling")
        # Text that fits doesn't move.
        vol = self.item("slotVolume").findChild(QQuickItem, "slotName")
        self.assertFalse(vol.property("overflowing") or vol.property("scrolling"))
        # Hidden (and fading): the scroll stops and the text goes back to the start.
        self.ov.holdBar(False)
        self.ov._hide_bar()
        self.assertTrue(spin(lambda: not any(mq.property("scrolling") for mq in boxes), timeout=2))
        self.assertTrue(all(mq.property("offset") == 0 for mq in boxes), "back at the start")
        self.ov.holdBar(True)
        self.assertTrue(spin(lambda: all(mq.property("scrolling") for mq in boxes), timeout=2),
                        "shown and faded in again: scrolls again")
        # Beam off with a long reason, then a toast: still nothing moves (the
        # bar window's size never changes while it's shown). Only the
        # timing line changes: "miss 0" gives way to the "beam off" control.
        self.beam_off(LONG)
        same = lambda g: {k: v for k, v in g.items() if k != "timing"}  # noqa: E731
        self.assertEqual(same(self.geometry()), same(before), "nothing moved with beam off")
        self.ov._set_toast(LONG)
        self.assertEqual(same(self.geometry()), same(before), "nothing moved with a long event")
        for it in self.win.findChildren(QQuickItem):
            if it.property("lineCount") is not None and it.property("visible"):
                self.assertLessEqual(it.property("lineCount"), 1, it.objectName())


class TunePanelClearsBar(unittest.TestCase):
    def test_tune_margins_clear_the_floating_bar(self):
        qapp()
        s = StubSession()
        h = Harness(s, tmpdir())
        try:
            h.populate()
            root, errs = h.load_overlay()
            self.assertEqual(errs, [])
            h.overlay.attach(root)
            s.connect_()
            bar = root.property("barWindow")
            spin(lambda: bar.height() > 0, timeout=5)
            left, top, right, bottom = h.overlay.tune_margins()
            sh = bar.screen().size().height()
            bar_top = sh - bar.property("bottomMargin") - bar.height()
            self.assertEqual(h.overlay.bar_margins(), (0, 0, 0, 32))
            self.assertLess(sh - bottom, bar_top, "the tune panel ends above the bar")
            self.assertEqual(bottom, top + bar.height() + 32, "by one edge gap")
            panel = root.property("tuneWindow")
            self.assertEqual(panel.property("barHeight"), bar.height() + 32)
            # The surface's size is fixed while shown: events, long names and
            # beam off never resize it.
            size = (bar.width(), bar.height())
            s.set_status(path="/v/" + LONG + ".mkv", message=LONG, misses=12345, audio_offset=-1.5)
            h.overlay._set_toast(LONG)
            spin(lambda: False, timeout=0.1)
            self.assertEqual((bar.width(), bar.height()), size)
            s.end()
            root.deleteLater()
        finally:
            h.close()


if __name__ == "__main__":
    unittest.main()
