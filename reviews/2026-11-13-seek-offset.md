# Audio offset after a seek — 2026-11-13

**Implementation follow-up:** a restart alignment fix was added;
see the final section. The investigation below describes the old behaviour
before that fix, including its original fix-pending conclusion.

The restart path can leave audio permanently late: it chooses the first audio
sample using the clock **before** it does a synchronous seek and refills the
queue. The picture keeps running during that work. A fake-clock test proves
that 200 ms of seek work leaves 200 ms of lag for the next ten simulated seconds,
for both backward and forward seeks. A second test proves that discarded
preroll can exhaust the 16-block allowance and resume an empty stream.

These are confirmed code behaviours, not proof that they account for every
millisecond in the reference logs. No production fix is made: the logs do not
record seek/refill duration, queue depth or first audible sample. A complete
restart fix needs to align the first queued sample with the current clock after
preparation, and keep audio unavailable until PCM exists. Merely delaying Resume
or removing the work limit does not solve the stale target.

## What the retained logs actually measure

`offset_s` is video minus estimated audible audio, in seconds. Positive means
sound is late. It is estimated from queued-end PTS minus SDL's software queue
and one backend buffer, plus the saved device offset
(`beamplay/internal/audio/pump.go:301`, `audio.go:162-178`). It is not a microphone
measurement. The first offset can be zero by construction, even with no queued
sound. Do not use that row as proof that lip sync was initially correct.

Read the 20 retained `player-*.log` files under
`~/.local/state/beamplay/logs/` line by line, parsing only `av_sync` JSON rows.
Also inspected the older stderr/text logs under
`beamplay/logs/`; six KMS stderr sessions contain
A/V rows but no generation boundaries. Inspected timing JSONL row samples and
their writer (`beamplay/cmd/beamplay/present_log.go:35-75`): they record presents,
plans and display state, but no A/V offset. The large timing files cannot fill
in missing audio measurements. No whole timing file was loaded into memory.

There are **69 `seek_or_load` boundaries** across nine retained player sessions.
**31 are explicitly shader switches**, identified by `event=look generation=N`;
two are explicitly in-place file loads (sessions A and C, generation 2).
The other 36 are position changes without a matching look/load event;
several happened while paused. The generation alone does not mean a user seek:
`look.go:160-162` restarts the same seek path.

The requested ten-second before/after curves **cannot be reconstructed**:
`av_log.go:12,76` logs every 30 seconds, plus state boundaries. Appendix A gives
every boundary and all available valid measurements in each ten-second window.
An absent measurement is not zero; invalid boundary rows encode zero on purpose
(`av_log.go:90-100`). No values were interpolated.

### Representative steps and persistence

Values below are milliseconds. `t` is seconds since the boundary; the pre row
is the nearest valid row in the preceding generation, even when outside 10 s.
The first routine row is usually 30 s after the first available row, not 30 s
after the request. A reset-to-zero row is listed separately from the measured
before/after difference.

| Session / generation | Event | Before @ t | First valid @ t | First routine @ t | Later evidence |
|---|---|---:|---:|---:|---|
| Session A / 2 | file load to 0 | +70.0 @ −5.3 | +1.0 @ +0.02 | +6.2 @ +30.0 | Different file; offset decreases |
| Session D / 4 | backward ≈10 s | 0.0 @ −2.1 | 0.0 @ +0.33 | +198.4 @ +30.3 | Session ends before another routine row |
| Session E / 2 | shader switch | +203.2 @ −14.2 | 0.0 @ +0.19 | +136.0 @ +30.2 | Settled offset decreases ≈67 ms |
| Session E / 3 | shader switch | +136.0 @ −10.8 | 0.0 @ +0.40 | +312.9 @ +30.4 | Next 297.4, 303.4, 310.0; +358.7 after another 2910 s |
| Session F / 13 | shader switch | 0.0 @ −0.7 | 0.0 @ +0.30 | +197.8 @ +30.3 | Next 204.3, 209.5, 215.5; +213.9 after another 1170 s |
| Session I / 4 | backward ≈10 s | 0.0 @ −0.3 | 0.0 @ +0.58 | +225.5 @ +30.6 | Next 211.0, 217.1, 222.4; +224.1 after another 210 s |
| Session I / 7 | backward ≈10 s | 0.0 @ −15.3 | 0.0 @ +0.36 | +112.7 @ +30.4 | +118.0 at +60.4 s |
| Session I / 10 | backward ≈10 s | 0.0 @ −10.1 | 0.0 @ +0.84 | +227.3 @ +30.8 | Next 233.6, 239.8, 245.9; +281.8 after another 2670 s |

The large offsets do **not** decay toward zero over the retained uninterrupted
segments. Small oscillations of roughly 21 ms and slow drift sit on top of them.
For example +312.9→+297.4 is part of a repeating sawtooth, not evidence of recovery.
Actual measured before/after changes can be negative (shader generation 2 above),
although the offset relative to the apparent zero at restart is usually positive.

