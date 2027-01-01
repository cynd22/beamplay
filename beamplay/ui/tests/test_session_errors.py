"""Each player process has its own stderr tail and exit error."""

import os
import unittest

from helpers import executable, qapp, spin, tmpdir, touch
from beamplay_ui.session import PlayerSession


class ErrorAcrossRestarts(unittest.TestCase):
    def test_silent_second_failure_does_not_reuse_the_first_error(self):
        qapp()
        d = tmpdir()
        binary = executable(os.path.join(d, "failed-player"),
                            "import sys\n"
                            "if sys.argv[-1].endswith('first.mkv'):\n"
                            "    print('event=error first file is corrupt', file=sys.stderr)\n"
                            "    sys.exit(3)\n"
                            "sys.exit(9)\n")
        s = PlayerSession(binary, log_dir=os.path.join(d, "logs"))
        summaries = []
        s.finished.connect(summaries.append)
        try:
            s.start(touch(os.path.join(d, "first.mkv")), os.path.join(d, "first.sock"))
            self.assertTrue(spin(lambda: len(summaries) == 1))
            self.assertEqual(summaries[0]["error"], "event=error first file is corrupt")
            s.start(touch(os.path.join(d, "second.mkv")), os.path.join(d, "second.sock"))
            self.assertTrue(spin(lambda: len(summaries) == 2))
            self.assertEqual(summaries[1]["exit_code"], 9)
            self.assertEqual(summaries[1]["error"], "player exited with code 9",
                             "the second run printed nothing about a corrupt file")
        finally:
            if s.running:
                s.stop()
                s.wait_finished(3000)


if __name__ == "__main__":
    unittest.main()
