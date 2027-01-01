"""The dependency preflight must accept the same quoted CC command as cgo."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


class QuotedCompiler(unittest.TestCase):
    def test_quoted_compiler_path_works_for_go_and_preflight(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            compiler = root / "compiler tools" / "cc"
            compiler.parent.mkdir()
            compiler.symlink_to(shutil.which("cc"))
            env = dict(os.environ, CC="'" + str(compiler) + "'", CGO_ENABLED="1",
                       GO111MODULE="off", GOPROXY="off", GOSUMDB="off")
            source = root / "main.go"
            source.write_text('package main\n/* int answer(void) { return 42; } */\nimport "C"\n'
                              'func main() { if C.answer() != 42 { panic("wrong answer") } }\n')
            build = subprocess.run(["go", "build", "-p", "2", "-o", str(root / "program"), str(source)],
                                   env=env, text=True, capture_output=True, timeout=60)
            self.assertEqual(build.returncode, 0, build.stdout + build.stderr)
            subprocess.run([str(root / "program")], check=True, timeout=5)
            preflight = subprocess.run(["sh", str(Path(__file__).with_name("check-deps.sh"))],
                                       env=env, text=True, capture_output=True, timeout=20)
            self.assertEqual(preflight.returncode, 0, preflight.stdout + preflight.stderr)


if __name__ == "__main__":
    unittest.main()