The three settled backward seeks above have about the same distance but leave
113–227 ms. Distance alone does not determine the step. Retained forward seeks
are closely spaced and/or followed by pause before a routine sample, so they do
not establish a direction effect. Shader switches, startup and resume also show
this pattern: e.g. Session E starts at 0 then +203 ms; its later resume,
without a new generation, starts at 0 then +115 ms. The problem is broader than
user seeks and is consistent with audio restart work.

## Seek and restart path

1. Socket seeks set `SeekSeconds` and increment `SeekGeneration`
   (`player/control_loop.go:600-610`); keyboard seeks do the same through the model.
2. `native_run.go:496-512` resets the video anchor and tells the picture worker
   to seek. The worker flushes/seeks FFmpeg (`native_picture.go:361-367`).
3. Video waits for the first picture, anchors at the greater of the requested
   position and first frame PTS, then runs from present feedback
   (`native_run.go:515-547,581-585`). `handOff` sends audio that clock, paused
   until that first picture (`native_run.go:608-613`).
4. The audio owner samples and extrapolates the mailbox once
   (`audio/playback.go:448-458`), then calls `pump.step` at line 484. Seek,
   queue fill and resume happen after that sample.
5. A changed generation pauses and clears the stream, chooses target = sampled
   clock + backend latency × speed − device offset, seeks, and trims earlier
   PCM (`audio/pump.go:204-283`). The C decoder seeks backward in the container
   and flushes the codec (`audio/shim.c:130-135`), so preroll is expected.
6. After at most 16 Next calls, even discarded blocks, audio resumes and is
   reported ready (`pump.go:243,262-264,284-302`). The target is not advanced to
   account for time spent preparing it. Free-run keeps the nominal speed, so
   this initial deficit persists (`pump.go:294-295`).

## Hypotheses, status and discriminators

| Hypothesis | Evidence for / against | Status and confirming test |
|---|---|---|
| Clock sampled before seek/refill leaves audio late | Correct order in production; first-row zero then positive offset; also applies to startup/resume/look. Logs contain no work durations, so magnitude is unassigned. | **Confirmed by fake-clock test as a mechanism; supported by logs as the cause.** `TestSeekOffsetWorkAfterClockSample` injects 200 ms of seek work, measures independent consumed PCM, and finds +200 ms for ten seconds at targets 90, 110 and 160 from 100. To attribute real offsets, record clock at entry, after Seek, first PCM queued and Resume. |
| 16-call preroll bound starts audio before PCM exists | Trimmed blocks consume the allowance; Resume/Ready have no queue check. Actual preroll lengths are absent from logs. | **Confirmed by fake-sink test as a mechanism; contribution to real logs unknown.** `TestSeekOffsetPrerollResumesEmptyQueue` returns one second of preroll: first step queues zero frames, resumes and reports ready/zero offset; +20 ms remains after ten seconds of immediate decode with 10 ms ticks. Record discarded blocks, queue depth and ticks until first PCM to confirm in real use. |
| SDL/PipeWire queue estimate misses downstream latency after Clear | Latency is explicitly estimated, backend reports only one buffer, no capture validates it. Fake sink has ideal accounting and still reproduces the fault, so this is not needed to explain the mechanism. | **Guess / unresolved additional contribution.** Timestamp first emitted PCM and compare physical A/V capture or acoustic loopback with estimate; dummy SDL cannot settle this. |
| Block PTS rounding / sub-10 ms overlap causes the large step | Free-run deliberately avoids tiny trims; at the anchor a sub-10 ms overlap can survive. Container PTS is used for queuedEnd. Neither explains 100–313 ms alone without a larger gap or expensive preroll. | **Possible small contribution, unsupported as main cause.** Feed exact sample counts with rounded PTS into the sink and compare accumulated PCM position against PTS; preserve the existing anti-crackle policy. |
| Slow oscillator/rate drift or beam toggle is the step | The drift investigation measures tens of ms/hour, far too slow for hundreds of ms in ≤30 s. Beam state is absent from audio clock handoff. Shader switches do trigger re-seeks. | **Disfavoured as step cause.** The audio drift-correction implementation's slow corrector intentionally preserves the restart baseline, so it does not solve restart offset. |

Do not replace the missing work-duration measurement with an assumed 200 ms:
that is an injected test input. Do not re-seek repeatedly against a moving clock
without a convergence bound. A fix could prepare/trim audio before committing
the shared start, or refresh the clock and trim prepared PCM before resuming;
it needs tests for changing generation and pause during that preparation.

## Change and verification

Added only `beamplay/internal/audio/seek_offset_test.go` (tests at lines 26 and
66). They deliberately characterize the current defect, and say to change their
assertions to alignment when restart is fixed. No production playback, defaults,
UI, display or safety invariant changed. No real audio device was opened.

Commands, from the repository root:

