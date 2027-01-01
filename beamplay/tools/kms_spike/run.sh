#!/bin/sh
# Run the probe from a text VT and leave its report in beamplay/logs/.
# Usage: run.sh [extra kms_spike arguments]
here=$(cd "$(dirname "$(readlink -f "$0")")" && pwd)
logs="$here/../../logs"; mkdir -p "$logs"
log="$logs/kms_spike-$(date +%Y%m%d-%H%M%S).log"
[ -x "$here/kms_spike" ] || cc -O2 -o "$here/kms_spike" "$here/kms_spike.c" $(pkg-config --cflags --libs vulkan libdrm) -lm || exit 1
"$here/kms_spike" --seconds 10 --log "$log" "$@" 2>>"$log.stderr"
echo "report: $log"; tail -n 6 "$log"
