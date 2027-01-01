# beamplay ↔ UI contract (v1)

The shell (`ui/`, PySide6 + QML) starts a separate Go player and exchanges
newline-separated JSON (structured text) over a local Unix socket. It also
uses `beamplay inspect --json`, `beamplay config` and `beamplay probe --json`;
media facts, setting values and display output choices come from those tools.
`beamplay config keys --json` supplies shared field metadata; older players
that lack it use the UI's recorded fallback metadata.
It reads preset lists and description/name comments, key names a shader sets,
and `tube_lines` from the look/config for the bar (status lacks that field).
FFmpeg grabs stills and clean source screenshots in background helpers.

`beamplay_ui/player_client.py` owns command names/fields and turns messages
into a typed `Status` snapshot. `session.py` owns the process and socket.
Consumers use named status attributes and presence flags: an absent field
from an older player can differ from an explicit null. The overlay falls
back to `hello` only for absent fields. This is a UI boundary, not a new
wire-protocol version. The Go command wires optional renderer/window services
through `player.Capabilities`; unsupported operations still return errors.

The pure Go wire types and JSON codecs live in `internal/player/control`;
the socket server, command execution and model state stay in `internal/player`.
Keys and socket preset/tune requests share named model actions. Within one
poll, preset and tune requests retain their existing bitwise-OR batching;
selection happens before tuning, after immediate commands and load/look reports.
For sliders, `tune` with `action:"step"` and a knob `code` (1–18) applies
each step immediately in request order, bypassing key batching.
An explicit-path tune save remains immediate. Protocol samples and a recorded
master comparison pin the messages and errors. See
[the request mapping](../internal/player/control/README.md).

## Console playlist handover

The Direct playlist tab writes the M3U and reads `beamplay list --json --file PATH`.
The reply contains ordered `rows` (path, duration, position, watched, updated,
missing), the zero-based resume row `current`, its `position`, `remaining`
seconds and the count of remaining files with `unknown` length. A cursor at
the row count means there is nothing left to resume. `finished` distinguishes
a completed list from one with only unavailable files left. `initial` is the
starting row stored in the M3U.

On the helper socket, a first request such as
`{"cmd":"list","cwd":"/path/to","args":["--resume","--file","/lists/list.m3u"]}`
runs `list play`. It also accepts `--restart` and an optional absolute
`--timing-log PATH` before `--file`. Started, stderr, exit and stop handling
are shared with the single-film request. The helper switches back before
sending exit. The list player handles keys locally and saves its own resume
record. For window playback the library runs `list play --window` directly.
[Console playlist file formats](../../docs/console-playlist.md).

## 1. Control socket

`beamplay play --control PATH [flags] FILE` (also `compare`) listens on a unix stream
socket at PATH (removed on exit; refuse if PATH exists and is live). One client at a
time; a second connection gets `{"ev":"error","error":"busy"}` and is closed. If PATH
exists but nothing accepts a connection on it, the player unlinks it and listens; if a
live server answers, the player refuses to start (exit 1). Newline-delimited JSON, UTF-8,
one object per line, both directions. Unknown fields are ignored; unknown `cmd` gets an
error reply. The player keeps running if the client disconnects; built-in keys come
back on disconnect (see Input).

### Commands (shell → player)

Every command may carry `"id"` (any JSON value); the reply echoes it:
`{"ev":"reply","id":…,"ok":true}` or `{"ev":"reply","id":…,"ok":false,"error":"…"}`.

