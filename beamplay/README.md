# beamplay usage

The reference setup uses 270-nit SDR white and a 400-nit peak from KDE System Settings →
Display & Monitor → HDR settings; use your output’s SDR brightness and peak brightness
values, and check what the player reads with `beamplay probe --no-gpu`.

`DP-1` is the reference setup’s output name; run `kscreen-doctor -o` in your desktop
session to list your outputs and use the matching name.

Commands below start in `beamplay/`. **Playback and calibration can flash.**
Plain `play` and `list play` start with the beam off. Press **B** once timing
qualifies. `compare`, `ab` and `play --auto-beam` request automatic activation
at planned rates of at least 49.5 Hz. See [planned rates](../DESIGN.md#cadence-planner).
For timing measurements use a fresh `--timing-log ./logs/NAME.jsonl` path.

```sh
sh scripts/check-deps.sh && . ./scripts/env.sh && go build -o beamplay ./cmd/beamplay
```

Build/runtime packages and installed versions: [system packages and build preflight](../docs/machine-assumptions.md#system-packages-and-build-preflight).

## Commands

| command | does |
|---|---|
| `beamplay list [--json] [--file PATH]` | print the console playlist, saved position and time left |
| `beamplay list play [--resume / --restart / --from N] [--window] [--file PATH]` | watch it from a text console ([console playlist guide](../docs/console-playlist.md)) |
| `beamplay play [flags] FILE` | play with the CRT look and beam |
| `beamplay compare [flags] PRESET... FILE` | play with up to nine presets on keys 1-9 |
| `beamplay ab --a P --b P [flags] FILE` | blind A/B of two presets on a looping segment |
| `beamplay pattern [flags] t1\|t2\|t4\|t4m\|decay` | calibration patterns (t4m: interactive linearity match; decay: dim fields, slow pans or a clip) |
| `beamplay version` | the release, and the commit it was built from |
| `beamplay monitors` | connected monitors, their names for `--output`, and which report HDR; works on a text console |
| `beamplay report [--film FILE] [--out FILE] [LOG]` | a [problem report](../docs/reporting.md) that leaves names out |
| `beamplay probe [--no-gpu \| --json]` | outputs, HDR reference/peak, Night Light; no window. `--json`: the outputs only, as JSON (the UI's output picker; no GPU) |
| `beamplay inspect [--json] [--config P] FILE` | media metadata (rates, colour, VFR, tracks); `--json` is the UI's schema (`ui/PROTOCOL.md` §2) |
| `beamplay config keys --json` | describe config keys, types, defaults, limits and layering classes; reads no config file |
| `beamplay config get\|set\|unset [--config P] [--json] [key=value... \| key...]` | read or atomically edit a config/preset; `set`/`unset` write nothing if any key is invalid; `unset` drops keys' lines (back to the default) |
| `beamplay tube FILE` | estimate the source's real line count |

`play` starts with the beam off unless you pass `--auto-beam`. `compare` and `ab` can turn
it on by themselves. The library's own setting does not affect these commands.

Automatic cadence detection preserves decoded progressive pictures unless the
container declares interlacing. Its image-detector fallback requires a consistent
field order; fine detail alone can resemble fields.

`play --check` prints the resolved configuration and probe results without
opening a display. It does not predict the file's cadence. `compare`, `ab`
and `pattern` also accept `--check`. Use `list` or `list --json` to inspect
a saved playlist.

## play

```sh
./beamplay play --config presets/hd.toml FILE
```

Standalone keys (see [library controls](../docs/controls.md) for the desktop
overlay) include **B** for the beam, **Space** for pause, **←/→** to seek
10 seconds and **-/=** for audio offset ±10 ms.
**Esc** closes an open panel or menu, then quits playback.
Tuning keys include **Q/A** for beam width,
**W/S** beam bloom, **E/D** horizontal softness, **T/G** grille size, **Y/H**
grille strength, **U/J** phosphor decay, **I/K** black lift, **O/L** white
nits, **X/Z** flash balance, **P** (single-file playback) save as `tune-<time>.toml` in the current
folder, **Backspace** reset. The OSD shows the cadence (`FPH 5/2 CRT 96`), brightness and missed
presents.

**V** opens the player’s shader settings at the lower right. The list follows
the shader features. Select a heading for its one-line idea, or a setting
for its value, help and range. **↑/↓** moves through the list, **←/→**
changes a value, **R** restores the selected setting’s config default, and
**Esc** closes the panel. Fixed settings show the reason. The letter-key
knobs use their usual steps. Other live changes use the same picture
preparation as switching a shader. Changes apply to the current session.

Click a slider or its **−/+** buttons, click a toggle, or scroll with
the wheel when pointer input is available. The desktop library overlay
has its own **T** panel and keymap.
The native panel loads Monaspace Argon Regular on opening. Set
`BEAMPLAY_PANEL_FONT` to an OpenType or TrueType font path to choose
another. A missing or unreadable font uses the built-in Go Regular face.

### Player-drawn playback bar

From this directory, run `mkdir -p logs` once, then
`./beamplay play --playback-bar --timing-log ./logs/playback-bar.jsonl FILE`.
The console launchers and `list play` enable the bar automatically.
Moving the pointer or pressing a key shows the bar for three seconds. The
direct-mode pointer follows the mouse across the whole picture. Pausing
or opening a drawer keeps the bar visible. The seek strip spans the top
edge. Hover for a time and chapter, or click to seek. Click a track to cycle it. Click volume to mute
or turn the wheel over it to adjust. Click the total time to cycle through
duration, time remaining and the local time the film will finish.

| Key | Action with the bar enabled |
|---|---|
| Tab / Shift+Tab, Enter | Focus the next / previous control and activate it |
| ← / →, Space | Seek, pause or resume |
| ↑ / ↓, M | Adjust volume, toggle mute |
| C, ↑ / ↓, Enter | Open the playlist, choose a row and start that entry. Clicking a row also starts it. Outside list playback the sole row restarts the file |
| N / P in `list play` | Next / previous entry, like the bar’s transport buttons |
| Shift+N in standalone single-file playback | Restart the file |
| / | Show or close the [details page](../docs/controls.md#details). F1 also works in a window |
| . | Open the standalone shader picker |
| ; | In a list, toggle stop after this file. In single-file playback, toggle the pinned bar and its tuning controls |
| V | Open shader settings |
| Right-click or <kbd>`</kbd> (backtick) | Open the playback menu |
| ↑ / ↓, → / Enter, ← | In the menu, choose a row, open or activate it, or return from a submenu |
| Esc | Close the open menu, panel or drawer, then leave playback |

The playback menu selects an audio or text subtitle track, including a
sidecar or subtitles off, or applies a look. It also toggles deband,
deflicker and the beam, and steps through a playlist. In single-file
playback it can restart the file. Click outside or press Esc to close it.
Look and source choices apply to the current player session.

A one-line notice near the top right reports track, look and source-fix
changes, playlist moves, save results and automatic beam withdrawal. It
leaves after three seconds. The notice gives way to subtitles that reach
its strip. The bar and menu keep their positions while a notice is shown.

The list drawer shows entry lengths, watched ticks and saved positions. The
current row is highlighted and the bar shows its number in the list, such
as `3/12`. See [console startup and pointer access](../docs/kms.md) for
direct display. To render still previews of the bar without opening a
window, run `. ./scripts/env.sh && go run ./tools/bar-preview OUTPUT_DIRECTORY`.
The preview also writes `menu.png` and `toast.png`.

A seek at or past the end shows the last frame and END OF FILE.
While paused, a seek, shader or subtitle change shows on the still.

The config is `~/.config/beamplay/config.toml` unless `--config` names
another; keys are in `config.example.toml`. Experimental startup GPU queue
priority is controlled by `gpu_priority`; see [GPU priority](../docs/gpu-priority.md).
Flags:

| flag | meaning |
|---|---|
| `--config PATH` | config file |
| `--look PATH` | shader/preset applied over the config; its user keys are ignored (`ui/PROTOCOL.md` §4) |
| `--save` | write this run's config + flags back to `--config` |
| `--check` | print the resolved launch config; no window |
| `--output NAME` | exact output name (`probe --no-gpu` lists them) |
| `--playback-bar` | enable the player-drawn playback controls and direct-mode pointer |
| `--fullscreen` | borderless fullscreen at native pixels |
| `--width/--height` | window size in logical pixels (not fullscreen) |
| `--white-nits N` | requested white, reduced to fit the model budget |
| `--crt-hz N` | target sweeps/s, subject to cadence limits. Zero selects the [defaults](../TIMING.md#defaults-for-240-hz) |
| `--pulldown` | for a positive fixed-rate target, round it to whole Hz and find a compatible grid. Pictures follow timestamps at normal speed and can get uneven repeats |
| `--tube-lines N` | simulated line count. Zero follows the source height |
| `--scanline-fit` | `integer` (may border), `fill` (fills) or `overscan` (crops) |
| `--phosphor-decay`, `--black-lift` | phosphor fade (refreshes, 0-0.5) and steady glass light (nits, 0-5) |
| `--fph-slew`, `--min-flash`, `--seam-soften`, `--flash-balance` | beam variations ([BUILD_SPEC §4.3](../BUILD_SPEC.md#43-beam)) |
| `--source key=value,…` | source fixes layered over the shader (deband, deflicker and their settings; `ui/PROTOCOL.md`) |
| `--kms` | direct display from a text console with configured peak and reference brightness ([guide](../docs/kms.md)) |
| `--start S` | finite, nonnegative start position in seconds |
| `--no-audio` | no audio |
| `--audio-lang L` | audio language preference (default `jpn,ja`) |
| `--audio-track N` | audio track N, from 0 (overrides `--audio-lang`; unavailable tracks report an error) |
| `--audio-offset-seconds S` | default audio latency offset (a saved `audio_device_offset."NAME"` for the open device replaces it) |
| `--audio-offset-extra S` | correction added to the device's offset (the UI's per-folder offset); kept across a device change, never saved |
| `--volume V` | audio gain 0-1 (1 = unity, the most; config `volume` and the socket clamp to 1 too) |
| `--sub FILE`, `--sub-track N`, `--sub-track sidecar`, `--no-subs` | external ASS/SSA file, embedded track (from 0), same-name sidecar, or none |
| `--slack-sweep`, `--slack-sweep-for DURATION` | Stress timing on one file and exit. [Measurement procedure](../TESTING.md#measure-playback-timing-slack) |
| `--present-queue N` | 1–6 frames waiting to be shown (default 3). Opt-in [comparison at depths 1 and 2](../TESTING.md#compare-short-present-queues) |
| `--reference-nits`, `--peak-nits` | supply display values. Direct mode also caps peak by the monitor's EDID |
| `--refresh` | prefer this rate among the largest direct modes. Window playback uses the opened desktop mode |
| `--output-watch DURATION` | recheck desktop output metadata every 30 s by default. Zero disables this check |
| `--timing-log PATH` | per-present JSONL; never overwrites |
| `--control PATH` | driven by the UI over a unix socket (`ui/PROTOCOL.md`) |
| `--guest P --guest-lut L` | guest-advanced preset path (LUT required) |

In timing-log `present` rows, `TimingReady` is the player's gated readiness:
it includes the wait for one steady second of hardware feedback after the
first decoded picture. `HardwareTimingReady` is the raw display qualification
before that gate. A true raw value alone does not mean B can enable the beam.
See [timing-log measurements](../TESTING.md#misses-from-ordinary-timing-logs).

Flags without a config key: `--config`, `--look`, `--save`, `--check`,
`--start`, `--control`, `--sub`, `--sub-track`, `--audio-track`,
`--no-audio`, `--no-subs`, `--timing-log`, `--guest`, `--guest-lut`,
`--source`, `--audio-offset-extra`, `--kms`, `--playback-bar`, `--slack-sweep`
and `--slack-sweep-for`.

The frame-drop tools below also use `--auto-beam`, `--quit-after`, `--drm-probe`,
`--count-clamps`, `--render-priority` and `--gpu-time`.

Automatic subtitles prefer a same-name `.ass` or `.ssa` sidecar, then
full-dialogue ASS/SSA tracks, preferring a default track. They can fall back
to signs-only ASS/SSA. Choose embedded SRT, WebVTT or mov_text explicitly.
`inspect` lists the tracks. The player draws text through libass before
scanlines, beam and mask. Bitmap tracks such as PGS and VobSub are unsupported.

### Fansub subtitle style

For a 1990s anime fansub look, set `subtitle_style = "fansub90s"` in
`~/.config/beamplay/config.toml`, or choose it in Settings → Subtitles, then
start the player again. The default, `"file"`, keeps the release's styling.
This is a user preference: switching shaders keeps it. Dialogue becomes pale
lemon yellow with a thick black rim, no shadow, regular sans lettering about
5 % of picture height, and bottom-centred placement. A tiny libass blur
softens the rim; the tube softens the whole line. Text tracks such as SRT
(selected with `--sub-track` or the tracks menu) get it too. Subtitles still
use the existing subtitle brightness and ceiling, before the tube stages;
there is no new work per display refresh.

`subtitle_font = "Cantarell,DejaVu Sans,sans-serif"` sets the system font
families in preference order. Cantarell is a common, friendly Linux face;
DejaVu Sans and generic sans provide fallbacks. If system font lookup fails,
the player logs it once and uses the file's styling and attached fonts.
For rounder, freely licensed
alternatives, install Varela Round or Nunito and put its family first. No
font is bundled. In this mode file font attachments are ignored, even for
signs, so they cannot replace your chosen family; missing sign faces fall
back to system fonts.

Only style fields change; inline ASS tags still win. Explicitly positioned
or moving signs keep their location, colours, size and styling through
libass's dialogue heuristic. Unpositioned signs can be treated as dialogue.
Inline colour/font/size tags stay in force. Ordinary `\k`/`\kf` karaoke keeps
its timing and words but gets the dialogue style: both karaoke colours are
yellow, so its colour highlight disappears unless inline tags set other
colours. `\ko` can still reveal the outline on each syllable. Positioned
karaoke keeps its script styling. This preserves typesetting where libass
recognises it, rather than moving every sign to the bottom.

The font and outline have offscreen coverage; readability and appearance
through the tube have not yet been judged by eye on a display.

## compare

Both comparison commands request the beam automatically once timing qualifies
at 49.5 sweeps/s or higher. Slower plans require **B**.

```sh
./beamplay compare --fullscreen --output DP-1 presets/sd480.toml presets/wega480.toml FILE
```

`compare` and `ab` take the output from the first preset or `--output`; the
default shaders (`sd480`, `pal576`, `wega480/576`) don't set one.

Keys **1-9** switch preset live at the current position; the OSD names the
one on screen. `--crt-hz N` (and `--pulldown`) apply to every preset.
Presets must differ only in live look keys (`config.LiveKeys`); others are
skipped with a reason. Tuning keys work as in `play`.

## ab (blind A/B)

```sh
./beamplay ab --output DP-1 --a presets/sd480.toml --b presets/wega480.toml --start 0 --loop 8 --trials 10 --fullscreen FILE
```

Choose a file at least 8.5 seconds long for this example.
Each trial plays the segment once as **1** and once as **2**, with a random
(seeded, `--seed N`) assignment, then keeps looping. **1**/**2** prefer one,
**0** no preference, **R** replay, **Esc** quit (answers kept). The same
automatic start rule applies as in `compare`. Trials with the beam off are
marked `beam_off`. Results go to `~/.local/state/beamplay/ab/ab-<time>.json`
(`$XDG_STATE_HOME/beamplay/ab/` if set), or to `--out FILE`. The directory
is created as needed, existing reports are never overwritten, and the saved
path is printed at the end. The JSON's `file` field contains only the media's
base name and a 12-digit SHA-256 hash of its absolute path, so equally named
files in different folders can be distinguished without storing those folders.
Results include an exact two-sided binomial p-value. `--start` and `--loop`
must be finite seconds; start is nonnegative and loop is positive.
The presets may differ only in live look keys
(`config.LiveKeys`); audio offsets and volume are A's.

## pattern

T1 (`t1`) is a raw-PQ brightness-step chart; T4 (`t4`) compares pulsed
and steady patches to check light linearity. T4 match (`t4m`) makes that
comparison interactive. The command below uses the reference setup’s values.

```sh
./beamplay pattern --config presets/hd.toml --refresh 240 --peak-nits 400 --reference-nits 270 --fph 2 --width 2400 --height 1350 t4m
```

Supply the output, refresh rate, peak and reference brightness in the
configuration or with flags for the standard patterns. Use `./beamplay probe
--no-gpu` to find them. Window launch still runs the desktop probe.
The default uses full test levels. `--calibrate=false` caps at 80 nits. `t4m` results go to
`t4-match-<time>.json` (or `--out`). Patterns never write the config.
`--fullscreen` applies to every pattern; for `t1`, `t2`, `t4` and `t4m`,
omitting it keeps the configured mode and `--fullscreen=false` overrides it.

`pattern decay` is a separate dim comparison at 96 or 120 Hz on a panel near 240 Hz, starting
at decay 0.25 with keys 1–6 for 0, 0.10, 0.18, 0.25, 0.35 and 0.50.
It can show static bands, slow pans or a silent film clip. See
[Decay calibration](../docs/decay-calibration.md) for exact commands and
required display values; no comparative viewing result is recorded yet.

## Frame-drop tools

```sh
tools/frame_suite.sh [-s 90] [-c presets/sd480.toml] [-r baseline,no-watch] [--pin] FILE
tools/ab_suite.sh [-r 4] [-s 300] [-c presets/sd480.toml] [-t START] BEFORE_BINARY AFTER_BINARY FILE
```

`frame_suite.sh` plays FILE once per configuration (fullscreen, automatic
beam requested, fixed length) and compares miss episodes per minute, GPU
time, lock waits, wake latency and GPU clock. `ab_suite.sh` interleaves runs
of two binaries. Logs go to `logs/`. `tools/kwin_join.py` matches misses to
KWin's perf CSV (`KWIN_LOG_PERFORMANCE_DATA=1`). Both suites retain
reports from usable runs and exit unsuccessfully if a player run or the report
command fails. A/B exposure adds individual beam-on intervals, excluding off
gaps; KWin statistics use those same intervals. Miss totals count lost
refreshes, while episodes group losses within 100 ms. Frame-suite discarded
feedback has no scanout time, so its startup cutoff uses the preceding timed
record in log order. Rearmed A/B runs still have a separate counting limit:
misses accrued while off can be included after rearming (see
[the report calculation](tools/ab_report.py)).

For existing logs, `python3 -I tools/misses_per_min.py` reports misses and
episodes per minute without opening playback. [TESTING.md](../TESTING.md)
explains pause accounting and the limits of sampled direct-mode feedback.

## Telecine scan

`python3 tools/telecine_scan.py FILE_OR_FOLDER...` prints a tab-separated table of sampled
cadence evidence; add `--json` for one JSON object per file. URLs such as
`sftp://host/path/episode.mkv` go straight to FFmpeg. Requires `ffmpeg`,
`ffprobe` and `python-numpy`. It opens no player and changes no media.
Defaults: three 20-second windows, skipping the first and last minutes;
`--windows`, `--seconds`, `--skip-ends` and `--timeout` adjust sampling (use
`--skip-ends 0` for short clips). Folder scanning is recursive.
Results distinguish 24p, 30/60 video, 3:2 fields, one repeat or two blends
per five frames, mixed footage and undetermined samples. JSON includes
rates, field flags, `idet`, `signalstats` differences and cycle phases.
Still windows are excluded from pattern fractions. Confidence is a heuristic
score, not a probability; a 30/60 result means no cadence was detected in
the samples, and cannot prove the whole file's origin. Unknown durations
and failed samples report errors; any error makes the exit status nonzero.
Cycle phases are relative to the window (positions 0–4); stability is the
fraction of complete motion cycles matching that phase. JSON also reports
coverage across phases and the number of eligible cycles.
Offscreen synthetic tests: `python3 -I tools/test_telecine_scan.py`.

## Layout

`cmd/beamplay` CLI · `internal/media` FFmpeg · `internal/gpu` libplacebo/cgo
and shader host · `shaders/` GLSL · `internal/beamref` CPU beam reference ·
`internal/clock` rationals and planner · `internal/present` window, vblank
clock, DRM matching · `internal/player` playback, compare, ab, pattern,
control socket · `internal/pipeline` beam safety (miss bursts) ·
`internal/config` config files, user/live keys · `internal/look` CRT look
(CPU side) · `internal/budget` brightness · `internal/signal`
scanlines/fit · `internal/osd` overlay text · `internal/probe` display
probes · `internal/calibration` patterns · `internal/tubedetect` line
count · `internal/subs` libass · `internal/audio` SDL audio · `presets/` ·
`ui/` the library window.

`present.Display` is the output contract used by `NativeRenderer`; the native
implementation covers both Wayland and KMS. `player/native_run_test.go` supplies
offscreen GPU images and scripted hardware feedback to test the real run loop,
picture worker and input safety together. Run these without a window or sound:
`go test ./internal/player -run '^TestNativeRun'`. The fake cannot judge real
scanout timing, native input/VT handling, or the OSD shader. Interface dispatch
allocations are checked by `go test ./internal/present -run TestDisplayDispatch`.

Compiled shaders are cached in `$XDG_CACHE_HOME/beamplay/shaders-v1.cache`
(or `~/.cache/beamplay/shaders-v1.cache`). The first launch compiles normally;
later launches reuse the cache while still warming every shader variant.
The cache has a 64 MiB limit for entries, is private to your user, and is tied
to the libplacebo version, Vulkan device and driver. A checksum catches damaged
files. Missing, obsolete or damaged files fall back to compilation. The player
reads the cache before playback and replaces it atomically after its workers
stop. It is safe to delete.

Audio seek/track restart preparation uses a 2 ms work budget per owner tick
(including seek/device work), with a finite block-count backstop. Cheap
preroll can finish without waiting through several otherwise idle 10 ms
ticks; slow calls yield before more preparation. Cancellation, queue alignment
and steady-playback sample handling retain their existing rules.
