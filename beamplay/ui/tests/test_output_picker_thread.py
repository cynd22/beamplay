"""Output discovery resolves SQLite settings before entering the worker thread."""

import os
import unittest
from unittest.mock import patch

from helpers import qapp, spin, tmpdir
from beamplay_ui.backend import Backend
from beamplay_ui.config_client import ConfigController
from beamplay_ui.db import Library
from beamplay_ui.playback_settings import OutputPicker
from beamplay_ui.session import PlayerSession


class SavedBinaryInOutputPicker(unittest.TestCase):
    def test_async_output_probe_works_without_a_command_line_binary_override(self):
        qapp()
        lib = Library(os.path.join(tmpdir(), "library.db"))
        lib.set_setting("beamplay_bin", "/a/saved/beamplay")
        # Normal app startup: args.beamplay is None, so the binary comes from SQLite.
        b = Backend(lib, session_factory=lambda binary: PlayerSession(binary))
        config = ConfigController(lambda: b.binary, lib, sync=True)
        picker = OutputPicker(b, config)  # default async path, including its default probe_fn
        try:
            with patch("beamplay_ui.playback_settings.probe_outputs", return_value=[
                {"name": "DP-1", "hdr": "enabled"}
            ]) as probe:
                picker.refresh()
                self.assertTrue(spin(lambda: not picker.loading))
                self.assertEqual(picker.error, "", "reading the saved binary must not cross SQLite threads")
                probe.assert_called_once_with("/a/saved/beamplay")
                lib.set_setting("beamplay_bin", "/a/different/beamplay")
                picker.refresh()
                self.assertTrue(spin(lambda: not picker.loading))
                self.assertEqual(picker.error, "")
                self.assertEqual(probe.call_args.args, ("/a/different/beamplay",))
        finally:
            config.shutdown()
            b.shutdown()
            lib.close()


if __name__ == "__main__":
    unittest.main()
