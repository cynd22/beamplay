"""The console launchers with a stand-in player on a pseudo terminal: nothing
plays, and no display or GPU is touched."""
import os
from pathlib import Path
import pty
import shutil
import tempfile
import unittest

SCRIPTS = Path(__file__).parent


class ConsoleLogs(unittest.TestCase):
    def launch(self, script, **extra):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp) / "a folder"       # a path with a space
            shutil.copytree(SCRIPTS, root / "scripts")
            (root / "presets").mkdir()
            (root / "presets/sd480.toml").touch()
            player = root / "beamplay"
            player.write_text('#!/bin/sh\nprintf "%s\\n" "$@" >"$0.args"\n')
            player.chmod(0o755)
            env = {k: v for k, v in os.environ.items()
                   if k not in ("WAYLAND_DISPLAY", "DISPLAY", "BEAMPLAY_TIMING_LOG")}
            pid, fd = pty.fork()                 # the launchers need a controlling terminal
            if pid == 0:
                os.execve("/bin/sh", ["sh", str(root / "scripts" / script), "film.mkv"], {**env, **extra})
            try:
                while os.read(fd, 4096):
                    pass
            except OSError:
                pass                             # the terminal closes with the script
            os.close(fd)
            self.assertEqual(os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]), 0)
            args = (root / "beamplay.args").read_text().splitlines()
            self.assertEqual(args[-1], "film.mkv")
            return args, str(root / "logs")

    def test_ordinary_playback_writes_no_timing_log(self):
        for script in ("kms-play.sh", "kms-list.sh"):
            with self.subTest(script=script):
                self.assertNotIn("--timing-log", self.launch(script)[0])

    def test_a_timing_log_can_be_asked_for(self):
        for script in ("kms-play.sh", "kms-list.sh"):
            with self.subTest(script=script):
                for value, suffix in (("1", ".jsonl.gz"), ("plain", ".jsonl")):
                    args, logs = self.launch(script, BEAMPLAY_TIMING_LOG=value)
                    path = args[args.index("--timing-log") + 1]
                    self.assertTrue(path.startswith(logs + "/kms-") and path.endswith(suffix), path)


if __name__ == "__main__":
    unittest.main()
