"""The bar screenshot tool must produce identical files in separate processes."""

import os
from pathlib import Path
import subprocess
import sys
import unittest

from helpers import tmpdir

from PySide6.QtGui import QImage


class BarRenders(unittest.TestCase):
    def test_two_runs_produce_identical_panel_sized_pngs(self):
        script = Path(__file__).with_name("render_bar.py")
        outputs = [Path(tmpdir()), Path(tmpdir())]
        names = {"1-everything.png", "2-beam-off.png", "3-paused.png",
                 "4a-bright.png", "4b-dark.png", "5a-hover-prev.png", "5b-hover-beam.png"}
        for output in outputs:
            result = subprocess.run([sys.executable, "-I", str(script), str(output)],
                                    cwd=script.parent.parent, env=dict(os.environ),
                                    capture_output=True, text=True, timeout=90)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertEqual(result.stderr, "")
            self.assertEqual({p.name for p in output.glob("*.png")}, names)
        for name in sorted(names):
            with self.subTest(image=name):
                a, b = (out / name for out in outputs)
                image = QImage(str(a))
                self.assertEqual((image.width(), image.height()), (3840, 2160))
                self.assertEqual(a.read_bytes(), b.read_bytes(), "PNG changed between processes")