| cmd | fields | effect (existing path it reuses) |
|---|---|---|
| `seek` | `to` (s, absolute) **or** `by` (s, relative) | SeekGeneration/SeekSeconds |
| `pause` | `paused` bool; omitted = toggle | Safety.Paused |
| `volume` | `level` 0.0–1.0 (1.0 = unity, the most; higher is clamped to 1.0, as are config `volume` and `--volume`) | new: SDL audio stream gain |
| `mute` | `muted` bool; omitted = toggle | new |
| `audio_offset` | `to` (s) **or** `by` (s) | Replace the requested offset (`to`) or nudge it (`by`), clamped ±10 s |
| `audio_offset_base` | `name` (device), `to` (just-saved seconds) | Adopt a device base after `config set`, clearing the folder correction. Keeps the current total when that device is still playing; does not write config. |
| `beam` | `on` and `auto` are optional booleans | Omit `on` to toggle as with B. Automatic starts and restores must include `"on":true,"auto":true`. |
| `preset` | `index` (0-based, compare mode) | select the compare preset |
| `tune` | `code` 1–20 (tune.go codes), or `action`: `save`/`reset` | apply a tuning code |
| `cursor` | `visible` bool | SDL show/hide cursor on the player window |
| `fullscreen` | `on` bool; omitted = toggle | leave / re-enter fullscreen (below) |
| `look` | `path` (regular preset .toml file, absolute) | switch the look live, or ok=false `"needs restart: …"` (below) |
| `source` | any of `deband`, `deband_iterations`, `deband_threshold`, `deband_radius`, `deband_grain`, `deflicker`, `deflicker_window`: a value sets it, `null` drops it | the source layer over the look (below) |
| `status` | — | publish status after this input poll |
| `details` | — | the reply carries `details`, a list of `{"section", "name", "value"}` rows ready to show; the values are text for people and can change |
| `chapter` | `by` +1 / -1 | seek to the next chapter's start; -1: the current chapter's start if more than 3 s into it, else the previous one's (the file start before the first chapter). Same path as `seek`; ok=false `"no chapters"` / `"no next chapter"`; refused during the A/B test |
| `sub_track` | `index` (embedded subtitle index, as in `inspect --json`), `"sidecar"` or `null` = off | text tracks only: ASS/SSA, and SRT/WebVTT/mov_text converted to ASS by FFmpeg; a bitmap track (PGS, VobSub) replies ok=false `"bitmap subtitles not supported"` |
| `audio_track` | `index` (audio track, as in `inspect --json`) | reopens audio on that track at the current position; clock, per-device offset and volume are kept |
| `quit` | — | quits (what Esc does without a client) |
| `load` | `path` (absolute), optional `start` (s), `audio_track`, `sub_track` (index, `"sidecar"`, `"auto"` or null = off), `audio_offset` (s) | replace the media without closing the window (below) |

`sub_track` and `audio_track` reply ok once the request is valid; the switch itself
happens in the background (the subtitle track's events are read by a second demuxer,
then swapped in between source frames; audio prepares and aligns a fresh
queue before resuming, with a device-dependent gap). `status` shows the new track when it lands; a failed load is logged, keeps the
old track and shows in `message`. While paused, a subtitle change redraws the still once
the track is in. `"sidecar"` reopens the same-name `.ass`/`.ssa` or the launch
`--sub` script, including its attached fonts. It appears after embedded tracks in
the menu and S cycle. Status carries its path even while another track is selected;
that path overrides cached inspect data. Folder memory stores the `"sidecar"`
selection, so another episode uses its own sidecar, not the previous script's path.
`play --sub-track sidecar` selects it at startup. If inspect has not read the
file's embedded tracks yet, the first A/S press reads the track list; press again
to switch once it is ready. The sidecar path in status does not complete that list.

#### `load`

The UI reports a session error if no reply arrives within 30 seconds, and
completes the pending command as failed so navigation can recover.

