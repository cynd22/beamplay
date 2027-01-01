# Focus changes and missed flips — 2026-11-09

**Confirmed:** KWin can both skip DP-1 vblanks and flip late during desktop
surface/capture changes, without heavy HDMI-A-1 rendering. **Still unproved:**
which focus-loss transition causes ordinary second-monitor clicks to
miss. The retained bursts below coincide with Spectacle or a Plasma restart;
calling them recorded alt-tabs would overstate the evidence. No behaviour or
system settings changed in this investigation.

## What the logs can establish

Read 20 unique player sessions (1,872 timestamped present samples), preferring
`~/.local/state/beamplay/logs/` over duplicate baseline files.
Scanned both complete KWin CSVs: 5,331,750 DP-1 and 148,994 HDMI-A-1 lines.
Times below are **CLOCK_MONOTONIC seconds**, matching journal
`-o short-monotonic`; DP-1's refresh is ~4.1667 ms.

- **No focus log exists.** SDL focus gained/lost events are not handled in
  `internal/present/native.c:bp_display_poll`. `display_state` records timing,
  beam and light state, not activation. The fullscreen state machine tracks
  an explicit fullscreen command, not keyboard focus. Neither a focus loss
  nor an overlay map/unmap has a timestamp in the retained player logs.
- Default stderr presents are sampled about once per second, with extra
  discard/discontinuity rows (`cmd/beamplay/present_log.go:record`). A change
  in cumulative `Missed` brackets an interval; it does **not** place all
  misses immediately before that sample. `display_state` feedback timestamps
  are zero. `# ui:` beam messages have wall time to one second and describe
  the consequence, not the original input.
- `tools/kwin_join.py` expects consecutive per-present feedback when it walks
  backward by `Missed` refreshes. Do not use its per-miss attribution directly
  on these sparse stderr logs. Here, compare successive sample intervals to
  every CSV row in each interval, retaining the previous flip at the boundary.
  A gap >1.5 refreshes shows no logged flip; target-minus-previous-flip tells
  a scheduled skip from a late flip. CSVs identify outputs, not windows,
  damage, scanout state, focus, HDR changes or the blocking thread.

## Located bursts

Session letters are local labels for the retained measurements.

| Player log / evidence | DP-1 | HDMI-A-1 / nearby events |
|---|---|---|
| Session A, lines 518–532; `# ui: beam off: missed present burst` | At 34304.061570, .069904 and .157406: ~8.333 ms gaps, targets also two refreshes ahead. At .374077: **25.000 ms gap**, target only one refresh ahead, **20.833 ms late**, render 2.140 ms. Further skips/lates follow. Player `Missed` rises **18** over (34303.565726,34305.928278]. | **Zero HDMI frame rows** over 34303–34306. Journal: **Spectacle starting 34304.034673**, started .229717. No player look/track/load event in this burst. Strong capture/desktop-transition correlation; not a labelled focus event. |
| Session B, lines 61–74; `# ui: beam off: warming up hardware feedback` | At **34963.546625**, a **20.833 ms gap**, target 20.834 ms after previous flip: scheduled five-refresh interval despite **1.700 ms render**. Then three ~8.333 ms scheduled gaps. `Missed` +8 by 34963.867466, discontinuities 0→1. | Zero HDMI rows over 34962–34964. **Spectacle starting 34963.311581**, started .436115. This drop is timing requalification, unlike the explicit miss-burst drops. A look switch was ~20 s earlier. |
| Same session, lines 80–161: severe later disturbance | At **34973.017654**, **79.169 ms gap**, **75.002 ms late**, but render only **1.409 ms**, completed at 34972.936668. Subsequent renders reach 10.322 ms and predicted render time ~20 ms. Player also records long beam/present calls and discarded feedback; do not attribute all of this run to a single cause. | Zero HDMI rows over 34972.8–34973.1. Journal: clipboard image timeout at 34972.775260; KWin window-mask warnings .981412/.984940/34973.014401, Spectacle pipe closure .390021. A capture/clipboard disturbance is a better-supported association than an unlogged alt-tab. |
| Session C, lines 230–237; `# ui: beam off: missed present burst` | At **50040.545130**, **16.666 ms flip gap**, render **17.092 ms** (50040.525439–.542531). At **50042.095167**, **20.833 ms gap**, render **19.729 ms** (50042.070186–.089915). Targets were one refresh ahead; late by 12.499/16.667 ms. Predicted time subsequently reaches **32.656/38.154 ms**. `Missed` +15 over (50039.624276,50043.382696]; timing stays qualified, discontinuities 0. | **Plasma stops at 50040.291662**, stopped .534450, starting .535733, started .613294. Widget/panel initialization continues through 50042.060547. HDMI renders: max **1.748 ms** in the first +5 interval, **4.098 ms** in the later +7 interval; the >4 ms HDMI row is **after** the second DP spike. No player look/track/load event. |