```text
cd beamplay && . ./scripts/env.sh && go test ./internal/audio -run TestSeekOffset -v -count=1
TestSeekOffsetWorkAfterClockSample/target90: initial 0.000000 s; after 10 s 0.200000 s
TestSeekOffsetWorkAfterClockSample/target110: initial 0.000000 s; after 10 s 0.200000 s
TestSeekOffsetWorkAfterClockSample/target160: initial 0.000000 s; after 10 s 0.200000 s
TestSeekOffsetPrerollResumesEmptyQueue: empty resumed queue initially; after 10 s 0.020000 s
PASS; ok beamplay/internal/audio 0.029s
```

The first full `go test ./internal/audio -count=1` failed because the checkout
used lacked ignored `phase0/clips/t2_checker_1px.png` (existing test at
`playback_test.go:407`). That one synthetic PNG was copied in from another
checkout's ignored fixture folder; it is not committed.

The rerun passed:

```text
cd beamplay && . ./scripts/env.sh && go test ./internal/audio -count=1
ok  beamplay/internal/audio  2.989s
```

`internal/audio/main_test.go` forces SDL's dummy driver for the entire package.
The new tests use only fake PCM/sink/time; they take no real time sleeps. No
whole-repo check was run for this report; heavy checks run once before merge.

## Listening confirmation

During ordinary playback, listen to a dialogue passage, press Left once
(back 10 seconds), then listen to the repeated passage for ten seconds. The
single question is whether sound shifts later relative to mouths and stays
there. That confirms the symptom by ear, not its implementation cause; do not
judge it from the first near-zero log row. Nothing needs to be played now.

The investigation reproduced persistent lag from audio restart work and an
empty-queue preroll start. Retained logs show 113–313 ms offsets after seeks
and shader switches, with no decay toward zero. The implementation follow-up
below records the fix and its validation.

## Appendix A: every retained generation boundary

Sessions A–I identify the nine retained logs; `line` locates the
request boundary in the corresponding local file. All times are elapsed seconds, all offsets ms.
`x@t` means offset x at t seconds from the boundary. Ten-second windows are
restricted to the immediately preceding/new generation. Multiple rows show
min…max and count. “Later” is the first routine valid sample in the new
generation, potentially after a pause/resume; its relative time is explicit.
`—` means no measurement. `position` means no matching look/load event; it does
not assert a direction. `P` means the request happened while paused.

