# beamplay UI

The direct-mode helper is the `kms-host` subcommand of `beamplay/beamplay`; launch it
from the repository root with the shipped `beamplay/scripts/kms-host.sh` script.

`DP-1` is the reference setup’s output name; run `kscreen-doctor -o` in your desktop
session to list your outputs and use the matching name.

A Kirigami/Breeze window (folder browser + playlist; "the library window")
and fullscreen overlay for `beamplay`. It
starts `beamplay play` as a separate fullscreen process and drives it over the
control socket ([PROTOCOL.md](PROTOCOL.md)). The library window can sit on the
other monitor.

## Install and run

Needs PySide6 6.11 or newer, Kirigami 6, qqc2-desktop-style and layer-shell-qt from your
distribution ([installing](../../docs/install.md)), and ffmpeg on PATH. Nothing is pip-installed. Build the player
first:

```sh
cd beamplay && . ./scripts/env.sh && go build -o beamplay ./cmd/beamplay
ui/beamplay-ui [FILE|FOLDER...] [--no-play] [--beamplay PATH] [--db PATH] [--new-instance]
```

`beamplay-ui` is `python3 -m beamplay_ui` with this folder on `PYTHONPATH`.

- One FILE is queued with the playable files after it in its folder (natural
  order) and started. Several (opened or dropped together) are queued in
  natural order by name, never in the order they arrive. A folder expands to
  its videos. `--no-play` only queues.
- A second launch hands its paths to the running window (queued while a file
  plays, else opened) and exits; `--new-instance` skips this.
- Dolphin "Open with": `beamplay/ui/install-desktop.sh` from the repository root (undo steps in the script).
- The player is `beamplay/beamplay`, else `beamplay` on PATH (Settings →
  Player).
- Sockets live under `$XDG_RUNTIME_DIR/beamplay/`.

### Where your files are

The paths below are the defaults; the `XDG_*` variables move them.

