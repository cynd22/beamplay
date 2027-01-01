# If something goes wrong

Each entry starts with what you would see, then what to do.

**Stuck in direct display with a dead keyboard?** [How to get out](kms.md#if-the-player-hangs).

- **The picture flickers, flashes unevenly or shows bands.** Stop the film first: it is hard on
  the eyes. This usually means refreshes were missed, and the beam can still be on. Go to
  "Frequent missed refreshes" below. The [report](reporting.md#where-the-logs-are) has one line a
  minute, so you can see what changed at the time it began.
- **The beam stayed off.** Startup needs one steady second of qualified
  display timing after the first picture. Check the reason on the bar.
  Below 49.5 planned sweeps/s automatic startup is disabled. Press
  <kbd>B</kbd> once ready to enable flashing manually. If the cadence
  is unavailable, <kbd>B</kbd> cannot enable it. See [planned rates](../DESIGN.md#cadence-planner).
- **The beam started automatically.** Folders requests it by default. To
  prevent this, open the library without a file and disable **Settings →
  Playback → Beam on automatically** before playing. The separate list
  player starts with the beam off.
- **The beam turned off by itself.** The bar gives the reason. Timing loss,
  output changes, media errors or a new slow cadence can disable it. In
  ordinary playback, four miss episodes or more than 24 missed refreshes
  in one second disable it. Gaps up to 100 ms count as one episode.
  If automatic activation is enabled, the library may retry once after
  startup or a playback change such as a seek. Otherwise press <kbd>B</kbd>
  after timing recovers. A restart warning requires a fresh player.
  If you manually enabled a slow rate, the library can restore it after
  a change within that file.
- **The details page says "System priority: refused".** The player asks a system service,
  rtkit, to let its timing go ahead of other programs. rtkit does that for 15 programs per
  user at once, and a browser can hold many of those by itself, often for tabs with sound.
  When they are taken, the player runs without it: it has less time to spare, and misses are
  more likely. Close those tabs or restart the browser, then open the film again.
  To see who was refused: `journalctl -u rtkit-daemon`.
- **Frequent missed refreshes.** Look for `miss` on the bar. Background
  redraws can delay KWin. Try closing busy applications. [Direct display
  mode](kms.md) bypasses KWin and gave more timing margin on the test setup.
- **"player output changed: …; restart to re-probe".** The player window
  moved to another monitor, HDR was turned off, or the window size changed.
  Put things back and play again.
- **"HARDWARE PRESENT TIMING UNAVAILABLE - RESTART PLAYER" or "WRONGOUTPUT".**
  The display timing failed its safety checks. Stop playback and play again
  to restart the player. Pressing <kbd>B</kbd> or moving to the next item
  cannot clear this. After the restart the timing is checked again before
  the beam can come on.
- **The player refuses to start.** Window playback needs a monitor that is
  already in HDR, and an output name the player can find. With nothing
  chosen the library uses the only monitor with HDR on; to pick one, go to
  Settings → Display → Output.
  See [machine assumptions](machine-assumptions.md) for every check.
- **No sound.** Check the audio track (<kbd>A</kbd>) and the volume
  (<kbd>↑</kbd>, or the mouse wheel over the picture).
- **To find the reason.** Open the newest player log: View → Open player
  log. Look at the error near the end, and at lines starting with `# ui:`,
  which say when and why the beam went off. Where the logs are kept:
  [player logs](../beamplay/ui/README.md#player-logs).

Still wrong? [How to report a problem](reporting.md) makes a report you can post.
