"""Render the overlay offscreen to PNGs over a dark stand-in picture, to judge
the styling without a display:

    cd beamplay/ui && python3 -I tests/render_overlay.py OUTDIR [WIDTH HEIGHT]

Writes playing.png (bar only), paused.png (paused: the bar only; there is no
pause panel), misses.png (the bar with a miss count), details.png (the details page), tune.png (the tune panel), tune_save.png (its Save as shader name field), menu.png (the
right-click menu with Audio timing open, AV +40 ms in the bar), shaders.png
(the menu with Shaders open, one marked "(restart)", two custom shaders, one
in a night/ subfolder), shaders_look.png (Shaders > look/ open, with the
presets' descriptions), shaders_more.png (More suggested) and
shaders_custom.png (the night/ folder). Offscreen only.
"""

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from helpers import spin, tmpdir  # noqa: E402  (forces QT_QPA_PLATFORM=offscreen)

from PySide6.QtQuick import QQuickWindow  # noqa: E402
import shiboken6  # noqa: E402

from overlay_harness import Harness  # noqa: E402
from test_overlay import StubSession  # noqa: E402


def grab(win, path):
    qw = shiboken6.wrapInstance(shiboken6.getCppPointer(win)[0], QQuickWindow)
    spin(lambda: False, timeout=0.3)
    img = qw.grabWindow()
    img.save(path)
    return path