In the last run, DP-1 median render duration rises **1.196 → 1.591 ms**
between 50039.5–50040.0 and 50040.5–50041.0, then falls to **1.253 ms** at
50043.0–.5. That is consistent with additional desktop surfaces, effects or
resource work, but does not identify which. HDMI is active in that run
(143 frame rows over 50039–50043, median 1.016 ms, max 4.675 ms); the older
examples have no logged HDMI repaint. This weakens a universal “heavy HDMI
repaint stalls DP” explanation. It does not exclude shared GPU/CPU contention,
or a stall that happens outside the logged render interval.

To inspect the same kind of external event anchors, read the user journal
with `journalctl --user -b -o short-monotonic --no-pager`, selecting the
interval around the captured session. Monotonic timestamps allow the
journal and display CSVs to be aligned without calendar-time labels.

CSV replay: select rows by column 2 in the monotonic ranges above, include
one preceding row, then compute `(flip - previous flip)`, `(target - previous
flip)`, `(flip - target)` and `(render end - render start)`. A normal render
interval alongside a very late flip rules out “long logged render” for that
frame; it does not rule out a compositor/driver/capture stall after rendering.

## What our windows do

The UI audit found no
focus-triggered pause, fullscreen change, map/unmap, resize or fade. SDL
forwards keys/motion/buttons/wheel; focus and pointer enter/leave events
are ignored. All three overlays retain keyboard interactivity **None** and
`activateOnShow=false`; they do not request activation. The fullscreen
state machine responds only to an explicit command, which the UI does not
send. Thus an app focus handler withdrawing the beam is contradicted by
source inspection; timing failures remain the explanation for these drops.

Motion **over the player**, including travel towards monitor 2, maps the
bar and shows the cursor. The bar fades for 130 ms, then unmaps after
2.5 s idle; visible text/progress/marquee can repaint. Pure default Alt+Tab
does not poke the bar. Focus loss does not dismiss an already visible
bar/menu/tune panel. A hidden bar stays hidden when the miss counter or
beam-off reason changes: a bar visible during a drop need not have been
mapped by that drop. Library activation can repaint its existing footer,
but does not map the fullscreen bar. These are opportunities for compositor
work, not measurements of a particular burst.

The UI audit's six offscreen controller probes passed: activation,
hidden-bar pointer leave, Alt+Tab and miss/beam status caused **zero maps**;
forwarded motion caused **one map**; leaving a shown bar caused no new map.
They do not trace SDL-generated motion or Wayland commits. The historical
overlay/miss correlation remains relevant, but there is no map timestamp to join.

## Mechanisms, ranked

