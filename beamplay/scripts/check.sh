#!/bin/sh
set -eu
unset BEAMPLAY_SANITIZE
# Dispatch separately so the established whole-suite modes retain their steps.
changed=0
for arg in "$@"; do
 [ "$arg" != "--changed" ] || changed=1
done
if [ "$changed" = 1 ]; then
 cpu=0
 # The published repository has main; development uses master.
 base=master
 git rev-parse -q --verify master >/dev/null 2>&1 || base=main
 seen_changed=0
 while [ "$#" -gt 0 ]; do
  case "$1" in
   --changed)
    [ "$seen_changed" = 0 ] || { echo 'duplicate --changed' >&2; exit 2; }
    seen_changed=1
    if [ "$#" -gt 1 ]; then
     case "$2" in
      --*) ;;
      *) base=$2; shift ;;
     esac
    fi ;;
   --cpu-only) cpu=1 ;;
   *) echo 'usage: scripts/check.sh --changed [<base>] [--cpu-only]' >&2; exit 2 ;;
  esac
  shift
 done
 cd "$(dirname "$0")/.."
 . ./scripts/env.sh
 if [ "$cpu" = 1 ]; then
  exec python3 -I tools/scoped_check.py --base "$base" --cpu-only
 fi
 exec python3 -I tools/scoped_check.py --base "$base"
fi
mode=${1-}
if [ "$#" -gt 1 ]; then
 echo 'usage: scripts/check.sh [--cpu-only|--sanitize|--full]' >&2
 exit 2
fi
case "$mode" in
 ''|--cpu-only|--sanitize|--full) ;;
 *) echo 'usage: scripts/check.sh [--cpu-only|--sanitize|--full]' >&2; exit 2 ;;
esac
cd "$(dirname "$0")/.."
started=$(date +%s)
# One line per finished stage, so a slow gate shows where its time went.
stage_at=$started
stage_done() {
 now=$(date +%s)
 printf 'stage %-22s %4s s (at %s s)\n' "$1" "$((now - stage_at))" "$((now - started))"
 stage_at=$now
}
if [ "$mode" = "--cpu-only" ] || [ "$mode" = "--sanitize" ]; then
 export BEAMPLAY_NO_GPU=1
else
 # The host gate must never inherit the worker's resource exclusions.
 unset BEAMPLAY_NO_GPU
fi
sh ./scripts/check-deps.sh
. ./scripts/env.sh
# Tests never open a real audio device (env.sh no longer sets this, so a
# player started from a shell that sourced it still has sound).
export SDL_AUDIO_DRIVER=dummy
fixtures="t1_pq_steps.mkv t2_checker_1px.png t4_temporal_linearity_240.mkv t6_scanlines_480p.mkv m_scroll_5994p.mkv m_scroll_23976p.mkv m_480i.mkv m10_pq_nearblack.mkv"
if [ "$mode" != "--cpu-only" ]; then
 fixtures="$fixtures grey_flat_160.mkv a3_smpte_bars.mkv"
fi
for fixture in $fixtures; do
 if [ ! -f "../phase0/clips/$fixture" ]; then
  sh ../tools/phase0/make_patterns.sh ../phase0/clips
  break
 fi
done
# Refresh external picture inputs before tests; keep an unchanged manifest's
# timestamp so developers can also use `go test ./internal/picture` safely.
python3 -I scripts/picture-test-inputs.py
unformatted=$(git ls-files "*.go" | xargs gofmt -l)
if [ -n "$unformatted" ]; then echo "gofmt needed:" $unformatted >&2; exit 1; fi
sh scripts/check-c-format.sh
python3 -I tools/test_objcode_compare.py
python3 -I tools/test_c_format.py
python3 -I tools/test_docs_map.py
python3 -I system/test_console_service.py
if [ "$mode" = "--sanitize" ]; then
 python3 -I scripts/test_summarize_tests.py
 python3 -I scripts/test_kms_logs.py
 export BEAMPLAY_SANITIZE=1
 export CGO_CFLAGS="${CGO_CFLAGS-} -O1 -g -fsanitize=undefined -fno-sanitize-recover=undefined -fno-omit-frame-pointer"
 export CGO_LDFLAGS="${CGO_LDFLAGS-} -fsanitize=undefined"
 export ASAN_OPTIONS=detect_leaks=1
 export LSAN_OPTIONS="suppressions=$PWD/scripts/lsan.supp:print_suppressions=1"
 export UBSAN_OPTIONS=print_stacktrace=1:halt_on_error=1
 results=$(mktemp -d)
 trap 'rm -rf "$results"' EXIT HUP INT TERM
 result=0
 # Go normally strips temporary test binaries; keep native source traces.
 go test -asan -ldflags='-s=false -w=false' -p 1 -timeout 20m -count=1 -json ./... >"$results/sanitize.jsonl" 2>&1 || result=1
 python3 -I scripts/summarize-tests.py "$results/sanitize.jsonl" || result=1
 printf 'Sanitizer elapsed: %s s (preflight, formatting, address + undefined behaviour)\n' "$(($(date +%s) - started))"
 exit "$result"
