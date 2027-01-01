# Choosing phosphor decay

The reference setup uses 270-nit SDR white and a 400-nit peak from KDE System Settings →
Display & Monitor → HDR settings; use your output’s SDR brightness and peak brightness
values, and check what the player reads with `beamplay probe --no-gpu`.

`DP-1` is the reference setup’s output name; run `kscreen-doctor -o` in your desktop
session to list your outputs and use the matching name.

The tool is implemented with offscreen checks; no viewing comparison of the
amounts on a display is recorded yet. The existing 0.25 default was approved
without such a sweep.

Decay shares a beam flash's light between neighbouring panel refreshes.
It can soften the line between them, at the cost of a faint trailing copy
on motion. This tool helps choose the smallest useful amount. It does not
establish why the line is visible: eye movement and the panel's behaviour
near black are still possible explanations.

Run these commands yourself, while ready to watch. They show dim grey
bands or a slowly moving dark room, with a small steady 2-nit label. The
beam begins off; **B** enables it only after hardware timing is ready.
**Esc** leaves immediately. The rolling beam may still be uncomfortable;
stop when you want. There are no full-screen flashes or black intervals
between decay choices. Only 96 or 120 Hz requests on a panel near 240 Hz
are accepted. They use exactly 5/2 or 2 panel refreshes per tube cycle.
The actual tube rate follows the measured panel rate within the normal
planner's ±0.5% tolerance: at 239.998 Hz, it is 95.9992 or 119.999 Hz.

1. From `beamplay/`, build with `. ./scripts/env.sh && go build -o beamplay ./cmd/beamplay`.
   Use your usual configured output, peak, compositor reference and refresh.
   If missing, pass `--output DP-1 --peak-nits P --reference-nits R --refresh 240`,
   replacing P and R with your measured/configured values. Add `--check`
   to validate without creating a display. Each log path is kept; an existing
   filename gets a numbered suffix rather than being overwritten.

2. Start with the dark static bands:

   ```sh
   ./beamplay pattern --fullscreen --crt-hz 96 --scene field --timing-log ./logs/decay-field.jsonl decay
   ```

   Press B when ready. The left, middle and right bands contain linear
   fractions 0.0005, 0.0036 and 0.02 of an 80-nit slot: about 0.04, 0.288
   and 1.6 nits averaged over time, plus your configured black lift.
   Watch for a horizontal line crossing the bands. Use keys **1–6** to
   choose **0, 0.10, 0.18, 0.25, 0.35, 0.50** refreshes of decay. Each launch
   starts at 0.25 (key 4). Changing value keeps the picture and beam running.
   Note the smallest value that makes the line unobtrusive. If comparing
   120 Hz is useful, change only `--crt-hz` and the log name; keep the choice
   tied to that tube rate. No lower rate is offered.

3. Check a slow horizontal pan, then a vertical pan:

   ```sh
   ./beamplay pattern --fullscreen --crt-hz 96 --scene horizontal --timing-log ./logs/decay-horizontal.jsonl decay
   ./beamplay pattern --fullscreen --crt-hz 96 --scene vertical --timing-log ./logs/decay-vertical.jsonl decay
   ```

   Run one at a time, leaving with Esc before starting the next. The same
   dark room moves at 5% of the picture per second and wraps continuously.
   Its brighter window edges peak at 12 nits of slot light (plus black lift).
   Follow an edge and look for a second, fainter edge behind it. Compare the
   useful field value against its neighbours. Prefer less decay if the copy
   becomes noticeable. These synthetic pictures bypass scanlines, grille,
   glass glow and source fixes so the motion test has one clear question.

4. Try your own film with the shader you normally watch:

   ```sh
   ./beamplay pattern --fullscreen --crt-hz 96 --clip '/path/to/film.mkv' --look presets/sd480.toml --start 60 --timing-log ./logs/decay-film.jsonl decay
   ```

   Replace the file, shader and starting seconds. Pick a dark passage with
   movement and leave the promising value on for about a minute, if
   comfortable. Judge both the line and trails in ordinary viewing. This
   mode is silent and uses the normal picture renderer, shader brightness,
   media-error handling and missed-present beam withdrawal. Clip playback
   keeps real time with a fixed 96 or 120 Hz tube grid; it does not change
   speed when decay changes. Some frame rates need uneven repeats on this
   grid. `min_flash`, `seam_soften` and phase slew are disabled for this
   calibration only, so they cannot obscure what decay does. Tune mode is
   disabled; number keys change decay without seeking.

5. Record the scene, tube rate, shader, chosen value and what you saw. Each
   initial value and changed value appears as `event=decay_step` in stderr
   and the timing JSONL. Its `Decay` object includes `phosphor_decay`, a UTC
   timestamp, `monotonic_ns`, the latest observed `target_msc`, and whether
   the beam was on. The monotonic timestamp shares the miss log's clock.
   It marks the input choice; queued presents can delay its appearance by
   a few refreshes. Look for missed presents or beam withdrawal around a
   doubtful observation before attributing it to decay.

6. Nothing is saved automatically. To keep the choice, copy your usual
   shader into your custom shader folder (or open its editable copy in the
   UI's shader editor), set `phosphor_decay = VALUE`, and save explicitly.
   Keep the session log name with your note so the choice can be revisited.

If no value makes the line unobtrusive without a visible trail, or only a
large value helps while film looks worse, decay may be the wrong tool.
Keep the previous choice and record that result instead of increasing the
range. The current supported maximum is 0.50; the suggested 0.75 step is
outside the player's existing range and is deliberately omitted.

For photographs and slow-motion analysis, see [Measuring decay with a camera](measuring-with-a-camera.md). Generated scenes include steady dim corner rings and a six-square step marker; the selected square is lit only while the beam is enabled. Clip scenes keep their existing text label only.

The offscreen tests check the software, not comfort or physical panel light.
Dim-field sums include the known finite-history tail loss, which can reach
about 1.8% in the worst row at 0.50 decay and 120 Hz; they are not an exact
light-conservation promise. Bright pictures can lose more light through
overlapping tails and the output cap. Neither a correct sum nor a smoother
pan alone identifies the cause of the line.
