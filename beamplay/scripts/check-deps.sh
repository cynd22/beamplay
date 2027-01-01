#!/bin/sh
# Read-only preflight; run from any directory. It looks for the programs,
# headers and modules themselves, so alternate toolchains and installations
# work. Package names come from scripts/packages, for the distribution family
# named by /etc/os-release, and are only hints.
set -u
failed=0
family=
os_release=${BEAMPLAY_OS_RELEASE:-/etc/os-release}
if [ -r "$os_release" ]; then
    ids=
    while IFS='=' read -r name value; do
        case $name in ID | ID_LIKE)
            value=${value#[\"\']}
            ids="$ids ${value%[\"\']}" ;;
        esac
    done <"$os_release"
    for id in $ids; do
        case $id in
            arch) family=arch ;;
            fedora | rhel) family=fedora ;;
            debian | ubuntu) family=debian ;;
            suse | opensuse*) family=suse ;;
        esac
        [ -z "$family" ] || break
    done
fi
case $family in
    arch) install='sudo pacman -S --needed' ;;
    fedora) install='sudo dnf install' ;;
    debian) install='sudo apt install' ;;
    suse) install='sudo zypper install' ;;
esac
needed=
optional=
# package KEY: set $package to this family's name for it, "" if unknown.
package() {
    package=
    [ -n "$family" ] || return 0
    while read -r key arch fedora debian suse; do
        [ "$key" = "$1" ] || continue
        eval "package=\$$family"
        [ "$package" != - ] || package=
        return 0
    done <"${0%/*}/packages"
}
# missing LEVEL WHAT KEY PURPOSE: build stops here, run is needed to use the
# player and its library, dev only for working on beamplay.
missing() {
    package "$3"
    hint=
    [ -z "$package" ] || hint=" Package: $package."
    if [ "$1" = build ]; then
        printf 'Missing build dependency: %s.%s\n' "$2" "$hint"
        failed=1
    else
        printf 'Warning: %s unavailable (%s).%s\n' "$2" "$4" "$hint"
    fi
    [ -n "$package" ] || return 0
    case " $needed $optional " in *" $package "*) return 0 ;; esac
    if [ "$1" = dev ]; then optional="$optional $package"; else needed="$needed $package"; fi
}
# binary LEVEL COMMAND KEY PURPOSE
binary() {
    command -v "$2" >/dev/null 2>&1 || missing "$1" "$2" "$3" "${4-}"
}

binary build go go
if command -v go >/dev/null 2>&1; then
    # A read-only check must not download a newer toolchain.
    go_env=$(GOTOOLCHAIN=local go env GOVERSION CGO_ENABLED 2>/dev/null) || go_env=
    { read -r version; read -r cgo; } <<EOF