A separate KWin audit inspected the running **6.8.2** desktop and matching
upstream tag (Arch's downstream patches were not audited). KWin uses
**OpenGL ES/EGL/radeonsi**; RADV is the player's driver. Blur was loaded and
active; popup/notification/highlight effects were loaded, but `diminactive`
and `translucency` were not. No window rules exist.

CSV “render” is the elapsed union of backend render queries, potentially
including CPU/GPU work, blocking and descheduling—not GPU utilization. [Query
implementation](https://raw.githubusercontent.com/KDE/kwin/v6.8.2/src/core/renderbackend.cpp).
Large predictions are adaptive history, not repeated 38 ms renders; scheduling
caps its expected compositing time at two refresh intervals and can change
buffering. This makes follow-on skips plausible after the initial disturbance.
[Scheduler](https://raw.githubusercontent.com/KDE/kwin/v6.8.2/src/core/renderloop.cpp).

1. **Desktop surfaces/capture/effects disturb KWin, then scheduling adapts.**
   Best supported for the *recorded* bursts: Spectacle launches and shell
   teardown/startup align with actual DP gaps. Blur, popup effects, buffer
   import/allocation or driver blocking are plausible contributors; no trace
   identifies one. The earlier allocation-error hypothesis is not confirmed:
   the KWin audit found no matching allocation/pageflip-timeout/reset warning.
   These examples do not establish the trigger of ordinary focus-only misses.
2. **Our bar/cursor activity during pointer travel.** Source establishes
   mapping, fades and repaint opportunities on DP-1; earlier observations supply
   correlation. No map timestamps exist. Pure Alt+Tab and hidden-bar miss
   feedback do not map it, so it cannot explain every focus-related miss.
3. **Scanout/plane-assignment changes caused by an overlay or effect.**
   Plausible, unmeasured. Eligibility depends on visible surfaces/effects and
   hardware planes, not keyboard focus alone; overlays can sometimes use
   another plane. HDR conversion is conditional on hardware capability and
   accuracy policy, not a blanket scanout prohibition.
   [Scene selection](https://raw.githubusercontent.com/KDE/kwin/v6.8.2/src/scene/workspacescene.cpp),
   [DRM checks](https://raw.githubusercontent.com/KDE/kwin/v6.8.2/src/backends/drm/drm_egl_layer.cpp).
   Importantly, `isActiveFullScreen()` preserves fullscreen priority when the
   newly active window is wholly on **another output**. A normal HDMI-only
   click should therefore retain DP-1's fullscreen layer; activating a DP-1
   or spanning window is different. “Losing focus always exposes panels” is
   contradicted by the source.
   [Fullscreen layering](https://raw.githubusercontent.com/KDE/kwin/v6.8.2/src/window.cpp).
4. **HDMI repaint delays shared compositor/GPU work.** Architecturally
   possible: per-output render loops feed a common compositor; separate DRM
   commit threads do not isolate scene work. But zero HDMI rows in the older
   bursts and short HDMI spans in the newest weaken this as their common
   cause. A global effect could affect DP eligibility without a long HDMI
   render. [Compositor](https://raw.githubusercontent.com/KDE/kwin/v6.8.2/src/compositor.cpp).
5. **Generic activation animation, HDR reconfiguration, or app focus policy.**
   No generic activation animation is identified, and dim-inactive is not
   loaded. The newest drop retains qualified timing and has no output-change
   guard, weighing against a reported mode/HDR change. A subtler compositor
   colour/plane change remains possible. An app focus-triggered pause or
   beam withdrawal has no source path; the observed safety reasons explain
   the beam going off.

## Candidate changes, ordered by expected usefulness

**None is a demonstrated fix for ordinary focus loss. System changes below
require explicit approval; none was applied.** HDR, refresh, brightness and existing
safety/diagnostic decisions remain as specified in DESIGN.md.

| Candidate | Likely effect / risk | Code and present-path impact |
|---|---|---|
| Reduce one relevant KWin effect: start with blur, then popup/notification/highlight effects or switcher work | Most plausible desktop-side mitigation, but unproved. Changes appearance. Runtime `/Effects` `unloadEffect blur` / `loadEffect blur` provides a reversible trial; do one effect at a time. `kwinrc [TabBox] HighlightWindows=false`, `ShowOutline=false` are narrower switcher proposals. | No app code; system approval needed. [Switcher schema](https://raw.githubusercontent.com/KDE/kwin/v6.8.2/src/kwin.kcfg). |
| Suppress/dismiss our bar while player unfocused; consider its fades/repaints if overlay-related misses recur | Could help pointer-mediated UI cases; cannot fix a bare-player miss or pure Alt+Tab with bar hidden. Would change feedback/control behaviour; no clearly redundant action was found. | Needs a reliable player-focus signal, IPC and UI policy. Existing interface has none; a native SDL event implementation touches `internal/present` **input** code, though it need not add render work. Not a UI-only safe fix today. |
| Player-only Keep Above rule | Low confidence, mainly for same-output occlusion. Another-output activation already retains fullscreen priority. Can hide intended DP windows; cannot guarantee scanout or block all OSDs. Focus-stealing refusal/forced fullscreen offers no demonstrated timing benefit. | No app code. Match actual player identity; its title is `beamplay — B beam, Esc quits`. Do not assume the library's `beamplay-ui` app ID identifies SDL's window. |
| `SDL_VIDEO_MINIMIZE_ON_FOCUS_LOSS=0` | Very low expected benefit: default `auto` minimizes exclusive fullscreen; ours is desktop fullscreen, and no minimization was demonstrated. Does not force focus or scanout. | Can be a launch-only environment proposal; persisting a hint in window creation touches `internal/present/native.c`. [SDL documentation](https://wiki.libsdl.org/SDL3/SDL_HINT_VIDEO_MINIMIZE_ON_FOCUS_LOSS). |
| `KWIN_DRM_OVERRIDE_SAFETY_MARGIN=2000` | Later, low-confidence deadline experiment: replaces the default 1000 µs override with 2000 µs. Cannot fit a 20 ms stall into 4.167 ms; may increase buffering/skips. Startup setting; apply/undo requires restarting the compositor session. | No app code; system approval needed. [Commit margin](https://raw.githubusercontent.com/KDE/kwin/v6.8.2/src/backends/drm/drm_commit_thread.cpp). |

Do not treat `KWIN_USE_OVERLAYS` as force-scanout, or revive commit timing
(previously rejected after measurement). No evidence justifies changing beam
safety, ignoring focus-adjacent misses, or automatically re-arming the beam.
The best next *code* work, if a clean reproduction still needs attribution, is
monotonic focus and overlay map/unmap telemetry; it is instrumentation, not a
fix.

## Smallest display discriminator: one 25-second run

**For an operator to run while watching; not executed in this review.** This isolates
focus/desktop work from our layer-shell bar. It changes no settings and keeps
the beam **off**. Use an already open ordinary window wholly on HDMI-A-1;
no Spectacle, shell restart or screen recording during the test.

From `beamplay/` (the existing fixture is ~30 s):

```sh
mkdir -p logs
./beamplay play --fullscreen --output DP-1 --look presets/sd480.toml \
  --auto-beam=false --quit-after 25s \
  --timing-log "./logs/focus-bare-$(date +%Y%m%d-%H%M%S).jsonl" \
  ../phase0/clips/m_scroll_23976p.mkv
```

1. Wait ~5 s. Without moving the pointer, Alt+Tab to the HDMI window, then
   back after ~2 s. Wait ~5 s.
2. Move/click that HDMI window, wait ~2 s, then click back on the picture.
   Note only whether DP panels appeared. Let the player exit at 25 s; never
   press B. If the stimulus is uncomfortable, stop with Esc.

Read the named per-present log with `python3 -I tools/kwin_join.py LOG.jsonl`
and compare both output CSVs around its misses (ignore startup's first 2 s).
A repeat here establishes that our bar is **unnecessary**; pure Alt+Tab versus
pointer travel separates two stimuli. A clean run only weakens that path;
it does not prove the bar caused historical bursts. CSV alone still cannot
confirm scanout loss or name an effect. There is no bar counter in the bare
player; its full timing log supplies the miss evidence.

## Validation

Documentation only. `go build ./...` and `scripts/check.sh --cpu-only`
passed: **35 package runs across 18 tested packages**, including race checks.
The offscreen UI suite passed **386 tests in 130.311 s**. Runs in a
restricted environment failed on denied local sockets/headless Vulkan;
unrestricted reruns passed. No real display window or system-setting change was made.