| Session | Gen / line | t / target (s) | Kind | −10…0 s | 0…10 s | Later |
|---|---|---|---|---|---|---|
| Session A | 2 / 204 | 156.306 / 0.000 | load | +70.0@-5.30 | +1.0@+0.01 | +6.2@+30.02 |
| Session B | 2 / 35 | 2.949 / 0.000 | position | +0.0@-1.85 | +0.0…+1.0 (2) | +32.5@+35.49 |
| Session B | 3 / 215 | 172.809 / 157.672 | position | — | +0.0@+0.21 | — |
| Session B | 4 / 218 | 173.588 / 148.275 | position | +0.0@-0.57 | +0.0@+0.08 | — |
| Session B | 5 / 222 | 174.974 / 139.625 | position | +0.0@-1.30 | +0.0@+0.14 | — |
| Session C | 2 / 1406 | 1311.439 / 0.000 | load | +87.7@-6.12 | +1.0@+0.01 | — |
| Session C | 3 / 1418 | 1317.663 / 16.223 | position | +1.0@-6.21 | -0.0@+0.06 | — |
| Session C | 4 / 1420 | 1317.984 / 26.488 | position | -0.0@-0.26 | -0.0@+0.07 | — |
| Session C | 5 / 1422 | 1318.336 / 36.819 | position | -0.0@-0.28 | +0.0@+0.20 | — |
| Session C | 6 / 1425 | 1318.610 / 46.903 | position | +0.0@-0.08 | — | — |
| Session C | 7 / 1426 | 1318.817 / 46.903 | position | — | — | — |
| Session C | 8 / 1427 | 1318.974 / 46.903 | position | — | +0.0@+0.32 | — |
| Session C | 9 / 1430 | 1319.647 / 57.277 | position | +0.0@-0.35 | — | — |
| Session C | 10 / 1431 | 1319.968 / 57.277 | position | — | — | — |
| Session C | 11 / 1432 | 1320.203 / 57.277 | position | — | — | — |
| Session C | 12 / 1433 | 1320.385 / 57.277 | position | — | +0.0@+0.52 | — |
| Session C | 13 / 1437 | 1321.482 / 67.895 | position | +0.0@-0.58 | +0.0@+0.18 | — |
| Session C | 14 / 1439 | 1321.678 / 77.922 | position | +0.0@-0.01 | +0.0@+0.24 | — |
| Session C | 15 / 1441 | 1321.950 / 87.999 | position | +0.0@-0.04 | +0.0@+0.38 | +49.8@+256.54 |
| Session C | 16 / 2091 | 1935.281 / 476.147 | look | — | +0.0@+0.26 | — |
| Session C | 17 / 2098 | 1936.643 / 477.285 | look | +0.0@-1.10 | +1.0@+0.04 | — |
| Session C | 18 / 2106 | 1938.104 / 478.732 | look | +1.0@-1.42 | +0.0@+0.15 | — |
| Session C | 19 / 2112 | 1938.800 / 479.316 | look | +0.0@-0.55 | +0.0@+0.19 | +7.3@+30.19 |
| Session D | 1 / 41 | 7.367 / 0.517 | look P | +4.3@-6.34 | — | — |
| Session D | 2 / 48 | 8.316 / 0.542 | look P | — | — | — |
| Session D | 3 / 53 | 8.814 / 0.542 | look P | — | +0.0@+2.29 | — |
| Session D | 4 / 165 | 109.253 / 17.511 | position | +0.0@-2.10 | +0.0@+0.33 | +198.4@+30.33 |
| Session E | 2 / 82 | 45.292 / 103.996 | look | — | +0.0@+0.19 | +136.0@+30.19 |
| Session E | 3 / 130 | 86.304 / 144.886 | look | — | +0.0@+0.40 | +312.9@+30.40 |
| Session F | 1 / 33 | 179.726 / 59.818 | look | — | +0.0@+0.06 | — |
| Session F | 2 / 39 | 180.783 / 60.865 | look | +0.0@-1.00 | -0.0@+0.03 | — |
| Session F | 3 / 44 | 182.739 / 62.821 | look | -0.0@-1.93 | +0.0@+0.09 | — |
| Session F | 4 / 49 | 183.143 / 63.163 | look | +0.0@-0.31 | +0.0@+0.11 | — |
| Session F | 5 / 54 | 184.488 / 64.431 | look | +0.0@-1.24 | +0.0@+0.16 | — |
| Session F | 6 / 61 | 185.447 / 65.244 | look | +0.0@-0.80 | +0.0@+0.18 | — |
| Session F | 7 / 66 | 188.401 / 68.047 | look | +0.0@-2.77 | +0.0@+0.03 | — |
| Session F | 8 / 72 | 189.030 / 68.664 | look | +0.0@-0.60 | +0.0@+0.05 | — |
| Session F | 9 / 78 | 190.329 / 69.941 | look | +0.0@-1.25 | +0.0@+0.11 | — |
| Session F | 10 / 84 | 190.889 / 70.395 | look | +0.0@-0.45 | +0.0@+0.12 | — |
| Session F | 11 / 90 | 193.331 / 72.727 | look | +0.0@-2.32 | +0.0@+0.23 | — |
| Session F | 12 / 96 | 194.787 / 73.970 | look | +0.0@-1.22 | +0.0@+0.29 | — |
| Session F | 13 / 102 | 195.747 / 74.670 | look | +0.0@-0.67 | +0.0@+0.30 | +197.8@+30.30 |
| Session G | 2 / 25 | 3.225 / 0.000 | position | +0.0@-1.95 | +1.0@+0.05 | — |
| Session H | 2 / 26 | 2.894 / 266.426 | position P | +0.0@-1.20 | — | — |
| Session H | 3 / 27 | 3.255 / 256.433 | position P | — | — | — |
| Session H | 4 / 28 | 3.432 / 256.433 | position P | — | — | — |
| Session H | 5 / 31 | 4.463 / 246.465 | position P | — | — | — |
| Session H | 6 / 32 | 5.090 / 236.496 | position P | — | — | — |
| Session H | 7 / 33 | 5.824 / 226.528 | position P | — | — | — |
| Session H | 8 / 36 | 37.108 / 226.560 | look P | — | — | — |
| Session H | 9 / 42 | 37.819 / 226.560 | look P | — | — | — |
| Session H | 10 / 46 | 40.178 / 226.560 | look P | — | +0.0@+0.61 | — |
| Session H | 11 / 52 | 41.731 / 227.511 | look | +0.0@-0.94 | +0.6@+0.06 | — |
| Session H | 12 / 58 | 47.228 / 230.047 | look P | +0.6@-5.44 | — | — |
| Session H | 13 / 62 | 48.248 / 230.063 | look P | — | — | — |
| Session H | 14 / 66 | 48.884 / 230.063 | look P | — | — | — |
| Session H | 15 / 70 | 49.369 / 230.063 | look P | — | — | — |
| Session H | 16 / 74 | 49.878 / 230.063 | look P | — | — | — |
| Session H | 17 / 81 | 493.062 / 220.063 | position P | — | — | — |
| Session H | 18 / 82 | 494.049 / 210.095 | position P | — | — | +70.0@+52.45 |
| Session I | 2 / 31 | 99.025 / 585.541 | position | — | +0.0@+0.30 | — |
| Session I | 3 / 33 | 99.588 / 575.810 | position | +0.0@-0.26 | +0.0@+0.55 | — |
| Session I | 4 / 35 | 100.435 / 566.121 | position | +0.0@-0.30 | +0.0@+0.57 | +225.5@+30.57 |
| Session I | 5 / 45 | 341.889 / 797.273 | position | +224.1@-0.87 | +0.0@+0.51 | — |
| Session I | 6 / 47 | 342.764 / 787.667 | position | +0.0@-0.37 | +0.0@+0.87 | — |
| Session I | 7 / 50 | 358.921 / 793.011 | position | — | +0.0@+0.36 | +112.7@+30.36 |
| Session I | 8 / 54 | 440.554 / 864.398 | position | — | +0.0@+0.99 | — |
| Session I | 9 / 56 | 450.006 / 862.876 | position | +0.0@-8.46 | +0.0@+0.84 | — |
| Session I | 10 / 59 | 460.918 / 862.985 | position | — | +0.0@+0.84 | +227.3@+30.84 |