fi
python3 -I scripts/test_summarize_tests.py
python3 -I scripts/test_kms_logs.py
stage_done preflight
go build ./...
go vet ./...
stage_done 'build + vet'
# JSON preserves skip reasons and subprocess exit codes (no shell pipeline).
results=$(mktemp -d)
# BEAMPLAY_CHECK_KEEP=DIR keeps the raw logs (Go JSON, interface shard logs
# and test ids) there, for timing or comparing runs.
keep=${BEAMPLAY_CHECK_KEEP-}
result=0
pids=
# Start one test process in the background; it records its exit code and
# seconds in $results/NAME.rc. settle waits for every started process.
spawn() {
 name=$1
 shift
 (
  s=$(date +%s)
  rc=0
  "$@" || rc=$?
  echo "$rc $(($(date +%s) - s))" >"$results/$name.rc"
  exit "$rc"
 ) &
 pids="$pids $!"
}
settle() {
 for pid in $pids; do wait "$pid" || true; done
 pids=
}
cleanup() {
 for pid in $pids; do kill "$pid" 2>/dev/null || true; done
 if [ -n "$keep" ]; then mkdir -p "$keep" && cp -R "$results/." "$keep/"; fi
 rm -rf "$results"
}
trap cleanup EXIT
trap 'exit 130' HUP INT TERM
# -count=1: the gate never trusts Go's test cache. The cache ignores files
# outside the module (the clips in ../phase0/clips) and native libraries
# (Mesa, FFmpeg, libplacebo), so a cached "ok" could be stale.
# The whole Go suite builds; in --cpu-only explicit helpers fence GPU and
# local sockets (BEAMPLAY_NO_GPU=1 above).
#
# Two stages (see TESTING.md, "Automated", for the busy and quiet stages):
#  busy:  every package except the quiet ones, plain and race side by side,
#         internal/picture's plain tests split over two processes, and (in
#         --full) the interface suite beside them;
#  quiet: the packages in internal/testenv/quiet_packages.txt (they run
#         real time: render loop, audio clock, console host),
#         plain and race side by side with nothing GPU-heavy beside them,
#         plus every test elsewhere that calls testenv.QuietMachine (it skips
#         itself in the busy stage; tools/quiet_tests.py reads those skips
#         from the busy logs, reruns them here and fails the gate if one did
#         not run). internal/testenv's guard test fails when a test outside
#         the quiet packages waits on wall time without that mark.
# Every test still runs once per pass, and every exit status is checked.
# --cpu-only keeps one plain then one race process: without the GPU there
# is little to gain and its machine is often a sandbox.
#
# PICTURE_SPLIT runs in its own process and is skipped in the main one, so
# together they run every picture test. The names below were balanced on
# 2026-11-25 (about 112 s of the package's 227 s); a renamed test simply runs
# in the main process.
PICTURE_SPLIT='TestDeflickerHugeCaption|TestDeflickerFadesWithoutLeadIn|TestDeflickerFadeTracksSource|TestDeflickerCutsDontPump|TestDeflickerSingleFrameFlash|TestDeflickerSyntheticClip|TestDebandKeepsCeiling'
# -skip applies to every package, so those names must exist only there.
elsewhere=$(grep -rlE --include='*_test.go' --exclude-dir=.cache "func ($PICTURE_SPLIT)\(" . | grep -v '^\./internal/picture/' || true)
if [ -n "$elsewhere" ]; then
 echo "check.sh: PICTURE_SPLIT test names are also defined in: $elsewhere" >&2
 exit 1
fi
quiet_packages=$(sed -n 's/^\(internal\/[^# ]*\)$/.\/\1/p' internal/testenv/quiet_packages.txt)
busy_packages=$(go list ./... | sed 's/^beamplay/./; s/^\.$/./' | while read -r pkg; do
 case " $(echo $quiet_packages) " in *" $pkg "*) ;; *) echo "$pkg" ;; esac
done)
if [ "$mode" = "--full" ]; then
 # UI integration tests use this executable; go build ./... only fills the
 # build cache and would leave those tests skipped (or using an old binary).
 go build -o beamplay ./cmd/beamplay
