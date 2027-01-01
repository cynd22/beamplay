"""Render the floating fullscreen bar offscreen at 4K, to judge it
without a display:

    cd beamplay/ui && python3 -I tests/render_bar.py OUTDIR

DP-1 is 3840x2160 at scale 1.45 (2649x1490 logical); the renders use the same
scale and are cropped to the panel's 3840x2160 pixels. Writes
1-everything.png (long labels at their start, miss > 0, 480p, tune on,
AV offset, audio and subtitle slots highlighted), 2-beam-off.png (a long
reason), 3-paused.png (paused: the bar only, no pause panel),
4a-bright.png and 4b-dark.png (over a bright and a dark frame), 5a-hover-prev.png
(the pointer on previous: its plate and its tip in the title slot) and
5b-hover-beam.png (the beam off by the user, the pointer on the "turn beam on"
control). Offscreen only.

Snapshots pin marquees to their start and set highlights explicitly; no
wall-clock wait chooses an animation phase. Qt's rounded 3841x2161 backing
store has an unstable last column/row at this fractional scale; cropping to
the panel size excludes that edge.
"""

import os
import sys

os.environ["QT_SCALE_FACTOR"] = "1.45"
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from helpers import spin, tmpdir  # noqa: E402  (forces QT_QPA_PLATFORM=offscreen)

import shiboken6  # noqa: E402
from PySide6.QtCore import QEvent, QObject, QPointF, Qt  # noqa: E402
from PySide6.QtGui import (QColor, QGuiApplication, QImage, QLinearGradient, QMouseEvent,  # noqa: E402
                           QPainter, QRadialGradient)
from PySide6.QtQuick import QQuickWindow  # noqa: E402

from overlay_harness import Harness  # noqa: E402
from render_overlay import grab as grab_window  # noqa: E402
from test_overlay import StubSession  # noqa: E402

W, H = 2649, 1490
PANEL_W, PANEL_H = 3840, 2160
LONG = ("an extremely long name that keeps going well past anything a real file would carry, "
        "so that the elision is exercised properly in every single slot of the bar ok")


def frame(path, bright):
    """A stand-in film frame: bright (sky, haze) or dark (night interior)."""
    img = QImage(W, H, QImage.Format.Format_RGB32)
    p = QPainter(img)
    g = QLinearGradient(0, 0, 0, H)
    if bright:
        g.setColorAt(0.0, QColor("#9fc4e8"))
        g.setColorAt(0.6, QColor("#e9e2d0"))
        g.setColorAt(1.0, QColor("#c8b48a"))
    else:
        g.setColorAt(0.0, QColor("#06070a"))
        g.setColorAt(0.7, QColor("#0d0b0a"))
        g.setColorAt(1.0, QColor("#030303"))
    p.fillRect(0, 0, W, H, g)
    r = QRadialGradient(QPointF(W * 0.45, H * 0.85), H * 0.35)
    r.setColorAt(0.0, QColor("#fff6dc" if bright else "#2a1d12"))
    r.setColorAt(1.0, QColor(0, 0, 0, 0))
    p.fillRect(0, 0, W, H, r)
    p.end()
    img.save(path)
    return path


def tracks(ov, long_names):
    a = [{"index": 0, "lang": "jpn", "title": ("Japanese QAAC q0.91 " + LONG) if long_names else "Japanese QAAC q0.91",
          "codec": "aac"},
         {"index": 1, "lang": "eng", "title": "English 5.1", "codec": "eac3"},
         {"index": 2, "lang": "jpn", "title": "Commentary", "codec": "aac"}]
    s = [{"index": i, "lang": "eng", "title": f"Track {i + 1}", "codec": "ass", "bitmap": False}
         for i in range(14)]
    s[5]["title"] = ("English secondary (Signs & Songs) " + LONG) if long_names else "English secondary (Signs & Songs)"
    ov._tracks = {"audio_tracks": a, "subtitle_tracks": s, "frame_rate": "24000/1001", "height": 1080}
    ov._audio_idx, ov._sub_idx = 0, 5
    ov.tracksChanged.emit()


def grab(win, path, highlighted=()):
    """Capture a defined visual state, independent of load/capture duration."""
    bar = win.property("bar")
    for item in bar.findChildren(QObject):
        if item.property("overflowing") is not None:     # BarMarquee
            item.setProperty("active", False)           # stops and resets its ticker
        if item.property("highlighted") is not None:     # BarSlot
            item.setProperty("armed", False)
            for timer in item.findChildren(QObject):
                if timer.metaObject().className() == "QQmlTimer":
                    timer.setProperty("running", False)
            item.setProperty("highlighted", item.objectName() in highlighted)
    grab_window(win, path)
    # Exclude the rounded backing store’s unstable edge, outside the panel.
    image = QImage(path)
    image = image.copy(0, 0, PANEL_W, PANEL_H)
    if not image.save(path):
        raise RuntimeError(f"could not save {path}")
    return path


def find(win, name):
    """An item of the bar by objectName through the visual tree (Repeater
    delegates too)."""
    todo = [win.property("bar")]
    while todo:
        cur = todo.pop()
        if cur.objectName() == name:
            return cur
        todo.extend(cur.childItems())
    raise LookupError(name)


