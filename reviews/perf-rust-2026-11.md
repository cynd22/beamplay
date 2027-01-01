# Go vs Rust: where beamplay's CPU goes (2026-11-07)

Question: how much performance does being in Go cost, and would a
Rust rewrite buy anything that matters — frame-time determinism, latency,
CPU, power, GPU submission overhead?

**Verdict: no rewrite.** On the render thread, the Go-specific cost is about
**5 µs per refresh** out of a 4,167 µs refresh, and frames are already
submitted about 12 ms early. Process-wide, Go's scheduler costs about
**35–40 ms of CPU per second** (about 4% of one core, roughly 15% of the
process). That cost comes from 1 ms sleep/ticker polling on locked OS
threads, and it can be cut in Go. GC (~0.1%) and cgo transitions (~0.03%)
round to nothing. Everything else is FFmpeg, libplacebo, RADV and the
compositor, and Rust would call the same libraries. No measurement links Go
to the remaining frame misses.

All numbers are hypotheses with the test that produced them; re-run the
tests before relying on a number.

## 1. Where CPU goes (logs/cpu.prof, 164 s of film playback, 2026-11-06)

`go tool pprof -top logs/cpu.prof`: 39.27 s of samples in 164 s, so 24% of
one core (matches "~25%"). This build is older than some fixes (see the
note under Go code). `logs/perf.data` is **0 bytes**, so the time inside
cgo (libplacebo vs RADV vs libwayland) can't be split. Go's profiler counts
all of it as `runtime.cgocall`.

| bucket | CPU s | % of process | ms CPU / s | per refresh (240 Hz) |
|---|---:|---:|---:|---:|
| C called from Go (`runtime.cgocall` flat: libplacebo, RADV, Wayland, SDL, libass, audio decode) | 16.5 | 42% | 101 | 420 µs (all threads) |
| libavcodec, own threads (software decode) | 9.2 | 24% | 56 | — |
| **Go scheduler** (`runtime.mcall`→`schedule`: findRunnable, futex, start/stoplockedm) | **6.7** | **17%** | **41** | 170 µs-equivalent, off the render thread |
| Go code, input thread: `VblankClock`/`regressionHz` | 1.2 | 3% | 7.3 | — |
| Go code, input thread: timing-log JSON (`encoding/json`, fmt) | 1.3–1.4 | 3.5% | 8 | — (diag only) |
| Go code, input thread: `Model.Snapshot` + `osd.Encode` + Sprintf every 1 ms | 1.25 | 3% | 7.6 | **already fixed**: now `state()` (0 allocs, tested) + OSD rebuilt every ≥50 ms |
| Go syscalls (`Syscall6`: log writes, epoll) | 1.1 | 3% | 6.7 | — |
| GC (bgMarkWorker, assists, sweep) | 0.16 | 0.4% | 1.0 | — |
| mallocgc | 0.39 | 1% | 2.4 | — |

**Render thread** (`NativeRenderer.Run`, 10.23 s = 62 ms/s = **260 µs per
refresh**):

| child | µs/refresh |
|---|---:|
| `Device.Refresh` → `bp_dispatch_halo` (libplacebo beam pass recording + submit) | 95 |
| `Submit` → `bp_display_submit` (queue submit/present) | 58 |
| `Overlay` (OSD pass; it now runs only while the OSD is visible) | 49 |
| `Begin` → `bp_display_begin_timed` (swapchain acquire) | 46 |
| `PollClamps`, publish, budget, select, Rebind, the rest of the Go loop | ~6 |

So the render thread is about 97% C. The Go code in the loop (plan
arithmetic, budget, params) is about 6 µs.

**The timing log agrees** (a local timing log, 188k presents):

| stage | p50 | p99 | p99.9 |
|---|---:|---:|---:|
| C wake in `WaitFeedback` → `RenderBeginNS` (cgo return + Go loop + cgo in) | 1.6 µs | 4.2 µs | 12.5 µs |
| render begin → present returned (almost all C) | 156 µs | 236 µs | 445 µs |
| submit → present on screen | ~12.7 ms | | |

Of 188k presents, 8 had wake→begin over 100 µs: 3 at startup and 5 at
`compare` preset switches. Each of those 5 lines up with a `slow_refresh
acquire_ms=12–15`, a swapchain acquire wait (compositor), not Go. In the
frame suite, GPU-lock wait (bp_object_mutex) is p99 0.00 / max 0.01 ms, so
the global mutex isn't a factor either.

## 2. Go-specific mechanisms, measured on this 5600X

Microbenchmarks used a temporary `cgobench/` folder. They are standalone and
don't touch the repo.