## Implementation follow-up, 2026-11-13

The restart fix incorporates the slow audio drift controller.

Restart PCM now stays on the audio owner while the device is paused
(`beamplay/internal/audio/restart.go`). The decoder seeks once. Preparation does
at most 16 decode/check iterations per owner tick, retains needed PCM across
ticks, and trims expired preroll against a fresh mailbox clock. It waits for
future track audio to become due and never resumes an empty prepared buffer.
A pause or newer seek generation cancels the old preparation before resume.
EOF with no PCM remains silent; a later seek can restart it normally.

Once enough PCM exists, it is copied to SDL and checked against the fresh clock
again. If the queue submission itself stalled enough to leave more than 5 ms
of estimated error, it clears that still-paused queue and continues preparing
without another decoder seek. After ten failed alignment checks it now
resumes with the currently trimmed queue and logs `aligned=false`, so broken
timestamps cannot silently hold the restart forever. Aligned restarts log
`aligned=true`. Each new restart gets a fresh retry count. The initial 200 ms
fake seek-work cases now leave about 0–0.009 ms of offset, unchanged after ten
simulated seconds, at unity and film speed, for backward, forward and same-time
(shader-style) seeks. These tests measure consumed fake samples independently
of the reported offset. They do not measure real acoustic delay.

All new trimming, queue clearing and retry logic is confined to restart
preparation. After resume, the prepared blocks are freed and this path is no
longer entered. Steady free-run keeps its existing sub-10 ms overlap policy and
the merged slow drift controller. There is no new fast resampling or periodic
sample removal/insertion, and no new per-refresh work.

Each successful resume logs `event=audio_restart`, generation, restart count,
`work_ms`, `aligned` and immediate estimated `offset_s`. Work is elapsed wall time from
starting the anchor through resume, including preroll ticks or waiting for late
track audio, rather than CPU time. The existing input-owner A/V logger also
samples once two seconds after each successful restart, then every 30 seconds;
JSON `restarts` correlates these samples with the restart line.

Regression cases cover long preroll, decode/seek work, a newer clock arriving
while the actual audio owner is blocked in Seek, pause or seek during Seek or
queue submission, back-to-back seeks, seeking while paused, future audio, EOF
and seeking back, and replacing pending preparation with a silent file. The
real-decoder track-switch test now checks its first sample against the clock
at resume rather than the request time. Focused player logging tests check the
early sample and later 30-second cadence, including a resume without a new
seek generation. Validation passed: `go build ./...`; `go vet ./internal/audio
./internal/player`; `go test ./internal/audio -count=1` (17.215 s);
`go test -race ./internal/audio -count=1` (176.139 s); and
`go test ./internal/player -run TestAVLog -count=1` (0.067 s).
The full repository gate runs once before merge.

Real SDL/PipeWire/acoustic alignment remains unmeasured. During ordinary
playback after merging, listen to a dialogue passage, press Left once, and hear
the repeat: mouths and sound should stay together instead of sound remaining
late. Read the restart line and two-second sample from that normal session.
No playback, window or real sound device was used to implement this fix.


## What changes during playback

After Left or a shader switch, there may now be a short silence while audio
catches up, instead of sound that stays late. The checker's **guess is 0.1–0.3 s**:
the audio decoder may have to catch up from an earlier keyframe, with at most
16 preparation iterations per 10 ms owner tick. This is not a measured delay
on the measured files. The new `work_ms` field will show the actual elapsed
restart time, including waiting between ticks. A possible follow-up is a time
budget per tick instead of a block count.

The follow-up allows 2 ms of clock-read jitter when holding future PCM; the
5 ms commit check remains. Failed submissions no longer inflate `QueuedFrames`.
Segment-recording tests cover the real 250 ms queue, gaps in block timestamps,
repeated Left requests for two seconds, and jittered clock reads. A fake with
persistently inconsistent timestamps resumes after ten failed checks (90 ms
between the first and tenth in that model), logs `aligned=false`, and counts
only the final queue. That fallback may have a nonzero offset; it prefers
available sound to indefinite silence on broken timestamps. The real-decoder
track-switch fixture resumes in 20 ms, under its restored 50 ms bound; neither
figure predicts seek latency in real files. All changes apply only while the
device is paused at restart; steady playback's sample and rate policy is unchanged.

## Follow-up: the startup offset and beam enable (2026-11-13)

**The supplied startup log does not establish a beam-induced clock step.**
Positive `offset_s` means video time minus estimated audible audio time: sound
is late if the estimate represents the output. The retained run first reports
+0.157 ms, then +80.527 ms two seconds later, and +85.038 ms after another
30 seconds. No acoustic measurement establishes the physical offset.