$go_env
EOF
    version=${version#devel }
    number=${version#go}
    major=${number%%.*}
    minor=${number#*.}
    minor=${minor%%[!0-9]*}
    if ! { [ "$major" -gt 1 ] || { [ "$major" = 1 ] && [ "$minor" -ge 27 ]; }; } 2>/dev/null; then
        missing build "Go 1.27 or newer (local version: ${version:-unknown})" go
    fi
    if [ "${cgo:-}" != 1 ]; then
        printf 'Missing build dependency: cgo. Check the C compiler and set CGO_ENABLED=1.\n'
        failed=1
    fi
fi
# Match Go's cmd/internal/quoted.Split: quotes only at the start of a
# field, no escape processing. Never evaluate CC as shell code.
cc_rest=${CC:-cc}
cc_space=$(printf ' \t\n\r')
set --
while [ -n "$cc_rest" ]; do
    cc_char=${cc_rest%"${cc_rest#?}"}
    case "$cc_char" in
        ["$cc_space"]) cc_rest=${cc_rest#?}; continue ;;
        "'"|'"')
            cc_quote=$cc_char
            cc_rest=${cc_rest#?}
            case "$cc_rest" in
                *"$cc_quote"*)
                    cc_field=${cc_rest%%"$cc_quote"*}
                    cc_rest=${cc_rest#*"$cc_quote"} ;;
                *)
                    missing build 'CC (unterminated quote)' gcc
                    cc_rest=
                    break ;;
            esac ;;
        *)
            cc_field=
            while [ -n "$cc_rest" ]; do
                cc_char=${cc_rest%"${cc_rest#?}"}
                case "$cc_char" in ["$cc_space"]) break ;; esac
                cc_field=$cc_field$cc_char
                cc_rest=${cc_rest#?}
            done ;;
    esac
    set -- "$@" "$cc_field"
done
[ "$#" -gt 0 ] || set -- ''
binary build "$1" cc
binary build pkg-config pkg-config

# Keep in step with all #cgo pkg-config lines, including audio and subtitles.
# One list of include paths, as the build has: some distributions keep FFmpeg's
# headers in a folder of their own, and libplacebo's include them.
# What cannot be checked yet is listed too, so that one install is enough.
all_flags=
while read -r module; do
    if ! command -v pkg-config >/dev/null 2>&1; then
        missing build "$module (not checked, pkg-config is missing)" "$module"
    elif pkg-config --exists "$module"; then
        all_flags="$all_flags $(pkg-config --cflags "$module" 2>/dev/null)"
    else
        missing build "pkg-config module $module" "$module"
    fi
done <<'MODULES'
libavformat
libavcodec
libavutil
libavfilter
libswresample
libplacebo
sdl3
vulkan
wayland-client
libdrm
libsystemd
libinput
libseat
libudev
libass
fontconfig
MODULES

# A .pc file does not prove headers exist: vulkan.pc belongs to the loader,
# but vulkan/vulkan.h belongs to vulkan-headers. Ask the compiler so
# its builtin include paths, CPATH and pkg-config include paths are respected.
if command -v "$1" >/dev/null 2>&1; then
    while read -r key headers; do
        for header in $headers; do
            # pkg-config emits shell-separated compiler flags.
            # shellcheck disable=SC2086
            if ! printf '#include <%s>\n' "$header" | "$@" $all_flags -E -x c - >/dev/null 2>&1; then
                missing build "C header $header (missing or unusable)" "$key"
            fi
        done
    done <<'HEADERS'
libc-headers stdlib.h stdint.h stddef.h stdio.h string.h pthread.h time.h limits.h fcntl.h unistd.h sys/stat.h sys/sysmacros.h poll.h errno.h math.h sched.h sys/resource.h termios.h sys/ioctl.h signal.h ctype.h stdarg.h
cc stdatomic.h
kernel-headers linux/vt.h
vulkan-headers vulkan/vulkan.h
libavformat libavformat/avformat.h
libavcodec libavcodec/avcodec.h
libavutil libavutil/error.h libavutil/avstring.h libavutil/display.h libavutil/hwcontext.h libavutil/hwcontext_vulkan.h libavutil/pixdesc.h libavutil/frame.h
libavfilter libavfilter/avfilter.h libavfilter/buffersrc.h libavfilter/buffersink.h
libswresample libswresample/swresample.h
libplacebo libplacebo/vulkan.h libplacebo/log.h libplacebo/dispatch.h libplacebo/renderer.h libplacebo/shaders/custom.h libplacebo/utils/libav.h
sdl3 SDL3/SDL.h SDL3/SDL_vulkan.h
wayland-client wayland-client.h
libsystemd systemd/sd-login.h systemd/sd-bus.h
libdrm xf86drm.h xf86drmMode.h
libass ass/ass.h
fontconfig fontconfig/fontconfig.h
HEADERS
else
    for key in libc-headers kernel-headers vulkan-headers; do
        missing build "$key (not checked, the compiler is missing)" "$key"
    done
fi

# The player hooks into libplacebo closely enough that a new version can build,
# pass the offscreen tests and still not play.
placebo=$(pkg-config --modversion libplacebo 2>/dev/null) || placebo=
if [ -n "$placebo" ]; then
    played=
    while read -r version _; do
        [ "$version" = "$placebo" ] && played=yes
    done <"${0%/*}/played-versions"
    [ -n "$played" ] || printf 'Warning: no film has been played on libplacebo %s yet (see scripts/played-versions). Play one before trusting this build.\n' "$placebo"
fi

# These do not prevent building the Go player. Say which feature needs them.
binary run ffmpeg ffmpeg 'stills, screenshots, fixtures and analysis tools'
# Some distributions ship FFmpeg without the decoders most films need.
if command -v ffmpeg >/dev/null 2>&1; then
    filters=$(ffmpeg -hide_banner -filters 2>/dev/null) || filters=
    encoders=$(ffmpeg -hide_banner -encoders 2>/dev/null) || encoders=
    case $filters in *" zscale "*) ;; *) missing dev "FFmpeg zscale filter" ffmpeg "test fixtures" ;; esac
    case $encoders in *" libx264 "*) ;; *) missing dev "FFmpeg libx264 encoder" ffmpeg "test fixtures" ;; esac
    decoders=$(ffmpeg -hide_banner -decoders 2>/dev/null) || decoders=
    for codec in h264 hevc; do
        case $decoders in *" $codec "*) continue ;; esac
        printf "Warning: this FFmpeg has no %s decoder, so many films will not play.\n" "$codec"
        no_codecs=yes
    done
    if [ -n "${no_codecs-}" ]; then
        case $family in
            fedora) echo '  Fedora leaves them out. RPM Fusion has the full FFmpeg: https://rpmfusion.org/Howto/Multimedia' ;;
            suse) echo '  openSUSE leaves them out. Packman has the full FFmpeg: https://en.opensuse.org/SDB:Installing_codecs_from_Packman_repositories' ;;
        esac
    fi
