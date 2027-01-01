"""Odd-sized source screenshots retain their displayed geometry."""

import json
from pathlib import Path
import shutil
import subprocess
import unittest

from helpers import tmpdir  # sets offscreen Qt and throwaway XDG paths
from PySide6.QtGui import QImage, QTransform

from beamplay_ui.screenshot import save_frame


def has_x264():
    """Fedora and openSUSE leave the H.264 encoder out of FFmpeg."""
    return bool(shutil.which("ffmpeg")) and " libx264 " in subprocess.run(
        ["ffmpeg", "-hide_banner", "-encoders"], capture_output=True, text=True).stdout


@unittest.skipUnless(shutil.which("ffprobe") and has_x264(), "needs ffprobe and FFmpeg's libx264 encoder")
class OddRotatedScreenshot(unittest.TestCase):
    def test_odd_rotated_source_can_be_saved(self):
        # ui/README.md promises source screenshots at full resolution,
        # including odd dimensions. This is a supported right-angle rotation,
        # not an unusual display matrix. Everything runs without a window.
        directory = Path(tmpdir())
        for width, height in ((63, 47), (63, 48)):
            original = directory / f"original-{width}x{height}.mp4"
            subprocess.run([
                "ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i",
                f"testsrc=s=64x48:r=4:d=1,format=yuv444p,crop={width}:{height}",
                "-c:v", "libx264", "-qp", "0", "-threads", "1", str(original),
            ], capture_output=True, check=True)
            plain = QImage(str(save_frame(original, 0.3, directory)))
            self.assertEqual((plain.width(), plain.height()), (width, height))
            for rotation in (90, 180, 270):
                with self.subTest(size=(width, height), rotation=rotation):
                    rotated = directory / f"rotated-{width}x{height}-{rotation}.mp4"
                    subprocess.run([
                        "ffmpeg", "-v", "error", "-y", "-display_rotation:v:0", str(rotation),
                        "-i", str(original), "-c", "copy", str(rotated),
                    ], capture_output=True, check=True)
                    stream = json.loads(subprocess.check_output([
                        "ffprobe", "-v", "error", "-show_streams", "-of", "json", str(rotated),
                    ]))["streams"][0]
                    self.assertEqual((stream["width"], stream["height"]), (width, height))
                    self.assertEqual(stream["side_data_list"][0]["rotation"] % 360, rotation)
                    result = QImage(str(save_frame(rotated, 0.3, directory)))
                    expected = plain.transformed(QTransform().rotate(-rotation))
                    self.assertEqual(result.size(), expected.size())
                    # Check the edges too: temporary padding must not remain
                    # in the PNG or crop a real row/column after rotation.
                    for x, y in ((0, 0), (result.width() - 1, 0),
                                 (0, result.height() - 1),
                                 (result.width() - 1, result.height() - 1)):
                        for actual, want in zip(result.pixelColor(x, y).getRgb(),
                                                expected.pixelColor(x, y).getRgb()):
                            self.assertAlmostEqual(actual, want, delta=1)
