#!/bin/sh
# Wait on this text VT for the library to play something in direct display
# mode (docs/kms.md, "From the library"). Once per boot: Ctrl+Alt+F3, log in,
# then:  kms-host        and go back to the desktop with Ctrl+Alt+F1.
# With Settings → Playback → "Play in direct display mode" on, playing a file
# in the library switches the screen here, and Esc switches back.
# Ctrl+C here stops it. Its log: ~/.local/state/beamplay/logs/kms-host.log
here=$(cd "$(dirname "$(readlink -f "$0")")" && pwd)
root=$(dirname "$here")
if [ -n "$WAYLAND_DISPLAY$DISPLAY" ]; then
  echo "kms-host: this is a desktop terminal. Start it on a text VT (Ctrl+Alt+F3, log in)." >&2
  exit 1
fi
[ -x "$root/beamplay" ] || { echo "kms-host: build the player first: cd $root && . ./scripts/env.sh && go build -o beamplay ./cmd/beamplay" >&2; exit 1; }
"$root/beamplay" kms-host "$@"
status=$?
# A player killed hard can leave the terminal raw; this is the backstop.
stty sane 2>/dev/null
echo "kms-host: exit $status"
exit $status
