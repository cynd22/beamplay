"""Malformed temporary shader lists do not prevent controller startup."""

import contextlib
import io
import os
import unittest
from unittest.mock import patch

from helpers import qapp, tmpdir, touch
from beamplay_ui import shaders as SH
from beamplay_ui.config_client import ConfigController
from test_shaders import make_presets


class InvalidSuggestedOverride(unittest.TestCase):
    def test_wrong_suggested_type_is_handled_at_controller_startup(self):
        qapp()
        d = tmpdir()
        root = make_presets(d)
        override = touch(os.path.join(d, "user", "suggested.toml"), b"suggested = 1\n")
        from pathlib import Path
        with patch.object(SH, "suggested_override", return_value=Path(override)):
            # load_suggested promises "a broken file gives []". ConfigController
            # calls it during Extras construction, before any window is made.
            for value in ("1", "false", '\"not a list\"', '{path = "foo.toml"}'):
                with self.subTest(value=value):
                    touch(override, f"suggested = {value}\n".encode())
                    diagnostic = io.StringIO()
                    with contextlib.redirect_stderr(diagnostic):
                        config = ConfigController(lambda: "/nonexistent", presets_root=root, sync=True)
                    try:
                        self.assertEqual(config._suggested, [])
                        self.assertIn("suggested must be a list", diagnostic.getvalue())
                    finally:
                        config.shutdown()


if __name__ == "__main__":
    unittest.main()
