"""Layer-shell surface placement without a real window or Wayland display."""

import contextlib
import io
import unittest
from unittest.mock import Mock, call, patch

from helpers import qapp, spin

from PySide6.QtCore import QObject

from beamplay_ui.overlay_surfaces import _Surface


class Surface(unittest.TestCase):
    def test_show_before_attach_places_and_shows_the_window(self):
        qapp()
        owner = QObject()
        surface = _Surface(owner, "DP-1", 20)
        screen, window = object(), Mock()
        surface.show()
        self.assertTrue(surface.mapped)
        with patch("beamplay_ui.overlay_surfaces.find_screen", return_value=screen):
            surface.attach(window)
        self.assertEqual(window.method_calls, [call.setScreen(screen),
                                               call.show()])
        surface.show()
        window.show.assert_called_once_with()
        surface.hide(immediate=True)

    def test_hide_before_attach_cancels_the_pending_show(self):
        qapp()
        owner = QObject()
        surface = _Surface(owner, "DP-1", 20)
        surface.show()
        surface.hide(immediate=True)
        window = Mock()
        surface.attach(window)
        window.show.assert_not_called()
        self.assertFalse(surface.mapped)

    def test_attach_keeps_a_pending_fade_deadline(self):
        qapp()
        owner = QObject()
        surface = _Surface(owner, "DP-1", 100)
        surface.show()
        surface.hide()
        window = Mock()
        surface.attach(window)
        self.assertTrue(surface._timer.isActive())
        self.assertTrue(spin(lambda: not surface.mapped, timeout=1))
        window.hide.assert_called_once_with()

    def test_missing_output_warns_and_shows_for_string_and_callable(self):
        qapp()
        for output in ("missing-output", lambda: "missing-output"):
            with self.subTest(output=output):
                owner = QObject()
                surface = _Surface(owner, output, 20)
                window = Mock()
                surface.attach(window)
                stderr = io.StringIO()
                with patch("beamplay_ui.overlay_surfaces.find_screen", return_value=None) as find, \
                        patch("beamplay_ui.overlay_surfaces.QGuiApplication") as app, \
                        contextlib.redirect_stderr(stderr):
                    app.platformName.return_value = "wayland"
                    surface.show()
                    surface.show()           # placement and warning happen once
                find.assert_called_once_with("missing-output")
                self.assertEqual(stderr.getvalue(),
                                 "beamplay-ui: no output named 'missing-output'; "
                                 "overlay on the default screen\n")
                window.show.assert_called_once_with()
                window.setScreen.assert_not_called()
                self.assertTrue(surface.mapped)
                surface.hide(immediate=True)
                window.hide.assert_called_once_with()

    def test_matching_output_places_the_window(self):
        qapp()
        owner = QObject()
        screen = object()
        output = Mock(return_value="DP-1")
        surface = _Surface(owner, output, 20)
        window = Mock()
        surface.attach(window)
        with patch("beamplay_ui.overlay_surfaces.find_screen", return_value=screen):
            surface.show()
        output.assert_called_once_with()
        window.setScreen.assert_called_once_with(screen)
        window.show.assert_called_once_with()
