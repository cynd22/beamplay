#!/bin/bash
# Interleaved before/after comparison of two beamplay binaries: same file,
# preset and desktop state, alternating runs so drift hits both equally.
# Records per run: timing log, CPU% of the process, GPU sampler; then
# tools/ab_report.py pools each side (misses/min with an interval, CPU,
# GPU busy, and KWin's own late flips/render time if its perf CSV exists).
#
#   tools/ab_suite.sh [-r ROUNDS] [-s SECONDS] [-c PRESET] [-t START] BEFORE AFTER FILE
#
#   -r  rounds (default 4: before,after x4)   -s  seconds per run (default 300)
#   -c  preset (default presets/sd480.toml)   -t  start position in seconds (default 0)
#   -C  preset for the AFTER side only (default: same as -c), e.g. one key changed
#   The output is $BEAMPLAY_OUTPUT (default DP-1): the default shaders leave
#   it to config.toml, so compare gets it as --output.
set -u
set -o pipefail
failed=0
cd "$(dirname "$0")/.."
rounds=4 secs=300 preset=presets/sd480.toml start=0 apreset=""
while [ $# -gt 3 ]; do
  case "$1" in
    -r) rounds=$2; shift 2 ;;
    -s) secs=$2; shift 2 ;;
    -c) preset=$2; shift 2 ;;
    -t) start=$2; shift 2 ;;
    -C) apreset=$2; shift 2 ;;
    *) break ;;
  esac
done
before=${1:?usage: tools/ab_suite.sh [-r N] [-s S] [-c PRESET] [-t START] BEFORE AFTER FILE}
after=${2:?}
file=${3:?}
. ./scripts/env.sh
dir=logs/ab-$(date +%Y%m%d-%H%M%S)
mkdir -p "$dir"
[ -n "$apreset" ] || apreset=$preset
printf 'before=%s\nafter=%s\nfile=%s\npreset=%s\nafter_preset=%s\nsecs=%s\nstart=%s\n' "$before" "$after" "$file" "$preset" "$apreset" "$secs" "$start" > "$dir/setup.txt"
echo "ab suite: $dir  ${rounds} rounds x ${secs}s per side"

cpu_ticks() { awk '{print $14+$15}' "/proc/$1/stat" 2>/dev/null || echo 0; }

run() { # side round
  local side=$1 n=$2 bin
  local p=$preset
  bin=$before; [ "$side" = after ] && bin=$after && p=$apreset
  local name="$side-$n"
  echo "== $name ($bin)"
  python3 -I tools/gpu_sampler.py "$dir/$name.gpu.tsv" $((secs + 30)) &
  local sampler=$!
  local extra=()
  [ "$start" != 0 ] && extra=(--start "$start")
  # compare with a single preset (as the suite always has; play has --start too).
  env -u SDL_AUDIO_DRIVER "$bin" compare --fullscreen --output "${BEAMPLAY_OUTPUT:-DP-1}" --timing-log "$dir/$name.jsonl" "${extra[@]}" "$p" "$file" 2>"$dir/$name.txt" &
  local pid=$!
  sleep 5
  local t0 c0
  t0=$(date +%s.%N); c0=$(cpu_ticks $pid)
  sleep "$secs"
  local t1 c1
  t1=$(date +%s.%N); c1=$(cpu_ticks $pid)
  kill -INT $pid 2>/dev/null
  local code=0
  wait $pid 2>/dev/null || code=$?
  if [ "$code" != 0 ]; then
    echo "   exit $code (see $dir/$name.txt)"
    failed=1
  fi
  kill $sampler 2>/dev/null; wait $sampler 2>/dev/null
  python3 -c "import os,sys; hz=os.sysconf('SC_CLK_TCK'); print(f'{(int(sys.argv[2])-int(sys.argv[1]))/hz/(float(sys.argv[4])-float(sys.argv[3]))*100:.1f}')" "$c0" "$c1" "$t0" "$t1" > "$dir/$name.cpu"
  echo "   cpu $(cat "$dir/$name.cpu")% of a core"
  sleep 3
}

for n in $(seq 1 "$rounds"); do
  if [ $((n % 2)) = 1 ]; then run before $n; run after $n; else run after $n; run before $n; fi
done
python3 -I tools/ab_report.py "$dir" | tee "$dir/report.txt" || failed=1
exit "$failed"
