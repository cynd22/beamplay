# Missed frames at track switches, 2026-11-08

## Summary

The player's own track-switch code did not delay its render thread in any
headless run: 0 misses in every phase, cold or warm, with or without
the most demanding look. What it did was waste resources. Each subtitle
switch read the whole file again (2.0–2.2 GB, ~17–19 s from the HDD) and
copied the 30 MB of fonts onto the Go heap, and a newer press cancelled the
read in flight and started over. That is fixed: the file is read once, on
the first switch, at idle I/O priority and nice 19, and every later switch
builds from memory in ~40 ms.

The observed misses at A/S presses line up with KWin's own flip gaps and
with KWin's render time going up as the UI's bar/toast surfaces appear. The
player is not the obvious cause there. That part is a guess until the
on-screen check below is run (bare player, no UI).

## Field data

Session letters are local labels for the retained measurements.

Session A from `~/.local/state/beamplay/logs/` against
the DP-1 KWin performance CSV (tools/kwin_join.py plus a per-frame
window script):

| t (s) | our misses | KWin at that time | player events nearby |
|---|---|---|---|
| 0.0–0.22 | 9 | flip gaps of 3 and 2 vblanks; our `slow_refresh` acquire 19–21 ms at msc 0 | window mapping, beam off ("warming up") |
| 5.22 | +6 | flip gap of 5 vblanks at 4.954; render 1.27 → 2.2 ms from 5.22 on | first `audio_track` (0→1, 6→2 ch) |
| 7.08, 8.08 | +1, +1 | gap of 2 at 7.075 | ~2.5–3 s later: the bar's `HIDE_MS` / toast `TOAST_MS` |
| 14.08 | +6 | gap of 5 vblanks at 13.671 | no player event at all |
| 24.80 | +5 | gap of 6 vblanks at 24.800 | second `audio_track` |
| 25.8, 27.8 | +3, +1 | | ~3 s later |

Session B contained 14 audio and 7 subtitle
switches, all on a warm cache, and had **0 misses after the first second**.
In three further sessions, every miss after startup that kwin_join
classifies is "kwin skipped", "kwin late" or "kwin flipped without our
frame", and the last of these comes with KWin's predicted render time
jumping to 5–20 ms. A and S are bar keys in the UI (`overlay.py`: the bar
shows on any bar key and hides after `HIDE_MS` = 2.5 s; the toast lasts
`TOAST_MS` = 3 s). The 14.08 cluster has no player event, which fits a
UI-side cause (a mouse move or another bar key) better than a player one.
The field logs have no per-event timestamps, so this alignment holds only
to about 0.3 s.

## Headless measurement

`beamplay/internal/player/switch_timing_test.go` is opt-in
(`BEAMPLAY_SWITCH_FILE`). It runs the real picture owner (`r.picture`:
decoder, libplacebo picture pass, subtitle switcher, audio pump and
decoders with a null device) on an offscreen device. A stand-in render
thread runs at SCHED_RR 20, as `play`'s does, and calls `d.Refresh` into an
offscreen 4K target every 1/240 s, paced by `clock_nanosleep` instead of
compositor feedback. Per phase it reports: lateness, refresh time,
GPU-object lock wait, whether the previous refresh's GPU work was still
running one refresh later, pictures more than 2 frames late, Go GC pauses
and scheduling latency (runtime/metrics), peak live heap, Go allocations,
and bytes read (`/proc/self/io`). COLD=1 evicts the file from the page
cache (`POSIX_FADV_DONTNEED`) before each switch. Files: TV episodes
from an HDD using mq-deadline, 2.0–2.2 GB each,
1080p h264, 3 audio tracks, 13 ASS tracks + 1 PGS, 35 fonts (30 MB).

Before (old code), per switch:

| case | switch time | read | Go alloc | GC cycles | heap peak | misses | worst refresh |
|---|---|---|---|---|---|---|---|
| S, warm (ep 01) | 205–294 ms | 2091 MB (page cache) | 28–31 MB | 1–2 | 38 → 66 MB | 0 | 1.49 ms (1.38 ms lock wait, once) |
| S, cold (ep 03) | 17.8 s, 17.7 s | 2025 MB from disk | 29–30 MB | 0–3 | 66 MB | 0 | 0.38 ms |
| A, warm | 30–52 ms | 42–47 MB | 0.1 MB | 0 | — | 0 | 0.24 ms |
| A, cold | 431–481 ms | 57 MB from disk | 0.2 MB | 0–1 | — | 0 | 3.58 ms (3.49 ms lock wait)* |
| S/A with the royale-strong look | as above | as above | as above | as above | 63–65 MB | 0 | 0.27 ms |

\* Lock waits of 2.2–3.9 ms also show up in plain playback phases and at
startup, so they are not caused by the audio switch. They come from the
picture owner holding the shared GPU-object lock (startup: the first
subtitle overlay). They are a real risk with ~4.2 ms per refresh, but
they're outside this investigation.

The video decoder never fell behind, even during the cold 17 s read on
the same HDD (0 pictures >2 frames late). GC pauses stayed ≤0.08 ms and
scheduler latency p99 ≤0.03 ms throughout. The GPU never fell a refresh
behind.

After (cached subtitle loading), same harness:

