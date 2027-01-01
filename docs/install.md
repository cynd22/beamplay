# Build beamplay from source

Three steps, from the repository root. There is no package to download.

**1. Install what it needs.** Copy the command for
[Arch](#arch), [Fedora](#fedora), [Debian testing or Ubuntu](#debian-testing-and-ubuntu),
[openSUSE](#opensuse-tumbleweed) or [any other Linux](#any-other-linux), or let this print it.
On Nix, skip to [Nix](#nix).

```sh
sh beamplay/scripts/check-deps.sh
```

**2. Run that script again.** It now checks the versions, and whether your FFmpeg can play
most films. On Fedora and openSUSE it cannot until you
[add the codecs](#fedora-and-opensuse-video-codecs).

**3. Build and open it.**

```sh
(cd beamplay && . ./scripts/env.sh && go build -o beamplay ./cmd/beamplay) && beamplay/ui/beamplay-ui
```

Oldest versions tried: Go 1.27, FFmpeg 8, libplacebo 7.360, SDL 3.4, PySide6 6.11. The
distribution does not matter as long as it has these or newer.

## Requirements, to install by hand

The script changes nothing itself. These are the packages it names on a system that has
none of them.

### Arch

```sh
sudo pacman -S --needed go gcc pkgconf ffmpeg libplacebo sdl3 vulkan-icd-loader \
  wayland libdrm systemd-libs libinput seatd libass fontconfig glibc linux-api-headers \
  vulkan-headers libkscreen xdg-utils util-linux python pyside6 shiboken6 \
  python-jeepney qt6-declarative kirigami qqc2-desktop-style layer-shell-qt
```

### Fedora

```sh
sudo dnf install golang gcc pkgconf-pkg-config ffmpeg-free-devel \
  libavfilter-free-devel libplacebo-devel SDL3-devel vulkan-loader-devel wayland-devel \
  libdrm-devel systemd-devel libinput-devel libseat-devel libass-devel \
  fontconfig-devel glibc-devel kernel-headers vulkan-headers ffmpeg-free libkscreen \
  xdg-utils util-linux python3 python3-pyside6 python3-shiboken6 python3-jeepney \
  qt6-qtdeclarative kf6-kirigami kf6-qqc2-desktop-style layer-shell-qt
```

### Debian testing and Ubuntu

```sh
sudo apt install golang-go gcc pkg-config libavformat-dev libavcodec-dev libavutil-dev \
  libavfilter-dev libswresample-dev libplacebo-dev libsdl3-dev libvulkan-dev \
  libwayland-dev libdrm-dev libsystemd-dev libinput-dev libseat-dev libudev-dev \
  libass-dev libfontconfig-dev libc6-dev linux-libc-dev ffmpeg libkscreen-bin \
  xdg-utils util-linux python3 python3-pyside6.qtcore python3-pyside6.qtgui \
  python3-pyside6.qtwidgets python3-pyside6.qtqml python3-pyside6.qtquick \
  python3-pyside6.qtquickcontrols2 python3-pyside6.qtnetwork python3-jeepney \
  qml6-module-qtquick qml6-module-qtquick-controls qml6-module-qtquick-layouts \
  qml6-module-qtquick-dialogs qml6-module-qtquick-shapes qml6-module-qtquick-templates \
  qml6-module-qtquick-window qml6-module-org-kde-kirigami qml6-module-org-kde-desktop \
  qml6-module-org-kde-layershell
```

### openSUSE Tumbleweed

```sh
sudo zypper install go gcc pkgconf-pkg-config ffmpeg-9-libavformat-devel \
  ffmpeg-9-libavcodec-devel ffmpeg-9-libavutil-devel ffmpeg-9-libavfilter-devel \
  ffmpeg-9-libswresample-devel libplacebo-devel SDL3-devel vulkan-devel wayland-devel \
  libdrm-devel systemd-devel libinput-devel seatd-devel libass-devel fontconfig-devel \
  glibc-devel linux-glibc-devel vulkan-headers ffmpeg libkscreen6-plugin xdg-utils \
  util-linux python3 python3-pyside6 python3-jeepney qt6-declarative-imports \
  kf6-kirigami-imports kf6-qqc2-desktop-style layer-shell-qt6-imports
```

### Any other Linux

To build: Go 1.27, a C compiler, pkg-config, and the
development files for FFmpeg, libplacebo, SDL3, Vulkan (loader and headers),
Wayland, libdrm, systemd (libsystemd and libudev), libinput, libseat, libass and
fontconfig. To run the library: Python 3.11 or newer, PySide6, jeepney, Qt Quick,
Kirigami, qqc2-desktop-style, layer-shell-qt, the `ffmpeg` program,
`kscreen-doctor`, `xdg-open` and `ionice`. Go downloads its own modules (listed in
`beamplay/go.mod`) during the build.

There is no `requirements.txt` on purpose. Kirigami and layer-shell-qt come from
the distribution and are built for its Qt, while PySide6 from pip brings a Qt of
its own, so the two may not work together. Use the distribution's PySide6.

## What has been tested

"Tests" are the CPU and offscreen interface suites in a container, on 2026-12-31.
Only Arch has played a film on a real display.

| Distribution | Printed command | Build | Tests | Films on a display |
|---|---|---|---|---|
| Arch Linux | yes | yes | yes, with GPU | yes |
| Fedora 45 | yes | yes | yes | not tried |
| Ubuntu 26.10 | yes | yes | yes | not tried |
| Debian testing | yes | yes | yes | not tried |
| openSUSE Tumbleweed | yes | yes | yes | not tried |
| NixOS / Nix | `flake.nix` | yes | not run; the library window opens | not tried |
| Debian 13 (stable) | – | no: libplacebo, SDL3 and Vulkan headers are too old | – | – |

Relatives such as CachyOS, EndeavourOS, Nobara and Linux Mint get the names of
the family they declare. If yours works or does not, please open an issue.

## Fedora and openSUSE: video codecs

Both leave the H.264 and HEVC decoders out of their FFmpeg. beamplay builds and
then cannot play most films. Install the full FFmpeg from
[RPM Fusion](https://rpmfusion.org/Howto/Multimedia) (Fedora) or
[Packman](https://en.opensuse.org/SDB:Installing_codecs_from_Packman_repositories)
(openSUSE). `check-deps.sh` warns when a decoder is missing.

## Nix

```sh
nix run .        # the library
nix develop      # a shell with everything to build it
```

Run these from the repository root. Off NixOS the graphics driver has to be
made visible to Nix programs, for example with
[nixGL](https://github.com/nix-community/nixGL).

## Direct display on other distributions

The same commands are there on every distribution, but only Arch has been tried on a
display:
`beamplay/scripts/kms-play.sh FILE`, or the
[helper started by hand](kms.md#starting-the-host-by-hand) for the library's
**Direct display** switch.

The [console service](console-service.md), which starts that helper by itself, can
only be installed on Arch and its relatives. It opens a login without a password
through the distribution's own PAM files, and each family arranges those
differently. Fedora also confines services with SELinux. It will not be offered
elsewhere until it has been tested there.
