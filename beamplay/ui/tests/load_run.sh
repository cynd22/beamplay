#!/bin/sh
# Run the suite under CPU load (timing-robustness check).
# usage: tests/load_run.sh [BURNERS] [NICE] [RUNS] [PATTERN]
#   BURNERS  busy-loop processes (default 2 x nproc)
#   NICE     niceness for the test run (default 10: the load gets more CPU)
cd "$(dirname "$0")/.." || exit 1
n=${1:-$(( $(nproc) * 2 ))}
pids=""
for i in $(seq "$n"); do python3 -c "while True: pass" & pids="$pids $!"; done
trap 'kill $pids 2>/dev/null' EXIT INT TERM
for r in $(seq "${3:-1}"); do
  nice -n "${2:-10}" python3 -I -m unittest discover -s tests -t tests -p "${4:-test*.py}" 2>&1 \
    | grep -E "^(FAIL|ERROR):|^Ran|^FAILED|^OK"
done
