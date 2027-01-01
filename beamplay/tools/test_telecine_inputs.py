"""Regressions for recursive folder inputs to the documented telecine scanner."""

import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


@unittest.skipUnless(shutil.which("ffmpeg") and shutil.which("ffprobe"), "needs ffmpeg/ffprobe")
class RecursiveVideoInputs(unittest.TestCase):
    def test_folder_finds_video_accepted_as_a_file(self):
        # beamplay/README.md documents FILE_OR_FOLDER inputs and recursive
        # folder scanning. Ogg video is also a playable UI video extension.
        for suffix, codec in (("ogv", "libtheora"), ("3gp", "mpeg4")):
            with self.subTest(suffix=suffix):
                self.check_folder(suffix, codec)

    def check_folder(self, suffix, codec):
        with tempfile.TemporaryDirectory(prefix="telecine-inputs-") as tmp:
            root = Path(tmp)
            video = root / "series" / ("episode." + suffix)
            video.parent.mkdir()
            subprocess.run([
                "ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i",
                "testsrc2=s=64x48:r=24:d=2", "-c:v", codec,
                "-threads", "1", str(video),
            ], capture_output=True, check=True)
            cli = [sys.executable, "-I", str(Path(__file__).with_name("telecine_scan.py")),
                   "--json", "--skip-ends", "0", "--windows", "1", "--seconds", "2"]
            direct = subprocess.run(cli + [str(video)], text=True, capture_output=True, timeout=30)
            self.assertEqual(direct.returncode, 0, direct.stdout + direct.stderr)
            self.assertNotIn("error", json.loads(direct.stdout))
            recursive = subprocess.run(cli + [str(root)], text=True, capture_output=True, timeout=30)
            self.assertEqual(recursive.returncode, 0,
                             "A folder containing a supported video fails: " + recursive.stdout + recursive.stderr)
            rows = [json.loads(line) for line in recursive.stdout.splitlines()]
            self.assertEqual([r["file"] for r in rows], [str(video)])


if __name__ == "__main__":
    unittest.main()
