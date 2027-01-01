# Reference setup and machine assumptions

`DP-1` is the reference setup’s output name; run `kscreen-doctor -o` in your desktop
session to list your outputs and use the matching name. The reference desktop scale is
1.45; find yours in System Settings → Display & Monitor → Scale.

The reference setup uses 270-nit SDR white and a 400-nit peak from KDE System Settings →
Display & Monitor → HDR settings; use your output’s SDR brightness and peak brightness
values, and check what the player reads with `beamplay probe --no-gpu`.

Inventory checked against the combined code, 2026-11-13.
The reference setup uses a Gigabyte MO27U2 QD-OLED, 3840 × 2160 at
nominally 240 Hz (measured 239.998 Hz), always-HDR KDE Plasma/Wayland and
AMD Radeon RX 9060 XT/RADV. It has no monitor-brand allowlist. This page records dependencies; it does not propose settings changes.

## Five things most likely to bite a second user first

1. Building and opening the library needs the system libraries and KDE
   Python/QML packages; this is not a bundled app.
2. Window playback requires an already-HDR output and the required
   Wayland/Vulkan path; there is no SDR fallback.
3. With nothing chosen, the first film goes to the only monitor with HDR on, and
   that is remembered. Choose another in Settings → Display.
4. Window launch and its continuing watch expect KScreen metadata. Explicit
   brightness/rate overrides supply missing launch numbers; `--output-watch 0`
   disables the continuing check. Direct mode has its own requirements below.
5. Cadence, grille and brightness judgements belong to this 4K/240 Hz OLED.
   Successful playback elsewhere does not establish the same comfort or look.

Each runtime row has one primary source location. Behaviour is read from
code; **inference** and **unverified** mark limits of that evidence. No other
machine or live display was tested. Paths are repository-relative; line numbers are navigation hints and can
move during integration. Search the named setting or function if they do.

Terms: a **refresh** is one panel redraw; **MSC** is its sequence counter;
**PQ/ST2084** is HDR’s absolute light encoding; **CRTC** is a kernel display
controller; **VRR** varies time between refreshes. **Wayland output v4** is
the protocol version supplying monitor names. **Layer-shell** places desktop
surfaces such as the bar above ordinary windows. **Linger** keeps the user’s
systemd manager running after logout. `WRONGOUTPUT` is a timing refusal
message, not a hardware model. These are software requirements, not brands.

## System packages and build preflight

**Before:** an orphan clean-up could remove Vulkan headers, leaving a fresh
build to fail deep in C compilation. **After:** `sh beamplay/scripts/check-deps.sh`
names what is unavailable and the packages for your distribution before building
([installing](install.md)). The tables below are the reference machine's, which runs Arch. Nothing
changes while watching. `scripts/check.sh` calls it before cache setup,
fixture generation or compilation. No package is installed or removed.

This is the direct dependency inventory, checked on 2026-11-13 with
`pacman -Qo <file>`, `pacman -Q <package>` and `pkg-config`; Arch resolves
transitive dependencies. Versions below are the observed setup, not
minimum-version claims. No pip installation is used.

Build-time packages (the shared libraries also remain runtime requirements):

| Arch package | Observed version | Needed for |
|---|---|---|
| `go` | `2:1.27.3-1` | Go 1.27 toolchain, including gofmt/vet. The player uses golang.org/x/image for interface drawing and golang.org/x/text for language names. |
| `gcc` | `16.2.1+r23+gd564253eb6c8-1` | cgo C compiler (`cc`), including `stdatomic.h`. |
| `binutils` | `2.47-4` | C assembler/linker; also `objdump` for object-code comparisons. |
| `glibc` | `2.44+r50+g1848099f063e-1` | C/POSIX headers and runtime (threads, maths, terminal and file APIs). |
| `linux-api-headers` | `7.3-1` | `linux/vt.h` for direct-mode terminal control. |
| `pkgconf` | `3.0.10-1` | `pkg-config`, which supplies cgo compiler/linker flags. |
| `ffmpeg` | `2:9.0.2-2` | `libavformat`, `libavcodec`, `libavutil`, `libavfilter`, `libswresample`; also `ffmpeg`/`ffprobe` commands. |
| `libplacebo` | `7.387.0-1` | `libplacebo` GPU rendering headers/library. Versions a film has played on: `beamplay/scripts/played-versions`. |
| `sdl3` | `3.4.18-1` | `sdl3` window, audio and Vulkan integration headers/library. |
| `vulkan-icd-loader` | `1.4.363.0-1` | `vulkan` pkg-config module and Vulkan loader library. |
| **`vulkan-headers`** | `1:1.4.363.0-1` | **`vulkan/vulkan.h` and related headers; the loader package does not supply them.** |
| `wayland` | `1.26.0-1` | `wayland-client` headers/library. Protocol bindings are checked in; no `wayland-scanner` generation step. |
| `libdrm` | `2.4.134-1` | `libdrm`, including `xf86drm.h`/`xf86drmMode.h`, for display timing and direct mode. |
| `libinput` | `1.32.0-1` (2026-11-25) | Direct-mode pointing devices. |
| `seatd` | `0.9.3-1` (2026-11-25) | libseat headers and library for borrowing devices from the active login. |
| `systemd-libs` | `262.2-1` (2026-11-25) | libudev headers and library for identifying pointing devices. |
| `libass` | `0.17.5-1` | `libass` subtitle headers/library. |
| `fontconfig` | `2:2.18.3-2` | `fontconfig` headers/library for subtitle font lookup. |