Between those first two valid rows, wall time advances 2.000269013 s, video
advances 2.001243376 s, and estimated sound advances only 1.920874124 s.
At the later planned speed (1.0009755), video minus expected wall advance is
**−0.977 ms**, whereas the offset change is **+80.369 ms**. Thus the rows do
not show a net +80 ms video jump. Shorter opposing clock excursions cannot
be excluded by two samples, nor can an audio underrun or queue-estimate error.

### Clock transitions checked in code

- `native_run.go:advance` integrates elapsed time before hardware timing
  qualifies, then target-refresh differences multiplied by playback speed.
  The first nonzero target still uses elapsed time; it does not replace
  media time with an absolute refresh-grid time. A beam-capable plan's speed
  is already used with the beam off. The measured panel rate refines that
  speed regardless of B. The ratio change in this run is only about 16 ppm,
  around 0.032 ms over two seconds, not 80 ms.
- B, miss-burst withdrawal and re-enabling affect the light pass, not
  `advance`, `rotate` or `handOff`. There is no fixed two-film-frame hold,
  drop or re-phase attached to B, and no clock step with a fixed size/sign
  or a size selected by the beam's cadence phase. `rotate` samples due
  pictures on tube cycles and may keep the previous picture when no new
  picture is ready; that does not re-anchor the media clock. A bad target
  sequence could still move the clock; the old log cannot identify one.
- Leaving fullscreen **pauses** as well as withdrawing the beam
  (`fullscreen.go:leaveFullscreen`). Hardware timing requalifies on return
  (`present/display.go:setAway`); audio is cleared on pause and freshly
  aligned when playback resumes. Ordinary pause/resume takes that same
  audio restart path without a new seek generation.
- A shader/source switch increments the seek generation
  (`look.go:applyLook`), even when its cadence stays the same. The new plan
  and first picture are adopted together in `rotate`; the clock sent to
  audio stays paused until that picture. Audio then uses the existing
  fresh-clock restart alignment. A cadence-changing switch does not rely
  on B to realign sound.

The paced fake-display test (`TestNativeRunBeamAudioClock`) uses the real
render loop, picture decoder and audio owner with a silent, ideal queue.
It starts beam-off, qualifies timing, enables the beam with B, samples two
seconds later, then tests B off/on. It cannot reproduce PipeWire buffering,
physical output latency or the original file's AAC timestamps.

### Discriminators added, without changing playback

`TestOffsetStepDiscriminators` consumes timestamped PCM segments independently
of the queue-end estimate. A synthetic ±80 ms video step leaves a real ±80 ms
offset for ten seconds; an empty queue leaves a real +80 ms deficit for ten
seconds. A +80 ms timestamp gap inside the queued audio instead moves the
estimate −80 ms while the earlier, still-playing PCM remains aligned. These
are separate mechanisms, not attribution of the retained run.

New `audio_offset_step` JSON rows appear on the **audio owner** when the
estimated offset moves at least 30 ms from its restart/last-step baseline.
They report video and estimated-audio advancement, clock advancement minus
wall time integrated at planned speed, empty-queue observations, largest owner
tick, queue depth before/after refill, backend latency, queued sample duration
and surviving timestamp gaps. `av_sync` also records beam on/off boundaries.
No work was added to the render thread and no sample handling was changed.

A row with clock-minus-wall near +80 ms would support a video clock step;
near zero with an empty queue and long owner tick would support starvation;
a timestamp gap accounting for the estimate change would support timestamp
accounting. Empty queue observations are clues, not proof of acoustic dropout:
SDL/backend buffering is still estimated. If none explains the step, physical
output timing remains unmeasured; do not add a B-triggered audio restart on
that evidence alone.

### Drift correction and history

Zero correction/error is expected here: correction skips 30 s, averages the
next 30 s to establish a baseline, and needs a further 30 s window to make its
first correction. The run lasts 187 s but no uninterrupted restart interval
reaches 60 s. Restarts reset settling/baseline/error, **not** a learned rate.
The 6 ppm-per-30 s limit is therefore never reached. A static startup offset
would be absorbed into the baseline even in a long uninterrupted run.

The project history dates the media integration to 2026-10-12, and the
intentional free-run/no-small-overlap-trim policy to 2026-11-06.
Free-run explains why an underrun or clock step can persist; it does not prove
when this particular startup deficit began. No introducing commit is known.
This follow-up adds diagnostics only: what the viewer hears is unchanged.

## Second follow-up: controlled starts and startup readiness (2026-11-13)

**At the A–D investigation stage, startup readiness was fixed and the audio
deficit remained unexplained. Run E below subsequently identifies and fixes
the missing device-start alignment.** Runs A/B/C and
the original reference run used the then-current master, without the new offset-step
logging. Run D used another build. The stderr logs show embedded subtitle
track 1 in A and C too; the early table's “no subtitles” description and its
comparison of two different elapsed-time origins must not be used as evidence.

Times below are from the first valid presentation timestamp, not process
start or the first A/V row. IDs are submitted-present IDs, rather than file
line numbers or the hardware refresh index (which includes missed refreshes).