Replaces the media without closing the window or changing the config or preset.
The beam can keep running at 49.5 Hz or faster, with black between files.
The reply comes once the new regular file is open. Named pipes and device
paths are refused. If opening fails, the reply gives `ok=false` and the error,
and the old file keeps playing. On success a `loaded` event `{"ev":"loaded","file":…,"duration":…,
"position":…,"chapters":[…]}` and status edges follow. EOF state clears. Details the
player fills in: the new file plays even if the old one was paused; a `load` while
another is pending answers the older one ok=false `"load: cancelled by a newer load"`;
an `audio_track`/`sub_track` the new file lacks falls back to the default choice
(logged; `status` shows what was chosen) instead of failing the load; `--sub FILE`
applies to the launch file only. Omitted `sub_track` keeps launch track/off
preferences; `sub_track: "auto"` ignores those overrides and selects automatically
with the configured language preference. The UI sends this for folders without
a remembered subtitle choice. Refused during the A/B test. A different frame rate,
size or colour is planned by the loader and adopted over black; a plan the
panel cannot draw (more scanlines than the window has rows) replies ok=false with the
reason. More `tube_lines` than the file has lines is not refused: the lines are
resampled up (a 480-line disc on a 576-line look plays like a DVD player set to PAL).

A status between the successful reply and `loaded` can already carry the new
start position. The UI keeps the outgoing file's resume spot until `loaded`
changes the media identity; a reconnect's `hello` can also report a load that
finished while disconnected.
The UI ignores replies, retry timers and deferred saves from superseded
navigation requests, even when the new request returns to the same path.

#### `look`

Load that preset and switch to it live if it differs from the running config only in
live-switchable keys (`config get` `live_keys`); otherwise reply ok=false `"needs
restart: k1, k2"` and keep the current look. The preset is layered over the user's
config as in section 4: its user keys are ignored (the running player's window, probed
display values and audio settings stay), and so are the diagnostics. The reply comes
once the preset is planned for the open file (ok=false with the reason if it cannot be,
e.g. more scanlines than the window has rows). The switch re-seeks to the current position
(as `preset` does); the new look appears with the first picture after that seek (while
paused, it replaces the still) and tuning restarts from the new preset. ok=false while a `load`
is in flight (and `load` while a look is), in compare/A-B runs, and before the first
frame. Status gains `look` (absolute path of the active preset file, `""` = the launch
config).

#### `source`

The source fixes (deband, deflicker and their settings) are a layer on top of the look,
the way a normal player has them: config.toml < shader < source layer. Each field given
sets that key (a JSON bool or number, checked with the config parser and ranges, as in
config.toml: `deband` true/false, `deband_iterations` 1-4, `deband_threshold` 0-256,
`deband_radius` 1-64, `deband_grain` 0-128, `deflicker` 0-1, `deflicker_window` 0.1-2);
`null` drops it, back to the look's value; a field left out keeps what the layer has.
ok=false with the key and the reason for a bad value (`"source: deflicker must be 0-1 and
…"`), for a command with none of these fields, during a `load`, in compare/A-B runs and
before the first frame. The change goes through the live look path (no restart: every
source key is a live key): the reply comes once it is planned, the switch re-seeks to the
current position like `look`, and tuning is kept (the shader is the same). A `source`
while a `look` (or another `source`) is being prepared waits for it and then goes, over
the new look; several waiting ones become one switch, each answered. A `look` while a
`source` is prepared is refused like a second look. The layer stays through `look`
switches (laid over the new shader) and in-place `load`s until a `source` command changes
it. A shader file that sets these keys keeps working where the layer sets nothing.
`play --source key=value,…` starts with a layer (same keys and checks). A tuned shader
saved with `tune` save never contains the layer (also after `play --source` without
`--look`): source keys are written only where the shader's own value differs from the
config it is laid over (config.toml and the flags), so it loads as saved.