The console helper also requires `libsystemd` at build and run time for login
sessions, lock notifications and sleep delays. Arch supplies its headers and
pkg-config module in `systemd-libs` (262.2-1 observed on 2026-11-25).

The comparison tool's “identical machine code” results for the C presenter
hold for GCC 16.2.1 recorded above on the reference desktop; a different
compiler will lay code out differently.

The exact pkg-config module versions here are `libavformat`/`libavcodec`
63.1.102, `libavutil` 61.1.102, `libavfilter` 12.1.102, `libswresample`
7.1.102, `libplacebo` 7.387.0, `sdl3` 3.4.18, `vulkan` 1.4.363,
`wayland-client` 1.26.0, `libdrm` 2.4.134, `libass` 0.17.5 and
`fontconfig` 2.18.3. These are library versions, distinct from Arch's package
versions/epochs above.

Additional runtime/desktop packages:

| Arch package | Installed version | Needed for |
|---|---|---|
| `vulkan-radeon` | `1:26.3.1-3` | Tested AMD RADV Vulkan driver; another GPU needs its own suitable Vulkan driver. |
| `kwin`, `plasma-workspace` | `6.8.2-2`, `6.8.2-1` | Tested KDE Plasma/Wayland HDR desktop and desktop services. |
| `libkscreen` | `6.8.2-1` | `kscreen-doctor` output metadata/watch; explicit launch overrides alone do not disable the watch. |
| `wayland-utils` | `1.3.0-1` | `wayland-info` protocol diagnostics (optional). |
| `systemd`, `dbus` | `262.1-1`, `1.16.2-2` | `busctl` Night Light diagnostics, `journalctl` log tool; session bus for UI MPRIS, sleep/notification inhibition. D-Bus tests use `dbus-daemon`. |
| `rtkit` | `0.14-2` | SDL's optional desktop real-time thread priority service; failure is logged and falls back. |
| `python` | `3.14.9-1` | Python UI/tools, including stdlib `tomllib` (needs 3.11+) and `sqlite3`. |
| `pyside6`, `shiboken6` | `6.12.0-3` each | Python QtCore/Gui/Widgets/Qml/Quick/QuickControls2/Network imports; QtTest for UI tests. |
| `qt6-base`, `qt6-declarative` | `6.12.0-3`, `6.12.0-4` | Qt libraries, Wayland/offscreen platform plugins; QML QtQuick, Controls, Layouts, Dialogs, Shapes, Templates and Window. |
| `kirigami` | `6.31.0-1` | QML `org.kde.kirigami`. |
| `qqc2-desktop-style` | `6.31.0-1` | QML `org.kde.desktop`, the UI's selected control style. |
| `layer-shell-qt` | `6.8.2-1` | QML `org.kde.layershell` fullscreen controls. |
| `python-jeepney` | `0.9.0-3` | UI D-Bus imports. |
| `xdg-utils` | `1.2.1-2` | `xdg-open` for opening files from the library. |

Developer and optional-tool packages:

| Arch package | Installed version | Needed for |
|---|---|---|
| `clang` | `23.1.4-1` | `clang-format` for C formatting checks; not needed to build the player. |
| `python-numpy` | `2.5.4-1` | Telecine survey, scene finder, camera analysis and README pictures. |
| `python-pillow`, `noto-fonts` | `13.0.0-1`, `1:2026.11.01-1` | README picture tools (`PIL` and hard-coded Noto Sans Bold font). Normal subtitles use fontconfig/attached fonts and generic fallbacks. |
| `python-pyelftools` | `0.33-1` | `elftools` import in object-code comparisons. |
| `vulkan-validation-layers` | `1.4.363.0-1` | Optional `BEAMPLAY_VULKAN_VALIDATION=1` tests. |
| `optipng` | `7.9.1-1` | Optional README PNG compression. |
| `desktop-file-utils` | `0.28-1` | Optional `update-desktop-database` in the desktop installer. |
| `git` | `2.56.0-1` | Tracked-file format gate, hooks and object-code comparisons. |
| `bash`, `coreutils` | `5.3.20-1`, `9.12-2` | Shell launchers/checks, file/text utilities, `stty`, `nice`, `nproc`; frame/A-B suites need Bash. |
| `findutils`, `grep`, `sed`, `gawk` | `4.11.0-1`, `3.12-2`, `4.10-2`, `5.4.1-1` | Check/script helpers (`xargs`, `grep`, `sed`, `awk`). |
| `util-linux` | `2.42.4-1` | Optional `ionice` for idle library probes/stills. |
| `sudo` | `1.9.17.p2-6` | Only the optional GPU-clock pinning experiment in `frame_suite.sh --pin`. |

Evidence and scope:

- The cgo module declarations are in `internal/{audio,gpu,media,present,subs}`
  under `beamplay/`; their C/header includes add the separate Vulkan,
  standard-C/POSIX and Linux terminal headers. `vulkan.pc` is owned by
  `vulkan-icd-loader`; `vulkan/vulkan.h` is owned by `vulkan-headers`.
  GCC's `stdatomic.h` lives in its compiler include directory, not `/usr/include`.
- `beamplay/internal/probe/probe.go` invokes `kscreen-doctor`, `wayland-info`
  and `busctl`. `beamplay/ui/beamplay_ui/app.py`, `dbus_qt.py` and the QML
  imports supply the UI requirements. On this installation the Wayland
  platform plugin is owned by `qt6-base`; a separate `qt6-wayland` package
  is not installed or needed here.
