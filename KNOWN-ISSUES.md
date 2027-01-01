# Known issues

What is known to be wrong or missing in this preview, so you do not have to find it
yourself. If you meet one of these, a short note that you did still helps. Anything else:
[how to report a problem](docs/reporting.md).

## You may run into these

- **A window can miss refreshes** when another program draws at the wrong moment, on any
  monitor. With the beam on it shows as a dark or bright band. This comes from the
  desktop's share of each refresh. [Direct display](docs/kms.md) leaves the desktop out.
- **A browser with many tabs can take away the player's priority,** in a window and in direct
  display. The [details page](docs/controls.md#details) says so, and
  [troubleshooting](docs/troubleshooting.md) says what to close.
- **The first time you use a look or turn on subtitles can cost a refresh.** The graphics card
  has to build a small program for it, and the beam waits. [Measured offscreen](reviews/2026-11-13-render-loop-holds.md#update-2-january-2027):
  4.7 to 6.4 ms the first time, where a refresh at 240 Hz is 4.17 ms. Pictures queued ahead can hide
  a wait like that. The program is saved when you close the player, so later films take about 1 ms.
  It happens again after a driver or libplacebo update. Only two changes were measured, with one kind of file.
- **A hung player in direct display cannot be left from the keyboard.** You need another
  computer and SSH: [what to do](docs/kms.md#if-the-player-hangs).
- **Some timing failures keep the beam off until you restart the player**, even for
  the next file. Look for a restart message about lost hardware timing or the wrong
  output. Neither appeared in the 31 logs checked.
- **Two monitors of the same size side by side** may stop window playback with "window on
  different display" at some scales. Reasoned from the code, not reproduced. A small gap
  between them in the display settings should avoid it.
- **Sound may start late on a device that is slow to wake**, such as Bluetooth headphones.
  Found by reading the code, not reproduced.
- **In direct display, Ctrl with a letter acts like the letter alone**, so a desktop
  shortcut pressed by habit can change a look setting.

## Pictures that come out wrong

- **RGB files marked limited range** (some screen recordings and FFV1) look washed out.
- **Files with Display P3 colour** (phone video) lose their strongest colours with the
  tube-colour, S-video or composite looks.
- **Dolby Vision profile 5** is untested and probably shows wrong colours. Profiles with an
  ordinary HDR10 layer should be fine, also untested.
- **Guest NTSC** gives no picture on sources wider than 4,096 pixels.

## Not there

- Picture subtitles (DVD VobSub, Blu-ray PGS). Only text subtitles are drawn.
- SDR output, variable refresh rate, decoding on the graphics card, games.
- Automatic beam start for 25 fps on a 144 Hz display. The only compatible
  [plan](README.md#sweeps-per-second) gives about 25 sweeps per second.
- The [console service](docs/console-service.md) outside Arch and its relatives.

## Not known

- **Anything but the one machine it was made on:** Nvidia, Intel, LCDs, other desktops and
  display refresh rates other than 240 Hz.
- **What it does to an OLED over years.** The beam shows short pulses brighter than a
  steady picture, and OLEDs age faster when driven brighter. Nobody has measured this
  with beamplay.
- **Direct display without Plasma.** It is built to need no desktop. Nobody has watched a film
  that way yet.
- **Long films in direct display.** The longest logged run there is about four minutes.
