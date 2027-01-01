> **PURELY EXPERIMENTAL. I haven't run this on Nvidia in fucking ages.** It was repaired in
> January 2027 by reading and tests, without the card. It flashes the screen. If it works for
> you, or doesn't, tell us.

# The experimental Nvidia player

This is the small Rust ancestor of [beamplay](../../README.md). The July 2026
version ran on an RTX 2070 Super under KDE Wayland. SDR worked there, HDR colours
were wrong, and the window library sometimes had no refresh rate to report.
Those observations belong to that driver and desktop. The repaired version has
had CPU tests, and one short start on an AMD card in a virtual desktop with the
beam off. Its beam has not been seen by anyone.

**Leave the beam off if anyone watching could be harmed by flashing light.**
Even regular flashes can be uncomfortable. Stop playback with Esc if anything
looks wrong. The cutoff below is a software rule, not a guarantee of comfort.

## What changed

- Startup is a steady SDR picture. It uses the beam's average gain in linear
  light, without the moving band, mask or scanlines. Actual brightness can differ.
- B toggles the beam. It needs focused fullscreen playback and steady timing.
  An early press does nothing. After a stop it takes a fresh press.
- Pause, seeking, leaving fullscreen, losing focus, a reported hidden window,
  a decoder stall or end of video, surface trouble and unsteady timing all
  switch the beam off. So do four stalls starting or more than 24 estimated
  missed refreshes in any one second. Misses at most 100 ms apart form one stall.
- [The clock](src/beam.rs) counts refreshes and skips whole steps on estimated
  misses. The [shader](shaders/beam.wgsl) emits for exactly one refresh per
  step. A late frame no longer widens the band.
- The default plan divides the estimated display rate by a whole number near
  the ratio to 60 Hz. At 120, 144 and 240 Hz that gives 60, 72 and 60 sweeps/s.
  An explicit `--crt-hz` can use fractional steps, such as 2.4 refreshes per
  sweep at 144 Hz and 60 sweeps/s. Ratios within 0.05 of a whole number snap
  to it. Plans need at least two refreshes per sweep and 49.5 sweeps/s.
  Film frames repeat as needed. Pans can judder.

## What we assume

Use a **fixed refresh rate**. Leave the beam off with variable refresh (VRR)
or if unsure. [wgpu schedules presentation](https://docs.rs/wgpu/29.0.3/wgpu/struct.SurfaceTexture.html#method.present).
We assume the wait for each new FIFO surface image usually tracks a refresh.
[The timing check](src/pacing.rs) measures those CPU intervals after half a
second of warm-up, requires a steady second and keeps checking. A reported
display mode can veto a disagreeing estimate. It cannot qualify one by itself.

There are no hardware presentation timestamps or refresh counts here. The
queue or compositor can hide missed or repeated pictures, CPU delays can
invent misses, and stable-looking VRR or a steady multiple of the actual
period can fool the check. Already queued pictures can still appear after
a stop. [winit cannot report minimisation on Wayland](https://docs.rs/winit/0.30.13/winit/window/struct.Window.html#method.is_minimized).
There we depend on focus, visibility, surface and timing signals.

## What nobody knows yet

Whether this build runs on Nvidia, how often its checks trip, what reaches
the glass, or how the colours, brightness and motion look. `--hdr` requests
a floating-point surface and falls back to SDR if unavailable. Getting that
format does not establish correct HDR output. This player has no sound,
uses 8-bit RGBA, assumes constant-rate video and stretches it to the window.

## Build and check

From this directory with Rust installed, and FFmpeg (`ffmpeg` and `ffprobe`)
for playback, run

```sh
cargo test
cargo build --release
./target/release/crt-beam-player --file FILE
```

Tests run without a display, including naga validation of both shaders.
The command above opens a plain window. F toggles fullscreen on the largest
monitor, Space pauses or resumes, S cycles the beam's spatial effects and
Esc quits. Only B starts flashing.

The player overwrites `~/.cache/crt-beam-player/crt-beam-player.log` on
each run. [Tell us](../../docs/reporting.md) what worked or failed. Paste the
adapter and driver, surface format, FIFO estimate and plan or refusal lines.
The player omits the film name. Review logs before sharing, especially old
logs and terminal output that may include your command.

## Licence

MIT, like the [Blur Busters CRT Beam Simulator](https://github.com/blurbusters/crt-beam-simulator)
its shader is a port of (Mark Rejhon and Timothy Lottes). Their notice is in
`beamplay/testdata/upstream/crt-simulator.reference.glsl` and [LICENSES](../../LICENSES/MIT-BlurBusters.txt).