- `beamplay/scripts/`, `tools/phase0/`, `beamplay/tools/` and
  `beamplay/ui/install-desktop.sh` supply the developer/tool requirements.
  FFmpeg executables provide stills, screenshots, fixtures and analysis;
  screenshot HDR conversion also needs FFmpeg's `zscale`/`tonemap` filters,
  and fixture generation needs its `libx264`/FFV1/MPEG-2 encoders.
- Preflight checks compiler-visible headers (including `CPATH`), all cgo
  pkg-config modules, selected feature commands, isolated Python imports and
  QML `qmldir` files. It exits nonzero only for missing/unusable build
  dependencies. Python, FFmpeg commands, clang-format and desktop/tool
  commands warn without blocking the Go player build. A full test run still
  needs the dependencies of its tests. It does not exercise the GPU, display,
  audio, running desktop services, FFmpeg filters/codecs or every library API;
  a passing preflight is not a substitute for build/tests.

Small preflight regression checks (private fake PATH; no build or display):
`python3 -I beamplay/scripts/test_check_deps.py` from the repository root.

Packages installed only as dependencies of something else can disappear in
an orphan clean-up. This happened to `vulkan-headers` and broke fresh builds
while the already-built player kept working. For packages you rely on
explicitly, `sudo pacman -D --asexplicit <pkg>` prevents their removal as
orphans; it does not install a missing package. See the
[dependency evidence](#system-packages-and-build-preflight)
for source locations and the preflight's limits.

## Display and picture

| Place | Assumption | Control; result if false |
|---|---|---|
| `beamplay/ui/beamplay_ui/overlay.py:113` | DP-1 is the fallback when the desktop does not name exactly one monitor with HDR on. | The library says so; choose in Settings → Display → Output. |
| `beamplay/ui/beamplay_ui/playback_settings.py:20` | The settings UI stores the player output and overlay output separately. | The output picker writes both; inconsistent stored values can separate picture and controls. |
| `beamplay/ui/beamplay_ui/overlay_surfaces.py:49` | The overlay can find the configured Qt screen. | If absent, it warns and uses the default screen; controls can be on another monitor. |
| `beamplay/cmd/beamplay/play.go:214` | Plain CLI play has an explicit output name. | `--output NAME` or config `output`; an empty name refuses launch. |
| `beamplay/internal/present/native_window.c:138` | The requested output identifies exactly one SDL display. | `--output`; absent or ambiguous selection refuses launch. |
| `beamplay/internal/config/keys.go:249` | The config window width defaults to 3840 logical pixels. | `width` / `--width`; windowed fit on another desktop is unknown. Fullscreen ignores this size. |
| `beamplay/internal/config/keys.go:251` | The config window height defaults to 2160 logical pixels. | `height` / `--height`; fullscreen instead uses the selected mode. |
| `beamplay/cmd/beamplay/play.go:123` | A missing config file instead gives CLI play a 1280 × 720 window. | Explicit dimensions or fullscreen override it; this is not a 4K-only gate. |
| `beamplay/config.example.toml:14` | The example config uses 2400 × 1350 logical pixels. | Edit dimensions for windowed use; these are example numbers, not detected panel pixels. |
| `beamplay/internal/config/live.go:61` | Older presets contain personal output/window values (index at the end). | `--look` / UI shader selection ignores user keys in the shader. `--config` uses them and can refuse an absent output. |
| `beamplay/cmd/beamplay/play.go:357` | Window launch has positive reference light, peak light and nominal refresh metadata. | KScreen probe or explicit `--reference-nits`, `--peak-nits`, `--refresh`; otherwise refuses. Positive but wrong numbers can silently misstate physical brightness (inference). |
| `beamplay/internal/budget/budget.go:9` | The reported peak is a useful bound on output light. | `peak_nits`; the 0.95 × peak ceiling uses the supplied number, not an independent light measurement. |
| `DESIGN.md` | Absolute PQ matched desktop white on this machine. PQ encodes HDR light levels. | `pq_mapping = "relative"` is retained; another compositor’s physical mapping is unverified. |
| `beamplay/internal/present/native_window.c:156` | The windowed output is already HDR. | No SDR fallback; HDR-disabled output refuses. No system setting is changed by the player. |
| `beamplay/internal/present/native_window.c:238` | The surface offers HDR10/PQ (also called ST2084). | Missing colour-space support refuses launch; an HDR film file is insufficient. |
| `beamplay/internal/present/native_window.c:244` | A 10-bit PQ/BT.2020 swapchain can be created and checked. | Swapchain/format errors refuse playback; this does not measure the physical link’s bit depth. |
| `beamplay/internal/present/native_window.c:61` | Wayland output protocol version 4 supplies names/descriptions matching SDL. | Exact output selection; absent names can prevent selection or beam qualification. No alternate identity backend in window mode. |
| `beamplay/internal/present/native.c:269` | Timing feedback identifies one unrotated physical output. | Rotation/ambiguous or foreign feedback prevents beam qualification; scale 1.45 itself is not required. |
| `beamplay/presets/sd480.toml:21` | Grille widths are chosen in panel pixels on this OLED. | `mask_size`, other mask keys; another density changes physical stripe pitch without refusal. |
| `beamplay/presets/sd480.toml:19` | Black lift 0.2 was chosen on the display. | `black_lift`; another panel’s black appearance is unverified; bars remain zero. |
| `DESIGN.md` | Decay 0.25 was liked and approved, not tuned by comparing amounts. | `phosphor_decay`; it is in refreshes: 0.25 is about 1.04 ms at 240 Hz, with a different duration at another refresh. |
| `beamplay/internal/look/damper.go:20` | Damper-wire shadow width is estimated for a 27-inch 4K panel at 2160 rows. | `damper_wires` defaults off; `damper_strength` changes depth. The fixed 0.5-pixel sigma does not preserve physical width on another panel. |
| `beamplay/internal/player/tune.go:78` | Live white tuning ends at a 400-nit request. | `white_nits` / `--white-nits` can request more, still budgeted. On brighter panels the tune control alone is limited; why 400 was chosen is inference. |
| `beamplay/ui/beamplay_ui/qml/overlay/Style.qml:1` | The dim overlay palette was designed around 270-nit desktop white. | No luminance calibration control; readability elsewhere is unverified. |
| `beamplay/ui/beamplay_ui/qml/overlay/BarStyle.qml:25` | The bar prefers Monaspace Argon. | Falls back to monospace; another font/desktop scale changes appearance. |
| `beamplay/ui/beamplay_ui/qml/OutputPage.qml:23` | Output settings display a 3840 × 2160 fallback size label. | Config-derived default text takes precedence; this label is not a detected resolution. |
| `beamplay/ui/beamplay_ui/qml/AudioOffsetsPage.qml:25` | Audio-offset settings repeat the same fallback size label. | No calibration meaning; a second user should not read it as hardware detection. |

## Cadence, feedback and missed refreshes

| Place | Assumption | Control; result if false |
|---|---|---|
| `beamplay/internal/clock/planner.go:34` | Film/25p/30p targets are 96/100/120 Hz, chosen on a 240 Hz panel. | `crt_hz`, `pulldown`; planner picks the nearest feasible cadence within the speed bound, or leaves the beam off. Comfort elsewhere is unknown. |
| `beamplay/internal/clock/vfr.go:11` | Variable-rate video defaults to a 60 Hz tube grid unless overridden. | `crt_hz` now works here; timestamps and speed 1 remain. This records the default, not a recommendation to view below 96 Hz. |
| `beamplay/internal/present/vblank_clock.go:63` | Feedback has a fixed nonzero period within 0.1% of the selected SDL mode. | Zero/differing period blocks timing until restart; nominal overrides do not replace hardware evidence. |
| `beamplay/internal/present/native.c:309` | Wayland feedback supplies hardware monotonic timestamps and vblank synchronisation. | No CPU-clock fallback qualifies the beam. A missing presentation protocol supplies no normal feedback stream. |
| `beamplay/internal/present/vblank_clock.go:17` | KWin can report a zero refresh counter (MSC). | Timestamps supply the index, with optional matched kernel sequences; a nonzero MSC elsewhere is not an error. |
| `beamplay/internal/pipeline/safety.go:30` | The raw miss threshold is counted in refreshes, not scaled to panel rate. | More than 24 misses in a sliding second disables the beam: the threshold corresponds to 10% at 240 Hz but 40% at 60 Hz. No setting. |
| `beamplay/internal/pipeline/safety.go:29` | Four miss episodes in one second also disable the beam; misses at most 100 ms apart share an episode. | No setting; these are time-based limits alongside the raw refresh count. |
| `beamplay/internal/present/native_private.h:47` | The feedback buffer holds 64 messages, about 267 ms of refreshes at 240 Hz. | No setting; overflow permanently fails timing for that run. The time covered changes with refresh rate. |
| `beamplay/internal/present/display.go:482` | A feedback wait is bounded at 5 ms, about one 240 Hz refresh. | No setting; this fixed duration bounds checking for stalls/cancellation, rather than adapting to another panel. |
| `beamplay/internal/player/native_run.go:46` | Scheduling rationale budgets about 0.25 ms of CPU work per 4.17 ms refresh. | `--render-priority`; this describes the local 240 Hz workload, not a measured guarantee elsewhere. |
| `beamplay/internal/config/keys.go:261` | Three frames in flight were chosen for KWin’s roughly two-refresh latency. | `present_queue` / `--present-queue` (1–6). Depths 1 and 2 are experimental options for direct playback. Other compositors can have different deadlines. |

## Desktop and compositor

| Place | Assumption | Control; result if false |
|---|---|---|
| `beamplay/internal/probe/probe.go:37` | KScreen prints English labels and starred current-mode syntax. | Explicit light/rate overrides bypass missing launch numbers; a misparse can lose metadata or silently misdescribe it. No forced locale. |
| `beamplay/cmd/beamplay/output_watch.go:93` | KScreen metadata remains readable and unchanged during window playback. | `--output-watch 0` disables the watch. Launch overrides alone do not: changed metadata or repeated query errors otherwise block timing until restart. |
| `beamplay/internal/probe/probe.go:89` | `wayland-info` provides presentation/colour-manager diagnostic strings. | Missing tool/protocol leaves diagnostics unknown with errors, not an independent colour-manager gate. |
| `beamplay/internal/probe/probe.go:104` | KWin’s Night Light D-Bus properties are available for diagnostics. | Missing service leaves unknown values and errors; this probe does not itself refuse Night Light. |
| `beamplay/ui/beamplay_ui/qml/overlay/Overlay.qml:17` | LayerShellQt and compositor layer-shell support place controls over fullscreen without focus. Layer-shell is the protocol for such desktop surfaces. | Missing plugin causes QML load errors; stacking/focus on another compositor is unverified. |
| `beamplay/ui/beamplay_ui/inhibit.py:48` | The session bus offers portal or legacy screen/sleep inhibition. | Failed calls are recorded; playback continues and sleep prevention may be unavailable. |
| `beamplay/ui/beamplay_ui/dbus_qt.py:25` | The UI can connect to session D-Bus for desktop integration. | Missing bus degrades integration with logged errors; tests use private buses. |
| `beamplay/ui/beamplay_ui/notifications.py:23` | KDE’s notification service can hold notifications while the player runs. | Settings → Playback opts out; optional D-Bus failures log once. No other desktop’s equivalent is assumed. |
| `beamplay/ui/beamplay_ui/session.py:34` | Periodic resume-position saves remain disabled after a development experiment; a causal link to misses was not established. | Position saves on stop/load/exit; a crash can lose progress since the previous save. No periodic-save UI setting. |
| `DESIGN.md` | KWin performance logging stays enabled for evidence. | External environment setting; no log means that evidence is absent, not that playback fails. |
| `DESIGN.md` | Commit-timing support stays off after local beam-killing bursts. | External setting; relevance to another KWin build is unknown. |
| `DESIGN.md` | PowerDevil DDC polling is disabled after local periodic misses. | External setting; it is not a player-managed requirement on every desktop. |
| `DESIGN.md` | The user manager has linger enabled: it survives logout. | Local environment changes therefore need reboot here; this is not a rendering requirement. |
| `reviews/2026-11-09-focus-misses.md:10` | Window-switch miss diagnoses concern this KWin build and background applications. | Historical hypotheses are not other desktops’ established causes. |

## GPU, driver and direct display mode

| Place | Assumption | Control; result if false |
|---|---|---|
| `beamplay/go.mod:3` | The build uses Go 1.27. | System toolchain; this is a checkout build rather than a bundled app. |
| `beamplay/internal/gpu/gpu.go:5` | Native GPU headers/libraries are installed through pkg-config. | Current setup uses FFmpeg 9, libplacebo 7.360, SDL3, Vulkan/Wayland/libdrm/libass and a C compiler. Missing APIs fail build/link; exact other-version compatibility is unknown. |
| `beamplay/internal/gpu/shim.c:356` | Offscreen GPU creation requires a physical Vulkan device. | No software-device option; creation fails if features/formats are unavailable. Only AMD/RADV is tested, with no brand allowlist. |
| `beamplay/internal/gpu/gpu.go:120` | Headless probes report optional present-timing, present-ID2/wait2 and HDR capabilities. | A reported capability alone does not establish a usable presentation path; direct mode checks its actual features separately. |
| `beamplay/internal/gpu/gpu.go:55` | Optional Vulkan validation requires an installed Khronos layer. | Tests can request it with `BEAMPLAY_VULKAN_VALIDATION=1`; device creation failure fails tests. |
| `beamplay/internal/media/capability.go:51` | Normal playback supplies no shared Vulkan decode device. | Software decode by choice; no normal hardware-decode flag. |
| `beamplay/internal/media/capability.go:54` | HEVC shared-device decode is gated after FFmpeg 9.0.2 validation failures. | Falls back with a named reason; newer libraries do not automatically remove the gate. |
| `beamplay/internal/media/capability.go:21` | FFV1 shared compute decode is gated separately; required device features are also checked. | Software fallback with a reason; no unsafe opt-out. |
| `beamplay/internal/present/native_drm.c:127` | Optional DRM counter audit seeks a matching readable card among card0–card63. | `--drm-probe`, off by default; unavailable/unqualified data falls back to timestamp timing. CRTC means the kernel’s display scanout controller. |
| `beamplay/internal/present/native_drm.c:141` | DRM audit timestamps must be monotonic, with a qualified progressive, non-cloned output and VRR state. | Unqualified audit gives a reason and falls back; no root requirement or fixed card number. |
| `beamplay/internal/player/native_run.go:358` | Shader warmup and short GPU jobs were measured on RX 9060 XT/RADV. | No automatic performance calibration; a slower GPU may miss refreshes and withdraw the beam. |
| `beamplay/internal/gpu/shim.c:1073` | Deband tile cost is fitted to a 3840 × 2160 luma plane on RX 9060 XT. | Source settings change work; the estimate is not a timing guarantee on another GPU. |
| `beamplay/cmd/beamplay/play.go:468` | Direct display mode is implemented; it has no desktop to probe. | `--kms` forces fullscreen and disables the KScreen watch/optional desktop DRM probe. It needs configured positive reference/peak nits. |
| `beamplay/internal/present/native_kms_lifetime.c:179` | Direct mode requires a real text console and exclusive display ownership. | Use a manual text login or the library’s console helper. [Direct display startup](kms.md#from-the-library) |
| `beamplay/internal/present/native_kms_lifetime.c:140` | Direct connector lookup searches card0–card15. | `--output`; a missing/unreadable connector refuses. This differs from the optional window-mode audit’s card0–card63 search. |
| `beamplay/internal/present/native_kms_lifetime.c:222` | Direct mode needs Vulkan direct-display extensions supported by the driver. | Instance/surface creation can refuse; it is not a generic fallback for an unsupported window path. |
| `beamplay/internal/present/native_kms_lifetime.c:265` | Direct mode chooses the largest mode, then requested-nearest or fastest refresh among equal sizes. | `--refresh` influences that selection; it does not force the desktop’s mode. |
| `beamplay/internal/present/native_kms_lifetime.c:376` | Direct beam timing needs usable present-ID/wait features plus kernel sequence evidence. | Without present-wait, depths one and two refuse startup. At the default depth the steady picture can show, with the beam off. |
| `beamplay/internal/present/native_kms_lifetime.c:401` | Direct HDR support comes from the driver surface, not KScreen. | Missing HDR10/PQ support refuses. No independent monitor light/EDID calibration is added. |

## Audio

| Place | Assumption | Control; result if false |
|---|---|---|
| `beamplay/internal/audio/shim.c:16` | SDL’s default playback device is usable. | External `SDL_AUDIO_DRIVER`, system default, or `--no-audio`; open failures report SDL errors and can be retried. PipeWire is used here, not forced by production code. |
| `beamplay/internal/audio/audio.go:181` | Queue plus backend buffering estimates audible latency. | Device/folder offsets and live nudges calibrate sound; acoustic/Bluetooth latency is not measured by this estimate. |
| `beamplay/internal/config/keys.go:112` | Per-device offsets match exact SDL device names. | `audio_device_offset."DEVICE NAME"`; renamed devices fall back to the base offset, potentially changing sync. |
| `beamplay/cmd/beamplay/play.go:277` | Normal audio free-runs with the planned speed plus optional slow drift correction. | No normal free-run toggle; `audio_drift_correction` controls the correction. |
| `beamplay/internal/audio/audio.go:72` | SDL 3.4 consumes whole-Hz source rates, not an exact fractional ratio. | Nearest-Hz requests now reduce the truncation bias that was the main measured slow-drift cause. This is a library behaviour on any machine, with residual quantisation and device-clock differences. |
| `beamplay/internal/audio/drift.go:46` | Slow drift correction is capped at ±200 ppm, with at most 6 ppm requested change per 30 s. | `audio_drift_correction` defaults true; baseline resets leave anchor jumps alone. Long-film acoustic results remain unverified. |
| `beamplay/internal/config/keys.go:243` | Japanese audio is the default language preference. | `audio_lang`, `--audio-lang`, track/folder choices; otherwise file default. This is a configurable preference, not hardware. |

## Paths, desktop tools and diagnostics

| Place | Assumption | Control; result if false |
|---|---|---|
| `beamplay/ui/beamplay_ui/paths.py:52` | The UI can locate a built player in the checkout or PATH. | `--beamplay` / binary setting; missing executable refuses launch. |
| `beamplay/ui/beamplay_ui/shaders.py:6` | Preset/QML resources live alongside the UI in an intact checkout. | No preset-root setting; missing presets disappear from lists. |
| `beamplay/ui/install-desktop.sh:8` | Desktop installation records the current checkout path. | Rerun after moving it; stale installed launcher paths fail. |
| `beamplay/ui/beamplay_ui/paths.py:34` | XDG/home directories are writable and Unix sockets have usable short paths. | XDG variables and explicit paths; runtime falls back to a temporary UID directory. OS errors occur at failed file/socket operations. |
| `beamplay/ui/beamplay_ui/screenshot.py:18` | Screenshots resolve XDG Pictures settings, falling back to `~/Pictures/beamplay`. | User-relative, not a hardcoded home; extraction/filter failures are reported. |
| `beamplay/ui/beamplay_ui/browser.py:14` | Places looks for drives under `/run/media/$USER`, `/media/$USER` and `/mnt`. | No base-path setting; other mounts may be omitted, but arbitrary folder browsing still works. |
| `beamplay/tools/systemd/beamplay-miss-watch.service:5` | The user watcher’s checkout location is a fixed path under `%h` in the unit file. | Edit installed service/override if moved; absent path fails and restart-on-failure retries. |
| `beamplay/scripts/env.sh:3` | The environment script is sourced from `beamplay/`. | Caches and TMPDIR are under `$PWD/.cache`; a different directory silently puts them elsewhere. |
| `beamplay/scripts/install-hooks.sh:2` | Git hooks are shared by worktrees. | Opt-in installer refuses to overwrite an existing hook; repository workflow, not player runtime. |
| `beamplay/ui/beamplay_ui/app.py:4` | System Python supplies PySide6/Qt, Kirigami, QQC2 style, LayerShellQt and jeepney. | Missing imports/plugins fail; exact behaviour on other Qt versions is unverified. No pip bundle. |
| `beamplay/ui/beamplay_ui/dbus_qt.py:3` | D-Bus marshaling works around a PySide6 6.12 issue. | Workaround compatibility elsewhere is unverified. |
| `beamplay/ui/beamplay_ui/extras.py:178` | Desktop associations can open folders/logs. | Missing `xdg-open` is caught; Dolphin is a workflow example, not a spawned requirement. |
| `beamplay/ui/beamplay_ui/stills.py:3` | External FFmpeg helpers and encoders/filters are available for stills. | Missing helper yields no still; linked FFmpeg libraries do not supply every CLI capability. |
| `beamplay/internal/player/worker_priority.go:25` | Linux per-thread scheduling can lower background worker priority. | Priority failure logs/falls back; performance elsewhere is unknown and Linux syscalls limit OS portability. |
| `beamplay/ui/beamplay_ui/probe.py:72` | UI helpers use available nice/ionice tools. | Detected tools change priority; exact Linux scheduling results are machine-specific. |
| `beamplay/tools/kwin_join.py:4` | The joiner defaults to KWin’s DP-1 performance CSV. | Second positional argument selects another CSV; missing file fails. Schema and monotonic clock must match for meaningful correlation. |
| `beamplay/tools/ab_report.py:63` | The A/B reporter falls back to a 4,166,667 ns (240 Hz) period. | CSV path/schema are fixed in the tool; missing KWin data is omitted, wrong period can mislead (inference). |
| `beamplay/tools/miss_watch.py:81` | The watcher’s flip-gap thresholds describe 240 Hz. | No output/rate/threshold flags; another rate can produce misleading skip labels. |
| `beamplay/tools/gpu_sampler.py:7` | GPU sampling uses the first matching amdgpu sysfs device. | Missing clock data refuses sampling; multiple GPUs can give samples from the wrong GPU (inference). Not needed for playback. |
| `beamplay/tools/frame_suite.sh:6` | Optional suite pinning writes a GPU performance-level node. | `--pin` restores `auto`, not the previous value; a diagnostic tool, not a player prerequisite. |

## Tests and retained evidence

| Place | Assumption | Control; result if false |
|---|---|---|
| `beamplay/internal/gpu/gpu_test.go:12` | GPU tests need offscreen Vulkan even though no monitor is opened. | No shared GPU-less skip; device/probe failures fail. RADV numerical/performance transfer is unverified. |
| `beamplay/internal/gpu/hardware_test.go:14` | Shared-device H.264 mapping tests require the decode bridge and fixture encoder. | Missing native path/encoder can fail; normal playback still uses software decode. |
| `beamplay/internal/gpu/hardware_compute_test.go:17` | The FFV1 diagnostic is outside short runs. | `go test -short` skips it; ordinary non-short coverage is not general hardware support. |
| `beamplay/internal/gpu/real_color_test.go:16` | Real-media tests use ignored, locally supplied clips. | Missing real clips skip cases, so a green run elsewhere can lack this evidence. |
| `beamplay/scripts/check.sh:19` | Synthetic phase0 clips are generated for the check workflow. | Direct package tests may need those fixtures already present; missing direct opens fail. |
| `beamplay/internal/subs/subtest/subtest.go:14` | Subtitle fixtures use `/usr/share/fonts/TTF/DejaVuSans-Bold.ttf`. | Helper skips if font/FFmpeg missing; encoder/filter failures can fail generation. |
| `beamplay/internal/gpu/spot_cost_test.go:37` | GPU cost measurements now require explicit opt-in. | `BEAMPLAY_COST_TESTS=1`; they also skip in short mode. Published milliseconds are local measurements, not acceptance limits. |
| `beamplay/ui/tests/helpers.py:11` | Offscreen UI tests still need system Python/QML plugins. | Private state/bus paths isolate tests; imports/plugin failures fail, explicitly optional binaries/buses can skip. |
| `beamplay/internal/audio/main_test.go:11` | Audio tests force SDL dummy, not the
reference setup’s sound device. | No acoustic calibration evidence; no real sound is
played. |
| `beamplay/internal/player/main_test.go:11` | Player tests also force dummy audio. | Offscreen rendering tests still need Vulkan; no live-display evidence. |
| `beamplay/ui/tests/load_run.sh:4` | The separate load harness sizes CPU burners from Linux processor count. | Results depend on CPU count/speed and nice; not an ordinary test prerequisite. |
| `beamplay/tools/crt_geometry.py:24` | Geometry comparisons use a 27-inch 4K panel. | Compared CRTs can vary; fixed reference panel otherwise misstates physical sizes. |
| `tools/phase0/make_patterns.sh:7` | The one-pixel checker fixture has fixed 4K geometry. | Scaling/rate changes invalidate physical interpretations (inference); generation needs no actual panel. |
| Viewing evidence | Comfort, fidelity and rate checks used the reference display and local clips. | Not portable viewing evidence. Dated reports retain historical measurements, not additional runtime gates. |
| `testclips/MANIFEST.md:3` | Real clips and session logs remain local/ignored. | Provide your own media/log paths; not all historical results can be reproduced from tracked files alone. |

Parser, clock, math and fake-UI fixtures also repeat DP-1, 4K, 240 Hz,
1.45 and 270/400-nit numbers. Those injected values alone create no live
hardware dependency (`beamplay/internal/probe/probe_test.go:6`); they do not
prove another compositor’s real format. Recorded command examples may name
local media, logs or sockets: substitute your own paths. No private clips,
real device serials or user-identifying home paths are needed here.

## Location indexes

### Older preset location index

Every file below sets `output = "DP-1"` and window dimensions. The line in
the first column is the output assignment; the second locates `width`
(`height` follows it). The shared behavior/settings are described above.
The four current SD/WEGA defaults omit these user keys.

| Preset output assignment | Window width assignment |
|---|---|
| `beamplay/presets/arcade-240.toml:10` | `beamplay/presets/arcade-240.toml:13` |
| `beamplay/presets/beam/1-fixed.toml:3` | `beamplay/presets/beam/1-fixed.toml:6` |
| `beamplay/presets/beam/2-spot-soft.toml:3` | `beamplay/presets/beam/2-spot-soft.toml:6` |
| `beamplay/presets/beam/3-spot-sharp.toml:3` | `beamplay/presets/beam/3-spot-sharp.toml:6` |
| `beamplay/presets/beam/4-h-035.toml:3` | `beamplay/presets/beam/4-h-035.toml:6` |
| `beamplay/presets/beam/5-h-060.toml:3` | `beamplay/presets/beam/5-h-060.toml:6` |
| `beamplay/presets/beam/6-tv.toml:3` | `beamplay/presets/beam/6-tv.toml:6` |
| `beamplay/presets/beam/7-tv-bright.toml:3` | `beamplay/presets/beam/7-tv-bright.toml:6` |
| `beamplay/presets/comfort-hd.toml:7` | `beamplay/presets/comfort-hd.toml:10` |
| `beamplay/presets/comfort-sd.toml:11` | `beamplay/presets/comfort-sd.toml:14` |
| `beamplay/presets/grille/coarse.toml:3` | `beamplay/presets/grille/coarse.toml:6` |
| `beamplay/presets/grille/current-soft.toml:3` | `beamplay/presets/grille/current-soft.toml:6` |
| `beamplay/presets/grille/current.toml:3` | `beamplay/presets/grille/current.toml:6` |
| `beamplay/presets/grille/fine-soft.toml:3` | `beamplay/presets/grille/fine-soft.toml:6` |
| `beamplay/presets/grille/fine.toml:3` | `beamplay/presets/grille/fine.toml:6` |
| `beamplay/presets/grille/off.toml:3` | `beamplay/presets/grille/off.toml:6` |
| `beamplay/presets/hd.toml:5` | `beamplay/presets/hd.toml:8` |
| `beamplay/presets/late-night.toml:10` | `beamplay/presets/late-night.toml:13` |
| `beamplay/presets/look/color-p22.toml:5` | `beamplay/presets/look/color-p22.toml:8` |
| `beamplay/presets/look/color-trinitron.toml:5` | `beamplay/presets/look/color-trinitron.toml:8` |
| `beamplay/presets/look/everything-nohalo.toml:3` | `beamplay/presets/look/everything-nohalo.toml:6` |
| `beamplay/presets/look/everything.toml:3` | `beamplay/presets/look/everything.toml:6` |
| `beamplay/presets/look/glass-diffuse-halo.toml:5` | `beamplay/presets/look/glass-diffuse-halo.toml:8` |
| `beamplay/presets/look/glass-diffuse.toml:5` | `beamplay/presets/look/glass-diffuse.toml:8` |
| `beamplay/presets/look/glass-halo-wide.toml:5` | `beamplay/presets/look/glass-halo-wide.toml:8` |
| `beamplay/presets/look/glass-halo.toml:6` | `beamplay/presets/look/glass-halo.toml:9` |
| `beamplay/presets/look/hd-everything-nohalo.toml:4` | `beamplay/presets/look/hd-everything-nohalo.toml:7` |
| `beamplay/presets/look/hd-everything.toml:4` | `beamplay/presets/look/hd-everything.toml:7` |
| `beamplay/presets/look/hd-plain.toml:3` | `beamplay/presets/look/hd-plain.toml:6` |
| `beamplay/presets/look/mask-dot.toml:5` | `beamplay/presets/look/mask-dot.toml:8` |
| `beamplay/presets/look/mask-rgb-cut.toml:5` | `beamplay/presets/look/mask-rgb-cut.toml:8` |
| `beamplay/presets/look/mask-rgb.toml:5` | `beamplay/presets/look/mask-rgb.toml:8` |
| `beamplay/presets/look/mask-slot.toml:5` | `beamplay/presets/look/mask-slot.toml:8` |
| `beamplay/presets/look/trinitron-all-gain07.toml:4` | `beamplay/presets/look/trinitron-all-gain07.toml:7` |
| `beamplay/presets/look/trinitron-all-nohalo.toml:5` | `beamplay/presets/look/trinitron-all-nohalo.toml:8` |
| `beamplay/presets/look/trinitron-all.toml:5` | `beamplay/presets/look/trinitron-all.toml:8` |
| `beamplay/presets/pal-100hz.toml:12` | `beamplay/presets/pal-100hz.toml:15` |
| `beamplay/presets/pvm-studio.toml:10` | `beamplay/presets/pvm-studio.toml:13` |
| `beamplay/presets/surprise/1-living-room-kv.toml:6` | `beamplay/presets/surprise/1-living-room-kv.toml:8` |
| `beamplay/presets/surprise/2-season-binge.toml:6` | `beamplay/presets/surprise/2-season-binge.toml:8` |
| `beamplay/presets/surprise/3-showroom-cranked.toml:6` | `beamplay/presets/surprise/3-showroom-cranked.toml:8` |
| `beamplay/presets/trinitron-tv.toml:10` | `beamplay/presets/trinitron-tv.toml:13` |
| `beamplay/presets/wega-hd.toml:8` | `beamplay/presets/wega-hd.toml:11` |

### Synthetic clip location index

These are the direct repo-relative clip references behind the fixture row
above (multiple occurrences within a file share the same requirement).

| Direct fixture user |
|---|
| `beamplay/internal/audio/playback_test.go:428` |
| `beamplay/internal/gpu/decode_only_test.go:39` |
| `beamplay/internal/gpu/guest_test.go:13` |
| `beamplay/internal/gpu/hardware_compute_test.go:20` |
| `beamplay/internal/gpu/hardware_test.go:85` |
| `beamplay/internal/gpu/look_test.go:306` |
| `beamplay/internal/gpu/ownership_test.go:19` |
| `beamplay/internal/gpu/scanline_test.go:13` |
| `beamplay/internal/gpu/spot_cost_test.go:44` |
| `beamplay/internal/media/media_test.go:34` |
| `beamplay/internal/picture/deband_test.go:616` |
| `beamplay/internal/player/eof_test.go:43`, `beamplay/internal/player/eof_test.go:117` |
| `beamplay/internal/picture/hsigma_test.go:42` |
| `beamplay/internal/picture/picture_test.go:26` |
| `beamplay/internal/player/render_av_test.go:25` |
| `beamplay/internal/player/tube_cost_test.go:35` |
| `beamplay/internal/picture/tube_test.go:187`, `beamplay/internal/picture/tube_test.go:306` |
