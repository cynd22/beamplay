# Changelog

What changed for someone using beamplay, newest first.

## 0.1.1 (2027-01-02): find your way around

The player itself is the same as 0.1.0. This one is about the documentation.

- **The rules for coding agents now say plainly that playback can start flashing without a key
  press.** If an agent works on your copy, use this version.
- A [map of the guides](docs/README.md), by what you are trying to do.
- **Stuck in direct display with a dead keyboard?** [How to get out](docs/kms.md#if-the-player-hangs)
  now starts with how you started the film. It needs SSH switched on beforehand.
- [Troubleshooting](docs/troubleshooting.md) says what to do when the picture flickers.
- [Known issues](KNOWN-ISSUES.md) says when a look change or subtitles can cost a refresh: the
  first time they are used.
- Windows and Mac: not started, [help wanted](README.md#windows-and-mac).

## 0.1.0 (2027-01-02): first public preview

The first version anyone else can try. Build it from source
([how](docs/install.md)). There is no prebuilt player. See [known issues](KNOWN-ISSUES.md).

- Plays film and TV with a rolling CRT beam on an HDR display, in a window or
  [directly](docs/kms.md), without the desktop.
- CRT looks for SD and HD sources, and a look with the beam only.
- A library with folders, playlists, resume and per-folder tracks and looks.
- A [details page](docs/controls.md#details) (<kbd>/</kbd>) that shows whether the beam is
  fed on time.
- [Problem reports](docs/reporting.md) that leave out what you watched.
- Builds on Arch, Fedora 45, Ubuntu 26.10, Debian testing, openSUSE Tumbleweed and with Nix.
