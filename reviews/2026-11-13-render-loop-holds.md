# Render-loop waits at transitions, 2026-11-13

The shared GPU lock can still delay a refresh by more than 4.17 ms. In
three offscreen runs, switching from SD 480 to 576 lines produced render-side
waits of **5.50–7.82 ms**; first enabling subtitles produced **3.54–6.77 ms**.
The long worker call was `bp_render_frame_begin_overlay`, which includes
libplacebo's picture render. This confirms a mechanism, not the number of
misses on the monitor. It does not contradict the recorded 0–1 misses
around real seeks.

## Update, 2 January 2027

**The long waits below come from first use, and the saved shader cache removes them.**
The cache was added on 14 November, the day after this note, and nobody measured these
waits again. The lock itself was not changed.

`TestRefreshHoldCost` (offscreen 3840 × 2160, 239.998 Hz pacing, SD 480, generated
1920 × 1080/24 file) records the longest time the picture worker held the shared lock:

| Phase | No saved cache, 4 runs | Saved cache, 3 runs |
|---|---|---|
| Ordinary playback, before and after | 0.90 to 1.69 ms | 0.88 to 1.27 ms |
| First subtitle on | 4.73 to 5.35 ms | 0.92 to 1.25 ms |
| First switch to 576 lines | 5.72 to 6.39 ms | 1.02 to 1.18 ms |
| The same switch again | 0.93 to 1.04 ms | 0.87 to 1.88 ms |

These are holds, the longest a refresh could be made to wait, not waits or misses.
Inside the long ones nearly all the time is in libplacebo's `pl_render_image`.

To repeat it, from `beamplay/internal/player`, twice with the same new cache path:

```sh
BEAMPLAY_COST_TESTS=1 BEAMPLAY_HOLD_CACHE=/tmp/hold.cache \
  go test -tags perfprobe -run '^TestRefreshHoldCost$' -count=1 -v .
```

**Not known:** other looks, HDR sources, debanding and real files. Splitting the lock would
not help the first use, and would give up the callback protection described below.

## Summary

**Visible effect:** unchanged. This investigation
does not change the player. A transition can still delay the rolling picture.
**State:** reproduced, not fixed. No small ownership-safe fix
was established. The requested regression test that fails before a fix and
passes afterwards is therefore still outstanding.

## What was measured

A temporary probe used the existing `fakeDisplay`, real
`NativeRenderer.Run`, picture worker, software decoder, track switchers and
control handler. Changes to the fixture: 3840 × 2160 target, 239.998 Hz paced
feedback, SD 480, a generated 1920 × 1080/24 FFV1 file, two FLAC tracks, one
SRT track and a silent audio sink. The fake display's synchronous pixel
download was removed so readback did not create the delays being measured.
The beam stayed off; the same render loop and GPU lock were exercised.

Each phase included its operation and another 750 ms. Startup and teardown
are excluded below. There were three complete runs (32.487 s together).
The temporary C guard measured wait and hold times with `CLOCK_MONOTONIC`;
outer acquisitions exceeding 0.2 ms in either measure were printed **after
unlocking**. All temporary changes are removed from the committed tree.

| Operation | Largest render-side object-lock wait in runs 1 / 2 / 3, ms |
|---|---|
| Plain playback | <0.20 / 1.416 / 4.233 |
| Seek forward 10 s | 0.926 / 0.849 / 1.304 |
| First subtitle on | 3.540 / 3.655 / 6.769 |
| Audio track 0 → 1 | <0.20 / 1.398 / 0.829 |
| SD 480 → 576 lines | 7.816 / 5.502 / 5.781 |
| Load another file | 0.921 / 0.842 / 0.864 |

The worker's longest picture-render holds during the subtitle phases were
5.781 / 5.202 / 8.011 ms; during look phases, 8.159 / 7.422 / 6.803 ms.
Scheduling delay is included in a hold: these are wall-clock measurements,
not isolated shader compilation timings. First-use shader/pipeline creation
is a plausible contributor, not a measured attribution within libplacebo.
The third run also had slower ordinary playback, so its seek/audio results
cannot be assigned exclusively to the action.

The stand-in's `BeginAt` calls `Texture.NativeHandle`, which takes the same
object lock that native `BeginAt` takes. Most long waits landed there; other
waits landed in rebind and diagnostic polling. This proves render-side
contention with the worker, while native swapchain, Wayland, KMS, real-time
priority and actual missed refresh counts remain unmeasured by this probe.
The probe adds timing overhead and is not a throughput benchmark.

