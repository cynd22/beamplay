# Play a direct playlist

In **Folders**, select files or folders and drag them onto the **Direct playlist**
tab, or right-click and choose **Add to Direct Playlist**. In the tab, **Add files…**
also accepts a selection. Use the arrows to reorder a row and the remove button
to take it out. Opening another film in Folders keeps this list for later.

The highlighted row shows the saved place. Missing files are skipped.
Each row shows its length, watched mark and saved spot. Time left and
finish time are estimates based on known lengths and starting now.
**From the top** starts the first available file at zero. Use it to replay
a finished list. The tab saves edits automatically and refreshes folder
shaders, audio and subtitle choices, and the desktop brightness again at Play.

The tab has its own buttons, independent of the **Direct display** switch
for Folders. Choose **Play on console** or **Resume on console** with a
[helper or service](kms.md#from-the-library). Without either, **Play in a
window** uses the same list and resume record. In both cases, the list
player starts with the beam off. Press **B** once ready to enable flashing.
A file change in the same player can keep the beam enabled.

## Play from a terminal

From the repository root, `beamplay/scripts/kms-list.sh -p` prints the list
in any terminal. To watch it, log in on a text console (Ctrl+Alt+F3) and run
`beamplay/scripts/kms-list.sh`. The next evening,
`beamplay/scripts/kms-list.sh -r` continues where you stopped. The launcher
writes timing and error logs under `beamplay/logs/`.

| Player command | What happens |
|---|---|
| `beamplay list` | Print numbered filenames, lengths and watched ticks. A `>` marks the resume row and its position. The last line gives time left and the local finish time. |
| `beamplay list play` | Play on the text console. At a saved spot, Enter or Y continues, N starts at the top and S returns to the prompt. |
| `beamplay list play --resume` | Continue without asking. |
| `beamplay list play --restart` | Start the whole list from the beginning. |
| `beamplay list play --from 4` | Start entry 4 at its beginning. |

A list without saved progress starts at its first row unless it has a
starting row in its display comment. Later files start at their beginnings,
including files already ticked as watched.
Unavailable files are marked in the printout and logged when skipped.
For a handwritten list, printing reads missing durations from the media.
If a length is still unknown, the last line gives a lower bound.

## During playback

The [player-drawn bar](../beamplay/README.md#player-drawn-playback-bar)
shows the current entry number. Press **C** to see the list, **N** or
**P** to move between entries, or **;** to stop after the current file.
The player saves the next entry for later if one remains. With drawers
and settings closed, **Esc** saves the current position and exits. A
console handover returns to the library. A manual run returns to the
prompt. Use `--restart` to replay a finished list.

List playback enables the bar. Pointer access follows the
[direct display rules](kms.md#how-to-run-it). For a manual run with
them off, use `beamplay/scripts/kms-list.sh -r --playback-bar=false`.

The player asks its existing loader to switch files on the same display.
This includes replanning for a different frame rate and applying shaders
that can switch live. A rejected or stalled change, a shader requiring
different startup settings, or a return from a shader to “My config” can
require restarting. The player saves the destination, closes its display
and starts a fresh player on the same console. The monitor may briefly
blank. A hardware timing block or incomplete display shutdown leaves the
saved destination for a manual restart. A media failure on a fresh start
is reported with the entry number.

## Files and resume

The default list is `$XDG_STATE_HOME/beamplay/list.m3u`, normally
`~/.local/state/beamplay/list.m3u`. To use a different list, append
`--file PATH` to either the print or play command. A plain UTF-8 M3U with
one local path per line also works. Relative paths are relative to the list.
For a list without the display comment, configure `output`, `reference_nits`
and `peak_nits` in the player's config. Direct mode also checks the monitor's
own reported peak before taking the display.

Other M3U readers can ignore the two kinds of export comments. The display
comment applies to the whole list. Each entry comment applies only to the
next path. Times are seconds, and the stored indices start at zero.

```m3u
#EXTM3U
#BEAMPLAY-DISPLAY {"output":"DP-1","reference_nits":270,"peak_nits":400,"current":0}
#BEAMPLAY-ENTRY {"look":"/looks/sd480.toml","audio_track":1,"subtitle":"off","duration":1440,"position":120,"watched":false,"updated":0}
episodes/First episode.mkv
episodes/Second episode.mkv
```

An empty shader uses the player's config. A missing or null audio track
uses its language preference. Subtitle choices are `auto`, `off`, `sidecar`
or the track number as a string. The export bounds peak brightness by the
desktop's reading for the selected output and reference brightness by that
peak. Starting from the tab reads the calibration again.

The adjacent `.resume.json` stores the current row, path and position, a
fingerprint of the list and progress for files played. The player requests
a save about every three seconds while ready, on changes and on exit. A
background writer syncs and atomically replaces the file. Only one player
can write a list at a time. After edits, resume follows the saved path in
the new order. If it was removed, the player looks for the first unfinished
entry. Reaching the end or the library's 92% threshold marks a file watched.
The per-file position can then be zero even when the list cursor has a
saved position.

After playback and on startup the library imports newer console positions and ticks in a
database transaction. Older records leave later library playback alone.
Lists played outside the state folder register a link to their adjacent
resume record under `beamplay/console-lists/` in that folder, so their
progress also returns to the library when the drive is available.
