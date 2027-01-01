"""The overlay's layer-shell windows: _Surface maps and unmaps one (after
the fade), and SurfacesMixin sets the bar's, tune panel's and menu's
layer-shell margins (QML can't build a QMargins)."""

import sys

from PySide6.QtCore import QMargins, QTimer
from PySide6.QtGui import QGuiApplication


def find_screen(name):
    for s in QGuiApplication.screens():
        if s.name() == name:
            return s
    return None


class _Surface:
    """One layer-shell window: show() maps it, hide() unmaps it after the fade."""

    def __init__(self, owner, output_name, fade_ms, input_filter=None):
        self._owner = owner
        self.window = None
        self.mapped = False
        self._output = output_name
        self._placed = False
        self._input_filter = input_filter
        self._timer = QTimer(owner, singleShot=True, interval=fade_ms)
        self._timer.timeout.connect(self._unmap)

    def attach(self, window):
        self.window = window
        if window is not None and self._input_filter is not None:
            window.installEventFilter(self._input_filter)
        if self.mapped:
            # A connection can request a show before asynchronous QML loading
            # supplies the window. Replay it without changing a pending fade.
            self._show_window()

    def show(self):
        self._timer.stop()
        if self.mapped:
            return
        if getattr(getattr(self._owner, "session", None), "direct", False):
            return    # direct display: the desktop is not on screen, nothing to map
        self.mapped = True
        self._show_window()

    def _show_window(self):
        if self.window is None:
            return
        if not self._placed:
            self._placed = True
            output = self._output() if callable(self._output) else self._output
            scr = find_screen(output)
            if scr is not None:
                self.window.setScreen(scr)
            elif QGuiApplication.platformName() == "wayland":
                print(f"beamplay-ui: no output named {output!r}; overlay on the default screen",
                      file=sys.stderr)
        self.window.show()

    def hide(self, immediate=False):
        if not self.mapped:
            self._timer.stop()
            return
        if immediate:
            self._unmap()
        elif not self._timer.isActive():
            self._timer.start()

    def _unmap(self):
        self._timer.stop()
        self.mapped = False
        if self.window is not None:
            self.window.hide()


class SurfacesMixin:
    """OverlayController's layer-shell placement: the bar's, the tune
    panel's and the menu's margins, and the menu's output size.

    Uses: only state (bar, tune_panel, menu, _menu_geom, _output)."""

    @staticmethod
    def layer_props(window):
        """The LayerShellQt::Window object attached to a QWindow (a child), or None."""
        if window is None:
            return None
        for c in window.children():
            if c.metaObject().className() == "LayerShellQt::Window":
                return c
        return None

    def bar_margins(self):
        """(left, top, right, bottom) for the floating bar: its float margin
        above the bottom edge (BarStyle.floatMargin)."""
        bar = self.bar.window
        return (0, 0, 0, int(bar.property("bottomMargin") or 0) if bar is not None else 0)

    def _place_bar(self):
        c = self.layer_props(self.bar.window)
        if c is not None:
            c.setProperty("margins", QMargins(*self.bar_margins()))

    def tune_margins(self):
        """(left, top, right, bottom) for the tune panel: a gap from the
        output's edges, plus the floating bar (its float margin and height) at
        the bottom so the two never overlap (the bar is centred, half the
        width; the tune panel the right 28%)."""
        w = self.tune_panel.window
        gap = int(w.property("edgeMargin") or 0) if w is not None else 0
        bar = self.bar.window
        bar_h = int(bar.height()) if bar is not None else 0
        return (0, gap, gap, gap + bar_h + self.bar_margins()[3])

    def _place_tune(self):
        """QML can't build a QMargins: the tune panel's layer-shell margins are set here."""
        c = self.layer_props(self.tune_panel.window)
        if c is not None:
            c.setProperty("margins", QMargins(*self.tune_margins()))

    def _place_details(self):
        w = self.details_panel.window
        c = self.layer_props(w)
        if c is not None:
            gap = int(w.property("edgeMargin") or 0)
            c.setProperty("margins", QMargins(0, gap, gap, 0))

    def _screen_size(self):
        """(w, h) of the menu's output (its screen, else the configured output)."""
        w = self.menu.window
        scr = w.screen() if w is not None else None
        if scr is None:
            scr = find_screen(self._output()) or QGuiApplication.primaryScreen()
        if scr is None:
            return (1920, 1080)
        g = scr.geometry()
        return (g.width(), g.height())

    def _apply_margins(self):
        """Layer-shell anchors the menu top-left; its margins place it."""
        c = self.layer_props(self.menu.window)
        if c is not None:
            c.setProperty("margins", QMargins(self._menu_geom["left"], self._menu_geom["top"], 0, 0))