def main(argv):
    out = os.path.abspath(argv[0] if argv else ".")
    w, h = (int(argv[1]), int(argv[2])) if len(argv) >= 3 else (1920, 1080)
    os.makedirs(out, exist_ok=True)
    s = StubSession()
    hs = Harness(s, tmpdir(), shaders=True)
    try:
        hs.populate()
        s.path = hs.backend.playlist.currentPath
        hs.overlay.shaders.start_look(s.path)        # as a real start does: --look
        s.connect_({"presets": ["sd480", "crt-96"], "preset": 1,
                    "chapters": [{"start": 90, "title": "OP"}, {"start": 700, "title": "B"},
                                 {"start": 1350, "title": "ED"}]})
        s.duration = 1447.0
        s.set_status(position=611.0, fph="5/2", crt_hz=96.0, misses=0, volume=0.85)
        s.message = ""

        win, errs = hs.load_preview(w, h)
        if errs:
            raise SystemExit("\n".join(errs))
        win.show()
        hs.overlay.holdBar(True)
        print(grab(win, os.path.join(out, "playing.png")))
        win.hide()

        s.set_status(paused=True)
        win2, _ = hs.load_preview(w, h)
        win2.show()
        print(grab(win2, os.path.join(out, "paused.png")))
        win2.hide()

        s.set_status(paused=False, misses=4)
        win3, _ = hs.load_preview(w, h)
        win3.show()
        print(grab(win3, os.path.join(out, "misses.png")))
        win3.hide()

        # Details page (/), with the rows the player would send.
        rows = [("Timing", "Shown through", "Window, through the desktop · DP-3"), ("Timing", "Beam", "On"),
                ("Timing", "Beam sweeps", "96 per second · 4 for each picture · 5/2 refreshes each"),
                ("Timing", "Panel refresh", "239.997 Hz measured · one every 4.17 ms"),
                ("Timing", "Missed refreshes", "4 · 3 with the beam on · last 14 s ago · most in a row 2"),
                ("Timing", "Missed, last minute", "3"),
                ("Timing", "Even motion", "6,020 of 6,021 pictures got their planned sweeps · 2 cut by a miss or pause"),
                ("Timing", "Pictures queued ahead", "3"), ("Timing", "Refresh times from", "wp-presentation"),
                ("Film", "File", "/media/videos/Series/Season 1/Episode 03 - A Rather Long Episode Title.mkv"),
                ("Film", "Pictures", "23.976 per second · played at 1.001×"),
                ("Film", "Size", "1920 × 1080 · drawn with 480 tube lines"),
                ("Film", "Format", "h264 · 8 bits · SDR, bt709"), ("Film", "Audio track", "Japanese · Stereo 1/2")]
        s.answers["details"] = {"details": [dict(zip(("section", "name", "value"), r)) for r in rows]}
        hs.overlay.run("details")
        win3b, errs3b = hs.load_preview(w, h)
        if errs3b:
            raise SystemExit("\n".join(errs3b))
        win3b.show()
        print(grab(win3b, os.path.join(out, "details.png")))
        win3b.hide()
        hs.overlay.run("details")

        # Tune panel: config start values, one confirmed by the player's message.
        cfg = {"beam_sigma": "0.24", "beam_bloom": "0.1", "beam_h_sigma": "0.5", "mask_size": "2",
               "mask_strength": "0.7", "black_lift": "0.5"}
        hs.overlay._config_text = lambda k: cfg.get(k, "")
        hs.overlay.run("tune_mode")
        hs.overlay.run("tune_beam_width_up")
        hs.overlay.run("tune_phosphor_decay_up")
        s.set_status(message="BEAM WIDTH 0.26", white_nits=110.0)
        s.message = "BEAM WIDTH 0.26"
        win4, _ = hs.load_preview(w, h, tune=True)
        win4.show()
        print(grab(win4, os.path.join(out, "tune.png")))
        win4.hide()
        # Save as shader…: the name field, typed with forwarded keys.
        s.set_status(tuned=True, message="")
        s.message = ""
        hs.overlay.tuneSaveAs()
        win4b, _ = hs.load_preview(w, h, tune=True)
        win4b.show()
        print(grab(win4b, os.path.join(out, "tune_save.png")))
        win4b.hide()
        hs.overlay.nameCancel()
        # Right-click menu: tune mode off, an offset set, Audio timing open.
        hs.overlay.run("tune_mode")
        s.set_status(paused=False, misses=0, message="", audio_offset=0.04)
        s.message = ""
        hs.overlay._screen_size = lambda: (w, h)
        hs.overlay.openMenu(w * 0.52, h * 0.30)
        hs.overlay.openSubmenu("timing")
        hs.overlay.holdBar(True)
        win5, errs5 = hs.load_preview(w, h, menu=True)
        if errs5:
            raise SystemExit("\n".join(errs5))
        win5.show()
        spin(lambda: False, timeout=0.3)
        print(grab(win5, os.path.join(out, "menu.png")))
        win5.hide()
        # Shaders open: the 3rd suggestion refused live ("needs restart"); two
        # custom shaders, one at the top and one in a night/ subfolder.
        sh = hs.overlay.shaders
        for rel, text in (("mine.toml", "# name: My soft look\n"),
                          ("night/dim.toml", "# name: Dim\n# why: For the dark: 100 nits, more lift.\n")):
            os.makedirs(os.path.dirname(os.path.join(sh.custom_root, rel)), exist_ok=True)
            with open(os.path.join(sh.custom_root, rel), "w") as f:
                f.write(text + "white_nits = 100\n")
        sh.refresh_custom()
        s.replies["look"] = (False, "needs restart: tube_lines, scanline_fit")
        sh.choose(sh.suggested[2]["path"])
        s.replies.pop("look")
        hs.overlay.closeMenu()
        hs.overlay.openMenu(w * 0.40, h * 0.12)
        hs.overlay.openSubmenu("shaders")
        win6, errs6 = hs.load_preview(w, h, menu=True)
        if errs6:
            raise SystemExit("\n".join(errs6))
        win6.show()
        spin(lambda: False, timeout=0.3)
        print(grab(win6, os.path.join(out, "shaders.png")))
        hs.overlay._enter_shader_group("shaders:look")
        spin(lambda: False, timeout=0.3)
        print(grab(win6, os.path.join(out, "shaders_look.png")))
        hs.overlay._shader_group_back()
        hs.overlay._enter_shader_group("shaders:more")
        spin(lambda: False, timeout=0.3)
        print(grab(win6, os.path.join(out, "shaders_more.png")))
        hs.overlay._shader_group_back()
        hs.overlay._enter_shader_group("shaders:custom/night")
        spin(lambda: False, timeout=0.3)
        print(grab(win6, os.path.join(out, "shaders_custom.png")))
        win6.hide()
        bad = hs.ours()
        if bad:
            print("\n".join(bad), file=sys.stderr)
    finally:
        hs.close()


if __name__ == "__main__":
    main(sys.argv[1:])