| Run | Long-startup missed-refresh increments | First row marked beam-on | Later early miss |
|---|---|---|---|
| A, from 600 | ID 84 at 0.3917 s: +10; ID 87 at 0.4500 s: +11 | ID 88, 0.4542 s | none in the first 65 s |
| B, from 0 | ID 10 at 0.0917 s: +14; ID 13 at 0.1458 s: +10 | ID 34, 0.2333 s | ID 158, 0.7542 s: +1 |
| C, from 600 | ID 77 at 0.4125 s: +20 | ID 78, 0.4167 s | none in the first 45 s |
| D, from 600 | ID 78 at 0.3583 s: +9; ID 81 at 0.4208 s: +12 | ID 81, during the second stall's feedback | none in the first 65 s |
| Reference, from 0 | ID 10 at 0.0875 s: +13; ID 13 at 0.1458 s: +11 | ID 61, 0.3500 s | ID 158, 0.7584 s: +1 |

Hardware rate qualification needs enough samples to fit a refresh period. It
can succeed while black frames are being submitted and does not require a
recent uninterrupted run of on-time pictures. This explains the readiness
race: D reports beam enabled around the last large startup gap, while A
reports it a few frames later. These old present rows carry the latest input
beam state, not a captured shader flag for that submitted picture; D alone
does not prove that the gap was visibly strobed. It is not a zero-versus-600 qualification rule.

Native playback now reports the ID of its first submitted decoded picture.
The input owner requires **one uninterrupted second of hardware presentations
after that picture** before reporting timing/beam readiness. Skips, discards,
non-monotonic feedback, discontinuities and timing loss restart the interval.
A pending-start signal prevents black-frame feedback qualifying before that
first picture. This is a startup-only gate: after it succeeds, existing
miss-burst withdrawal/manual re-arm rules continue. Hardware targets and the
media clock still advance while readiness is false. The one-second window
covers the observed early stalls, including the repeat at about 0.75 s; it
is a conservative startup policy, not proof that no later stall can occur.
Both CLI auto-beam and the library's `beam_ready` see the same stricter gate.

The end-to-end regression uses a wall-paced fake display whose raster keeps
advancing during blocked acquires, a real video/audio decoder and an ideal
silent sink. It injects 58 ms and 49 ms acquisitions, then 5 ms near hardware
refresh 181 plus a missed refresh. With the startup gate disabled through a
temporary Go overlay, auto-beam is on during that later stall and the test
fails. With the gate enabled, all three stalls are beam-off, auto-beam waits
for subsequent steady feedback, and the two-second offset is under 1 ms.

### What the audio evidence does and does not establish

- **A clock aligned before playback really starts:** unsupported as the
  +80 ms mechanism. `rotate` anchors once on taking the first picture;
  `handOff` sends paused clocks until then. B's first two valid rows advance
  video 2.000815 s over 2.000494 s of wall time, while estimated audio advances
  only 1.920874 s. An 80 ms backward video anchor would make sound early,
  the opposite sign. A short opposing clock excursion is still possible
  between sparse samples; `audio_offset_step.clock_minus_wall_s` would show it.
- **A no-seek/no-clock-reread shortcut at zero:** ruled out in the code.
  `pump.step` always seeks at restart and `prepareRestart`/`commitRestart`
  reread the clock. Seeking near the first keyframe is cheap; 600 seconds
  needs container/video-keyframe preroll, explaining the work-time difference
  without a separate branch. Audio decoder priming alone is not a proven
  explanation for the time spent.
- **Initial AAC timestamps/priming:** not sufficient to reproduce the
  deficit. A new opt-in test decodes the retained file's actual track-2
  packets through the production pump and an independent segment sink,
  including whole-Hz rate quantization and measured seek/decode work. At
  starts 0/600 the two-second estimated offsets were +0.302/+0.287 ms and
  the independently consumed sample positions +0.325/−0.684 ms. Both restart
  once. This checks packet timestamps and trimming, without opening SDL.
- **A start-specific 150 ppm rate error:** unsupported. A's sampled offsets
  also rise roughly 4–5 ms per 30 seconds, then wrap from +4.56 to −10.91 ms;
  C rises from −5.15 to −0.88 ms. A's first learned correction is about
  −1.7 ppm, not +150 ppm. Sparse samples of the queue estimate cannot establish
  the proposed continuous slope. The whole-Hz rounding residual here is
  only a few ppm. B ends before the first 90-second correction opportunity.

The fake display plus immediately consuming ideal sink does **not** reproduce
+80 ms from the long acquires. It lacks SDL/PipeWire's asynchronous device
start, conversion/buffering and real output latency, and the live workload's
scheduling/I/O contention. The retained-file sink does include actual AAC
packets; those are no longer an untested difference.
The reopened device is reported about 0.10 s before the first available audio
row in B, compared with about 0.43–0.45 s in A/C. That gives the real device a
different amount of startup time; it supports investigating device startup
without proving that a delayed first consumption occurred.