fi
if [ "$mode" = "--cpu-only" ]; then
 spawn 'Go plain' sh -c 'exec go test -count=1 -json ./... >"$1/plain.jsonl" 2>&1' sh "$results"
 settle
 stage_done 'Go plain'
 spawn 'Go race' sh -c 'exec go test -count=1 -race -json ./... >"$1/race.jsonl" 2>&1' sh "$results"
 settle
 stage_done 'Go race'
else
 export BEAMPLAY_QUIET_LATER=1
 # shellcheck disable=SC2086 # one package per word
 spawn 'Go plain' sh -c 'r=$1 split=$2; shift 2; exec go test -count=1 -json -skip "$split" "$@" >"$r/plain.jsonl" 2>&1' \
  sh "$results" "^($PICTURE_SPLIT)\$" $busy_packages
 spawn 'Go plain, picture part' sh -c 'exec go test -count=1 -json -run "$2" ./internal/picture >"$1/plain-picture.jsonl" 2>&1' \
  sh "$results" "^($PICTURE_SPLIT)\$"
 # shellcheck disable=SC2086
 spawn 'Go race' sh -c 'r=$1; shift; exec go test -count=1 -race -json "$@" >"$r/race.jsonl" 2>&1' sh "$results" $busy_packages
 if [ "$mode" = "--full" ]; then
  # The interface suite needs only the player binary. Its isolated processes
  # are described in tools/ui_suite.py; its output is printed after the Go
  # summary so the two do not interleave.
  spawn interface sh -c 'exec python3 -I tools/ui_suite.py --shards "${BEAMPLAY_UI_SHARDS:-3}" \
   --ids "$1/ui-ids.tsv" --logs "$1" >"$1/ui.log" 2>&1' sh "$results"
 fi
 settle
 unset BEAMPLAY_QUIET_LATER
 stage_done "busy stage$([ "$mode" != "--full" ] || echo ' (with interface)')"
 # One process per pass: the quiet packages, then each package's marked tests.
 quiet_run() { # LOG RACEFLAG BUSY-LOG...
  log=$1 race=$2
  shift 2
  rc=0
  # shellcheck disable=SC2086
  go test -count=1 $race -json $quiet_packages >"$log" 2>&1 || rc=1
  python3 -I tools/quiet_tests.py list "$@" >"$log.list" || rc=1
  while read -r pkg pattern; do
   # shellcheck disable=SC2086
   go test -count=1 $race -json -run "$pattern" "$pkg" >>"$log" 2>&1 || rc=1
  done <"$log.list"
  python3 -I tools/quiet_tests.py check "$@" -- "$log" || rc=1
  return "$rc"
 }
 spawn 'Go plain, quiet stage' quiet_run "$results/plain-quiet.jsonl" '' \
  "$results/plain.jsonl" "$results/plain-picture.jsonl"
 spawn 'Go race, quiet stage' quiet_run "$results/race-quiet.jsonl" -race "$results/race.jsonl"
 settle
 stage_done 'quiet stage'
fi
for name in 'Go plain' 'Go plain, picture part' 'Go race' interface 'Go plain, quiet stage' 'Go race, quiet stage'; do
 if [ ! -f "$results/$name.rc" ]; then
  if [ "$name" = interface ] && [ "$mode" != "--full" ]; then continue; fi
  if [ "$mode" = "--cpu-only" ] && [ "$name" != 'Go plain' ] && [ "$name" != 'Go race' ]; then continue; fi
  echo "check.sh: $name left no exit status" >&2
  result=1
  continue
 fi
 read -r rc secs <"$results/$name.rc"
 printf 'stage %-24s %4s s%s\n' "$name" "$secs" "$([ "$rc" = 0 ] || echo "  (exit $rc)")"
 [ "$rc" = 0 ] || result=1
done
logs=
for log in plain plain-picture plain-quiet race race-quiet; do
 [ ! -f "$results/$log.jsonl" ] || logs="$logs $results/$log.jsonl"
done
# shellcheck disable=SC2086 # temporary paths without spaces
python3 -I scripts/summarize-tests.py $logs || result=1
[ ! -f "$results/ui.log" ] || cat "$results/ui.log"
case "$mode" in
 --cpu-only) what='preflight, formatting, build, vet, plain + race' ;;
 --full) what='preflight, formatting, build, vet, plain + race, interface' ;;
 *) what='preflight, formatting, build, vet, plain + race incl. GPU' ;;
esac
printf '%s elapsed: %s s (%s)%s\n' "${mode:-Go-only}" "$(($(date +%s) - started))" "$what" \
 "$([ "$result" = 0 ] || echo '; FAILED')"
exit "$result"