| case | switch time | read | Go alloc | GC cycles | heap peak | misses |
|---|---|---|---|---|---|---|
| first S, cold (ep 04) | 19.3 s (2203 MB, 115 MB/s as before) | | 31 MB once | 1 | 59 MB | 0 |
| later S, cold cache evicted again | 39 ms, 44 ms | 15 MB (the decoder's own reads) | 0.9–1.8 MB | 0 | 41 MB | 0 |
| first S, warm, with the look (ep 01) | 258 ms | 2091 MB | 28 MB once | 2 | 35 MB | 0 |
| later S, warm, with the look | 44, 45 ms; off 4 ms | 6–7 MB (the decoder) | 0.3 MB | 0 | 36 MB | 0 |
| A (unchanged) | 27–43 ms warm, 449–502 ms cold | 43–64 MB | 0.2 MB | 0 | — | 0 |

## What changed

- `media.SubtitleCache` (C: `bp_sub_cache_*`): one demux pass keeps every
  text subtitle stream (ASS and the FFmpeg-converted SRT/WebVTT/mov_text).
  Each stream's events are recorded exactly as `feed_subtitle` hands them to
  a sink, with its header. The demuxer closes once the file is read.
  Replaying the events into a renderer is read-only.
- `subs.ReadTracks` / `subs.LoadCached`: the read, plus a renderer built
  from it with the cached fonts. No file I/O, no font copy.
- `player.trackStore`: the switcher's single shared read. It starts on the
  first switch and runs under the switcher's ctx, not the request's, so
  a superseded press doesn't restart it. It is freed after the last
  loader.
- `lowerWorkerPriority`: the reader and the loaders lock their goroutine
  to its thread for good and set IOPRIO_CLASS_IDLE and nice 19 on it. The
  thread exits with the goroutine, so the priority never reaches another
  goroutine.
- The render thread, the picture owner's per-frame path and the audio
  switch are unchanged. The launch-time `--sub-track` path
  (`chooseSubtitles` → `LoadTrack`) is unchanged too.

Memory cost: the events of every text track stay in C memory while the
file plays: 1.0 MB for the 13 ASS tracks of episode 01 (logged as
`event=subtitle_tracks_read ms=… bytes=…` when the read finishes). The
30 MB font copy also stays, once per file, for as long as the switcher
lives.

Tests: `TestReadTracksMatchesLoadTrack` checks that every fixture track
(ASS, SRT, ASS) gives LoadTrack's events and drawing at six times, works
with the file deleted, gets no duplicates from the live demux afterwards,
and allocates <64 KB per load (LoadTrack: >600 KB). Also
`TestReadTracksHonoursCancel`, and `TestTrackStoreReadsOnceAtIdlePriority`
(one read for four gets, reader thread I/O class idle and nice 19, the
caller's thread untouched, a superseded get returns at once, close after
cancel). `TestSubSwitcherReadsTheFileOnce` runs the production switcher:
the first switch reads the file, then three more switches work with the
file deleted.

## Known vs. guessed

- Known (measured): the switch code doesn't delay the player's render
  thread, its GPU work or the decoder. Each S used to cost a whole-file
  read and a 30 MB allocation, and now only the first one does.
- Known (field logs): misses at presses coincide with KWin flip gaps.
  Warm-cache switching without UI-side activity (session B) produced none.
- Guessed: the UI's layer-shell bar/toast mapping (and unmapping ~3 s
  later) makes KWin stall or mispredict. It fits the timing (press, then
  ~2.5–3 s later) and the KWin render-time step. Not tested: it needs a
  window.
- Tried and dropped: passive KWin frame statistics during a 20 s cold
  `cat` of an episode, normal vs. `ionice -c3`. One normal-priority run
  had a 20.9 ms KWin render, but the desktop's own frame rate changed
  between runs (the screen content wasn't controlled), so it doesn't
  separate anything.
- Not fixed: the ~9 misses in the first 0.22 s of every start (window
  mapping; KWin gaps; our acquire waits 20 ms). The beam is off then and it
  touches the present path, so it's out of scope here.

## Proposed on-screen check (one short session, beam off)

It separates the player's switch from the UI's overlay. Run the bare player
(no UI, so no bar or toast), with the beam left **off** (don't press B):
misses are counted the same with the beam off, and nothing strobes. It lasts
~70 s and quits itself; Esc quits it early. From `beamplay/`, after `.
./scripts/env.sh && go build -o beamplay ./cmd/beamplay && mkdir -p logs`:

    ./beamplay play --control $XDG_RUNTIME_DIR/bp-probe.sock --fullscreen --output DP-1 --start 134.8 --sub-track 8 --audio-track 0 --timing-log ./logs/switch-bare.jsonl "<episode.mkv>"

then, in a second terminal, within a few seconds:

    python3 -I tools/track_switch_probe.py $XDG_RUNTIME_DIR/bp-probe.sock > logs/switch-bare.probe.txt

Read back with `python3 -I tools/kwin_join.py logs/switch-bare.jsonl` and
the probe's `mono_ns` times (same clock as `feedback.TimestampNS`).
Expected if this report is right: no miss cluster within ~0.5 s of the
seven switches, beyond KWin's usual 1–2 a minute. If there are clusters
here, the player side is implicated after all; retain the log for investigation.