fi
binary dev ffprobe ffmpeg 'media analysis tools'
binary dev clang-format clang-format 'C format check'
binary run kscreen-doctor kscreen-doctor 'desktop output metadata and watch'
binary dev wayland-info wayland-info 'Wayland protocol diagnostics'
binary dev busctl busctl 'Night Light diagnostics'
binary run xdg-open xdg-open 'opening files from the library'
binary run ionice ionice 'idle I/O priority for library probes'
binary dev objdump objdump 'object-code comparison'

command -v python3 >/dev/null 2>&1 || missing run python3 python3 'library, tests and Python tools'
while read -r level module purpose; do
    case $module in tomllib | sqlite3) key=python3 ;; *) key=$module ;; esac
    python3 -I -c "import $module" >/dev/null 2>&1 || missing "$level" "Python module $module" "$key" "$purpose"
done <<'PYTHON'
run tomllib library (Python 3.11 or newer)
run sqlite3 library database
run PySide6.QtCore library
run PySide6.QtGui library
run PySide6.QtWidgets library
run PySide6.QtQml library
run PySide6.QtQuick library
run PySide6.QtQuickControls2 library
run PySide6.QtNetwork library
dev PySide6.QtTest UI tests
run shiboken6 library
run jeepney library D-Bus features
dev numpy telecine and scene/camera analysis
dev elftools object-code comparison
PYTHON
# Inspect QML installations without creating a Qt application or window.
# Without PySide6 their folder is unknown: name the packages all the same,
# so one install is enough.
qml=$(python3 -I -c 'from PySide6.QtCore import QLibraryInfo; print(QLibraryInfo.path(QLibraryInfo.LibraryPath.QmlImportsPath))' 2>/dev/null) || qml=
[ -n "$qml" ] || qml_unknown='; not checked, PySide6 is missing'
while read -r module; do
    [ -n "$qml" ] && [ -r "$qml/$module/qmldir" ] || missing run "QML module $module" "$module" "library${qml_unknown-}"
done <<'QML'
QtQuick
QtQuick/Controls
QtQuick/Layouts
QtQuick/Dialogs
QtQuick/Shapes
QtQuick/Templates
QtQuick/Window
org/kde/kirigami
org/kde/desktop
org/kde/layershell
QML

if [ -n "$needed$optional" ]; then
    echo
    [ -z "$needed" ] || printf 'To install what the player and its library need:\n  %s%s\n' "$install" "$needed"
    [ -z "$optional" ] || printf 'Only for working on beamplay itself:\n  %s%s\n' "$install" "$optional"
elif [ -z "$family" ] && [ "$failed" -ne 0 ]; then
    echo 'Package names are not known for this distribution; look for the ones that provide the items above.'
fi
if [ "$failed" -ne 0 ]; then
    echo 'The player cannot build until the build dependencies above are available.'
    exit 1
fi
echo 'Build dependencies found. Warnings above affect the named runtime features or checks.'