Status `source`: `{"deband":…,"deband_iterations":…,"deband_threshold":…,"deband_radius":…,
"deband_grain":…,"deflicker":…,"deflicker_window":…,"set":["deband", …],"deband_error":""}`:
the values in effect (the look's where the layer sets none), the keys the layer sets, and
why the deband is not running while it is on (`"shader"`: its shader failed; `"skipped"`:
libplacebo handed it no plane; `""` = it runs, or it is off). The picture is then shown
without the deband (also `event=deband-failed` in the log); it tries again at the next
look or source change or `load`.

#### `fullscreen`

Off: pause, beam off, leave fullscreen into a normal window (config width/height,
3840×2160 config defaults or 1280×720 without a config file, same output) showing the frozen frame steadily (no strobe). The window
may land on another monitor (KWin places it); the player keeps the still there and does
not exit. On: back to fullscreen, requested on the configured output; once the window is
on it at full size, a previously active beam can return once timing qualifies
and the rate is still allowed. If the window fails to settle within 2 s the
player goes back to a window and status `message` says `"fullscreen failed: …; still windowed"` (on=true
again retries); stays paused (the shell unpauses). Status gains `fullscreen` (bool). Out
of fullscreen `beam` replies ok=false `"windowed: beam off"`; a B press or `beam`
command there cancels the automatic return. A player opened windowed only pauses and
turns the beam off; on=true replies ok=false. ok=false `"not started yet"` before the
first frame.

### Events (player → shell)

All have `"ev"`. Times are seconds as floats unless a field names another unit.

- `hello` — once on connect: `{"ev":"hello","version":1,"file":"/abs/path","duration":…,"position":…,
  "presets":["sd480", …],"preset":0,"chapters":[{"start":0.0,"end":312.4,"title":"Intro"}, …],
  "control_keys":true}` — `chapters` as in `inspect --json` (`[]` if none, or if the file
  is not open yet when the client connects)
- `status` — about 10 Hz while connected, and on every state edge:
  `position, duration, paused, eof, beam (bool), beam_ready (bool), beam_auto (bool: the tube
  rate is at least 49.5 Hz for a planned cadence), beam_reason ("" or why
  not), fph ("5/2"), decode (decode path, e.g. "software"), source_rate (exact source
  frame rate, e.g. "24000/1001"; both strings are "" until a plan is available),
  crt_hz, panel_hz, misses (total), volume, muted, audio_offset,
  audio_offset_base (the configured part of audio_offset for the open device: its
  `audio_device_offset."NAME"`, else `audio_offset_seconds`; the rest is the correction,
  `play --audio-offset-extra` plus `audio_offset` nudges, which a device change keeps),
  audio_device (the open audio device's name, "" before one opens), preset (index), tuned (bool), white_nits, message ("" or current OSD message),
  sub_track (embedded index, `"sidecar"` for an external script, or null when off / none),
  sidecar_subtitle (path of the selectable sidecar or launch `--sub` script, "" if none),
  audio_track (index, or null without audio), fullscreen (bool: the mode last asked for;
  false for a player opened windowed), look (absolute path of the active look preset, "" = the launch config),
  source (the source fixes in effect, the keys the source layer sets and a deband failure; see `source`)`
  The bar uses `decode` and `source_rate` even when no plan message is shown;
  with older players that omit them, it falls back to the plan message and
  the probe's frame rate.
- `key` — `{"ev":"key","key":"Space","mods":["shift"],"repeat":false}`; `key` is
  `SDL_GetKeyName` of the keycode. Key down only.
- `mouse` — `{"ev":"mouse","kind":"move"|"down"|"up"|"wheel"|"leave","x":…,"y":…,"button":1,
  "dx":…,"dy":…,"timestamp_ns":…}`; window logical pixels; `move` coalesced to ≤ 60/s.
  Button `down`/`up` events carry SDL's capture timestamp in nanoseconds
  (`SDL_GetTicksNS`); compare differences within one player, not against the
  UI clock. The UI uses the gap between presses to classify picture double-clicks
  even when socket delivery is buffered. Missing/zero timestamps (older players)
  allow single clicks only.
  `leave` forwards SDL's pointer-leave event immediately, after pending motion;
  its coordinates are unused. The UI cancels pending bar dwell on leave.
- `exit` — last line before the socket closes: `{"ev":"exit","reason":"quit"|"error"|
  "output_changed"|"signal","error":"…"}`

### End of file

The player does not exit at EOF: it holds the last picture (as today) and status carries
`eof:true` once the final picture's display duration and audio tail have elapsed.
Decoder exhaustion alone is not playback completion. An explicit seek at/past the
end also reports EOF, including while paused; a subtitle redraw preserves a
completed still's EOF. A backwards seek clears it. The shell decides what happens
next (`quit`).

### Start position

`play --start S` (seconds) starts there, like `compare --start`, so resume needs no
visible seek.

### Input in control mode

With a desktop client in window mode the player forwards every key/mouse event, Esc included, and
runs **no** built-in key binding: Esc is an ordinary `key` event (the UI pins it to "back
to the library": pause, save, `quit`). What still quits while connected: the window being closed (SDL quit /
window close: Alt+F4, the compositor), SIGINT/SIGTERM, and the `quit` command. There is no
Esc failsafe; the failsafes are window close and disconnect. On client disconnect the
built-in bindings return (Esc quits again), the cursor goes back to its startup state
(hidden in fullscreen), and the player shows its normal OSD. The player's
own bitmap OSD is suppressed while a client is connected (the shell's overlay replaces
it), except sticky safety messages (errors, blocked output, miss bursts) which still show.
Direct library playback keeps the player OSD (`Diag.OSDWithClient`) and
routes input to the player-drawn controls first. The player handles pointer
events, keys used by its bar, drawers or playback menu, and **V** for
shader settings. While settings are open, its unmodified arrows, **R**
and **Esc** stay local. Unhandled keys go to the library.
When the library owns the playlist, the native controls send
`{"ev":"playlist_step","direction":1}` for next or `"direction":-1`
for previous. The library uses its existing playlist navigation and load
commands directly. After a beam switch in those controls the player sends
`{"ev":"beam_choice","on":false}` (the resulting state) before the next status;
the library treats it as the viewer pressing B. The Direct playlist tab launches a
self-controlled list player. [Direct display startup](../../docs/kms.md#from-the-library)

## 2. `beamplay inspect --json FILE`

Stable snake_case JSON on stdout, exit 0; on failure exit 1 with `{"error":"…"}`.
Plain `inspect` (no flag) is unchanged.

```json
{"path":"/abs","duration":5400.1,"start":0.0,"width":1920,"height":1080,
 "frame_rate":"24000/1001","vfr":false,"codec":"h264","field_order":"progressive",
 "color":{"primaries":"bt709","transfer":"bt709","matrix":"bt709","range":"tv"},
 "audio_tracks":[{"index":0,"lang":"jpn","title":"","codec":"aac","channels":2,"default":true}],
 "subtitle_tracks":[{"index":0,"lang":"eng","title":"Full","codec":"ass","default":true,
   "forced":false,"bitmap":false,"signs_only":false}],
 "sidecar_subtitle":"/abs/x.ass or null",
 "chosen":{"audio_track":0,"subtitle_track":0},
 "chapters":[{"start":0.0,"end":312.4,"title":"Intro"}]}
```
`index` is the per-type index that `--audio-track N` / `--sub-track N` take. `chosen` is
what `play` would pick by default with the current config. `chosen.subtitle_track`
is an embedded index, `"sidecar"` when the sidecar wins, or null for none.
The UI adds the `sidecar_subtitle` path as the selectable `"sidecar"` entry. `chapters` are in start order,
seconds on the playback timeline (`end` filled from the next start or the duration when
the container has none); `[]` if the file has none.

## 3. `beamplay config`

- `beamplay config keys --json` → an array of key descriptions from
  `internal/config/keys.go`; no config file or display is read. Each has
  `name`, `kind` (`bool`, `int`, `float`, `string`, `enum`, `device-offset`),
  `default` (a typed JSON value, strings unquoted), `user`, `look`, `source`,
  `live` and `description`. Optional `range` describes bounds/restrictions;
  optional `allowed` lists enum choices. Optional numeric `min` and `max`
  describe the interval; absent bounds are unbounded. `min_inclusive` and
  `max_inclusive` say whether each present bound is accepted. Optional
  `sentinels` lists additional accepted numbers outside the interval; `note`
  holds extra rules, including cross-key constraints. All constraints apply;
  NaN and infinity are excluded. The existing text `range` stays available:
  `[]` means inclusive, `()` exclusive, and `or` gives alternatives.
  The generated reference is [settings.md](../../docs/settings.md).
  A source key is also a look/live key. The family
  `audio_device_offset.*` takes a quoted device name in place of `*` and
  has a null default (no device override). `legacy: true` identifies the
  old boolean gates: accepted on read, then discarded, with null defaults
  and all class flags false. They cannot be set or saved. Retired keys and
  the refused measured transmission values are not settings in this table.
  Field order is stable; existing key-list order in `get` is unchanged.
  Optional `feature` names the picture feature file (`beamplay/shaders/`,
  [shader-features.md](../../docs/shader-features.md)) that owns the key:
  `{"name", "order", "idea", "settings", "fallback"}`, where `order` is the
  feature's `feature-order` and `idea`/`settings` are its one-line Idea and
  Settings summaries, verbatim (they may contain Markdown backticks). Every
  look key has one; a look key no feature file owns gets the single fallback
  group (`fallback: true`, named "Settings without a feature file", ordered
  after every feature). Other keys have it only when a feature owns them
  (for example `peak_nits`). The shader editor builds its groups from this.

- `beamplay config get [--config PATH] --json` → `{"path":"…","exists":true,
  "values":{"white_nits":"110", …},"defaults":{…},"live_keys":[…]}` — values as the
  config file spells them (strings), every key present.
- `beamplay config set [--config PATH] key=value [key=value…]` → validates every pair
  with the same parser as loading; on any error writes nothing, exit 1, errors on stderr
  as `key: message` lines. On success edits the file in place, atomically (only the touched keys' lines change or
  are appended; comments kept; a `beam = true` line becomes false) and prints the new
  `get --json` object.
- `beamplay config unset [--config PATH] key [key…]` → removes every line that sets
  each key (comments and other lines kept), so the key falls back to the layer under
  the file: the default for config.toml, config.toml for a shader. A key the file
  doesn't set is fine; an unknown key is an error (`key: unknown key`, exit 1,
  nothing written). A missing file stays missing. Prints the new `get --json` object.
- Works on preset files too (`--config presets/x.toml`). Neither `set` nor `unset`
  refuses user keys in a shader or a base preset: the UI's guard does (the shader
  editor writes only look keys, and only to a custom shader or config.toml).

