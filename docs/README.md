# Find the right guide

Pick the line that sounds like you. Each page is listed once.

**The player flashes the screen.** Read the warning at the top of the [main page](../README.md)
before you play anything.

## I want to watch a film

- [Build it from source](install.md): what to install on your system, and the build command.
- [Controls](controls.md): which key or button does what, and what the details page tells you.
- [The library](../beamplay/ui/README.md): how folders, looks, source fixes and the shader editor work.
- [Direct display](kms.md): how to watch without the desktop in the way, and how to get out if it hangs.
- [The console service](console-service.md): how the library can start direct display for you, and
  what installing that allows.
- [Direct playlists](console-playlist.md): how to play a list of films in direct display.
- [The command line](../beamplay/README.md): how to play, compare and measure without the library.
- [Looks](../beamplay/presets/README.md): what each look imitates, and how they differ.
- [Settings](settings.md): every setting of the player, its built-in default and its allowed values.
  Generated from the code. The library's own options are on its page.
- [Choosing phosphor decay](decay-calibration.md): how much to use on your screen. Its test pictures
  use the beam.

## Something is wrong

- **[Stuck in direct display with a dead keyboard](kms.md#if-the-player-hangs)**: how to get out.
- [Troubleshooting](troubleshooting.md): start from what you see, and find what to do.
- [Known issues](../KNOWN-ISSUES.md): is it already known?
- [Report a problem](reporting.md): what to send, and where the logs are.
- [Security](../SECURITY.md): how to report something harmful in private.
- [Machine assumptions](machine-assumptions.md): what the player expects from your system, and what
  was only seen on one machine.

## I want to change the code

Start here:

- [Contributing](../CONTRIBUTING.md): what a change needs, and how to test on your hardware.
- [Working in this repo](../AGENTS.md): the rules for people and agents.
- [How a picture gets to the screen](how-a-picture-gets-to-the-screen.md): what happens to a frame, in
  order. Its [map of the code](how-a-picture-gets-to-the-screen.md#map-of-the-code) says what each
  package does.
- [Testing](../TESTING.md): what to run, what it covers and what it cannot show.
- [Working practices](working-practices.md): how to write up a fix, and how merging works.

For one part:

- [Picture features](features.md): what each effect does, and how to make your own look (TOML). Generated.
- [Shader feature files](shader-features.md): how to add an effect of your own (GLSL). Generated.
- [Suggested looks](../beamplay/presets/SUGGESTED.md): the format of the list the library offers first.
- [Library protocol](../beamplay/ui/PROTOCOL.md): what the library and the player say to each other.
- [Player control](../beamplay/internal/player/control/README.md): the order in which the player acts on
  those messages.
- [Compositor pacing](pacing.md): an experiment for window timing, off by default.
- [GPU priority](gpu-priority.md): an experiment in asking the graphics card to go first, off by default.

For a test or a measurement:

- [Finding test scenes](finding-test-scenes.md): how to find a short passage in your own videos.
- [Measuring with a camera](measuring-with-a-camera.md): how to photograph decay, and what a photo can prove.
- [Test clips](../testclips/MANIFEST.md): which optional real clips the tests can use.
- [Recorded shader layout](../beamplay/internal/crt/testdata/README.md) and
  [recorded flash shapes](../beamplay/internal/gpu/testdata/flash-shapes.md): what these fixed test
  files hold, and why you must not record them again to make a test pass.

## Why is it like this?

- [Design and measurements](../DESIGN.md): why it works this way, which defaults were chosen, and what
  was measured.
- [Timing](../TIMING.md): how sweeps are fitted to a film's frame rate.
- [Specification](../BUILD_SPEC.md): what each stage is meant to do. Code comments cite its section numbers.
- [Sources](../SOURCES.md): what the ideas came from. Its notes on other projects are dated.
- [Third-party material](../THIRD-PARTY.md): what was taken from others, and under which licence.
- [Shader lookup data](../beamplay/shaders/reference/README.md): where one borrowed file came from.
- [Changelog](../CHANGELOG.md): what changed in each release.

**Dated pages.** These record what was known on the day. Newer code or guides may say otherwise:
for how it works now use the guides above, and for what is still wrong, the known issues.

- [Research notes](../reviews/README.md): an index of experiments and measurements.
- [Is the beam doing the right thing?](../reviews/2026-11-13-beam-correctness.md): the beam compared with
  a real tube, November 2026.
- [Skipping the compositor in a window](../reviews/2026-11-13-wine-wayland-fullscreen.md): what KWin
  allowed in November 2026.
- [Defect review](../reviews/2026-11-14-defect-review.md): bugs found after the code was reorganised.
- [Ways to start direct display](kms-host-startup-options.md): the four designs compared before the
  console service was built.
- [The old Nvidia player](../contrib/nvidia-2070-super/README.md): a separate, smaller, experimental player.
