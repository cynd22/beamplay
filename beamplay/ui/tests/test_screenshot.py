"""Real ffmpeg fixtures, colour/geometry/seek checks, and worker delivery."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import threading
import unittest
from unittest.mock import patch

from helpers import qapp, spin, tmpdir
from PySide6.QtCore import QThread
from PySide6.QtGui import QImage

from beamplay_ui import screenshot as S


@unittest.skipUnless(shutil.which("ffmpeg") and shutil.which("ffprobe"), "needs ffmpeg/ffprobe")
class Frames(unittest.TestCase):
    def setUp(self):
        qapp()
        self.directory = Path(tmpdir())

    def clip(self, matrix="bt709", transfer="bt709", sar=2, black_frames=2):
        path = self.directory / f"source {matrix} {transfer}.mkv"
        # Black for half a second, then a flat grey patch (limited Y=126).
        # The right half is a coloured patch in the 709 fixture.
        size = 16 * 12
        y = bytes([126]) * size
        u = v = bytes([128]) * size
        if matrix == "bt709" and transfer == "bt709":
            def plane(a, b):
                return (bytes([a]) * 8 + bytes([b]) * 8) * 12
            # BT.709 coefficients for nonlinear RGB (0.25, 0.5, 0.75).
            y, u, v = plane(126, 118), plane(128, 162), plane(128, 97)
        black = bytes([16]) * size + bytes([128]) * (size * 2)
        primary = "bt2020" if transfer in ("smpte2084", "arib-std-b67") else matrix
        params = (f"setsar={sar},setparams=colorspace={matrix}:color_primaries={primary}"
                  f":color_trc={transfer}:range=limited")
        result = subprocess.run([
            "ffmpeg", "-v", "error", "-nostdin", "-y", "-f", "rawvideo",
            "-pixel_format", "yuv444p", "-video_size", "16x12", "-framerate", "4",
            "-i", "pipe:0", "-vf", params, "-c:v", "ffv1",
            "-colorspace", matrix, "-color_primaries", primary,
            "-color_trc", transfer, "-color_range", "tv", str(path)],
            input=black * black_frames + (y + u + v) * 2, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        tags = json.loads(S._run(["ffprobe", "-v", "error", "-show_streams", "-of", "json", str(path)]))["streams"][0]
        self.assertEqual(tags["color_transfer"], transfer)
        self.assertEqual(tags["color_space"], matrix)
        return path

    def grey_clip(self, name, values, width=16, height=12, sar="1", pts=None, codec="ffv1"):
        path = self.directory / (name + ".mkv")
        size = width * height
        raw = b"".join(bytes([v]) * size + bytes([128]) * size * 2 for v in values)
        vf = f"setsar={sar},setparams=colorspace=bt709:color_primaries=bt709:color_trc=bt709:range=limited"
        if pts:
            vf += ",setpts='" + pts + "'"
        subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "rawvideo",
                        "-pixel_format", "yuv444p", "-video_size", f"{width}x{height}",
                        "-framerate", "1000" if pts else "4", "-i", "pipe:0",
                        "-vf", vf, "-fps_mode", "passthrough", "-c:v", codec, "-bf", "2", str(path)],
                       input=raw, capture_output=True, check=True)
        return path

    def test_frame_containing_clock_time_and_held_final_picture(self):
        for offset in (0, 12):
            clip = self.grey_clip(f"four-frames-{offset}", [16] * (offset * 4) + [32, 80, 160, 220])
            for when, expected in ((0, 34), (.1, 34), (.249, 34), (.25, 90), (.3, 90),
                                   (.5, 176), (.749, 176), (.75, 240), (.8, 240), (.99, 240), (1, 240), (2, 240),
                                   (5, 240), (12, 240), (3600, 240)):
                with self.subTest(offset=offset, when=when):
                    out = S.save_frame(clip, offset + when, self.directory)
                    self.assertEqual(QImage(str(out)).pixelColor(8, 6).getRgb()[:3], (expected,) * 3)

    def test_last_frame_probe_treats_duration_as_hint(self):
        clip = self.grey_clip("bad-duration", [32, 80, 160, 220])
        real_run = S._run
        for duration in ("100", "0.1", None):
            with self.subTest(duration=duration):
                def inaccurate_duration(args):
                    result = real_run(args)
                    if "-show_streams" in args:
                        info = json.loads(result)
                        info["format"]["duration"] = duration
                        result = json.dumps(info)
                    return result
                with patch.object(S, "_run", side_effect=inaccurate_duration):
                    out = S.save_frame(clip, 3600, self.directory)
                    self.assertEqual(QImage(str(out)).pixelColor(8, 6).getRgb()[:3], (240,) * 3)
                    # An underestimated duration must not clamp a mid-file shot.
                    out = S.save_frame(clip, .3, self.directory)
                    self.assertEqual(QImage(str(out)).pixelColor(8, 6).getRgb()[:3], (90,) * 3)

    def test_vfr_frame_containing_clock_time(self):
        clip = self.grey_clip("vfr", [32, 80, 160, 220],
                              pts="if(eq(N,0),0,if(eq(N,1),100,if(eq(N,2),450,900)))")
        for when, expected in ((.09, 34), (.1, 90), (.44, 90), (.45, 176), (.89, 176), (.9, 240)):
            with self.subTest(when=when):
                out = S.save_frame(clip, when, self.directory)
                self.assertEqual(QImage(str(out)).pixelColor(8, 6).getRgb()[:3], (expected,) * 3)

    def test_b_frames_and_nonzero_start_timestamp(self):
        clip = self.grey_clip("reordered-offset", [32, 80, 160, 220], pts="N*250+5000", codec="mpeg4")
        for when, expected in ((0, 34), (.1, 34), (.25, 90), (.3, 90), (.6, 176), (.99, 240), (1, 240)):
            with self.subTest(when=when):
                out = S.save_frame(clip, when, self.directory)
                rgb = QImage(str(out)).pixelColor(8, 6).getRgb()[:3]
                for value in rgb:
                    self.assertAlmostEqual(value, expected, delta=2)

    def test_multi_video_stream_uses_player_selection_and_its_colour_tags(self):
        for chosen in (0, 1):
            clip = self.directory / f"two-videos-{chosen}.mkv"
            subprocess.run([
                "ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i",
                "color=c=red:s=128x96:r=4:d=1,format=yuv444p,"
                "setparams=colorspace=bt709:color_primaries=bt709:color_trc=bt709:range=limited",
                "-f", "lavfi", "-i", "color=c=blue:s=64x48:r=4:d=1,format=yuv444p,"
                "setparams=colorspace=smpte170m:color_primaries=smpte170m:color_trc=bt709:range=limited",
                "-map", "0:v", "-map", "1:v", "-c:v", "ffv1",
                "-disposition:v:0", "default" if chosen == 0 else "0",
                "-disposition:v:1", "default" if chosen == 1 else "0", str(clip)],
                capture_output=True, check=True)
            reference = self.directory / f"chosen-{chosen}.mkv"
            subprocess.run(["ffmpeg", "-v", "error", "-y", "-i", str(clip), "-map", f"0:{chosen}",
                            "-c", "copy", str(reference)], capture_output=True, check=True)
            out = S.save_frame(clip, .3, self.directory)
            expected = S.save_frame(reference, .3, self.directory)
            self.assertEqual(out.read_bytes(), expected.read_bytes())
            image = QImage(str(out))
            size = (128, 96) if chosen == 0 else (64, 48)
            self.assertEqual((image.width(), image.height()), size)
            native = Path(__file__).resolve().parents[2] / "beamplay"
            if native.is_file() and os.access(native, os.X_OK):
                inspected = json.loads(S._run([str(native), "inspect", "--json", str(clip)]))
                self.assertEqual((inspected["width"], inspected["height"]), size)

    def test_odd_sdr_dimensions_keep_all_pixels_and_display_aspect(self):
        for width, height, sar, display_width in ((63, 47, "1", 63), (63, 48, "2", 126),
                                                  (64, 47, "1", 64), (63, 47, "8/9", 56)):
            with self.subTest(width=width, height=height, sar=sar):
                clip = self.grey_clip(f"odd-{width}-{height}-{sar.replace('/', '-')}",
                                      [126] * 4, width, height, sar)
                out = S.save_frame(clip, .1, self.directory)
                image = QImage(str(out))
                self.assertEqual((image.width(), image.height()), (display_width, height))
                for x, y in ((0, 0), (display_width - 1, height - 1), (display_width // 2, height // 2)):
                    self.assertEqual(image.pixelColor(x, y).getRgb()[:3], (140, 140, 140))

    def test_source_frame_accurate_seek_sar_and_srgb(self):
        for matrix in ("bt709", "smpte170m", "bt470bg"):
            with self.subTest(matrix=matrix):
                clip = self.clip(matrix)
                out = S.save_frame(clip, 0.75, self.directory / "pictures")
                self.assertTrue(out.is_file())
                self.assertEqual(out.name, f"{clip.stem} 00-00-00.750.png")
                image = QImage(str(out))
                self.assertEqual((image.width(), image.height()), (32, 12))
                # BT.709 / 601 transfer -> linear -> sRGB, NOT a straight
                # matrix-only YUV-to-RGB (which would yield ~128 here).
                self.assertEqual(image.pixelColor(4, 6).getRgb()[:3], (140, 140, 140))
                if matrix == "bt709":
                    # Independently evaluate the 709 matrix and transfer.
                    yy, cb, cr = (118 - 16) / 219, (162 - 128) / 224, (97 - 128) / 224
                    rgb = (yy + 1.5748 * cr, yy - .187324 * cb - .468124 * cr, yy + 1.8556 * cb)
                    def srgb(value):
                        linear = value / 4.5 if value < .081 else ((value + .099) / 1.099) ** (1 / .45)
                        return round(255 * (12.92 * linear if linear <= .0031308 else 1.055 * linear ** (1 / 2.4) - .055))
                    expected = tuple(srgb(c) for c in rgb)
                    actual = image.pixelColor(27, 6).getRgb()[:3]
                    for a, e in zip(actual, expected):
                        self.assertAlmostEqual(a, e, delta=1)
                tags = json.loads(S._run(["ffprobe", "-v", "error", "-show_streams", "-of", "json", str(out)]))["streams"][0]
                self.assertEqual(tags["color_transfer"], "iec61966-2-1")
                self.assertEqual(tags["color_primaries"], "bt709")

    def test_two_stage_seek(self):
        clip = self.clip("smpte170m", black_frames=50)
        out = S.save_frame(clip, 12.75, self.directory)
        image = QImage(str(out))
        self.assertEqual(image.pixelColor(4, 6).getRgb()[:3], (140, 140, 140))

    def test_sdr_without_zscale_and_hdr_requires_tonemapping(self):
        clip = self.clip("smpte170m", sar=1)
        real_run = S._run
        def no_zscale(args):
            return " TS. colorspace V->V" if "-filters" in args else real_run(args)
        with patch.object(S, "_run", side_effect=no_zscale):
            out = S.save_frame(clip, .75, self.directory)
        image = QImage(str(out))
        self.assertEqual((image.width(), image.height()), (16, 12))
        for value in image.pixelColor(4, 6).getRgb()[:3]:
            self.assertAlmostEqual(value, 140, delta=2)
        with self.assertRaisesRegex(RuntimeError, "HDR screenshot needs"):
            S.frame_filter({"height": 1080, "color_transfer": "smpte2084"}, {"colorspace"})

    def test_hdr_tonemaps_and_duplicate_capture_keeps_both(self):
        available = S._run(["ffmpeg", "-hide_banner", "-filters"])
        if "zscale" not in available or "tonemap" not in available:
            self.skipTest("needs zscale/tonemap")
        clip = self.clip("bt2020nc", "smpte2084")
        out = S.save_frame(clip, .75, self.directory)
        image = QImage(str(out))
        self.assertEqual((image.width(), image.height()), (32, 12))
        rgb = image.pixelColor(8, 6).getRgb()[:3]
        self.assertLess(max(rgb) - min(rgb), 2)
        self.assertTrue(100 < rgb[0] < 255, rgb)
        hlg = S.save_frame(self.clip("bt2020nc", "arib-std-b67"), .75, self.directory)
        self.assertEqual(QImage(str(hlg)).size(), image.size())
        again = S.save_frame(clip, .75, self.directory)
        self.assertNotEqual(out, again)
        self.assertEqual(out.read_bytes(), again.read_bytes())
        held = S.save_frame(clip, 3600, self.directory)
        self.assertEqual(held.read_bytes(), out.read_bytes())
        self.assertTrue(held.name.endswith("01-00-00.000.png"))
        self.assertEqual(list(self.directory.glob(".frame-*")), [])


class Worker(unittest.TestCase):
    def test_work_is_off_gui_thread_and_result_is_on_gui_thread(self):
        app = qapp()
        saver = S.ScreenshotSaver()
        release = threading.Event()
        calls, results = [], []
        def save(path, position):
            calls.append((path, position, QThread.currentThread() == app.thread()))
            release.wait(2)
            return Path("test.png")
        saver.finished.connect(lambda msg: results.append((msg, QThread.currentThread() == app.thread())))
        with patch.object(S, "save_frame", side_effect=save):
            saver.save("first.mkv", 1.25)
            try:
                self.assertTrue(spin(lambda: bool(calls)))
                self.assertTrue(saver.busy)
                saver.save("second.mkv", 2)
                self.assertEqual(results, [("Screenshot already in progress", True)])
            finally:
                release.set()
            self.assertTrue(spin(lambda: not saver.busy))
        self.assertEqual(calls, [("first.mkv", 1.25, False)])
        self.assertEqual(results[-1], ("saved test.png", True))
        with patch.object(S, "save_frame", side_effect=OSError("disk full")):
            saver.save("first.mkv", 1)
            self.assertTrue(spin(lambda: not saver.busy))
        self.assertEqual(results[-1], ("Screenshot: disk full", True))

    def test_pictures_directory_and_timestamp(self):
        root = Path(tmpdir())
        with patch.dict(os.environ, {"XDG_PICTURES_DIR": str(root / "photos")}):
            self.assertEqual(S.pictures_dir(), root / "photos/beamplay")
        with patch.dict(os.environ, {"XDG_PICTURES_DIR": "", "XDG_CONFIG_HOME": str(root)}), patch.object(Path, "home", return_value=root):
            (root / "user-dirs.dirs").write_text('XDG_PICTURES_DIR="$HOME/My Pictures"\n')
            self.assertEqual(S.pictures_dir(), root / "My Pictures/beamplay")
            (root / "user-dirs.dirs").unlink()
            self.assertEqual(S.pictures_dir(), root / "Pictures/beamplay")
        self.assertEqual(S.timestamp(3661.9996), "01-01-02.000")
