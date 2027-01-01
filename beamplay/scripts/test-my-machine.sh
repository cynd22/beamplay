#!/bin/sh
# Run beamplay's own tests on this machine and write one file to attach to an
# issue or a pull request: what the machine is, and what passed or failed.
#
#   sh beamplay/scripts/test-my-machine.sh
#
# About 10 to 15 minutes. Nothing is shown on a screen and nothing flashes; it
# keeps the processor and graphics card busy, so do not watch a film meanwhile.
# The complete output stays here, in beamplay/logs/. Your login and home folder
# are taken out of the file to attach. Read it through first all the same.
cd "$(dirname "$0")/.." || exit 1
. ./scripts/env.sh
mkdir -p logs
stamp=$(date +%Y%m%d-%H%M%S)
full=logs/tests-$stamp.log
share=logs/my-machine-$stamp.txt
echo "Building..."
go build -o beamplay ./cmd/beamplay || { echo "It did not build. Try: sh scripts/check-deps.sh" >&2; exit 1; }
echo "Running the tests, about 10 to 15 minutes. All output: beamplay/$full"
sh scripts/check.sh --full >"$full" 2>&1
status=$?
{
    echo "beamplay tests on my machine"
    echo
    # The system part of a problem report, without any player log.
    ./beamplay report /dev/null | sed -n '/^beamplay  /,/^Player log/p' | sed '$d'
    echo "Tests: exit $status (0 means everything passed)"
    grep -E '^stage |ran, |^Interface suite|elapsed|^Missing|^Warning' "$full"
    echo
    echo "Failures, if any (the first 200 lines, each test with its reasons above it):"
    # A Go test prints its reasons before its verdict: keep them until we know.
    awk '/^=== RUN/ {held = ""; next}
         /^[[:space:]]*--- FAIL/ {printf "%s%s\n", held, $0; held = ""; next}
         /^[[:space:]]*--- (PASS|SKIP)/ {held = ""; next}
         /^panic:|DATA RACE|^FAIL:|^ERROR:|^[A-Za-z]*Error:/ {print; next}
         /_test\.go:[0-9]+:/ {held = held $0 "\n"}' "$full" | head -n 200
} 2>/dev/null | sed -e "s|$HOME|~|g" -e "s|\\b$(id -un)\\b|<user>|g" >"$share"
echo
echo "Done. Read this through, then attach it: beamplay/$share"
exit "$status"