**cgo call.** 19.8 ns for a no-op and 35 ns with a pointer argument
(cgocheck). LockOSThread makes no difference. Calls per refresh on the
render thread: about 12–16 (WaitFeedback, MonotonicNS, 3× lock/begin/unlock,
Rebind, dispatch, 3× lock/submit/unlock, PollClamps, +3 with the OSD, +2
with `--gpu-time`). The input thread makes about 4–6 calls per 1 ms poll,
and the DRM sampler (when on) one per ms. That's about 10k calls/s × ~30 ns
= **0.3 ms/s total; ~0.4 µs per refresh on the render thread**. Batching
cgo calls isn't worth doing.

**Sleeping wake-ups.** This is the real Go tax. Whole-process CPU per 1 ms
wake:

| pattern | µs CPU / wake |
|---|---:|
| `time.Sleep(1ms)`, ordinary goroutine | 10–12 |
| `time.Sleep(1ms)` on a **LockOSThread** goroutine (picture thread) | **~20** |
| 1 ms `Ticker` on a locked goroutine (input thread, DRM sampler) | **~16** |
| one cgo call per 1 ms sleep (C `clock_nanosleep`), locked | ~10 (sysmon P retake + reacquire) |
| plain C/Rust thread `clock_nanosleep` loop | **2.3** |

A locked goroutine that parks has to hand its P to another M, and wake-up
needs `startlockedm`: two futex round trips and two context switches.
beamplay has about 2,000–3,000 such wakes per second. The input ticker runs
at 1 kHz. The picture thread sleeps 1 ms whenever no new source frame is due
(about 950/s at 24p), and `waitPicture` polls on a 1 ms `time.After`. Add
the DRM sampler at 1 kHz when enabled, the audio pump at 100 Hz, and one
`publish`→input-goroutine wake per refresh. 2,000–3,000 × ~15 µs extra =
30–45 ms/s, which matches the profile's 41 ms/s of scheduler time
(`startlockedm` + `stoplockedm` alone are 2.7 s = 16 ms/s). Native threads
doing the same polling would cost about 5 ms/s.

**GC.** Allocation runs at about 1.2–2.5 MB/s: a 960 B `Snapshot` (1152 B
size class) per ms; with the timing log, ~1.9 KB of JSON per present plus a
`C.GoString` per feedback. A simulated load (1.15 MB/s on a 20 MB live heap)
gave 1 GC in 20 s with 23.5 µs total STW. beamplay's live Go heap is
probably smaller (GPU and frame buffers live in C), so a GC every few
seconds, each with tens of µs of STW. The profile shows 1 ms/s of GC CPU.
The render goroutine spends almost all its time inside C, which doesn't
block STW, and it allocates almost nothing, so it gets no mark assists.
Worst case is a ~50 µs delay every few seconds against a 12 ms submit lead.
No measured effect.

**Goroutine/thread hops on the hot path.** None between the compositor's
feedback event and the next refresh: the render thread blocks in C on the
Wayland file descriptor. The one hop left is `publish()` once per refresh. That
channel send to the input goroutine makes the RT thread call `wakep`/futex
(~1–3 µs) and adds 240 handoffs/s.

## 3. What Rust would change

| axis | Go today | Rust | Gain |
|---|---|---|---|
| render-thread CPU per refresh | ~260 µs, ~6 µs of it Go | ~255 µs (same C) | ≲5 µs/refresh (0.1% of budget) |
| wake → render begin | p50 1.6 / p99 4.2 / p99.9 12.5 µs | ~1 / ~3 / ~10 µs | negligible; frames go out 12 ms early |
| determinism (GC) | STW tens of µs every few s; no assists on render | none | not measurable at 240 Hz with a 12 ms lead |
| process CPU | ~240 ms/s | ~200 ms/s | ~35–40 ms/s (scheduler tax) — **Go can recover most of this** |
| power | 2–3k futex/context-switch pairs per second | ~same wake count, cheaper wakes | ~3.5% of a core (estimate, tenths of a watt at most; GPU at 4K240 HDR dominates) |
| GPU submission | libplacebo dispatch + RADV | identical if libplacebo stays | 0 |
| frame misses | traced to KWin in the retained timing comparison | same compositor | 0 |

**libplacebo has no first-class Rust binding.** The choices are:
1. **Generate a `-sys` crate with bindgen** and keep the C shim. Same libraries,
   same mutex, same GPU path. FFI calls drop from ~30 ns to ~2 ns, which
   saves about 0.3 ms/s. That's essentially a no-op rewrite.