def hover(win, name):
    """Move the (offscreen) pointer onto the centre of the named item, once
    the window has laid out."""
    spin(lambda: False, timeout=0.3)
    it = find(win, name)
    c = it.mapToScene(QPointF(it.width() / 2, it.height() / 2))
    qw = shiboken6.wrapInstance(shiboken6.getCppPointer(win)[0], QQuickWindow)
    pos = QPointF(round(c.x()), round(c.y()))
    QGuiApplication.sendEvent(qw, QMouseEvent(QEvent.Type.MouseMove, pos, qw.mapToGlobal(pos),
                                              Qt.MouseButton.NoButton, Qt.MouseButton.NoButton,
                                              Qt.KeyboardModifier.NoModifier))
    spin(lambda: False, timeout=0.1)


def main(argv):
    out = os.path.abspath(argv[0] if argv else ".")
    os.makedirs(out, exist_ok=True)
    s = StubSession()
    hs = Harness(s, tmpdir(), shaders=True, fade_ms=0)
    try:
        hs.populate()
        s.path = hs.backend.playlist.currentPath
        hs.overlay.shaders.start_look(s.path)
        s.connect_({"presets": ["sd480", "crt-96"], "preset": 1,
                    "chapters": [{"start": 90, "title": "Opening"}, {"start": 700, "title": "Part B"},
                                 {"start": 1350, "title": "Ending"}]})
        s.running = True
        s.duration = 1447.0
        # The active shader draws 480 tube lines of the 1080-line source: "480p".
        look = os.path.join(tmpdir(), "halo-ring.toml")
        with open(look, "w") as f:
            f.write("tube_lines = 480\n")
        s.set_status(position=611.0, fph="5/2", crt_hz=95.9992, panel_hz=239.998, misses=0,
                     volume=1.0, beam_ready=True, beam=True, look=look,
                     message="software 24000/1001 FPH 5/2 CRT 96")
        s.set_status(message="")
        tracks(hs.overlay, long_names=True)
        ov = hs.overlay
        shaders = ov.shaders
        # A long shader title: the active one's name, as a custom title.
        p = shaders.active_path()
        if p:
            shaders._custom_titles[p] = "halo strobed ring " + LONG
        shaders.changed.emit()

        # 1: everything at once.
        ov.run("tune_mode")                         # tune on (its panel isn't drawn here)
        s.set_status(misses=9, audio_offset=0.04)
        s.path = "/v/" + ("A very long episode title " + LONG) + ".mkv"
        win, errs = hs.load_preview(W, H)
        if errs:
            raise SystemExit("\n".join(e.toString() if hasattr(e, "toString") else str(e) for e in errs))
        win.show()
        ov.holdBar(True)
        print(grab(win, os.path.join(out, "1-everything.png"),
                   highlighted=("slotAudio", "slotSub")))
        if ov.tuneMode:
            ov.run("tune_mode")
        # 2: beam off with a long reason.
        s.set_status(misses=0, audio_offset=0.0)
        s.set_status(beam=False, beam_reason="missed present burst: beam disabled until timing requalifies, "
                     + LONG)
        print(grab(win, os.path.join(out, "2-beam-off.png")))
        win.hide()
        s.set_status(beam=True, beam_reason="")
        # 3: paused: the bar only (no pause panel).
        s.set_status(paused=True)
        win3, _ = hs.load_preview(W, H, tune=True)   # the tune panel would show if it were open
        win3.show()
        print(grab(win3, os.path.join(out, "3-paused.png")))
        win3.hide()
        s.set_status(paused=False)
        # 4: plain bar over a bright and a dark frame.
        tracks(hs.overlay, long_names=False)
        s.path = "/v/Harbour Lights - 01 - Lantern Shores.mkv"
        with open(look, "w") as f:          # this shader doesn't downsample: no suffix
            f.write("tube_lines = 0\n")
        s.set_status(misses=0)
        if p:
            shaders._custom_titles[p] = "halo strobed ring"
        shaders.changed.emit()
        for name, bright in (("4a-bright.png", True), ("4b-dark.png", False)):
            pic = frame(os.path.join(tmpdir(), name), bright)
            w4, _ = hs.load_preview(W, H, picture=pic)
            w4.show()
            ov.holdBar(True)
            print(grab(w4, os.path.join(out, name)))
            w4.hide()
        # 5: the transport and beam controls under the pointer.
        w5, _ = hs.load_preview(W, H)
        w5.show()
        ov.holdBar(True)
        hover(w5, "buttonPrev")
        print(grab(w5, os.path.join(out, "5a-hover-prev.png")))
        s.client.beam()                      # the user's B: off, and no alarm
        s.set_status(beam=False, beam_reason="")
        hover(w5, "chipArea")
        print(grab(w5, os.path.join(out, "5b-hover-beam.png")))
        w5.hide()
        bad = hs.ours()
        if bad:
            print("\n".join(bad), file=sys.stderr)
    finally:
        hs.close()


if __name__ == "__main__":
    main(sys.argv[1:])
