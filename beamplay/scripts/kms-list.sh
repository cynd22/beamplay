#!/bin/sh
# Run from the repository.
set -u
here=$(cd "$(dirname "$(readlink -f "$0")")" && pwd)
root=$(dirname "$here")
case ${1-} in
  -p|--print) shift; exec "$root/beamplay" list "$@" ;;
  -r) shift; set -- --resume "$@" ;;
esac
if [ -n "${WAYLAND_DISPLAY-}${DISPLAY-}" ]; then
    echo "kms-list: play from a text VT (Ctrl+Alt+F3), or use -p to print here." >&2
    exit 1
fi
mkdir -p "$root/logs" || exit 1
stamp=$(date +%Y%m%d-%H%M%S)-$$
log=$root/logs/kms-list-$stamp
# One row per refresh, compressed to about 120 MB an hour at 240 Hz: only when
# asked for. BEAMPLAY_TIMING_LOG=plain leaves it uncompressed, ten times that.
timing=
case ${BEAMPLAY_TIMING_LOG-} in
  "") ;;
  plain) timing=$log.jsonl ;;
  *) timing=$log.jsonl.gz ;;
esac
tty_state=$(stty -g </dev/tty) || exit 1
trap 'stty "$tty_state" </dev/tty' EXIT
child=
signal_code=
stop() {
    signal_code=$1
    [ -n "$child" ] || return
    trap '' HUP INT TERM
    kill -TERM "$child" 2>/dev/null
    wait "$child" 2>/dev/null
    exit "$signal_code"
}
trap 'stop 129' HUP
trap 'stop 130' INT
trap 'stop 143' TERM
"$root/beamplay" list play --playback-bar ${timing:+--timing-log "$timing"} "$@" </dev/tty 2>"$log.stderr" &
child=$!
[ -z "$signal_code" ] || stop "$signal_code"
wait "$child"
status=$?
echo "kms-list: exit $status; log $log.stderr"
[ "$status" -eq 0 ] || tail -n 5 "$log.stderr" >&2
exit "$status"
