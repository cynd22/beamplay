#!/bin/sh
# Play a file straight to the monitor with no desktop in between (docs/kms.md).
# Run from a text VT: Ctrl+Alt+F3, log in, then:  kms-play [-l SHADER] FILE
# Extra arguments go to `beamplay play`. Keys: B beam, Space pause, arrows
# seek, Esc quits. Ctrl+Alt+F1 returns to the desktop once the player quit.
# The monitor: BEAMPLAY_OUTPUT=NAME, else `output` in config.toml, else the one
# connected monitor that reports HDR. `beamplay monitors` lists the names.
here=$(cd "$(dirname "$(readlink -f "$0")")" && pwd)
root=$(dirname "$here")
if [ -n "$WAYLAND_DISPLAY$DISPLAY" ]; then
  echo "kms-play: this is a desktop terminal. The monitor can only be taken from a text VT (Ctrl+Alt+F3)." >&2
  exit 1
fi
[ $# -ge 1 ] || { echo "usage: kms-play [-l SHADER] [beamplay play flags] FILE" >&2; exit 2; }
# The library always plays through a shader (--look); the bare player would
# use its built-in defaults, which are not any of the suggested looks.
# -l NAME picks one by name from presets/ or ~/.config/beamplay/shaders/;
# without it, the first suggested shader (SD 480).
look=sd480
if [ "$1" = "-l" ]; then
  [ $# -ge 3 ] || { echo "kms-play: -l needs a shader name and then the file: kms-play -l wega576 FILE" >&2; exit 2; }
  look=$2; shift 2
fi
lookfile=
for candidate in "$look" "$root/presets/$look.toml" "$HOME/.config/beamplay/shaders/$look.toml"; do
  [ -f "$candidate" ] && { lookfile=$candidate; break; }
done
if [ -z "$lookfile" ]; then
  echo "kms-play: no shader named $look. Names:" >&2
  ls "$root/presets" "$HOME/.config/beamplay/shaders" 2>/dev/null | sed -n 's/\.toml$//p' | tr '\n' ' ' >&2; echo >&2
  exit 2
fi
case " $* " in *" --look "*) lookfile= ;; esac
mkdir -p "$root/logs"
stamp=$(date +%Y%m%d-%H%M%S)
# One row per refresh, compressed to about 120 MB an hour at 240 Hz: only when
# asked for. BEAMPLAY_TIMING_LOG=plain leaves it uncompressed, ten times that.
timing=
case ${BEAMPLAY_TIMING_LOG-} in
  "") ;;
  plain) timing=$root/logs/kms-$stamp.jsonl ;;
  *) timing=$root/logs/kms-$stamp.jsonl.gz ;;
esac
# Save the exact input state; process death does not restore termios. The
# launcher survives a killed child and handles signals sent to the wrapper.
tty_state=$(stty -g </dev/tty) || { echo "kms-play: cannot save terminal settings" >&2; exit 1; }
restore_tty() { stty "$tty_state" </dev/tty; }
child=
pending_signal=
stop_child() {
  code=$1
  # A trap may run between spawning the child and capturing $!.
  if [ -z "$child" ]; then pending_signal=$code; return; fi
  trap '' HUP INT TERM
  if [ -n "$child" ]; then
    kill -TERM "$child" 2>/dev/null
    wait "$child" 2>/dev/null
  fi
  exit "$code"
}
trap restore_tty 0
trap 'stop_child 129' HUP
trap 'stop_child 130' INT
trap 'stop_child 143' TERM
"$root/beamplay" play --kms --playback-bar \
  ${BEAMPLAY_OUTPUT:+--output "$BEAMPLAY_OUTPUT"} \
  --reference-nits "${BEAMPLAY_REFERENCE_NITS:-270}" \
  --peak-nits "${BEAMPLAY_PEAK_NITS:-400}" \
  ${timing:+--timing-log "$timing"} \
  ${lookfile:+--look "$lookfile"} \
  "$@" </dev/tty 2>"$root/logs/kms-$stamp.stderr" &
child=$!
[ -z "$pending_signal" ] || stop_child "$pending_signal"
wait "$child"
status=$?
child=
restore_tty
trap - 0
echo "kms-play: exit $status; log $root/logs/kms-$stamp.stderr"
grep -E '^beamplay:|event=kms_|error|FAIL' "$root/logs/kms-$stamp.stderr" | tail -n 8
exit $status
