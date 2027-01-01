"""Stand-in for `beamplay kms-send -- [play flags] FILE` (internal/kmshost).

FAKE_KMS (environment):
  relay   (default) run tests/fake_player.py with `play <args>` in its place
          (exec), so the session sees the same player, socket and exit code
  nohost  print kms-send's one line and exit 69 (no kms-host listening)
  hang    never connect; on SIGTERM write "TERM" to FAKE_KMS_SIGNALS and
          exit 0 (what kms-send does after the host stopped the player)
  stuck   never connect; record SIGTERM as above, but exit 137 only on the
          second (a stuck player killed by the host), logging its exit
FAKE_KMS_ARGV  file to append this run's argv to (one JSON list per line)
"""

import json
import os
import signal
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))


def main(argv):
    if os.environ.get("FAKE_KMS_ARGV"):
        with open(os.environ["FAKE_KMS_ARGV"], "a") as f:
            f.write(json.dumps(argv) + "\n")
    if argv[:2] == ["kms-send", "--start-service"]:
        # The real sender waits here until the library opens the gate.
        if sys.stdin.buffer.read(1) != b"P":
            return 3
        del argv[1]
    if argv[:2] != ["kms-send", "--"]:
        print("fake kms-send: want kms-send -- ARGS", file=sys.stderr)
        return 2
    mode = os.environ.get("FAKE_KMS", "relay")
    if mode == "nohost":
        print("kms-send: no kms-host is running (/run/x): on a text VT (Ctrl+Alt+F3) "
              "log in and run beamplay kms-host, then play again", file=sys.stderr, flush=True)
        return 69
    if mode in ("hang", "stuck"):
        terms = 0
        def term(*_):
            nonlocal terms
            terms += 1
            with open(os.environ["FAKE_KMS_SIGNALS"], "a") as f:
                f.write("TERM\n")
            if mode == "stuck":
                if terms < 2:
                    return
                print('event=kms_send phase=exit code=137 signal="killed"', file=sys.stderr, flush=True)
                sys.exit(137)
            sys.exit(0)
        signal.signal(signal.SIGTERM, term)
        print("event=kms_send phase=started", file=sys.stderr, flush=True)
        while True:
            time.sleep(0.05)
    player = os.path.join(HERE, "fake_player.py")
    os.execv(sys.executable, [sys.executable, "-I", player, "play"] + argv[2:])


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
