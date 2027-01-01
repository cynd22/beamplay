"""Source screenshot filenames respect the destination byte limit."""

import os
from pathlib import Path
import shutil
import subprocess
import unittest

from helpers import tmpdir
from beamplay_ui import screenshot


@unittest.skipUnless(shutil.which("ffmpeg") and shutil.which("ffprobe"), "needs ffmpeg/ffprobe")
class ScreenshotFilenameLimit(unittest.TestCase):
    def _clip(self, name):
        directory = Path(tmpdir())
        source = directory / name
        self.assertLessEqual(len(os.fsencode(source.name)), os.pathconf(directory, "PC_NAME_MAX"))
        subprocess.run([
            "ffmpeg", "-v", "error", "-nostdin", "-f", "lavfi", "-i",
            "color=c=gray:s=16x12:r=1:d=1", "-c:v", "ffv1", "-threads", "1",
            "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709",
            str(source)], check=True, capture_output=True)
        self.assertTrue(source.is_file(), "the video name is legal and ffmpeg can write it")
        return directory, source

    def test_valid_multibyte_video_name_can_be_captured(self):
        # 80 Japanese characters fit within Linux's 255-byte filename limit.
        # Adding the screenshot timestamp makes the destination too long.
        directory, source = self._clip(("あ" * 80) + ".mkv")
        try:
            saved = screenshot.save_frame(source, 0, directory / "pictures")
        except OSError as error:
            self.fail(f"Ctrl+S cannot save a valid {len(os.fsencode(source.name))}-byte video name: "
                      f"errno={error.errno} {error.strerror}")
        self.assertLessEqual(len(os.fsencode(saved.name)), os.pathconf(saved.parent, "PC_NAME_MAX"))
        self.assertTrue(saved.name.endswith(" 00-00-00.000.png"))
        self.assertTrue(saved.is_file())
        self.assertTrue(saved.read_bytes().startswith(b"\x89PNG\r\n\x1a\n"))

    def test_duplicate_capture_also_reserves_room_for_its_suffix(self):
        directory, source = self._clip(("あ" * 79) + "a.mkv")
        first = screenshot.save_frame(source, 0, directory / "pictures")
        self.assertTrue(first.is_file())
        try:
            second = screenshot.save_frame(source, 0, directory / "pictures")
        except OSError as error:
            self.fail("first capture succeeded, but its duplicate cannot be saved: "
                      f"errno={error.errno} {error.strerror}")
        self.assertNotEqual(first, second)
        self.assertEqual(first.read_bytes(), second.read_bytes())
        self.assertTrue(second.name.endswith(" 00-00-00.000 (2).png"))
        self.assertLessEqual(len(os.fsencode(second.name)), os.pathconf(second.parent, "PC_NAME_MAX"))
        self.assertNotIn("\ufffd", second.name)
        self.assertEqual(list(second.parent.glob(".frame-*")), [])


if __name__ == "__main__":
    unittest.main()
