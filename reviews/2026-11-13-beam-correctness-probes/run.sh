#!/bin/sh
# Rerun the beam-correctness probes. Offscreen only: nothing is shown,
# no window is opened. Do not run while someone measures the display:
# the CPU load disturbs refresh timing.
#
#   sh reviews/2026-11-13-beam-correctness-probes/run.sh [cpu|pursuit|gpu|all]
#
# The probe files are compiled into the production packages through a Go
# -overlay map, so no file in beamplay/ is added or changed. Each go test
# run is capped to 4 cores and stays under about a minute; the pursuit
# probe runs one speed/level case per invocation.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
mod=$(cd "$here/../../beamplay" && pwd)
what=${1:-all}
cd "$mod"
. ./scripts/env.sh
export GOMAXPROCS=4
ov="$TMPDIR/beamprobe-overlay.json"
cat > "$ov" <<J
{"Replace": {
  "$mod/internal/beamref/zz_beamprobe_test.go": "$here/beamprobe_test.go",
  "$mod/internal/gpu/zz_beamprobe_gpu_test.go": "$here/beamprobe_gpu_test.go"
}}
J
export PROBE_OUT="$here"
gt() { go test -p 1 -parallel 1 -count=1 -overlay "$ov" "$@"; }
if [ "$what" = cpu ] || [ "$what" = all ]; then
  gt ./internal/beamref -run '^TestProbe(1|3|2Skew)' -v | grep -v '^=== RUN' > "$here/cpu-output.txt"
fi
if [ "$what" = pursuit ] || [ "$what" = all ]; then
  : > "$here/probe2-output.txt"
  for v in 480 1920; do
    for l in 0.05 0.18 0.7 1; do
      PROBE_SPEED=$v PROBE_LEVEL=$l gt ./internal/beamref -run '^TestProbe2Pursuit$' -v -timeout 5m \
        | grep -v '^=== RUN' >> "$here/probe2-output.txt"
    done
  done
fi
if [ "$what" = gpu ] || [ "$what" = all ]; then
  gt ./internal/gpu -run '^TestProbeGPU' -v -timeout 5m | grep -v '^=== RUN' > "$here/gpu-output.txt"
fi
