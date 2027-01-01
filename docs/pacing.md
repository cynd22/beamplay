# Experimental compositor pacing

`pacing = "compositor"` in config.toml enables an experiment for windowed
Wayland playback. The default is `"off"`; restart after changing it. Direct
KMS playback does not use this scheduler. This has not been measured on the
reference display and makes no claim to reduce misses.

The arithmetic lives in `beamplay/internal/pacer`. It uses monotonic
nanoseconds and never sleeps. Actual flip feedback anchors the refresh grid.
The assumed compositor draw starts 4.45 ms before its target flip and lasts
1.33 ms, measured on KWin at 240 Hz. These are constructor parameters, not
facts inferred from the player's feedback. Flip latency cannot distinguish
compositor drawing from time spent queued, so the player does not pretend to
learn compositor draw duration.

The client initially reserves 0.6 ms for its refresh, plus a 0.2 ms margin.
A rolling maximum of observed refresh recording/submission duration and the
latest available GPU duration raises that reservation immediately and decays
it by 2% per refresh, never below 0.6 ms. GPU duration samples can arrive late;
this is not a measurement of the whole compositor chain. Source admission
reserves another 0.2 ms before the refresh interval and after compositor work.
A look pass is admitted with an estimated 0.8 ms cost; a deband tile with
0.3 ms. Those priors need reference-GPU validation. Larger jobs can overrun.

The native loop keeps the existing cadence target (including queued frames),
then waits before recording its refresh pass so that work should finish before
the corresponding compositor draw begins. A missed deadline runs immediately;
it does not silently advance the beam to another target. Source passes wait
for the predicted gap, rechecking after waking. Before usable feedback, after
eight periods without feedback, or when a job cannot fit, source work falls
back to ordinary submission rather than deadlocking playback. Fallbacks are
logged. Cancellation interrupts waits.

Deband admission runs inside libplacebo's renderer callback, with the existing
shared object guard held. Releasing that guard mid-render would expose mutable
renderer state to polling. Consequently a deferred tile can block the refresh
thread from that guard too. This experiment schedules GPU submissions; it does
not solve the ownership problem described in the render-loop-holds review.

## Evidence

With `--timing-log ./logs/pacing.jsonl`, each paced present row gains a
`Pacing` object matched by present ID. Existing fields keep their meanings.
It records the predicted flip/draw window, planned refresh start deadline,
actual start, timestamp immediately before the beam flush, source-job counts,
deferral totals, and individual source admission decisions. Each source
entry carries requested/planned/actual times, assumed cost, draw window,
deferral and fallback. The bounded source list reports overflow through
`SourceDropped`; the existing `LogRowsDropped` still reports writer drops.
Paced rows bypass ordinary once-per-second sampling. All times are monotonic
nanoseconds; `PlannedSubmitNS` includes the client rendering allowance and is
therefore the time to begin the refresh pass, not the compositor handoff.

The off path installs no source hook, creates no estimator, takes no pacing
wait, and performs no extra GPU timer read. Existing drawing and presentation
calls keep their order and arguments; shader code is unchanged. New disabled
branch checks still execute, so this is behavioral equivalence, not a claim
that the compiled binary executes an identical instruction stream.

Later display evidence should compare misses/minute, handoff-to-flip latency,
beam-flush time against the predicted window, source deferrals/fallbacks and
shared-lock stalls in ordinary playback logs. Align KWin's actual draw CSV
with predicted windows to test the premise. Keep content/settings comparable;
separate startup, pauses and background activity. Ordinary tube settings
are sufficient. No display run was made here.
