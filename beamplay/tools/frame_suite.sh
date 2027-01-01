#!/bin/bash
# Frame-drop test suite: plays the same file once per configuration, beam on
# automatically, fullscreen, fixed length, with a GPU sampler alongside, then
# prints a comparison. Just start it and let it play; Esc skips a run.
# After the first missed-present burst, automatic beam-on leaves the beam
# off until B; the report notes the shorter beam-on exposure.
#
#   tools/frame_suite.sh [-s SECONDS] [-c PRESET] [-r RUNS] [--pin] FILE
#
#   -s  seconds per run (default 90)
#   -c  preset (default presets/sd480.toml)
#   The output is $BEAMPLAY_OUTPUT (default DP-1): the default shaders leave
#   it to config.toml, so play gets it as --output.
#   -r  comma-separated subset of runs (default: all below except pinned)
#   --pin  also run "pinned": GPU clocks forced high for that run only
#          (needs sudo; restored to auto afterwards, and on Ctrl+C)
#
# Runs:
#   baseline    the old defaults: 1 s kscreen-doctor, DRM probe, clamp counter
#   no-watch    baseline without the kscreen-doctor check
#   no-drm      baseline without the DRM vblank probe / connector audit
#   no-clamps   baseline without the per-pixel clamp counter
#   prio-high   baseline, render thread nice -10 instead of realtime
#   prio-normal baseline, render thread at normal priority
#   all-off     no kscreen-doctor, no DRM probe, no clamps, nice -10
#   defaults    current defaults (30 s kscreen-doctor, no probe, no clamps)
#   defaults-nort  defaults with the render thread at normal priority
# (realtime/nice need rtkit; it refuses when its per-user limit is used up,
#  see event=thread_priority in the .txt)
#   pinned      baseline with GPU clocks pinned high (--pin)
#   baseline2   baseline again, to see drift between start and end
set -u
set -o pipefail
failed=0
cd "$(dirname "$0")/.."
secs=90 preset=presets/sd480.toml only="" pin=0
while [ $# -gt 1 ]; do
  case "$1" in
    -s) secs=$2; shift 2 ;;
    -c) preset=$2; shift 2 ;;
    -r) only=$2; shift 2 ;;
    --pin) pin=1; shift ;;
    *) break ;;
  esac
done
file=${1:?usage: tools/frame_suite.sh [-s SECONDS] [-c PRESET] [-r RUNS] [--pin] FILE}
. ./scripts/env.sh
go build -o beamplay ./cmd/beamplay || exit 1

old="--output-watch 1s --drm-probe=true --count-clamps=true"
declare -A args=(
  [baseline]="$old"
  [no-watch]="--output-watch 0 --drm-probe=true --count-clamps=true"
  [no-drm]="--output-watch 1s --drm-probe=false --count-clamps=true"
  [no-clamps]="--output-watch 1s --drm-probe=true --count-clamps=false"
  [prio-high]="$old --render-priority 1"
  [prio-normal]="$old --render-priority 0"
  [defaults]=""
  [defaults-nort]="--render-priority 0"
  [all-off]="--output-watch 0 --drm-probe=false --count-clamps=false --render-priority 1"
  [pinned]="$old"
  [baseline2]="$old"
)
order=(baseline no-watch no-drm no-clamps prio-high prio-normal all-off defaults pinned baseline2)
if [ -n "$only" ]; then IFS=, read -ra order <<<"$only"; fi

level=$(ls /sys/class/drm/card*/device/power_dpm_force_performance_level 2>/dev/null | head -1)
restore() { [ "$pin" = 1 ] && [ -n "$level" ] && [ "$(cat "$level")" != auto ] && echo auto | sudo tee "$level" >/dev/null && echo "GPU clocks back to auto"; }
trap 'restore; exit 130' INT TERM
if [ "$pin" = 1 ]; then sudo -v || exit 1; fi

dir=logs/suite-$(date +%Y%m%d-%H%M%S)
mkdir -p "$dir"
echo "suite: $dir  file: $(basename "$file")  ${secs}s per run"
for run in "${order[@]}"; do
  [ -n "${args[$run]+x}" ] || { echo "unknown run $run"; continue; }
  if [ "$run" = pinned ]; then
    [ "$pin" = 1 ] || continue
    echo high | sudo tee "$level" >/dev/null
  fi
  echo "== $run ${args[$run]}"
  python3 -I tools/gpu_sampler.py "$dir/$run.gpu.tsv" $((secs + 30)) &
  sampler=$!
  # shellcheck disable=SC2086
  env -u SDL_AUDIO_DRIVER ./beamplay play --config "$preset" --output "${BEAMPLAY_OUTPUT:-DP-1}" --fullscreen --auto-beam --gpu-time \
    --quit-after "${secs}s" --timing-log "$dir/$run.jsonl" ${args[$run]} "$file" 2>"$dir/$run.txt"
  code=$?
  echo "   exit $code"
  [ "$code" = 0 ] || failed=1
  kill "$sampler" 2>/dev/null; wait "$sampler" 2>/dev/null
  if [ "$run" = pinned ]; then restore; fi
  sleep 3
done
restore
python3 -I tools/frame_suite_report.py "$dir" | tee "$dir/report.txt" || failed=1
exit "$failed"
