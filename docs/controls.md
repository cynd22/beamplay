# Controls

These are the default controls for **Folders** playback in a desktop window.
Change action bindings in Settings → Hotkeys or `~/.config/beamplay/keys.toml`.
<kbd>Esc</kbd> is fixed. See the [library guide](../beamplay/ui/README.md#keys)
for the main window's keys and menus.

The library normally requests the beam automatically after timing qualifies
at 49.5 sweeps/s or above. To leave it off, disable **Settings → Playback →
Beam on automatically** before opening a file. <kbd>B</kbd> can also enable
[slower flashes](../DESIGN.md#cadence-planner) once ready.

Console playback and the **Direct playlist** tab use the
[player-drawn playback bar](../beamplay/README.md#player-drawn-playback-bar).
It has separate controls, including [keys for a saved list](console-playlist.md#during-playback).
In the player-drawn controls, use **right-click** or <kbd>`</kbd> (backtick)
for the playback menu. Use the arrows and Enter to choose a track, look,
source fix, beam state or playlist action. Esc closes the menu. Short
notices near the top right confirm changes and explain automatic beam
withdrawal.

## Keys while playing

| Key | What it does |
|---|---|
| Click the picture | Pause or play, after the desktop's double-click interval |
| Double-click the picture | Save your place and go back to the library |
| <kbd>Space</kbd> | Pause or play. At the end of a file, play it again from the start |
| <kbd>←</kbd> / <kbd>→</kbd> | Seek back or forward 10 seconds |
| <kbd>Shift</kbd>+<kbd>←</kbd> / <kbd>→</kbd> | Seek 60 seconds |
| <kbd>↑</kbd> / <kbd>↓</kbd>, mouse wheel | Volume up or down 5 % |
| <kbd>M</kbd> | Mute |
| <kbd>B</kbd> | Toggle the beam. If timing is still settling, try again once ready |
| <kbd>A</kbd> / <kbd>S</kbd> | Next audio track / next subtitle track (the list includes off) |
| <kbd>N</kbd> / <kbd>Shift</kbd>+<kbd>N</kbd> | Next / previous playlist item. 3 seconds or more into an item, <kbd>Shift</kbd>+<kbd>N</kbd> first goes back to its start |
| <kbd>Enter</kbd> | Next item, only at the end of a file |
| <kbd>Ctrl</kbd>+<kbd>S</kbd> | Save the current film frame as a PNG in Pictures/beamplay, without the CRT look or subtitles |
| <kbd>Ctrl</kbd>+<kbd>K</kbd> | Skip the opening: the next chapter if one starts within 3 minutes, otherwise forward 90 seconds |
| <kbd>Page Up</kbd> / <kbd>Page Down</kbd> | Previous / next chapter |
| <kbd>[</kbd> / <kbd>]</kbd> | Audio 10 ms earlier / later (with <kbd>Shift</kbd>: 100 ms). <kbd>\\</kbd> resets |
| <kbd>,</kbd> / <kbd>.</kbd> | Previous / next look |
| <kbd>1</kbd> to <kbd>9</kbd>, <kbd>0</kbd> | Suggested look 1 to 9. <kbd>0</kbd> goes back to the folder's look, else your default |
| <kbd>C</kbd>, <kbd>Menu</kbd> or right-click | Menu: tracks, audio timing, chapters, looks, source fixes |
| <kbd>F</kbd>, <kbd>Tab</kbd> | Show the bar |
| <kbd>/</kbd> or <kbd>F1</kbd> | [Details](#details): timing and the film's format. Again to close |
| <kbd>T</kbd> | Tune mode (below) |
| <kbd>Esc</kbd> | Close the menu, else save your place and go back to the library |
| <kbd>L</kbd> | Save your place and go back to the library, even with the menu open |

The menus call a look a "shader". Both words mean the same thing here: a
named set of picture settings. The looks on keys 1 to 9 are listed in
[the presets guide](../beamplay/presets/README.md#suggested-suggestedtoml).

In the library window, <kbd>Esc</kbd> asks "Quit beamplay?", and Cancel is
the default. <kbd>Ctrl</kbd>+<kbd>Q</kbd>, File → Quit and
<kbd>Alt</kbd>+<kbd>F4</kbd> quit without asking, but still offer to save a
tuned look.

## The bar

The bar floats at the bottom of the picture. It appears when the pointer
rests there for 300 ms, or at once on a key, click or wheel turn. It normally
hides after 2.5 seconds and can stay visible while paused, tuning or at the
end of a file. It has three rows.

- **Timing and title.** `fph 5/2` is the number of panel refreshes per
  simulated tube frame (on a 240 Hz panel, 240 ÷ 96 = 5/2). `crt 96` is the
  tube rate in Hz, rounded. `tune` lights up in tune mode. `av 0 ms` is your
  audio offset. `miss 0` counts reported missed refreshes. `480p` is the tube's line
  count. Then comes the title. If the beam turns itself off, the title is
  replaced by `beam off · ` and the reason. While the beam is off, `miss 0`
  gives way to an outlined `turn beam on`; clicking it works like
  <kbd>B</kbd>.
- **Position.** Elapsed time, the seek line with chapter marks and the total
  time. Then three buttons: previous, play or pause (it shows what a click
  will do), and next. They do what <kbd>Shift</kbd>+<kbd>N</kbd>,
  <kbd>Space</kbd> and <kbd>N</kbd> do. At the end of a file, play starts it
  again; next is greyed out on the last item. With the pointer on a button
  or on `turn beam on`, the title says what it does and its key.
- **Tracks and look.** `a` and `s` are the audio and subtitle tracks (`—`
  when there are none), then the look (`1 sd 480 (ntsc)`), then `db` / `df`
  when deband or deflicker is on, then the volume.

## Details

Press <kbd>/</kbd> to see whether the beam is being fed on time. It works the same in a
window and in direct display, and is also in the right-click menu in a window.

| Row | What it tells you |
|---|---|
| Shown through | A window or direct display, and which monitor |
| Beam | On, or off with the reason |
| Beam sweeps | Sweeps per second, how many each picture is planned to get, and how many refreshes one sweep takes |
| Panel refresh | The measured rate and the time between refreshes |
| Missed refreshes | The total since the player started, how many with the beam on, when the last one was, and the most at once |
| Missed, last minute | The same, for the last 60 seconds only. Read this one after changing something |
| Even motion | How many pictures got exactly their planned number of sweeps. Lower means uneven pans even with nothing missed. Not counted for films without a fixed number, such as variable frame rates |
| System priority | Whether the system lets the beam go ahead of other programs. If it says refused, see [troubleshooting](troubleshooting.md) |
| Pictures queued ahead | More gives time to spare, fewer a shorter delay (`present_queue`) |
| Refresh times from | Where the times come from, or why they are not ready |

Below that is the film: its frame rate, size, format, decoder, tracks and when it ends.

A few misses while a film starts are normal. In a window this page is one more thing for
the desktop to draw over the film, so it can itself cost a refresh: compare with it
closed, using `miss` on the bar.

## Tune mode

Press <kbd>T</kbd> to adjust the current look while you watch. A panel opens
on the right. Each pair of letters moves one setting up or down:

| Up / down | Setting |
|---|---|
| <kbd>Q</kbd> / <kbd>A</kbd> | Beam width |
| <kbd>W</kbd> / <kbd>S</kbd> | Bloom |
| <kbd>E</kbd> / <kbd>D</kbd> | Horizontal softness |
| <kbd>R</kbd> / <kbd>G</kbd> | Grille size |
| <kbd>Y</kbd> / <kbd>H</kbd> | Grille strength |
| <kbd>U</kbd> / <kbd>J</kbd> | Phosphor decay (how long the glow lingers) |
| <kbd>I</kbd> / <kbd>K</kbd> | Black lift |
| <kbd>O</kbd> / <kbd>L</kbd> | White level |
| <kbd>X</kbd> / <kbd>Z</kbd> | Colour-balanced flash (experimental, off by default) |

<kbd>P</kbd> asks for a name and saves the result as your own look.
<kbd>Backspace</kbd> resets, and <kbd>T</kbd> leaves tune mode. While
tuning, <kbd>A</kbd>, <kbd>S</kbd>, <kbd>P</kbd> and <kbd>L</kbd> tune
instead of doing their usual jobs.

To change more than these nine settings, use the shader editor: View →
Shaders → Edit Shader… See the
[shader editor guide](../beamplay/ui/README.md#shader-editor).
