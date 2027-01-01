"""A shader edit must change the effective (last duplicate) value."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


spec = importlib.util.spec_from_file_location("shader_set", Path(__file__).with_name("shader_set.py"))
shader = importlib.util.module_from_spec(spec)
spec.loader.exec_module(shader)


class DuplicateKeys(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.temp.cleanup)
        cls.root = Path(cls.temp.name)
        cls.binary = cls.root / "beamplay"
        build = subprocess.run(["go", "build", "-p", "2", "-o", str(cls.binary), "./cmd/beamplay"],
                               cwd=Path(__file__).resolve().parents[1],
                               env=dict(os.environ, GOPROXY="off", GOSUMDB="off"),
                               capture_output=True, text=True, timeout=60)
        if build.returncode:
            raise RuntimeError(build.stdout + build.stderr)

    def effective(self, text):
        path = self.root / "shader.toml"
        path.write_text(text)
        result = subprocess.run([str(self.binary), "config", "get", "--json", "--config", str(path)],
                                capture_output=True, text=True, check=True, timeout=10)
        return json.loads(result.stdout)["values"]["black_lift"]

    def test_setting_duplicate_changes_effective_value(self):
        text = "# my shader\nblack_lift = 0.1\nblack_lift = 0.2 # effective value\n"
        edited = shader.set_key(text, "black_lift", "0.3")
        self.assertEqual(self.effective(edited), "0.3", edited)

    def test_show_reports_effective_value(self):
        text = "black_lift = 0.1\nblack_lift = 0.2\n"
        self.assertEqual(shader.current(text, "black_lift"), self.effective(text))


if __name__ == "__main__":
    unittest.main()