## Every application hand-off on the refresh path

References below are relative to `beamplay/`. “No wait” means no application
wait for another owner; it is not a hard real-time bound on the OS or Go
runtime. An observed maximum is not a guaranteed worst case.

| Hand-off | Other owner and longest possible application hold |
|---|---|
| `snapshots.Load()` (`player/native_run.go:80`) | Input/model owner publishes immutable snapshots. One atomic pointer load; no owner-held mutex. |
| `metadata` receive, `setup` reply (`native_run.go:86`, `:430`) | Picture owner sends startup/load plans. Receive is nonblocking. Reply is a plain send into capacity 1; the single picture owner consumes each reply before it can send the next metadata update (`native_picture.go` handshake and load adoption). No frame-production work is performed while waiting for a render reply. Startup planning is exceptional; load plans arrive prepared. |
| Picture mailbox and six slot states (`slot_ring.go`) | One picture producer, one render consumer. Fixed six-slot scans, single CAS operations; worker GPU waits are outside this hand-off. Held slots prevent worker reuse, rather than making the render thread wait. |
| `wanted`, `paused`, `seekNS`, `seekVariant`, `seekLook`, `seekGeneration`; park fields and `wake` (`native.go:286`, `:488`) | Picture worker reads scheduling atomics and publishes park conditions. `nudge` uses a CAS and nonblocking capacity-1 send. Worker park/timer waits never hold a render mutex. |
| Audio-holder pointer and `UpdateClock`; tune pointer (`native_run.go:595`, `audio/playback.go:118`, `:249`) | Audio worker reads a sequence-numbered mailbox; render publishes a fixed series of atomic stores. Audio's retry loop and device/decoder/offset locks are on other owners. Tune publishes an immutable copy only when changed. |
| Plan, media outcome, first-frame and clamp/timing counters (`native_run.go:719–840`, `native.go`) | Input, picture and logging owners exchange atomic pointers/counters. `storeMax` has a CAS retry loop against input-thread resets, not a held lock or GPU wait. |
| Status and `slowLog` channels (`native.go:151`, `:333`, `native_run.go:803`) | Input/recorder and stderr writer consume bounded channels; offers use `select/default` and drop rather than await a consumer. Go channels have internal runtime locks; “nonblocking” does not mean lock-free. The stderr writer can block without holding the render thread. |
| `ctx.Err()` | On installed Go 1.27.3, an atomic read during playback. Once cancelled it can await closure of `Done`; that is exit coordination, not ordinary refresh pacing. |
| Global recursive `bp_object_mutex` (`gpu/shim.c:21`) | All libplacebo object users, including picture worker and native display, share it because completion callbacks can mutate another object. No finite hold bound: whole picture rendering, shader creation, allocation, upload, synchronous readback and `Finish` can run under it. Measured render waits above; this is the demonstrated problem. |
| Native `feedback_lock` (`present/native.c:111`) | Input dispatch, render dispatch/submit callbacks and, in KMS, feedback worker. Covers request/ring updates, Wayland callback dispatch/listener work and `wl_display_flush`; KMS includes bounded-count error printing. No measured or enforceable millisecond hold bound. No picture decoder/look work owns it. The fake display replaces this lock, so these runs cannot clear it. |
| libplacebo/Vulkan queue, recording and driver synchronization | Picture and refresh commands share a GPU. Host calls are serialized by the object guard; GPU work can still queue behind earlier submissions. Driver/WSI waits have no proven 1 ms bound. Native acquisition and swap-buffer throttling happen under the object guard. These are not emulated by the fake display. |
| Optional window/OSD and KMS paths | Windowed scaling (`gpu.lookPass`) and native OSD each use the same object guard. KMS slot waiting uses a condition variable with the feedback timeout; it releases `feedback_lock` while sleeping. KMS present completion waits happen outside that lock, although swapchain retirement can wait for the feedback worker. No direct-display test was run. |

For a normal fullscreen refresh, the object lock is acquired by native
`BeginAt`, **four** C calls in `Texture.Rebind` (rebind, width, height, bits),
`Refresh`, optional OSD, native `Submit`, optional `GPUTimeNS`, and
`PollClamps`. Thus it is eight outer acquisitions without OSD/GPU timing,
not an older 4–6 estimate. First frame skips rebind.

