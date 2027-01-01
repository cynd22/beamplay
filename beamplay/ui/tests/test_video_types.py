"""Advertised OGM videos reach the library queue and folder scanner."""

import os
from pathlib import Path
import shutil
import subprocess
import unittest

from helpers import tmpdir

from beamplay_ui.extras import expand_paths
from beamplay_ui.paths import MODULE_DIR, UI_DIR
from beamplay_ui.scanner import folder_siblings, scan


@unittest.skipUnless(shutil.which("ffmpeg"), "needs ffmpeg")
class AdvertisedVideoInput(unittest.TestCase):
    def test_dolphin_ogm_input_is_queued(self):
        directory = Path(tmpdir())
        video = directory / "episode.ogm"
        # The documented installer registers video/x-ogm+ogg, and the player
        # itself can open this generated Ogg video. No player is launched.
        desktop = (UI_DIR / "beamplay-ui.desktop").read_text()
        self.assertIn("video/x-ogm+ogg;", desktop)
        subprocess.run([
            "ffmpeg", "-v", "error", "-nostdin", "-y", "-f", "lavfi", "-i",
            "testsrc2=s=176x144:r=24:d=4", "-c:v", "libtheora", "-threads", "1",
            "-f", "ogg", str(video),
        ], capture_output=True, check=True)
        binary = MODULE_DIR / "beamplay"
        self.assertTrue(binary.is_file() and os.access(binary, os.X_OK),
                        "build the player as documented before running this test")
        inspected = subprocess.run([
            str(binary), "inspect", "--json", "--config", str(directory / "config.toml"), str(video),
        ], text=True, capture_output=True, timeout=30)
        self.assertEqual(inspected.returncode, 0, inspected.stdout + inspected.stderr)
        # app.main hands its FILE arguments to Extras.openPaths, which calls
        # this exact discovery function before it can enqueue or play them.
        self.assertEqual(expand_paths([str(video)]), [str(video)],
                         "A video offered by Open with beamplay is discarded before it can be queued")

        self.assertEqual(expand_paths([str(directory)]), [str(video)])
        self.assertEqual([f.path for f in scan(str(directory))], [str(video)])
        self.assertEqual(folder_siblings(str(video)), [str(video)])
