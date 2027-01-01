"""The desktop installer preserves checkout paths and executable quoting."""

import os
from pathlib import Path
import shutil
import subprocess
import time
import unittest

from helpers import tmpdir


class DesktopCheckoutPath(unittest.TestCase):
    @unittest.skipUnless(shutil.which("desktop-file-validate"), "needs desktop-file-validate")
    def test_percent_is_escaped_as_a_literal_in_the_desktop_entry(self):
        root = Path(tmpdir())
        source = Path(__file__).resolve().parents[1]
        ui = root / "100% CRT" / "ui"
        ui.mkdir(parents=True)
        for name in ("install-desktop.sh", "beamplay-ui.desktop"):
            shutil.copy2(source / name, ui / name)
        data = root / "data"
        result = subprocess.run(["sh", str(ui / "install-desktop.sh")],
                                env=dict(os.environ, XDG_DATA_HOME=str(data)),
                                text=True, capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)
        entry = data / "applications" / "beamplay-ui.desktop"
        self.assertIn('100%% CRT/ui/beamplay-ui" %F', entry.read_text())
        validated = subprocess.run(["desktop-file-validate", str(entry)],
                                   capture_output=True, text=True, timeout=5)
        self.assertEqual(validated.returncode, 0, validated.stdout + validated.stderr)

    @unittest.skipUnless(shutil.which("gio"), "needs gio to execute the desktop entry")
    def test_special_paths_launch_the_installed_executable(self):
        root = Path(tmpdir())
        source = Path(__file__).resolve().parents[1]
        for name in ("Video & CRT", "Video | CRT", 'Video "quoted" $HOME `name` \\',
                     "Video\nwith\twhitespace"):
            with self.subTest(name=name):
                ui = root / name / "ui"
                ui.mkdir(parents=True)
                for filename in ("install-desktop.sh", "beamplay-ui.desktop"):
                    shutil.copy2(source / filename, ui / filename)
                # A harmless launcher records its invocation. Never run the UI.
                launcher = ui / "beamplay-ui"
                launcher.write_text('#!/bin/sh\nprintf "%s" "$0" > "$LAUNCH_RESULT"\n')
                launcher.chmod(0o755)
                data = root / "data"
                marker = root / "launched"
                marker.unlink(missing_ok=True)
                env = dict(os.environ, XDG_DATA_HOME=str(data), LAUNCH_RESULT=str(marker))
                installed = subprocess.run(["sh", str(ui / "install-desktop.sh")],
                                           env=env, capture_output=True, text=True, timeout=15)
                self.assertEqual(installed.returncode, 0, installed.stderr)
                entry = data / "applications" / "beamplay-ui.desktop"
                launched = subprocess.run(["gio", "launch", str(entry)], env=env,
                                          capture_output=True, text=True, timeout=5)
                self.assertEqual(launched.returncode, 0, launched.stderr)
                deadline = time.monotonic() + 5
                while not marker.exists() and time.monotonic() < deadline:
                    time.sleep(.01)
                self.assertTrue(marker.is_file(), launched.stderr)
                self.assertEqual(marker.read_text(), str(launcher))

    def test_installer_keeps_ampersand_in_checkout_path(self):
        # README: install-desktop.sh points at the checkout it is run from.
        # Keep the installation entirely in a throwaway XDG_DATA_HOME.
        root = Path(tmpdir())
        source = Path(__file__).resolve().parents[1]
        ui = root / "Video & CRT" / "ui"
        ui.mkdir(parents=True)
        for name in ("install-desktop.sh", "beamplay-ui.desktop", "beamplay-ui"):
            shutil.copy2(source / name, ui / name)
        data = root / "data"
        result = subprocess.run(["sh", str(ui / "install-desktop.sh")],
                                env=dict(os.environ, XDG_DATA_HOME=str(data)),
                                text=True, capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)
        installed = data / "applications" / "beamplay-ui.desktop"
        command = next(line for line in installed.read_text().splitlines() if line.startswith("Exec="))
        self.assertEqual(command, f'Exec="{ui}/beamplay-ui" %F',
                         "Dolphin's installed launcher no longer points at this checkout")
