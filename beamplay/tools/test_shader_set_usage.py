#!/usr/bin/env python3
"""Command-line guidance and explicit-file behavior for shader_set.py."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

TOOL = Path(__file__).with_name("shader_set.py")


class ShaderSetTests(unittest.TestCase):
    def run_tool(self, config, *args):
        return subprocess.run(
            [sys.executable, "-I", str(TOOL), *args],
            env={**os.environ, "XDG_CONFIG_HOME": str(config)},
            capture_output=True, text=True, check=False,
        )

    def test_bare_run_explains_default_search_and_custom_files(self):
        with tempfile.TemporaryDirectory() as tmp:
            result = self.run_tool(tmp)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("usage:", result.stdout)
            self.assertIn(str(Path(tmp) / "beamplay/shaders/test480-*.toml"), result.stdout)
            self.assertIn("0 files found", result.stdout)
            self.assertIn("--files '/path/to/shaders/*.toml'", result.stdout)

    def test_missing_default_files_explains_how_to_choose_files(self):
        with tempfile.TemporaryDirectory() as tmp:
            result = self.run_tool(tmp, "black_lift")
            self.assertEqual(result.returncode, 1)
            self.assertIn("no files match", result.stderr)
            self.assertIn(str(Path(tmp) / "beamplay/shaders/test480-*.toml"), result.stderr)
            self.assertIn("--files", result.stderr)

    def test_explicit_files_still_show_values_and_preview_edits(self):
        with tempfile.TemporaryDirectory() as tmp:
            shader = Path(tmp) / "custom.toml"
            original = "black_lift = 0.2 # keep this\n"
            shader.write_text(original)
            shown = self.run_tool(tmp, "black_lift", "--files", str(shader))
            self.assertEqual(shown.returncode, 0, shown.stderr)
            self.assertIn("black_lift = 0.2", shown.stdout)
            preview = self.run_tool(tmp, "black_lift", "0.3", "--files", str(shader), "--dry-run")
            self.assertEqual(preview.returncode, 0, preview.stderr)
            self.assertIn("would set black_lift: 0.2 -> 0.3", preview.stdout)
            self.assertEqual(shader.read_text(), original)


if __name__ == "__main__":
    unittest.main()