2. **Replace it with ash (raw Vulkan) plus custom shaders.** This would require
   reimplementing what libplacebo does now: YUV→RGB with correct matrices and
   ranges, linearisation, scaling, PQ/BT.2020 encode, dithering, AVFrame
   upload, and the `pl_swapchain` HDR colourspace and present plumbing that
   present.c already works around. That is months of colour-science
   regression risk. The per-refresh beam pass could get leaner
   (pre-recorded command buffer, fixed descriptors: perhaps 95→20 µs), but
   the C shim can do the same against raw Vulkan without changing language
   (see 4.6).
3. **wgpu.** No usable control over the HDR10/PQ swapchain colourspace or
   `wp_presentation` feedback on Wayland. That's a non-starter for the beam,
   which needs vblank-exact phase.

FFmpeg (rsmpeg/ffmpeg-next), SDL3 and libass are all FFI from Rust too, so
the "no cgo boundary" gain comes down to cheaper calls into the same C.

**Rewrite cost and risk.** 11.8k lines of non-test Go, 10k lines of tests,
2.7k of C, and 22 milestones of empirically tuned timing behaviour (including
FrameTarget, vblank-clock requalification, rtkit RLIMIT_RTTIME ordering,
shutdown ordering, safety invariants). Realistically weeks of work, with a
high chance of reintroducing timing bugs that took weeks to find. Payoff:
about 4% of one core, which is mostly available in Go anyway.

## 4. Cheaper Go-side wins (ranked)

| # | change | saves | risk |
|---|---|---|---|
| 4.1 | **Stop 1 ms polling on locked goroutines.** Picture thread: sleep until the next source frame's due time (`wanted` vs `next.pts`, capped at a CRT cycle) or wait on a channel the render thread signals on cycle change. Make the `waitPicture`/slot-free polls event-driven. | 15–20 ms/s (~950 wakes/s → ~50–100) | low; picture timing doesn't depend on 1 ms granularity |
| 4.2 | Input thread: 1 kHz ticker → 250–500 Hz, or `SDL_WaitEventTimeout` in C (one cgo call that blocks). Feedback dispatch already moved to the render thread, so the 1 kHz loop mostly serves keys and timing state. Changing the default needs explicit approval; Esc latency stays ≤4 ms. | 8–12 ms/s | low |
| 4.3 | `regressionHz`: keep running sums (Σx, Σy, Σxx, Σxy, subtracting the sample that leaves the 4096 ring), or recompute ≤4 Hz. It's 8.5 µs per call (benchmark), now on every feedback. Language-neutral; Rust has the same O(n). | ~7 ms/s | low; existing clock tests cover it |
| 4.4 | Replace `publish()`'s per-refresh channel send with an atomic store that the input loop reads on its own tick. Takes a futex wake off the RT thread every refresh. | ~3–4 ms/s; 1–3 µs per refresh off the RT thread | low |
| 4.5 | Timing log: hand-written `strconv.Append*` encoder instead of reflection-based `encoding/json`; cache `OutputIdentityReason` instead of a `C.GoString` per feedback. Only matters with `--timing-log`. | ~6 ms/s when logging | low |
| 4.6 | (only if GPU host time ever matters) Record the beam pass against raw Vulkan in the shim, with a pre-recorded command buffer and fixed descriptors, bypassing `pl_dispatch` for that one pass. | perhaps 50–80 µs/refresh of C | medium; it's the libplacebo-replacement work in miniature, but scoped to one pass and in C |
| — | GOGC/GOMEMLIMIT tuning, Snapshot double-buffering, batching cgo, moving the per-refresh loop into C | each <1 ms/s or ≲5 µs/refresh | **not worth it** |

Doing 4.1–4.4 would bring process CPU from ~24% to roughly 18–19% of a core.
That recovers about 85% of what a Rust rewrite would, in perhaps a day of
work, with the existing tests still valid.

## 5. Gaps and follow-up tests

- `logs/perf.data` is empty. During ordinary playback, `perf record
  -g --call-graph dwarf -p $(pidof beamplay) -- sleep 60` would split the
  101 ms/s of cgo time between libplacebo, RADV and libwayland. That split
  is where any real host-side GPU win (4.6) would show up.
- The profile predates the `state()`/cached-OSD change. A fresh 60 s
  `cpu.prof` after 4.1–4.4 would confirm the savings; the scheduler bucket
  (`runtime.mcall`) is the number to watch.
- To confirm GC is innocent on real playback: `GODEBUG=gctrace=1` for one
  run, then line up GC timestamps with miss episodes in the timing log.