| What | Where |
|---|---|
| Your config | `~/.config/beamplay/config.toml` (every key: [settings reference](../../docs/settings.md); commented example: [config.example.toml](../config.example.toml)) |
| Your key changes | `~/.config/beamplay/keys.toml` (defaults: [keys.default.toml](beamplay_ui/keys.default.toml)) |
| Your saved shaders | `~/.config/beamplay/shaders/` |
| A temporary suggested list | `~/.config/beamplay/suggested.toml` (only while it exists) |
| Built-in shaders (presets) | `beamplay/presets/`; the library window never writes them |
| Resume spots, watched marks, playlist, settings, folder memory | `~/.local/share/beamplay/library.db` |
| Stills of the remembered spot | `~/.cache/beamplay/stills/` |
| Player logs | `~/.local/state/beamplay/logs/player-*.log` (the newest 20; see [Player logs](#player-logs)) |

## Library window

- **Top:** the folder browser. Left, **Places**: Home, mounted drives
  (`/run/media/$USER/*`, `/media/$USER/*`, `/mnt/*`), recent folders and
  **Continue watching** (recently played unfinished files, one per folder;
  a click shows it in its folder, a double-click plays it). Right, a path
  bar (back, up, an editable path, reload) and the folder as a list:
  subfolders, then videos, in natural order, with a resume bar or a ✓. The
  last folder is remembered. Drag the splitter to resize; the split is
  remembered. Drives appear when mounted even if their per-user mount folder
  did not exist when the UI started.
- **Bottom left:** a 16:9 box with a still of the current or remembered spot,
  letterboxed or pillarboxed, never stretched, and "Remembered spot m:ss"
  (plus "Unsaved tuned shader · Save…" when there is one). Double-click or
  Enter plays from there. Below 900 px wide it sits above the playlist.
- **Bottom right:** the playlist. **Very bottom:** the now-playing bar.

The toolbar has Open, Open Folder, Add to Playlist and Settings. Ctrl+1 puts
the keyboard in the folder list, Ctrl+2 in the playlist, Ctrl+3 / Ctrl+,
opens Settings. Menu shortcuts follow `keys.toml` live.

| File menu | Key | Does |
|---|---|---|
| Open File… | Ctrl+O | one file, queued with the files after it in its folder, played |
| Open Files… | Ctrl+Shift+F | those files, in natural order |
| Open Folder… | Ctrl+D | the folder's videos (recursive, natural order), played |
| Add to Playlist… | Ctrl+Shift+A | files appended to the playlist |
| Recent ▸ | | the last 10 played files |
| Quit | Ctrl+Q | quits (asks first with unsaved tuning) |

- **Folder list keys:** ↑/↓, Home/End, PageUp/PageDown move; Enter opens a
  folder or plays a video; Backspace or Alt+↑ goes up a folder (the one you
  came from stays selected), Alt+← back; Ctrl+A selects the videos.
- **Selection:** click, Ctrl+click toggles, Shift+click selects a range.
- **Drag** rows (or the selection) onto the playlist; a line shows where they
  land. Files and folders from Dolphin drop the same way; dropped anywhere
  else they're opened. Playlist rows reorder by their grip or Alt+↑/↓.
- **Right click** (or the Menu key) on a row: Play, Play Next, Add to
  Playlist / Remove from Playlist, Open Containing Folder, Mark
  Watched/Unwatched (on a folder: the videos in it), Play Next Unwatched in
  Folder, Forget Remembered Tracks. On empty space: the File actions.

Double-click or Enter on a video replaces the playlist with that file and the
rest of its folder and starts the player fullscreen, at the resume position
if there is one. The position is saved on stop, load and exit. A crash
can lose progress since the last save. Past 92 % a file counts as watched.

The **Direct playlist** tab keeps a separate saved queue. Add from Folders
with **Add to Direct Playlist**, drag a selection onto the tab, or use
**Add files…**. It can play the list on the console or in a standalone
window and reads the saved progress when playback exits.
[Direct playlist guide](../../docs/console-playlist.md)

Moving to another item while the player runs (Enter at the end, N / Shift+N,
the bar's buttons, a playlist row, MPRIS Next/Previous) loads it into the same window: the beam
keeps running. If the player refuses the `load`, the shell restarts it (the
window blinks).

At the end of a file nothing starts by itself. While the player stays open,
Space or play/pause replays it; Enter in the player starts the next item.
Settings → Playback → "Play next episode automatically" loads the next
item at the end, but only through `load`: it never restarts the player.

Keys no control in the window uses (Space, M, `[`/`]`, B, …) go to the running
player; arrows only where the focused view doesn't use them. While connected,
Space and the library's play/pause button replay a finished file from the start.

### Per folder

A folder is a "series". The audio track, subtitle track, audio offset and
source fixes you pick while playing are remembered for the folder and used
for every file in it (tracks matched by language and title, else by index). An offset also
carries forward through the playlist: advancing keeps it, starting fresh
from the browser uses the folder's. Forget them from a row's menu or
Settings → Remembered per folder.

The still in the box is grabbed with ffmpeg when the player pauses (after
0.6 s) and when it exits, never while it plays.

## Playback overlay

For playback from Folders in a desktop window, fullscreen controls are layer-shell surfaces over the player on
DP-1 (Settings → Display → Output changes it with the player's output), never drawn into
the video. No surface takes the keyboard: the player forwards every key and
the shell routes it to the open menu, then the tune knobs (in tune mode),
then the keymap. This
keeps KDE's panels from popping up over the player. Hidden surfaces are
unmapped; the only animation is a short opacity fade.

- **Bar** (floating 32 px above the bottom, centred, half the screen wide;
  warm colours and lowercase Monaspace Argon). Row 1:
  the dim timing line `23.976 fps · 24000/1001 · fph 5/2 · crt 96 · tune ·
  av 0 ms · miss 0 · 480p` (the frame rate first, after the decode path when
  it isn't software, with tune and a nonzero av bright and miss red above 0;
  `480p` / `576p` whenever the shader is an SD tube (tube_lines set), nothing for HD;
  never shortened; while the player reports the beam off, `miss N` is an
  outlined `turn beam on` control: a click sends `beam` on=true, B's command and
  gate, so the player may still refuse it; only it is a button for
  accessibility, the other parts are plain text) and, right, the title, which gives way first. The title slot shows `beam off · <reason>` in red while the
  beam is off and you didn't turn it off, else for ~2 s an event (a toast,
  a player message), the chapter under the pointer on the seek line, or the
  EOF hint; with the pointer on a bar button or the beam control, its tip
  (`next item · n`) instead, even over beam off. Row 2: elapsed, a thin seek
  line with chapter marks (click or drag), total, then the transport
  buttons (drawn icons, a plate and rim on hover, a stronger plate and a
  pixel lower pressed): previous (Shift+N), play or pause (the icon is the
  action; Space; at EOF it shows play and plays the file again from the
  start) and next (N; dim and disabled on the last item, as in the menu). Row 3: `a` and `s` (language, name, i/n; a click switches),
  `shd`, the source marks (`db` deband on, `df` deflicker on, `db!` a deband
  that failed; empty when both are off), `vol`; a slot shows bright for ~2 s after it changes. Text that
  doesn't fit its slot (names, the title, the beam-off reason) scrolls
  slowly while the bar is shown: 1.5 s still, 30 px/s to the end, 1.5 s,
  and back; labels, language codes and indexes stay put. A hidden bar shows
  after the pointer rests within 8 logical pixels for 300 ms over the picture;
  crossing motion does not show it, and leaving cancels the wait. Keys,
  clicks, the wheel and explicit show actions show it immediately. It
  hides after 2.5 s while playing, and stays while
  paused, at the end, in tune mode or with the pointer on it.
- **Pausing** only pauses: the bar shows and nothing else appears. There is
  no pause panel, folder list or playlist in the desktop fullscreen overlay. The library window has them, and N / Shift+N and
  auto-advance still use the playlist.
- **Tune panel** (right edge, 28 % wide, above the bar; only in tune mode):
  the 9 knobs with values,
  sliders, −/+, **Save as shader…** and Reset. ↑/↓ pick a knob, ←/→ step it.
  "tuned · not saved" shows while the look differs from the shader. Save as
  shader… (or P) opens a name field typed with the forwarded keys (letters,
  digits, Space, Backspace, Shift); Enter saves it as a custom shader for the
  folder, Esc closes the field. T leaves tune mode.
- **Details** (/ or F1, top right, the bar's colours): rows the player sends
  (`details` in [PROTOCOL.md](PROTOCOL.md)), asked for once a second and only while
  it is open. Esc closes it. What the rows mean:
  [details](../../docs/controls.md#details).
- **Context menu** (right click on the picture, or C / Menu at the pointer):
  Pause/Play (Play from the start at EOF), Audio track ▸, Subtitles ▸ (text tracks; bitmap ones disabled),
  Audio timing ▸ (±10/±100 ms, Reset; stays open), Chapters ▸, Shaders ▸,
  Source ▸ (below; stays open),
  Next item, Previous item (or "Back to the start", as Shift+N would), the File actions (they go back to the library
  and open the dialog there), Tune mode, Show library, Quit. ↑/↓ move,
  →/Enter open a submenu, ← closes it, Esc or a click elsewhere closes the
  menu. Long columns scroll with the wheel; ↑/↓ keep the selected row in view.
  Both columns fit within the output; long labels are shortened with an ellipsis.

Mouse on the picture: the wheel is volume; a single click toggles pause after
the platform double-click interval. A double-click saves your place and returns
to the library, like Esc / L, without toggling pause. Bar controls and the
right-click menu do not count toward a picture double-click. Pointer motion
shows the cursor with the bar after the same dwell; motion over an already
visible bar refreshes its hide timer as before. Clicks show the bar and cursor
immediately.

### Leaving playback

**Esc** closes the menu or the name field if one is open. Otherwise it goes
back to the library: the player pauses, the position (and a tuned look, see
below) is saved, the player quits gracefully, and the library window comes up
with the still and "Remembered spot". Play (the now-playing bar, Space,
Enter, or a double-click on the box or a row) starts again there with the
folder's tracks, offset and shader. L, Show library and the File actions do
the same.

Esc never quits the UI by itself. It is pinned to `back` (other keys can be
added to `back`; a keys.toml that gives Esc to another action is ignored for
Esc). In the library window it first closes an open menu, dialog or field;
otherwise it asks "Quit beamplay?": Quit / Cancel, plus Stop playback while a
player runs. Cancel has focus, and Esc or Enter on the prompt cancels.
**Ctrl+Q**, **File → Quit** and closing the library window (Alt+F4) quit
without that prompt. Alt+F4 on the
player window ends playback only; the UI stays.

## Keys

Defaults are in [`beamplay_ui/keys.default.toml`](beamplay_ui/keys.default.toml).
Override in `$XDG_CONFIG_HOME/beamplay/keys.toml` (`action = ["Key",
"Shift+Key"]`) or in Settings → Hotkeys (click a key, press the new one; a
key already in use asks before moving; × removes one key; reset per action
or all). An action listed there replaces its defaults; a key it takes is
removed from the default that had it. The overlay reloads the file live.
Errors go to stderr. If every key in an override is rejected, its defaults
stay; an explicit empty list (`pause = []`) deliberately unbinds the action.
Valid keys in a mixed override still replace the defaults. Entries for actions
that no longer exist (e.g. `playlist`) do nothing; the page offers to remove
them. Every change on the page rewrites keys.toml with the keys in effect, so comments in
it and entries the page reports as errors are dropped. After an edit the
keyboard focus stays on the row (after a ×, on the next key, else on +).
Removing a shader's last key removes its row and returns focus to Bind a
key…. Esc cancels key capture and returns focus to its starting control.

How far the keys move is set in Settings → Hotkeys → Steps (short and long
seek, volume, audio offset and its big step; db settings `step_*`, used from
the next key press). Each step names the keys bound to it now. The table
shows the defaults.

| Key | Action |
|---|---|
| Space | pause / play (at EOF: play again from the start) |
| ←/→, Shift+←/→ | seek 10 s / 60 s |
| ↑/↓, wheel | volume ±5 % |
| M | mute |
| `[` / `]`, Shift+`[` / Shift+`]` | audio offset −/+10 ms, −/+100 ms (`{` `}` count as Shift) |
| `\` | audio offset back to the device's own (drops the folder's correction) |
| A / S | next audio / subtitle track (subtitles include off, skip bitmap tracks) |
| P | nothing in fullscreen (no fullscreen playlist); Save as shader… in tune mode |
| N / Shift+N | next / previous playlist item; Shift+N 3 s or more into an item (or with none before it) goes back to its start first, and a second press within 3 s goes to the previous item (any other seek in between cancels that); right after a move, before the new item has loaded, Shift+N goes back to the item before it |
| Enter | next item, only at the end of a file |
| Ctrl+S | save a clean source-frame PNG (no shader or subtitles) |
| Ctrl+K | skip opening: next chapter within 3 minutes, else +90 s |
| PageUp / PageDown | previous / next chapter |
| C, Menu | context menu |
| L | back to the library |
| Esc | close the menu, else back to the library (in the library window: "Quit beamplay?"); fixed |
| B | beam, through the player's timing gate |
| F, Tab | show the bar |
| / , F1 | the details page on/off: timing, then the film |
| T | tune mode on/off |
| `,` / `.` | previous / next shader of Custom + Suggested (wraps) |
| 1–9 / 0 | suggested shader 1–9 / back to the folder's shader, else the default shader |
| Ctrl+O, Ctrl+Shift+F, Ctrl+D, Ctrl+Shift+A | File actions (from fullscreen: back to the library, then the dialog) |
| Ctrl+, / Ctrl+Q | Settings / quit |

**Save source screenshot** and **Skip opening** are also in the right-click
menu and rebindable in Settings → Hotkeys. Screenshots decode the source frame
containing the reported playback position (including the final picture after
an arbitrarily long hold at EOF)
in a background ffmpeg worker. They select the same video stream as the player,
keep full resolution including odd dimensions, and make anamorphic pixels
square. Capture time is clamped to the last decoded frame, while the filename
keeps the reported clock time. They go to
`$XDG_PICTURES_DIR/beamplay/` (also reads `user-dirs.dirs`, fallback
`~/Pictures/beamplay/`) as `<file stem> <hh-mm-ss.mmm>.png`; repeated captures
get a numbered suffix. Long source stems are shortened at a character boundary
to fit the destination filesystem, keeping the timestamp and counter. PNGs use sRGB colour, with BT.709/601 tags honoured
(untagged SD assumes 601, HD 709). PQ/HLG HDR uses zscale + Mobius tone mapping;
if those ffmpeg filters are unavailable, a toast explains why it cannot save
an HDR frame. A toast confirms the filename or reports the error.

With the menu open, the arrows and Enter drive it; in tune mode ↑/↓ pick a
knob and ←/→ step it. Otherwise, paused or playing, every key does what the
table says (↑/↓ volume, Enter the next item at the end of a file).

**Tune mode** (T): Q/A beam width, W/S bloom, E/D horizontal softness, R/G
grille size, Y/H grille strength, U/J phosphor decay, I/K black lift, O/L
white nits, X/Z flash balance (up/down), P Save as shader…, Backspace reset. So A, S, P and L
mean tune there, not tracks, playlist or library. Grille size up is R (the
player's own key is T, which here leaves tune mode). The shader keys still
work.

## Shaders

- **config.toml** (`~/.config/beamplay/config.toml`) is yours. Its user keys
  (output, audio, display) always apply.
- **A shader** is a preset .toml laid over it with `play --look` (live: the
  `look` command); it sets only the look. **Base shaders** are
  `beamplay/presets/**.toml` and are never written. **Custom shaders** are in
  `$XDG_CONFIG_HOME/beamplay/shaders/` and its subfolders, named by their
  `# name:` line. **My config** is no shader: config.toml's own look.
- **Suggested** is every entry of `presets/suggested.toml`
  (`presets/SUGGESTED.md`): #1-9 have the number keys, #10 on sit under
  **More suggested**. A temporary test set: while
  `$XDG_CONFIG_HOME/beamplay/suggested.toml` exists it replaces that list
  (and the 1–9 keys), with paths absolute or relative to it; delete it to go
  back. A malformed list is reported on stderr and leaves Suggested empty;
  the library still opens.
- **Descriptions:** a suggested shader shows its `why`; any other shader
  its `# why:` line (every base preset has one; add one to a custom shader
  by hand). The fullscreen menu shows it as a dim second line, View ▸ Shaders
  as a tooltip, Settings → Picture under the picker.

Shaders are offered in the context menu's Shaders ▸, View ▸ Shaders and
Settings → Picture, in the order Custom, Suggested, My config, All (one entry
per presets folder). In the two menus, custom shaders at the top of the
shaders dir are listed inline and each subfolder is its own submenu
(`night/`, `night/old/`); Settings → Picture lists them as `folder/ name`.
The active one has a check. View ▸ Shaders and Settings → Picture also
rename and delete custom shaders (rename rewrites only the `# name:` line).

- **Picking** switches live. A shader that changes a key that can't switch
  live (`color_profile`, `pq_mapping`, `gamut`) shows "(restart)"; picking it again warns "the screen
  will blink" and restarts the player at the same spot after 1.5 s. Nothing
  else restarts the player for a shader.
- **Keys:** `,` / `.` walk Custom (top level, then each subfolder) and then
  every suggestion (#10 on too: the cycle is what the menus list above My
  config; a shader in both lists comes once), wrapping; 1-9 pick suggested
  #1-9. **Keys for one shader** (Settings → Hotkeys, at the end: pick a
  shader, Bind a key…, press it) are unbound by default and saved in
  keys.toml as `"shader:custom/<path>"`, `"shader:base/<path>"` or
  `"shader:config"` (no .toml). A rename keeps the key (the file stays); a
  deleted or moved shader shows "(not found)" there and its key only says so.
  Its binding stays until you remove it with × or the row's remove button;
  cleaning up retired actions keeps these shader bindings.
  The fullscreen menu shows such a key on the shader's row.
- **Remembered:** a menu pick becomes the folder's shader and the global
  default; a key pick only the folder's. `0` goes back to the folder's
  shader, else the default. With no choice yet, the default is the first
  suggestion, or My config if config.toml exists.
- **Save your shader changes?** When you leave a tuned player (Esc, Stop,
  Quit, closing the window, MPRIS Quit, moving to another file) the library
  window asks for a name (default "<shader> (tuned)"): Save makes it a custom
  shader for the folder, Don't save drops it, Cancel keeps it unsaved for the
  next start in that folder (and cancels a quit). Quitting still asks about
  that pending shader while an untuned file from another folder is playing.
  A save interrupted by player exit is reported; its old timeout or reply
  cannot stop a later player run.

## Source fixes

Deband (smooths banding and blocking in flat dark areas, mpv's deband) and
deflicker (evens out film-scan exposure flicker) fix the file, not the tube,
so they are not part of a shader: the player keeps them as a source layer on
top of the look (config.toml < shader < source layer; PROTOCOL.md `source`).

- **Source ▸** in the fullscreen menu: Deband and Deflicker, each a check
  (what plays now) and Light / Normal / Strong / Custom. Picking a strength
  turns that fix on. The menu stays open; a toast says what changed
  (`Deband on · strong`), and the bar's tracks row shows `db` / `df`.
  While connected, strength checks follow the player's reported numbers,
  including when it refuses a saved choice.
- **Remembered per folder** (table `folder_source` in library.db), per field,
  over the **default** in Settings → Source. The folder's choice wins; **Use
  default for this folder** forgets it. Remembered per folder lists it and
  Forget clears it. A field neither sets is not sent, so a shader that still
  sets the key plays with its own value (base shaders: off). In Settings
  each fix's default is **Not set (the shader decides)**, **Off** (off even
  over a shader that turns it on) or **On**; **No default** clears both.
- **Strengths:** deband Light 1 pass / threshold 32 / radius 16 / grain 16,
  Normal 2 / 48 / 16 / 32 (the player's default, mpv's threshold and grain),
  Strong 3 / 96 / 24 / 48; deflicker 0.5, 0.8 and 1 (window 0.5, 0.5, 1 s).
  Custom is the numbers in Settings → Source (checked against the player's
  ranges).
- **Applying:** a start passes `play --source`; a running player gets
  `source` when the choice changes or a `load` moves to a folder with
  another one (after the folder's shader). It switches like a shader, at the
  same spot, and keeps tuning. A deband the GPU can't run shows as a toast
  and `db!` (status `source.deband_error`). After a reconnect to the same
  player the UI checks status `source.set` against what it last sent and
  resends when they differ (a change made while disconnected).

## Shader editor

View ▸ Shaders ▸ Edit Shader…, or Settings → Picture (Edit shader…, or
Edit… next to a custom shader), opens the editor on a shader. It edits a
custom shader or **My config** (config.toml's look keys) through
`beamplay config set --config FILE`, one field at a time, so the player
validates every value (its error shows under the field, "Not saved: …") and
the file keeps its comments and `# name:` line.

- **Grouped by feature:** one group per picture feature file
  (`beamplay/shaders/`, [shader-features.md](../../docs/shader-features.md)),
  titled with the feature's name and headed by its own Idea and Settings
  sentences. Groups with editable settings come first, in feature order;
  groups whose settings are all read-only follow in feature order, collapsed
  under their own names. This uses the key permissions below, so it also
  applies to new features. The player says which feature owns
  each key (`config keys --json`, `feature`; PROTOCOL.md section 3), so a
  new feature file's keys appear here with no UI change: an editable field
  with the player's description as help and its range. `ui_config_policy.py`
  `FIELDS` adds labels, units, steps and the editor's own help for the keys
  it knows; it does not choose groups. Deband and deflicker (the source
  fixes) show only a note pointing to the Source menu, unless the file
  still sets them (then read-only). `color_profile` and `pq_mapping` are
  marked "(restart)". The damper-wire and video-link groups start
  collapsed; the base shaders keep them off/RGB (DESIGN.md).
- **Read-only here:** `crt_hz`, `pulldown`, `fph_slew`, `min_flash`,
  `seam_soften` (they set how the picture flashes) and `tube_lines`,
  `tube_samples`, `scanline_fit` (chosen per shader on purpose), with a note
  in their group; `gamut` has only "accurate". `READONLY` and `KEY_NOTES`
  in `ui_config_policy.py` are the one place that lists them; a new key is
  editable unless it is added there. A look key the player names no feature
  for (an older player) shows read-only under "Other look keys".
- **Where a value comes from** is written next to it: "set in this shader",
  "from My config" (a key the shader doesn't set plays with config.toml's
  value, so that's what it shows), "default" (neither sets it), or for My
  config "set in config.toml" / "default". The undo button removes the key
  (`beamplay config unset`).
- **Base and suggested shaders** open read-only. **Duplicate as custom…**
  copies any shader (base, suggested, custom or My config) to a new
  `<name>.toml` in the custom shaders dir with a `# name:` line, without user
  keys or `beam`, and opens the copy. Nothing under `beamplay/presets/` is
  ever written; user keys and `beam` are refused in the editor. The unsaved
  tuned shader (`.unsaved.toml`) opens read-only until the save prompt names it.
- **Applying:** edits apply from the next start. If the edited shader is the
  one on screen, the editor offers **Apply to the player** (`look` with the
  same path, not remembered anywhere). Edits made while an apply is pending
  stay unapplied until you apply again after its reply. A shader switch restarts the player's
  tuning, so it warns that unsaved tune changes are dropped (louder while
  status `tuned`). A "(restart)" key answers "needs restart"; then **Restart
  the player** restarts it at the same spot (the screen blinks once).
- **Applying re-reads config.toml**, including hand edits and removed keys,
  with the original launch flags. If it is invalid, the player keeps the
  current picture and reports the error. A deleted config uses defaults under an existing shader;
  if that changes a setting which needs a restart, applying is refused.
  Window, display, audio-language and subtitle choices need a restart: the
  reply names changed keys. Audio offset, saved device offsets, volume and
  drift correction keep their running values when a shader is applied;
  use their audio controls or restart to change them. The explicit source
  fixes still sit on top of the new shader.
- Esc in a field leaves the field; Esc again closes the editor.

## Beam on automatically

The player always starts with the beam off. With Settings → Playback "Beam on
automatically" (default on) the shell turns it on once per start when timing
qualifies and the planned rate is about 50 Hz or faster, unless you turned it off with B this session and haven't turned
it on again. Quick successive toggles keep the last accepted choice.
If the beam drops
within 5 s of a change the shell made (shader, load, seek, chapter, track,
restart), it turns it back on once when timing is ready again (waiting up to
30 s; never twice within 10 s). A missed-present burst during plain playback
is never undone, including after reconnecting the control socket to the same
player. While the beam is off and you didn't turn it off, the bar
and the now-playing line show why (no toast).

## Direct display mode

Turn on **Direct display** in the toolbar (also in View and Settings →
Playback) to play files from Folders without the desktop in between. It is off
by default. It uses a waiting console helper, or starts the optional service.
The **Direct playlist** tab has its own Play buttons. [Direct display startup and controls](../../docs/kms.md#from-the-library)

## Settings

Settings edits only config.toml, through `beamplay config get/set`; it never
writes a shader or anything under `beamplay/presets/`. `set` edits the file in
place: only the changed keys' lines change, comments and other keys stay.
Playback, Audio, Subtitles, Display and Window show the user keys; look keys
belong to shaders and tune mode and are refused under Advanced. User keys no
page places are under Advanced as raw `key = value`. The player validates;
errors show under the field and nothing is written.
**Subtitles** offers File styling or `fansub90s` (pale yellow dialogue with
a black rim), plus the fansub system font preference list. These take effect
at the next player start, including when selected from the library. Signs
and inline tags are preserved where libass recognises them; details and
font suggestions are in [the player README](../README.md#fansub-subtitle-style).
This style has not yet been judged by eye through the tube on a display.
**Source** (the default deband / deflicker and the Custom strength's
numbers) is the shell's own, in library.db, not config.toml (Source fixes
above).

**Audio offsets.** The player starts with the **device's offset plus the
folder's correction**. The device's offset is its
`audio_device_offset."NAME"` (Settings → Audio → Devices; removing one goes
through `beamplay config unset`), else the default audio offset
(`audio_offset_seconds`). The folder's correction is what Remembered per
folder keeps: status `audio_offset` minus `audio_offset_base`, passed as
`play --audio-offset-extra`, and sent absolute (base + correction) with an
in-place `load`. So a saved device offset never hides a folder's sync fix,
and the fix follows you to other headphones; the playlist carries the
correction too. The devices listed are those in config.toml and those the
player reported while playing (status `audio_device`, kept in the db). The
fullscreen menu's Audio timing shows `device + folder` (a long device name is
cut in the middle). **Save as offset for <device>** saves the current total
through `config set`, then resets this folder's correction and the playlist's
carried correction to zero. It also updates the running device's base, so
Reset uses the saved value immediately without changing the sound timing.
The confirmation names the device. A failed save leaves the offsets alone.
A status without `audio_offset_base` (an older player)
counts `audio_offset_seconds` as the base everywhere. Device keys are spelled
as the player spells them (Go `strconv.Quote`), so a name with control
characters still matches.

**Output** lists the outputs from `beamplay probe --json` with mode and HDR.
Picking one writes config.toml's `output` and the overlay's
`overlay_output` together. With neither set, the first film goes to the only
monitor with HDR on, which is then remembered as `overlay_output`. A warning
shows when the chosen output has HDR off or isn't connected (the player needs
HDR there; nothing changes display settings for you). When the probe fails,
outputs it couldn't check aren't called "not connected". Without a
config.toml, both pickers say that saving creates it, which changes plain
`beamplay play`'s window from 1280×720 to the Window size.

**Window** (fullscreen, width, height) is for `beamplay play` run by hand:
the library always starts the player fullscreen and never windowed.

**Picture** shows the active shader, **Save as my config** (copies the keys
the active shader sets into config.toml; never user keys or `beam`), **Edit
shader…** (the shader editor above), the default shader for new folders, and
the custom shaders (Edit…, Rename…, Delete…). Playback also has the
automatic options above and the notification hold below. Remembered per
folder lists and forgets folder tracks, offsets and shaders.

## Player logs

Each run's stderr goes to
`$XDG_STATE_HOME/beamplay/logs/player-YYYYmmdd-HHMMSS.log` (default
`~/.local/state/beamplay/logs/`): a header (time, file, argv), the player's
lines (`event=plan`, `event=look_prepared`, …), the shell's own `# ui: …` notes
(beam off and why, restores) and the exit code. The newest 20 are kept.
View → Open player log opens the newest.
The log names what you played. **View → Make a problem report** saves
`report-*.txt` beside it, with names withheld and the system's details added, and opens
it: see [how to report a problem](../../docs/reporting.md).

Start the library with `BEAMPLAY_TIMING_LOG=1 beamplay/ui/beamplay-ui` (from
the repo root) to also write `timing-YYYYmmdd-HHMMSS.jsonl.gz` in that directory
(`=plain` leaves out the compression, for `tools/miss_watch.py`).
These contain one JSON row per display refresh for timing investigations
(`tools/kwin_join.py`), about 120 MB an hour at 240 Hz, or 1.3 GB uncompressed. At player start
and exit, the oldest timing logs are removed until at most 20 files and
8 GiB remain, whichever limit bites first.
The running file is never deleted and can temporarily exceed the cap until
exit; pruning does no periodic work during playback. The limits are
`TIMING_LOG_KEEP` and `TIMING_LOG_MAX_BYTES` in `beamplay_ui/session.py`.
Copy evidence you need to keep outside this directory before another run.

`event=look_settings` records the shader's absolute `path` (`"none"` without
one) at launch and after each successful live shader switch, including a
switch to an identical shader under another name. It lists the effective
layered values of `phosphor_decay`, `black_lift`, `fph_slew`, `crt_hz`, `gain`,
`white_nits`, `min_flash`, `seam_soften`, `tube_lines`, `mask` and `mask_type`.
Zero `crt_hz` means automatic cadence (the `plan` event gives the resolved
rate); zero `tube_lines` means the source's lines. With `--timing-log`, the
same event is also a JSONL row with these keys in its `Look` object. Settings
are logged only at launch and shader switches, not on every refresh or tune
key press.

## Desktop integration

MPRIS (`org.mpris.MediaPlayer2.beamplay`) for Plasma's media controls, and a
sleep inhibit while a file plays unpaused.
Media-control position requests identify the file, so a delayed request for
an earlier file cannot seek a replacement playlist's item at the same row.

Settings → Playback → **Hold desktop notifications while playing** is on by
default, saved in `library.db` (`hold_notifications`). On KDE Plasma it holds
notifications from player start until exit, including pause and EOF, and
releases them on stop, error, player crash or UI exit. Turning it off releases
the hold immediately. This uses Plasma's `org.freedesktop.Notifications`
`Inhibit(ssa{sv}) → u` / `UnInhibit(u)` extension, through python-jeepney.
Other desktops may lack it: a failure is logged once and playback continues.

## Tests

The suite is unittest (no pytest), offscreen Qt with throwaway XDG dirs and
a private dbus-daemon, so it never touches the display, your library.db or the
session bus. It runs with `scripts/env.sh` sourced or not.

```sh
cd beamplay/ui
python3 -I -m unittest discover -s tests -t tests              # all, roughly 2–3 min; varies with cache and machine load
python3 -I -m unittest discover -s tests -t tests -p test_session.py -v
sh tests/load_run.sh [BURNERS] [NICE] [RUNS]                   # under CPU load
python3 -I tests/render_overlay.py OUTDIR                      # overlay → PNGs
python3 -I tests/render_bar.py OUTDIR                          # stable 4K bar PNGs
python3 -I tests/render_library.py OUTDIR [W H]                # library window → PNGs
python3 -I tests/render_editor.py OUTDIR [W H]                 # shader editor → PNGs
```

The bar renders fix scroll positions and highlights explicitly and crop Qt’s
fractional-scale backing store to 3840×2160; repeated runs produce identical
PNGs for visual diffs.

`beamplay_ui/session.py` owns the player process and socket lifecycle.
`beamplay_ui/player_client.py` owns command names and fields (`session.client`)
and the typed `session.status` snapshot. Read its named attributes and presence
flags rather than JSON keys: a missing old-player field can differ from an
explicit null. The overlay's status view falls back to hello for absent fields.
`tests/test_player_client.py` checks this boundary and the shared protocol samples.

`tests/fake_player.py` stands in for the player on the control socket
(`FAKE_*` environment variables switch on old-player, refusal, delay and
beam-drop behaviour; see its docstring) and `tests/fake_cli.py` for
`beamplay config`. Waits use `spin(cond)` with generous deadlines, so a
loaded machine slows the suite rather than failing it.

## For agents

**The async-load rule (don't break it).** With PySide6 6.12, a synchronous
QML load that imports `org.kde.kirigami` deadlocks on the GIL
(`QQmlApplicationEngine.load()` / `loadData()` hang). Use
`QQmlComponent(engine, url, QQmlComponent.Asynchronous)` and `create()` from
`statusChanged` (`app.AsyncLoader`). Import every QML module the UI uses in
`qml/Main.qml` (and `qml/overlay/Overlay.qml`); avoid synchronous
`Qt.createComponent()` or `Loader { asynchronous: false }` on files that
import other modules.

**Focus.** Overlay surfaces keep keyboard interactivity None and nothing calls
`requestActivate()` or raises a window while the player is fullscreen; the
library window is raised only after the player has exited.

**Overhead.** Adding several files inserts and saves the playlist as one batch,
avoiding a complete queue rewrite for each added file. Newly seen files are
recorded in one database transaction, preserving existing probe and resume data.
History queries fetch played files, and Next unwatched reads only its folder.
The shell renices itself to 5; `spawn.py` forks the player from
a launcher thread kept at nice 0. Inspecting playlist files waits while a
player runs (the paused still doesn't); folders are listed on a worker
thread (scandir, no stat per file); background ffmpeg and `inspect` run
under `nice -n 19 ionice -c 3`. Status (~10 Hz) reaches QML only when a shown
value changes; the library window updates once a second while inactive.
The overlay shares one hello/status fallback view across its readouts until
status or hello values change, instead of reconstructing it for every field.
Each partial update and fallback merge constructs one immutable snapshot;
explicit null still overrides a fallback, and missing fields retain their meaning.
MPRIS coalesces status changes for 100 ms from the first change, so a burst
of control updates cannot keep postponing the desktop's media notification.

**D-Bus** is jeepney on a QSocketNotifier (`dbus_qt.py`), async: QtDBus in
PySide6 6.12 can't send MPRIS's int64 or the portal's uint32.

**Config metadata.** At startup the config worker asks the selected binary for
`config keys --json` once; settings, shader fields/copy filtering and source
custom numbers share that cache. Failed commands or malformed replies use
`config_keys_fallback.json`, a snapshot of the Go key table. Older
`config get` replies retain their own defaults and key lists. Changing the
Player setting selects a separately cached table.

Refresh the fallback from the selected build with
`./beamplay config keys --json > ui/beamplay_ui/config_keys_fallback.json`
from `beamplay/`; it records the complete key table, including descriptions.
When adding user keys, also update the fake CLI's defaults and key list and
the `user_keys`/`dropped` lists in `tests/fixtures/ui_fields_before_metadata.json`.
Keep that fixture's recorded controls unchanged unless the controls change.

`ui_config_policy.py` owns the library's labels, Settings layout (the shader
editor's groups come from the player), permissions, editing
and key steps, and Light/Strong source recipes. Deliberate differences are
named there: positive editor floors (white 1, gain/beam width 0.01), enabled
custom deflicker minimum 0.05, Normal deflicker 0.8, whole-number grille size,
integer damper choices, and absolute-first PQ choices. Normal source numbers
otherwise follow the player defaults; saved Custom numbers still win. Tests
compare all controls with the values recorded before migration and reject
new config range declarations outside the policy module.

Module docstrings in `beamplay_ui/` say what each file owns; `tests/` has one
file per area.