Not additional steady native refresh locks: `native_queues_lock` registers
queues at creation; DRM sequence matching is input-side and uses `TryLock`
when associating feedback; FFmpeg frame/video-queue locks are absent from
this software-decoded refresh path. GPU submit-trace registry/trace mutexes
are optional diagnostics, disabled here and on the normal borrowed native
context; their holders do not have a proven time bound either.

## Why no change was made

Some inexpensive changes already exist. Each Go
look pass takes/releases the guard separately, picture leases and slot
completion wait on fences outside it (`picture/wait.go`), and picture/look
publication already uses immutable pointer hand-offs. `bp_flush_render_pass`
submits separate GPU jobs, but remains inside `pl_render_image`'s outer
critical section: submission boundaries do not release the CPU lock.

Removing the guard around that call, its internal callbacks, or GPU
completion would discard the documented cross-object callback protection
(`gpu/shim.c:18`, `gpu/gpu.go:25`). A pointer swap cannot isolate libplacebo's
shared recording/callback state. Priority inheritance could reduce a
preempted holder's delay, but does not bound work that already takes several
milliseconds. Preparing known shader combinations earlier may help first
use, but was not proved to cover changed source geometry, overlays and
looks. None is a demonstrated small fix for the measured longest hold.

## Reading an ordinary session

`slow_refresh` goes to the companion **player stderr `.log`**, not directly
into the timing JSONL at this revision. Locate the operation there:

```sh
rg -n 'event=(look_request|look_prepared|look |look_settings|load |audio_track|subtitles|slow_refresh)|"reason":"seek_or_load"' PLAYER.log
```

`av_sync` gives seek/load generation, elapsed time and wall-clock time;
`look_request`/`look_prepared`/`look generation=` bracket a successful look;
`subtitles_loaded` and `audio_track` identify track changes. Compare nearby
`slow_refresh` stages: `acquire_ms` includes native acquisition's object
lock; `prepare_ms` includes rebind's four lock acquisitions and hand-offs;
`beam_ms` includes refresh recording and its lock; `present_ms` includes
OSD/submit. Then compare that refresh's `msc` with the timing JSONL's
`TargetMSC`, `Missed`, `Feedback.PresentID`, submit/present timestamps and
`Beam`. A slow operation with no increase in `Missed` did not establish a
miss; queue headroom can absorb delay.

Two limitations matter. `LockWaitMaxNS` only measures entering
`bp_dispatch_halo`, and only updates with `--gpu-time`; it cannot exclude a
wait in begin/rebind/poll. In the repeated look phases it reported only
0.00007–0.00014 ms despite the 5.50–7.82 ms waits elsewhere. Also
`slow_refresh` tests elapsed time **before** `GPUTimeNS` and `PollClamps`,
so their waits can be absent from its stage totals. Both counters are
evidence of the calls they cover, not proof that all render waits were small.

To settle actual transition misses, retain the companion stderr log and
per-present JSONL from ordinary watching, including successful action,
generation/MSC and miss-count changes. Those logs distinguish player delay
from a compositor/scanout gap, but cannot identify the lock holder by
themselves. If attribution is still needed, the temporary guard probe must
be adapted for an explicit diagnostic build; do not add unconditional work
to production refreshes. No dedicated on-screen test is requested.

## Reproduction and validation

The temporary probe patch and raw summaries were retained locally and are
not distributed. The patch applied to the code of that date and is not an
implementation proposal. Run it in a disposable checkout, with GPU
access, from `beamplay/`:

```sh
. ./scripts/env.sh
go test ./internal/player -run '^TestStallProbe$' -count=3 -v -timeout 2m
go test -race ./internal/player -run '^TestStallProbe$' -count=1 -v -timeout 2m
```

The existing host checks, requiring no temporary patch, are:

```sh
. ./scripts/env.sh
go test ./internal/player -run '^(TestNativeRunSeekAndLoad|TestPictureWorkerLook|TestPausedSubtitleSwitchRedrawsStill)$' -count=1 -v -timeout 2m
go test -race ./internal/player -run '^(TestNativeRunSeekAndLoad|TestPictureWorkerLook|TestPausedSubtitleSwitchRedrawsStill)$' -count=1 -v -timeout 2m
```

They check transition correctness; they do not set a lock-latency limit.
The probe does not establish a latency bound for the existing regression tests.
