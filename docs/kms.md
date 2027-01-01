# Direct display mode (`--kms`)

## How direct display works

In a window, the desktop compositor decides when the monitor gets each
picture. In direct mode the player takes over the monitor from a text
console and queues pictures through the graphics driver. The desktop
cannot draw on that monitor during playback. The player draws its own
controls. It has been tried on one machine. Read [recovery](#if-the-player-hangs)
before starting.

## Timing: why this is the recommended way to watch

**With the beam on, use direct display if it works on your machine.** The beam needs a
new picture at every refresh, every 4.17 ms at 240 Hz, and a late one shows as a dark or
bright band. In a window the desktop takes part of that time, and another program can
make it late. Direct display leaves the desktop out.

| Measured at 240 Hz, 24 fps film | Window | Direct |
|---|---|---|
| Median extra delay tolerated | 6.8 ms | 11.8 ms |
| Missed refreshes without added delay | 2 of 16,230 | 0 of 13,759 |

[How this was measured](../DESIGN.md#window-mode-and-direct-display)

Start in a window all the same. It shows whether HDR, the look and the sound work, and
it is easier to leave. Direct display has been tried on one machine only, and a hung
player cannot be left from the keyboard: read [what to do then](#if-the-player-hangs)
first. With the beam off, a window is fine.

## The layers, top to bottom

| Layer | What it is | Who it is here |
|---|---|---|
| The player | Decodes video, draws the tube picture, decides which refresh each picture is for | beamplay |
| Vulkan | The language the player uses to tell the GPU what to draw and when to show it | a standard |
| The driver | Turns Vulkan into commands for this GPU. It also contains a small "show this on a monitor" part | Mesa (RADV) |
| The compositor | The desktop. Owns the monitors, mixes every window into one picture per refresh | KWin. **Skipped in direct mode** |
| KMS | The kernel's interface for monitors: set a resolution, show this picture at the next refresh | Linux |
| The monitor | Shows whatever the kernel sends | MO27U2 on DP-1 |

Words that come up:

- **Refresh / vblank.** The reference monitor redraws 240 times a second.
  The short gap between redraws is the vblank.
- **Flip.** Swapping the picture the monitor reads from for a new one. It
  takes effect at a vblank. If the new picture is not ready in time, the old
  one is shown again. With the beam on, a missed refresh can leave a dark
  or bright stripe.
- **Present.** The player saying "this picture is finished, show it".
- **Swapchain.** The few pictures in rotation: one on screen, the others
  being drawn or waiting their turn. "Frames in flight" is how many are
  waiting.
- **DRM master.** Only one program at a time may control the monitors. On
  the desktop that is KWin. This is why direct mode cannot start inside the
  desktop session: KWin already holds it.
- **VT (virtual terminal).** The text consoles on Ctrl+Alt+F3 and friends.
  Switching to one makes KWin let go of the monitors, so another program can
  take them. The desktop keeps running on its own VT, often F1.

```
Normal:   beamplay -> Vulkan -> Mesa -> Wayland -> KWin -> KMS -> monitor
                                         (KWin decides when it is shown)

Direct:   beamplay -> Vulkan -> Mesa ---------------------> KMS -> monitor
                                 (shown on a hardware refresh)
```

Mesa sets the display mode through `VK_KHR_display`. Both paths use the
same picture shaders and require HDR10. Direct mode also manages console
input, reads DRM connector information and samples kernel refresh counters.
It chooses the largest pixel area first, so a faster mode available only at
a lower resolution cannot be selected with `--refresh`.

## How to run it

Before leaving the desktop, check `beamplay/beamplay probe --no-gpu`.
The launcher defaults to DP-1, 270 nits reference and 400 nits peak.
Set the environment variables below on the console if your values differ.
Press **Ctrl+Alt+F3** and log in on a spare console. From the repository root run

```sh
beamplay/scripts/kms-play.sh FILE
```

By default the launcher picks SD 480 and waits for **B** to enable flashing.
Add `-l wega576` before the filename to pick another preset, a custom
shader name or a shader path. For a saved list, see
[console playlist commands](console-playlist.md#play-from-a-terminal).
To start playback from the library while still on the desktop, see
[From the library](#from-the-library).

The launcher enables the [player-drawn controls](../beamplay/README.md#player-drawn-playback-bar).
Move the mouse or press a key to show them. The pointer uses libseat and
libinput from an active local login. If pointing device access fails,
terminal keys still work and the reason goes to the log. To run without
the bar and pointer, pass `--playback-bar=false`. **V** opens shader
settings. **Esc** closes the open panel or drawer first, then leaves
playback. After a manual run, use **Ctrl+Alt+F1** to return to the desktop
if it is on VT 1.

The launcher takes reference brightness and peak from
`BEAMPLAY_REFERENCE_NITS` and `BEAMPLAY_PEAK_NITS`, defaulting to 270 and
400. It writes `beamplay/logs/kms-*.stderr`
and, with `BEAMPLAY_TIMING_LOG=1` in front of the command, a detailed
[timing log](reporting.md#where-the-logs-are) next to it. When running the player without the launcher,
set brightness in config or pass it explicitly:

```sh
beamplay/beamplay play --kms --output OUTPUT --reference-nits REFERENCE --peak-nits PEAK FILE
```

The player caps the configured peak at the monitor's reported EDID peak
and refuses startup if it cannot read a peak. `event=kms_peak_bound` logs
any reduction and `event=kms_brightness` gives the applied peak and the
0.95 × peak ceiling. EDID reports a display capability. Physical light has
to be measured separately.

**While the player runs, switching VT is held.** Ctrl+Alt+F1 does nothing
until it quits. This is on purpose: if the desktop came back while the
player still owned the monitor, the desktop would stay black until you
switched away and back again. If it hangs, see
[how to get out](#if-the-player-hangs). Ctrl+C needs a responsive input thread.
The hold is released after the feedback thread stops and the swapchain and Vulkan device are destroyed;
it also ends when the process dies. Startup fails if raw terminal input or
the VT hold cannot be established.

Terminal input is restored even if GPU retirement cannot safely finish. The
launcher also saves the exact `stty -g` state and restores it after child
exit (including SIGKILL) and on HUP/INT/TERM sent to the launcher, after
stopping and waiting for its child. A bare `beamplay play --kms` has no
surviving launcher to recover input after an uncatchable death: save
`tty_state=$(stty -g)` before it, then run `stty "$tty_state"` afterwards
(type blind if echo is off). Killing the launcher itself with SIGKILL
also bypasses its traps.

### Without Plasma

Direct display needs no desktop. The mode, HDR and the monitor's peak brightness come from the
kernel and the monitor itself. From a text console, `kms-play.sh` works the same with any
desktop or none.

Started from the library, beamplay uses Plasma's brightness settings where Plasma is running.
Elsewhere it uses 270 nits for white and a peak of 400, or the monitor's own peak if that is
lower. Change them with `reference_nits` and `peak_nits` in `~/.config/beamplay/config.toml`.
The library still needs KDE's Kirigami packages to open, but not Plasma.

Tried so far: next to Plasma only. With Plasma's tools hidden it finds the monitor and sends
the film to the helper. No film has been watched that way.

### Choose the monitor

With one HDR monitor connected there is nothing to set: direct display uses the only
connected monitor that reports HDR. To see what the computer calls your monitors:

```sh
beamplay/beamplay monitors
```

```
  DP-1       MO27U2           HDR, peak 465 nits
  HDMI-A-1   OFFICE           no HDR reported
```

The first column is the name to use. With several HDR monitors, or to pick another:

| How you play | How to choose |
|---|---|
| From the library | **Settings → Display → Output**. It is used for the window and for direct display |
| `kms-play.sh`, once | `BEAMPLAY_OUTPUT=DP-2 beamplay/scripts/kms-play.sh FILE` |
| From a text console, always | `output = "DP-2"` in `~/.config/beamplay/config.toml` |
| The player itself | `--output DP-2` |

If the choice is unclear the player lists your monitors and stops. It does not guess.
The name belongs to the socket, so it changes when you move the cable.

## What is different from the window mode

| | Window (default) | Direct (`--kms`) |
|---|---|---|
| Who shows the picture | KWin | the driver, at a hardware refresh |
| Starts from | the desktop | a text VT |
| Playback controls | Library overlay or player-drawn bar, depending on what launched playback | Player-drawn controls |
| Keys | keyboard through the desktop | the terminal's keys |
| Mouse | yes | The console launchers enable the player’s pointer on an active local login |
| Leave fullscreen into a window | yes | no |
| Brightness values | KDE probe unless overridden | Config or flags, with peak bounded by EDID |
| Timing feedback | Wayland presentation feedback | Driver completion and sampled kernel refresh counter when supported |
| Desktop surfaces on the selected monitor | Available | Hidden during playback |

Each player starts with the beam off. **B** requires qualified timing, a
compatible cadence and ready media. Without present completion support the
default queue can play video with the beam off. Short queues require that
support. Miss bursts and media errors can withdraw the beam. See the
[activation and retry rules](troubleshooting.md).

## How the code does it

Taking the monitor, setting up console input and restoring the terminal
live in `native_kms_lifetime.c`. Shutdown goes through the shared closer in
`native_window.c`. The Vulkan hooks, feedback thread and terminal key
decoder are in `native_kms.h`, included by `native.c` so they can share the
same helpers as desktop playback. The file map at the top of `native.c`
describes which thread runs each part.

1. **Taking the monitor** (`bp_display_open_kms`). The driver knows
   monitors by their product name, not as `DP-1`, so the player first asks
   the kernel which connector is `DP-1`, then asks the driver for "the
   monitor on that connector". It picks the largest mode, then the refresh
   nearest `--refresh` if supplied, otherwise the fastest, and creates a
   Vulkan surface on it. From there
   the swapchain, HDR request and drawing are the same calls as in window
   mode. If HDR10 is not offered it refuses to start, like window mode.

2. **Estimating the refresh for each picture.** When the driver supports
   present completion, this replaces desktop feedback.
   - Every present is given a number (a *present id*).
   - One small thread asks the driver "wake me when picture N is on screen"
     (`vkWaitForPresentKHR`).
   - When it wakes, it reads the kernel's counter for that monitor: which
     refresh number we are on and that refresh's timestamp
     (`DRM_IOCTL_CRTC_GET_SEQUENCE`, the same read-only call the existing
     diagnostics use).
   - That sampled pair goes to the same clock code as before, marked
     `kms-sampled`. A jump greater than one counts as a skipped refresh.

   The counter is read *after* the wake-up; it is not the flip's recorded
   sequence. A delayed read can invent **or hide** misses, and move their
   apparent times enough to affect the burst interlock. For example, actual
   flips at 100 and 103 sampled at 102 and 103 show no gap. Real-time thread
   priority reduces that risk without making the attribution exact.

   An independent cross-check compares the time from `vkQueuePresentKHR`
   returning to the sampled refresh with the configured frames in flight
   times the refresh period. Deviations greater than half a refresh count
   as suspects. Only the first three log as `event=kms_attribution_suspect`
   ("attribution suspect"), to limit logging on the timing thread; the
   close-down `event=kms_feedback` line totals `attribution_suspect` beside
   `skipped_or_late`. In 29,096 measured presents, exactly the first three
   of each run were suspect, about 60–65 refreshes late from the mode-set
   delay. Interpret that count alongside the observed startup and steady
   samples. Steady-state time from return
   to sample was 3.00 / 3.02 / 3.03 refreshes (p1 / median / p99), against
   an expected three, with no suspects.
   This diagnostic neither repairs attribution nor proves a miss. A
   transient unreadable sample withdraws timing until valid samples
   requalify it; giving up after 200 CRTC attachment attempts logs
   `abandoned=true restart_required=true`.

3. **Keys** (`tty_decode`, `kms_poll_keys`). There is no desktop to deliver
   key presses, so the player reads the terminal it was started from, one
   byte at a time, retaining incomplete sequences between reads, and turns
   them into the same key codes the window mode uses. The decoder accepts
   Linux-console paging and Home/End, normal/application cursor sequences,
   `CSI 1;2 A/B/C/D` (Shift), `CSI 1;5 A/B/C/D` (Ctrl), and rxvt's
   `CSI a/b/c/d` (Shift) / `SS3 a/b/c/d` (Ctrl); CSI means Esc followed
   by `[`, SS3 means Esc followed by `O`. Function keys,
   Alt and unknown sequences are swallowed, including their tails.

4. **Holding the VT** (`kms_tty_open_with`). Explained above.

5. **The Go side.** `present.NativeOptions.KMS` selects the mode;
   `play --kms` sets it, skips the desktop probes and turns off the checks
   that ask KWin about the output.

## First results (2026-11-12)

One probe run and one player run (24p film at 96 Hz on the tube,
3 frames in flight, beam on for the second half). Logs:
`beamplay/logs/kms_spike-*.log` and
`kms-*.{stderr,jsonl}` (local, not committed).

| | Probe (10 s) | Player (89 s) |
|---|---|---|
| Pictures reported presented | 2,338 | 21,380 |
| Refreshes reported missed | 0 | 0, start-up included |
| Kernel refresh counter between pictures | always +1 | always +1 |
| Time between refreshes (min / typical / max) | 4.165 / 4.167 / 4.168 ms | 4.165 / 4.167 / 4.168 ms |

What the runs settled:

- **The monitor is handed over** on connector DP-1, at 3840×2160, 239.998 Hz.
- **HDR signalling:** the connector reported PQ, BT.2020 colour and a bit
  depth cap of 16. The cap is a capability rather than a link measurement.
- **Driver feedback arrived close to the kernel timestamp.** The
  feedback thread handled each flip about 0.23 ms *before* the kernel's
  timestamp for that refresh, 0.13 ms after it at worst. Those samples were
  close to the expected timestamp. The counter read still has the attribution
  limits described above.
- **Audio works** from a VT login (PipeWire, same device as on the desktop).
- **Startup:** these direct logs reported zero missed refreshes at startup.
  One windowed session on 10 November reported 15.
- **Present timing capability:** the probe reports whether the driver
  advertises `VK_EXT_present_timing`. Direct playback currently reads the
  kernel counter.

What they did **not** settle:

- **The sustained miss rate.** See the later
  [window and direct timing comparison](../DESIGN.md#window-mode-and-direct-display).
- **Film-length stability, colour accuracy and sound alignment.**

Known weak spot: inside the driver, one ordinary (not real-time) thread
receives the kernel's "flip done" messages, wakes our waiting thread, and
sends the next queued picture. If that thread is held up for a whole
refresh, a picture can be late. The recorded sample did not isolate that
thread’s scheduling or work.

## From the library

Turn on **Direct display** in the library's toolbar (also under **View**
and **Settings → Playback**). Films opened from **Folders** then play in
direct mode, and Esc brings the desktop back. It is off by default.

The library uses a listening helper first. You can [start it by hand](#starting-the-host-by-hand)
or install the optional [console service](console-service.md) for on-demand
startup. Read what it grants before installing. With neither available,
Folders uses a window and explains how to set up direct mode.

The **Direct playlist** tab has its own launch buttons and uses the same
helper or service. See [Direct playlist](console-playlist.md) for building,
playing and resuming a list.

### Starting the host by hand

On a spare text console, log in and run the following from the repository root:

```sh
beamplay/scripts/kms-host.sh
```

Once it says it is
waiting, return to the desktop. The helper keeps waiting until you stop it.
From the desktop, `beamplay/beamplay kms-send --check` reports whether it is
listening. Its log is `~/.local/state/beamplay/logs/kms-host.log`.

### During handover

The helper switches to its console for playback and returns to the previous
console when the player exits. The player's own bar, drawer, settings and
pointer work there. For a single file opened from Folders, the library
still controls loads, resume and automatic beam-on. A restart from Folders
returns to the desktop before it opens direct playback again. A playlist
restart runs on the same console.

The terminal forwards Shift/Ctrl+arrows, Page Up/Down and Home/End when it
sends the recognised sequences. In a library-controlled film, Shift+←/→
seeks 60 seconds and Page Up/Down changes chapters. The standalone player's
horizontal arrows seek 10 seconds, including with those modifiers. Home/End
have no default actions. Function keys, Alt sequences and Ctrl+B are
consumed. Use **/** for playback information. **Right-click** or <kbd>`</kbd>
(backtick) opens the playback menu. Use the arrows and Enter to choose an
action, and Esc to close the menu. **Ctrl+C** asks a responsive player to
exit.

### If the player hangs

**If it is still flashing, turn the monitor off at its own button first.**

The keyboard cannot stop a stuck player. Log in to this computer over SSH from
another computer or a phone. SSH has to be switched on here beforehand, so set
it up and try it before you need it. Then it depends on how you started the film.

**I started it from a text console** (`kms-play.sh` or `kms-list.sh`):

1. `ps -C beamplay -o pid,tty,args` lists the players. Pick the one on the
   console you used (F3 is `tty3`).
2. `kill -TERM PID` with its number.
3. Only if it is still there after a few seconds: `kill -KILL PID`.

Leave the `kms-play.sh` or `kms-list.sh` script running. It gives the console back.

**I started it from the library:**

1. `pgrep -af 'beamplay kms-send'` shows the sender for this run.
2. `kill -TERM PID` with its number.
3. If nothing changes after a few seconds, run the same `kill -TERM PID` again.

Leave the host running. It gives the console back and returns to the desktop.

If neither works, the graphics driver itself may be stuck. Restart the computer:
`sudo reboot`.

**What happens underneath.** The host does not read keys while the player runs,
and Ctrl+C is decoded by the player in raw terminal mode.
A Folders handover uses the single control connection for the library.
A saved list runs independently without that connection. Silence in the
player log during playback is normal.

After the first `kill -TERM` to the sender, the host asks the player
to quit, kills it after the helper’s grace period (five seconds for the manual
helper, one second for the service), restores the terminal and returns to the previous VT. A second
`kill -TERM PID` to the same sender requests an immediate player kill. Keep
the host running so it can restore the terminal and switch back. This
recovery needs a working host and kernel; it cannot recover a stuck driver.

For a connected Folders player, Stop first uses the control socket,
then after 3 seconds sends SIGTERM to kms-send. After another 3 seconds it
sends a second SIGTERM to request the player kill, keeping kms-send alive
for the exit report after the host switches back. If kms-send itself is
stuck, the library kills it after a further 3 seconds; the host treats its
disconnect as a stop. Without an established control connection, Stop sends
the first SIGTERM immediately.

### How it is built

- `beamplay/internal/kmshost/`: the host (`host.go`), the sender
  (`send.go`), the VT calls (`console.go`) and running the player
  (`runner.go`). The wire format is at the top of `protocol.go`.
- The host only takes the arguments and the working directory from the
  sender; the player runs with the VT login's environment. The socket is
  `$XDG_RUNTIME_DIR/beamplay/kms-host.sock` (mode 0600, own user only).
  Without `XDG_RUNTIME_DIR`, it uses `/tmp/beamplay-UID/kms-host.sock`.
  Both host and sender refuse a socket directory unless it is a real
  directory owned by the current user with mode 0700; symlinks are refused.
- The switch: `VT_ACTIVATE` on the host's own terminal (the kernel allows
  that without privileges for your controlling terminal), then the host
  checks `VT_GETSTATE` every 20 ms until its VT is in front (5 s at most)
  instead of blocking in `VT_WAITACTIVE`, which cannot be cancelled. Then a
  300 ms pause (`--settle`) so the desktop has let go of the monitor before
  the player starts. The switch back goes to whichever VT was in front.
  If the first switch times out or is cancelled, no player starts: the host
  stays busy and watches for another 5 seconds, even during shutdown. If
  the pending switch completes in that time it restores the previous VT,
  logging the late switch and return. Otherwise it logs that the watch
  ended. VT_ACTIVATE cannot be cancelled. A switch after the bounded watch
  may need a return to the previous desktop VT by hand before the next
  request can pass the foreground login check. If the sender stops
  or disconnects during the switch or settle, no player starts: the host
  returns to the previous VT and logs the cancellation.
- The player keeps its own text overlay while the library is connected in
  this mode (`Diag.OSDWithClient`). It also handles the player-drawn settings panel locally.
- Tests: `go test ./internal/kmshost` runs the host against a fake VT and a
  fake player (normal run, player fails to start, crashes, the sender goes
  away mid-film, a second request while busy, the host stopped, a VT that
  never switches, late switches after timeout or cancellation, recovery at
  the next request, sender disconnects during switching or settling, unsafe
  socket directories, and killing a
  stuck player through a second sender SIGTERM); `ui/tests/test_direct.py`
  runs the library side with a fake kms-send, including stop escalation.

The host closes each child stderr reader after draining it, or after a
one-second drain timeout if another process inherited the writer. If the
listener fails, it stops the player and attempts to restore the console
before returning the error.