An additional synthetic test holds a resumed device's sample consumption for
80 ms, while its queue stays nonempty and video keeps moving. It produces the
retained shape exactly: an aligned restart followed by +80 ms at two seconds,
without a clock step, timestamp gap, underrun or another restart. **This is a
hypothesis, not identification of a PipeWire fault.** A new-build offset-step
row with normal clock advance but stationary estimated audio and unchanged
nonempty queue would support it. An empty queue, timestamp gap or video-clock
residual instead would falsify this simple delayed-consumption model. The
existing master runs lack those fields, so no restart/trim workaround is made.

### Focus evidence

SDL focus-gained/lost and fullscreen-entered/left events now go to stderr and
the timing file, with wall time and an event-age-adjusted CLOCK_MONOTONIC
timestamp. A bounded input-owner queue preserves multiple changes in one poll
and reports dropped events. It is independent of key/mouse forwarding and does
not affect playback or beam state. Present rows distinguish hardware rate
qualification (`HardwareTimingReady`) from player readiness (`TimingReady`).

The ordinary miss tool adds a subset count for beam-on misses within one
second before or after a focus/fullscreen change. Overlapping intervals count
a miss once; totals/rates remain unchanged. Older logs or dropped event/row
coverage show unavailable rather than zero. This is correlation, not blame.
Synthetic tests cover both time directions, exact boundaries, overlap, missing
coverage, event order and serialization.

## Run E: confirmed delayed consumption, restart fix and CLI re-arm (2026-11-13)

**The startup deficit is real sample lateness. A cold audio device accepts
Resume before it starts taking samples; alignment previously assumed samples
would start advancing immediately.** Run E used the diagnostic working tree
from media time zero. Its first two step rows cover 37.87 and 40.88 ms. Video
advances 37.89 and 40.82 ms; estimated audio advances exactly zero. The full
0.259969 s queue does not drain or refill; backend latency stays 0.021333 s.
No timestamp gaps, empty queue observations or stale clocks occur. Offset
reaches +78.94 ms, with clock-minus-wall only −0.01/−0.10 ms.

The installed SDL_audio.h contract says queued input is not converted until
consumed by SDL_GetAudioStreamData. Those source samples have not left that
queue while video advances, so they cannot have reached the output on time. When the device eventually
starts pulling, the old source samples play at normal speed, preserving the
startup deficit. This is not a video anchor change or just the logged estimate
resetting. Absolute acoustic latency still includes the saved device offset
and unmeasured downstream buffering; that does not explain away the observed
79 ms period with no source consumption. The queued-end estimate can also
oscillate by a backend chunk afterward, explaining why E's settled rows vary
roughly +62 to +80 ms rather than reporting a single exact physical delay.

`internal/audio/startup.go` now primes asynchronous outputs with zero-valued
PCM at restarts and waits until queue consumption is observed. It then
pauses/clears the silence and takes the existing seek/fresh-clock PCM alignment
path. This repeats only at restarts, including resume after a long pause when
a device may be cold again. A hot output normally needs only one owner tick;
there is no fixed 80 ms wait. Audio stays unavailable until real PCM has been
aligned. A device that does not pull within two seconds fails with a logged
error instead of playing stale PCM. Pause, device replacement and close retire pending startup work; a track
change keeps any pending device priming silent until the new PCM is aligned. `audio_device_warmup` records the observed wait.
Synchronous fake sinks opt out; SDL explicitly opts in.

The wall-paced end-to-end test now includes an 80 ms delayed first device
consumption as well as the early acquisition stalls. A temporary overlay
restoring the old audio handling reproduces **+80.03 ms** at two seconds.
The fixed test reports **+2.47 ms**, with one real-PCM restart and all startup
stalls beam-off. Independent segment tests at speeds 1 and 1.001 verify cold
startup, ten seconds of subsequent alignment, a hot seek, a pause during
warmup, cold resume and a non-consuming-device timeout. Real dummy SDL also
passes cold start and seek. No sample insertion/trimming/correction was added
to steady playback, and no November 6 anti-crackle change was reversed.

Run E also confirms the new readiness gate on the real display: beam starts
about 1.8 seconds after first presentation; the early ID-159 miss stays
beam-off. This run was deliberately heavily loaded, so its remaining misses
are a stress result and are not a performance baseline.

E's later automatic re-arms come from **pre-existing CLI behavior**, not the
new gate. The then-current master retried `--auto-beam` two seconds after
withdrawal unless `AutoBeamOnce` was set. The project history dates this to
the 2026-11-06 frame-drop test suite. The library's separate one-shot
policy was already different. CLI auto-beam now stops retrying after a
miss-burst withdrawal too. A fake-display test with auto-beam enabled injects
a burst, watches more than two seconds of continued playback without re-arm,
then verifies that the B key works. Restoring the old condition through
a temporary overlay makes that test fail by re-arming.

The asynchronous SDL Resume call predates the restart fix; intentional
free-run (November 6) preserves an initial
deficit. This identifies the faulty assumption and its persistence, but not
the first historical run/build in which this particular backend delayed its
start. The restart preparation fix remains necessary and is reused here.
