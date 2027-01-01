#!/bin/sh
# Offscreen only. Optional argument: gpu; default: CPU probes + package tests.
set -eu
cd "$(dirname "$0")/../../beamplay"
. ./scripts/env.sh
probe_dir="$(cd ../reviews/2026-11-12-seam-adversary-probes && pwd)"
overlay_file="$(mktemp /tmp/seam-adversary-overlay.XXXXXX)"
trap 'rm -f "$overlay_file"' EXIT
python3 - "$PWD" "$probe_dir" "$overlay_file" <<'PY'
import json, pathlib, sys
root, probes, output = map(pathlib.Path, sys.argv[1:])
replace = {}
for pkg, name in [('beamref', 'adversary_test.go'), ('gpu', 'adversary_gpu_test.go')]:
    replace[str(root / 'internal' / pkg / name)] = str(probes / (name + '.txt'))
output.write_text(json.dumps({'Replace': replace}))
PY
if [ "${1:-cpu}" = gpu ]; then
    go test -overlay "$overlay_file" -run TestAdversaryPresetOutput -count=1 -v ./internal/gpu
else
    go test -count=1 ./internal/beamref ./internal/budget
    go test -overlay "$overlay_file" -run TestAdversary -count=1 -v ./internal/beamref
fi