## Notes

- In control mode the shell owns every binding (configurable hotkeys); it maps keys to
  the commands above, including `tune`/`preset`. Manual `beam` uses the B key's gate.
- The UI no longer sends `fullscreen`: Esc saves the position (and a tuned look, `tune`
  save) and sends `quit`, then resumes later with `play --start`. The command stays
  for other clients. With "Beam on automatically" enabled, the UI sends `beam`
  with `on=true` and `auto=true` once per start when status first shows
  `beam_ready` and `beam_auto`. It asks once more after a
  drop within 5 s of a transition it sent itself (`look`, `load`, `seek`,
  `chapter`, track switches, a restart), when `beam_ready` returns. It never asks
  after a missed-present burst during plain playback. It shows `beam_reason` while the
  beam is off and keeps every run's stderr in `$XDG_STATE_HOME/beamplay/logs/`.
- The player checks automatic requests again on arrival. Below 49.5 Hz only
  B or an explicit manual beam command can approve the rate for this film.
  Restores allow 1% drift from that choice. Seeking, changing looks or failing
  to open another file preserves the choice. Turning off or committing a new
  file clears it before the next picture. A refusal returns `ok=false` with
  the reason. Use the matching player build since older binaries ignore
  unknown fields.
- The UI starts a player with its folder's source fixes (`play --source`) and sends
  `source` (every key, `null` for those it doesn't set) when the playing folder's
  choice changes or a `load` moves to a folder with another one; a `source` refused
  because a load is in flight is retried, and so is a `load` refused because a look is
  being prepared (instead of restarting the player).

## 4. Shaders over the user's config (v1 additions)

- **Layering.** `config.toml` is the user's file. A *shader* is a preset .toml (base ones in
  `beamplay/presets/`, never written by the UI; custom ones in
  `$XDG_CONFIG_HOME/beamplay/shaders/`). `play --look PATH` applies the shader's keys over
  the config **except user keys**: `gpu_priority, output, audio_offset_seconds, audio_device_offset.*,
  audio_lang, audio_drift_correction, subtitle_style, subtitle_font, volume, width, height, fullscreen, reference_nits, peak_nits, nominal_hz,
  present_queue` (these always come from the config). `look` (command) uses the same rule;
  it switches live when every shader key that differs from the running look is in
  `live_keys`, else `needs restart: …`. Without `--look`, the config's own look is used.
  Look keys a shader does not set stay the config's (not the defaults); command-line
  flags still override both. `config get --json` lists the user keys as `user_keys`.
  `gpu_priority` (`default`, `high` or `realtime`) selects the experimental
  Vulkan queue priority at player start; see [GPU priority](../../docs/gpu-priority.md).
  `subtitle_style` (`file` or `fansub90s`) and `subtitle_font` (ordered system
  families) are set through `config set`, including Settings → Subtitles;
  they take effect at the next player start. `sub_track` uses that launch
  style for subsequent track switches and file loads; there is no live style command.
- **Live config reload.** A `look` command re-reads config.toml and reapplies
  the launch flags to its base before layering the shader. Invalid config
  leaves the current look intact with an error reply. A missing file uses
  the configuration the player started with, including flags, and reports
  that config.toml is missing once in the visible status message. Changed
  restart-only user keys (window, display, audio language, subtitles) and
  cadence inputs (`crt_hz`, `pulldown`, `nominal_hz`, `fph_slew`) refuse the
  switch with `needs restart: …`. Shaders can still set their own cadence
  keys as before. Ignored
  audio keys (offsets, volume, drift correction) retain their running values.
  The source layer remains on top. The accepted base is also used by tune-save.
- **Saving a shader.** `tune` with `action:"save"` and `path` (absolute, under the custom
  shaders dir) writes the *current effective look* (shader + tune changes, look keys only,
  no user keys) to that file, with a first-line comment `# name: <name>` if `name` is given;
  replies ok with the path (`{"ev":"reply","ok":true,"path":"…"}`). The path must be a
  `.toml` file in that dir (created) or an existing subdir of it, also after symlinks;
  anything else replies ok=false. Without `path` it keeps the old `tune-DATE.toml` behaviour.
- **Status `tune`:** `{"beam_sigma":…, "beam_bloom":…, "beam_h_sigma":…, "mask_size":…,
  "mask_strength":…, "phosphor_decay":…, "black_lift":…, "white_nits":…, "flash_balance":…}`, the current
  effective values (exact), and `tuned` true once any differs from the active shader.
  `beam_h_sigma` -1 is auto (a round spot); its knob steps AUTO → 0 → 0.05 … and the
  player's step message is `H SOFTNESS AUTO` there.

## Shared control-message samples

`tests/protocol/*.json` are deterministic messages encoded from the real Go
structs by `internal/player/control/protocol_test.go`. The Go test fails if
the wire representation changes. From `beamplay/`, regenerate deliberately:

```sh
. ./scripts/env.sh
BEAMPLAY_UPDATE_FIXTURES=1 go test ./internal/player/control -run '^TestControlProtocolFixtures$' -count=1
```

From `beamplay/ui/`, run
`python3 -I -m unittest discover -s tests -t tests -p test_protocol.py`.
It checks the fields the UI reads (including nested chapters, tune and source
values), and compares the fake player's actual socket messages with the same
samples. Keep its required-field lists current when adding UI consumers;
regenerating samples alone must not bless removal of a field still read by
the UI. Command dispatch is a Go switch, so these samples cover outgoing
player messages only. Input events in the fake use its `fake_input` forwarding
hook; abnormal exits are sampled on the Go side only.
