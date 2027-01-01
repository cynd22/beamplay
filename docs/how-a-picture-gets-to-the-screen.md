# How a picture gets to the screen

Looking for a package? Jump to the [code map](#map-of-the-code).
For what the player does at each step, start with [the layers](#who-does-what).

beamplay makes the tube picture once per film frame, then makes a different
beam picture for every panel refresh. At nominal 24 frames/s on a 240 Hz panel,
one film frame lasts ten refreshes; the simulated tube sweeps it four times
at 96 Hz. The decoder does not decode it ten times. This panel measures 239.998 Hz;
actual rates follow that timing, while the examples use nominal values.

This follows the normal window player on this integration (2026-11-13); stage 7
also explains the implemented direct-display alternative.
Full paths start at the repository root. Short package paths start at
`beamplay/internal/`. Search for the named function in each file.
Optional stages run only when enabled; the order follows the usual SD look.
`present.Display` is the renderer's output interface for both native backends;
offscreen run-loop tests inject images and feedback through it. Command
constructors wire optional services explicitly through `player.Capabilities`.

## Who does what

| Layer | Its job | Where to start reading |
|---|---|---|
| Library UI | Choose files, remember a place, send controls | `beamplay/ui/beamplay_ui/backend.py`, `playCurrent` |
| Go player | Keep media time, picture history and beam safety | `beamplay/internal/player/native_run.go`, `NativeRenderer.Run` |
| Picture pipeline | Draw each source frame through the source fixes and look | `beamplay/internal/picture/draw.go`, `Draw` |
| FFmpeg | Read the file and decode compressed video | `beamplay/internal/media/shim.c`, `bp_media_open` |
| libplacebo | Map decoded pictures to the GPU, convert colour, scale and dispatch shaders | `beamplay/internal/gpu/shim.c`, `bp_render_frame_begin_overlay` |
| C presenter + SDL3 | Own the window and Vulkan presentation; collect Wayland feedback | `beamplay/internal/present/native_window.c`, `bp_display_open` |
| GLSL shaders | Draw the tube and calculate each refresh's light | `beamplay/shaders/beam_output.glsl`, `beamplay` |
| Vulkan + driver | Submit drawing and presentation to the GPU | `beamplay/internal/present/native.c`, `native_present` (handover) |
| Wayland + KWin | Carry the window to the desktop compositor, which owns the output | `beamplay/internal/present/native.c`, `present_request` (boundary) |
| Kernel + monitor | Deliver and show the output | Beyond the inspected player code; see stage 7 |

```
file -> FFmpeg decode -> libplacebo colour + scale -> subtitles
                         [optional deband first; deflicker before subtitles]
  -> tube colour -> horizontal spot -> scanlines -> glass + separate halo
  -> ready picture mailbox -> three-picture history
                                     |
                  each panel refresh v
           rolling beam -> grille -> halo + black lift -> ceiling -> PQ
                                     |
                       C presenter / Vulkan / driver
                                     |
                           Wayland -> KWin -> monitor
                                     |
                 presentation feedback -> clock -> phase + miss safety

sound: file -> FFmpeg audio -> SDL3 audio device
                    ^ video media time, planned speed, pause/seek and offset
UI: library <------- local control socket -------> Go player
```

The picture package owns the textures, pass order, deflicker history and
cancellable frame-lease wait (`picture/textures.go`, `draw.go`, `deflicker.go`,
`wait.go`). It accepts the shared `plan.PictureSetup`, field/halo textures and
beam tuning values. It does not import the player, audio or display packages.
The player's picture-owner goroutine still opens media, prepares subtitles,
handles seek/load/look requests, and publishes finished slots; its render
loop still plans and draws every panel refresh.

The ready-picture hand-off does not isolate the two owners' GPU calls.
They still share a libplacebo object lock: an offscreen investigation
reproduced 3.54–7.82 ms render-side waits during subtitle/look changes.
The [lock inventory and measurements](../reviews/2026-11-13-render-loop-holds.md)
explain the remaining contention and the limits of existing timing counters;
The investigation measured the waits. It left the rendering path unchanged.

## 1. Open the film and decode a frame

FFmpeg opens the container, finds the video stream and turns its compressed
packets into a frame with a presentation time and colour tags. The Go
picture worker uses software decode here; it also detects whether the file
needs deinterlacing or removal of film-to-TV repeated fields.
Where: `beamplay/internal/player/native_picture.go`, `NativeRenderer.picture`
(no hardware device requested);
`beamplay/internal/media/media.go`, `OpenWithOptions` and `Decoder.Next`;
`beamplay/internal/media/shim.c`, `decode_frame`.
Interlaced material uses `bwdif`; telecine uses `fieldmatch`, `bwdif`, then
`decimate` (`beamplay/internal/media/media.go`, `OpenWithOptions`). Progressive film passes without those filters.

Guard: a decode error must withdraw the beam, rather than keep sweeping a
bad picture. `NativeRenderer.mediaFailed` (`beamplay/internal/player/native.go`)
sets a sticky stop flag; `renderLoop.beam` checks it on every refresh.

## 2. Turn it into a picture the tube can use

libplacebo uploads/maps that frame, reads its colour information and renders
it as linear BT.2020 RGB in a floating-point texture. It scales into the
planned picture rectangle: an SD look uses the configured tube samples and
lines, with black bars where the film does not fill the tube.
Where: `beamplay/internal/player/plan/plan.go`, `BuildVariantWithDecay` (size and cadence),
and `beamplay/internal/picture/draw.go`, `Draw` (pass order);
`beamplay/internal/gpu/shim.c`, `bp_render_target` and
`bp_render_frame_begin_overlay` (Spline36 enlargement, Mitchell reduction).

Phone-style display matrices are honoured here: right-angle rotation and
horizontal/vertical mirroring share that same scale pass, once per source
frame. The upright dimensions and pixel aspect determine the picture window,
tube lines and subtitle layout; subtitle text stays upright. Decode and
deinterlacing still use the stored rows. Ordinary image-origin translations
are absorbed when fitting the picture. Other angles, scale, shear and
perspective are ignored with one `event=display-transform-ignored` line per
decoder. Orientation changes carried only on individual frames are also
unsupported: playback keeps the file's fixed stream orientation and logs once.
Files without an orientation transform keep the existing pixel path.

Optional deband smooths steps in the source planes before scaling/colour
conversion (`beamplay/internal/gpu/shim.c`, `bp_deband_hook`). Optional
deflicker measures the scaled film, changes its exposure, then draws the
subtitles, so text does not flicker with the correction
(`beamplay/internal/picture/deflicker.go`, `LookTextures.deflick`;
`beamplay/shaders/deflicker.glsl`, `look_mean`, and
`beamplay/shaders/deflicker_gain.glsl`, `look_gain`).
Without deflicker, libplacebo blends subtitles during the picture render.
Subtitle changes update placement and colour alone when the packed coverage
bytes are identical; changed glyphs or atlas layout trigger a full upload.

Guard: source fixes and subtitles must still pass through the final light
ceiling. A GPU/render failure stops playback; a deband failure instead
turns that optional correction off and is reported (`beamplay/internal/player/native_picture.go`,
`pictureWorker.deliver`; `beamplay/internal/gpu/shim.c`, `bp_render_frame_begin_overlay`).

## 3. Draw the tube, in this order

These passes change the still picture before anything rolls down the screen. `picture.Draw` (`beamplay/internal/picture/draw.go`)
orders them; they run once for each new source picture, not every refresh.

| Order | What the pass adds | File and function |
|---|---|---|
| 1. Signal | Optional tube colours, white point and gamma; S-video/composite settings also soften the encoded signal. RGB skips that cable blur. | `beamplay/internal/gpu/look.go`, `Device.LookSignal`; `beamplay/shaders/tube_colour.glsl`, `look_yiq` then `look_signal` |
| 2. Horizontal spot | Spreads each line sideways, resampling toward panel width. A fixed spot narrower than 1/8 source pixel scales its filter weights to keep the nearest weight from rounding to zero. Automatic spot width follows brightness only with `beam_bloom > 0`. Optional SVM moves light toward the bright side of edges. | `beamplay/shaders/svm.glsl`, `svm_texel`; `beamplay/shaders/horizontal_spot.glsl`, `line_colour` and `line_spot`; called from `picture.Draw` |
| 3. Scanlines | Places the tube's lines on panel rows, with bright lines wider when bloom is enabled and dark gaps between them. | `beamplay/shaders/scanline.glsl`, `scanline`; `beamplay/shaders/bloom.glsl`, `spot_light` |
| 4. Spot skirt and glass | The optional skirt spreads a small share of the field's light across nearby pixels. Glass makes a smaller copy of the field for its separate halo and can subtract the local picture for spill-only glow. The glass-thickness option samples rings whose size comes from the picture plan. Diffusion mixes a soft blur into the main field and uses a finer grid when a width is chosen. | `beamplay/internal/gpu/look.go`, `Device.ApplySpotSkirt`, `Device.ApplyGlass`, `Device.ApplyFineDiffusion`; `beamplay/shaders/spot_skirt.glsl`, `halation.glsl`, `diffusion.glsl`, `glass_halo.glsl` |

Without scanlines, the horizontal spot and scanline passes are skipped.
With [panel emitter offsets](features.md#panel-emitter-offsets) on, those two
passes sample the colours at separate positions inside each panel pixel. They
prepare one source picture before the glass passes. The rolling beam still
uses one timing position per pixel.
The grille runs **later**, in the refresh pass; the halo is prepared here
but its light is added later.

Guard: these passes must not bypass the brightness budget or light the bars.
`renderLoop.beam` (`beamplay/internal/player/native_run.go`) budgets the
look's losses and glow; `output_code` (`beamplay/shaders/output.glsl`)
forces everything outside the picture to code zero, including spread light.

## 4. Hand the finished picture to the refresh worker

The picture worker waits for drawing to finish, then publishes a picture buffer with
its time and seek generation through a one-picture mailbox. At a new tube
cycle the refresh worker accepts a due picture and rotates a three-picture
history; repeated sweeps can point to the same film picture.
Where: `beamplay/internal/player/native_picture.go`, `pictureWorker.deliver`;
`beamplay/internal/player/native_run.go`, `renderLoop.rotate`;
`beamplay/internal/player/native.go`, `takePicture`.

Guard: never overwrite a picture the GPU/history still uses, or show an old
seek's picture. Buffer ownership, GPU completion waits and generation checks
in those functions enforce the hand-off; cancellation lets Esc interrupt waits.

## 5. Make the rolling beam for this panel refresh

The cadence planner chooses tube sweeps per film frame and refreshes per sweep (`fph`). At 240 Hz, film's 96 Hz tube has `fph = 5/2`: each sweep lasts
2.5 refreshes; four sweeps occupy the film frame's ten refreshes.
On an exactly 240 Hz panel, 24000/1001 fps (23.976) film plays as 24 fps,
0.1% fast, with its sound sped up too. Measured panel rate slightly changes
that speed (`clock/planner.go`: `nominalSource`, `Plan`; `native_run.go`: `advance`).
25 fps normally uses 100 Hz; 30 fps uses 120 Hz. Small playback-speed
changes can fit a cadence; if none fits within 0.5%, the planner refuses the
beam and leaves a steady picture.

Where: `beamplay/internal/clock/planner.go`, `Plan`;
`beamplay/internal/player/native_run.go`, `renderLoop.advance`;
`beamplay/internal/player/player.go`, `FrameTarget` (accounts for queued presents).

For each row and colour channel, the shader starts a flash further down in
time as the row gets lower. Without decay/minimum-flash changes, its length
is `clamp(pixel light * fph * gain, 0, fph)` in refresh units: darker values
have shorter flashes. It calculates how much of that flash falls in this
whole refresh, using the three-picture history so one picture can finish
at the bottom while the next starts at the top.

Where: `beamplay/shaders/beam.glsl`, `beam_emission`, and
`beamplay/shaders/flash.glsl`, `flash_light`.
This is light sharing across whole panel refreshes, not a panel row turning
on and off at the exact calculated sub-refresh times.

Before playback, the player prepares a general shader, a version for common
look features, and one for the exact default grille. It warms all five ways
the history buffers can share pictures: 15 combinations for each state of the player's own interface (hidden,
and visible when the interface is enabled), and twice that when clamp
counting is requested. Look changes select a ready program and update
its parameters. The normal beam pass reuses its compiled libplacebo pass;
encoded black bars and impossible newer halo flashes skip work whose result
is already zero. Float comparisons and unchanged picture goldens check the
result. See `beamplay/shaders/specialize.go`, `beamplay/internal/gpu/beam_pass.h`
and `renderLoop.warmShaders`. The [GPU measurements](../DESIGN.md#gpu-cost)
cover the combined refresh work.

### Worked example: one row during one 24 fps film frame

Take a row halfway down the render target, a channel value of 0.2 before
the grille, `gain = 1`, and temporarily set decay, minimum flash and soften
to zero for the arithmetic. Choose time zero at the top of the first sweep,
ignoring queue latency. One film frame spans refresh units 0–10
(41.67 ms); four sweeps start at 0, 2.5, 5 and 7.5. The middle row starts
half a sweep later: 1.25 refreshes (5.21 ms). Its flash length is
0.2 × 2.5 = 0.5 refreshes (2.08 ms).

| Sweep | Row's ideal flash interval (refresh units) | Light assigned to whole refreshes, as a fraction of flash peak |
|---|---|---|
| 1 | 1.25–1.75 | Refresh [1,2): 0.5 |
| 2 | 3.75–4.25 | Refresh [3,4): 0.25; [4,5): 0.25 |
| 3 | 6.25–6.75 | Refresh [6,7): 0.5 |
| 4 | 8.75–9.25 | Refresh [8,9): 0.25; [9,10): 0.25 |

The other refreshes receive zero from these flashes. Total light is
2 peak-refresh units over ten refreshes, giving mean 0.2. Each assigned
level is held for a whole panel refresh; the ideal intervals are how the
shader calculates those levels. The default SD/WEGA shaders instead use decay 0.25:
this example's flash holds for 0.25 refreshes, then has an exponential tail
with a 0.25-refresh time constant. History limits and caps can lose tail
light. This is arithmetic from `flash.glsl`: `flash_light`, `decay.glsl`: `tail_light`
and `beam.glsl`: `beam_emission`,
not a measurement of the monitor's response.

`flash_balance = 1` gives all channels a shared flash profile at lower
intensity for weaker channels; 0 keeps the separate channel profiles, and
intermediate values partly align them. No preset enables it (`flash_balance.glsl`: `balanced_flash`).

Optional `min_flash` lengthens dim flashes at lower intensity;
`seam_soften` shares edges more gently across refreshes. `phosphor_decay`
replaces both with a full-strength hold followed by an exponential fade
(or a fainter fade for dim pixels). The finite history cuts old tails off,
and overlapping tails lose excess light at the one-flash-peak cap: decay does
not preserve all light in every case (`beamplay/shaders/decay.glsl`, `tail_light`, and `beamplay/shaders/flash.glsl`,
`flash_light`).

Guard: start with the beam off; B may enable it only after fullscreen,
media, cadence and hardware timing qualify. `NewSafety`
(`beamplay/internal/pipeline/safety.go`), `Model.beamKey`
(`beamplay/internal/player/player.go`) and `renderLoop.beam`
(`beamplay/internal/player/native_run.go`) enforce this; media errors
and loss of timing withdraw permission. Native playback additionally waits
for one uninterrupted second of qualified presents after the first decoded
picture (`player/startup_beam.go`); a skip, discard, discontinuity or timing
loss restarts that startup wait. Input polling retains up to 64 feedback
records, matching the native ring; a larger drain marks a discontinuity so
lost records cannot count as uninterrupted presents. It does not enable the beam. Beam off uses
the newest steady picture.

## 6. Put the grille and output encoding on that light

In the same refresh pass, each field's brightness sets the grille strength
for the light it emits. If the dark and highlight strengths match, the beam
applies their shared strength to the sum of the fields. With the beam off,
the steady picture sets the strength. Fractional magenta/green stripe widths
blend the two stripes in pixels that cross their edges, so both cover the
same area over each full repeat and white stays neutral on average. Optional
dark damper wires shade the beam after the grille. `physical_nits` adds halo light and steady
black lift inside the picture, sanitizes invalid channels and clamps to 95%
of the reported peak. `output_code` encodes PQ, adds small changing dither,
and caps the code again so rounding to 10 bits cannot break the ceiling.
Where: `beamplay/shaders/beam_output.glsl`, `beamplay`;
`beamplay/shaders/mask.glsl`, `mask_pattern` and `grille_of`;
`beamplay/shaders/halo_mask.glsl`, `halo_nits`;
`beamplay/shaders/black_lift.glsl`, `physical_nits`, and
`beamplay/shaders/output.glsl`, `output_code`.
The halo can flash with the beam (using the same flash function), or remain
steady; it can carry part of the grille. Its peak is reserved separately
by `Compute` (`beamplay/internal/budget/budget.go`).

Guard: the final ceiling applies even to invalid numbers, glow and lift;
black bars receive neither light nor dither. Relative PQ mapping scales
requested light by `203 / reference_nits`; absolute PQ skips that step.
These are implemented mappings; the exact light KWin and the monitor
produce from either mapping is **(not verified)** here.

### Player-drawn controls

The player rasterises its settings, bar and drawers into an RGBA image.
A worker uploads the latest image when it changes. Pointer motion on its
own updates coordinates without uploading pixels. The refresh shader
blends the image and pointer over the encoded picture. Interface white is
limited to 80 nits or 95% of the reported peak, whichever is lower, before
encoding and rounding down to a 10-bit code. An opaque backing keeps the
controls steady across beam phases. With the controls hidden, the GPU uses
the original beam body and bindings. The small safety text draws last.
[Compositing code](../beamplay/internal/gpu/interface_layer.inc)

## 7. Ask the desktop to show it

The C presenter submits the finished Vulkan image through libplacebo's
swapchain, using FIFO presentation and requesting 10-bit PQ/BT.2020 HDR.
The driver carries that window image through Wayland to KWin; KWin owns
when the desktop output reaches the monitor, so submission alone does not
prove that a picture was shown.
`renderLoop.present` in `beamplay/internal/player/native_run.go` calls into
the presenter. `bp_display_open` is in `beamplay/internal/present/native_window.c`.
`bp_display_begin_timed` and `bp_display_submit` are in `native.c`.
The driver's internals, KWin's composition/colour processing, kernel output
and the monitor's conversion to emitted light are **(not verified)** here.

Guard: refuse an output without HDR or a swapchain that fails the requested
format checks. Do not change desktop HDR, brightness or refresh to make it
work. `bp_display_open` and `bp_display_begin_timed` check those contracts;
they cannot independently measure the monitor's actual light output.

Direct mode (`play --kms`) is implemented here. It bypasses KWin and gives
the driver the monitor from a text console, while keeping this picture/beam
pipeline (`bp_display_open_kms` in `beamplay/internal/present/native_kms_lifetime.c`).
It uses kernel sequence timestamps and Vulkan present completion instead
of Wayland feedback. The counter is sampled after present completion.
[Direct mode startup and attribution limits](kms.md#how-the-code-does-it)

## 8. Learn what reached the screen, and handle a miss

The presenter requests Wayland presentation feedback for each submission;
`presented` records its hardware timestamp, refresh period and output
identity, while `discarded` records that it was not shown. The clock uses
hardware timestamps to count refreshes (or exact matched kernel sequences
when available), since the compositor can report a zero sequence number.
See `present_request`, `presented` and `discarded` in
`beamplay/internal/present/native.c`, `VblankClock.Observe` in
`vblank_clock.go` and `SequenceMatcher.Associate` in `drm_sequence.go`.

A jump of more than one refresh counts the intervening refreshes as missed.
The next render targets forward from observed timing; it cannot repair a
refresh already missed. A discarded message has no show time and cannot
qualify timing on its own. The Go input loop folds feedback into safety;
returning from `Submit` is not that evidence.

Guard: CPU timing must never qualify beam phase. Qualification needs at
least 32 hardware samples plus the output/timing checks (`beamplay/internal/present/clock.go`,
`Clock.regressionHz`; `beamplay/internal/present/vblank_clock.go`, `VblankClock.Observe`). Four miss episodes in a second
(misses no more than 100 ms apart form one episode), or more than 24 missed
refreshes in a sliding second, switch the beam off (`beamplay/internal/pipeline/safety.go`,
`Safety.Missed`; `beamplay/internal/player/player.go`, `Model.Events`).

After a miss burst the rolling light becomes a steady, continuing picture.
The UI bar shows “beam off · missed present burst: beam disabled”. It does
not automatically re-arm during ordinary watching; B (or the bar's beam-on
control) must pass the timing gate again. The UI has a separate, one-shot
restore after its own transitions (`beamplay/ui/beamplay_ui/autobeam.py`, `AutoBeam._on_drop`,
`beamplay/ui/beamplay_ui/qml/overlay/BarContent.qml`, `timingParts`).

## Sound beside the picture

A separate FFmpeg audio decoder and SDL3 audio owner receive video media
time, planned speed, pause and seek generation from `renderLoop.handOff`
(`beamplay/internal/player/native_run.go`). The audio pump anchors after
starts/seeks using estimated device buffering and saved audio offset.
Before preparing real samples, it warms a cold SDL device with silence until
its queue starts draining (`audio/startup.go`, `playbackPump.warmDevice`;
`audio_device_warmup` logs the wait). It then prepares samples while paused,
trims them against a fresh clock, and resumes at the planned speed plus any
slow drift correction (`beamplay/internal/audio/pump.go`, `playbackPump.step`).
SDL 3.4 applies a whole-Hz source rate: truncating that rate was a main
cause of the measured slow drift. `Stream.SetSpeed` now requests the
nearest whole Hz (`beamplay/internal/audio/audio.go`, `Stream.SetSpeed` and `nearestStreamRatio`), and latency
estimation uses that applied rate (`audio.go`, `Stream.Latency`).

Normal play sets `FreeRun: true` and passes `audio_drift_correction`
(`beamplay/cmd/beamplay/play.go`, `playAudioOptions`). This setting is on by default. The
corrector compares estimated A/V offset with a settled baseline and slowly
bends the requested rate by at most ±200 ppm, moving at most 6 ppm per
30 seconds; SDL still applies whole-Hz steps (`beamplay/internal/audio/drift.go`, `driftMax`, `driftStep` and `driftWindow`).
It limits accumulating drift rather than correcting an initial or post-seek
offset jump. The separate restart alignment addresses those steps;
after ten failed alignment checks it resumes with a logged offset.
`audio_drift_correction = false` leaves the nearest-Hz planned
speed without that correction. Guard: audio work must not block video or
Esc; it owns its own worker (`beamplay/internal/audio/playback.go`,
`NewPlayback`). Acoustic sync is **(not verified)** here.

## Keys and device events

The presenter reports raw key codes and modifiers. The plain player's bindings
live in `beamplay/internal/player/keys.go`, including pause, beam, seek, audio
nudges, A/B answers, compare digits and tune codes. Repeats are ignored; within
one poll each toggle or seek direction counts once, and the last preset digit (1–9) or tune
key wins. The existing terminal decoder still consumes whole escape sequences
before reporting keys, so a sequence ending in B or Ctrl+B cannot enable the
beam. Ctrl+Alt+function keys have no player binding.

C retains a separate Esc signal so the bounded input ring cannot lose it. Go
assigns its action; the input thread keeps polling while picture/render work is
stuck, and leaving never waits for that work. With a control client connected,
raw keys still go to the UI, which owns menus and leaving for the library. The
socket's preset/tune commands construct named model actions directly
(`player/actions.go`); key bindings translate to those same actions. Socket
requests retain bitwise-OR batching within one poll, while the last keyboard
digit/tune key wins among keyboard events.

Audio-device events report whether a playback or recording device was added,
removed or changed format. The player reopens sound only for playback devices
appearing/disappearing; SDL handles format conversion itself. Quiet polls skip
the raw-key drain and name conversion. Feedback draining and rendering are
unchanged.

## The library and control socket

The Python/Qt library starts a separate `beamplay play --control` process,
sends newline-separated JSON commands through a local socket, and consumes
status, replies and forwarded input through `beamplay_ui/player_client.py`.
That client owns commands and typed status, while `session.py` owns socket
and process lifetime. It remembers position on exit; its bar and menus are
separate UI windows. With the optional direct-display library setting,
`kms-send` relays the request to `kms-host` on a text console; the same client
and socket control the player. The player supplies the bar, drawers and settings during handover.
[Direct display from the library](kms.md#from-the-library)

Where: `beamplay/ui/beamplay_ui/session.py`, `PlayerSession.start`,
`_handle` and `_finish`;
`beamplay/internal/player/control.go`, `ListenControl`;
`beamplay/internal/player/control_loop.go`, `Model.controlCommand`.
See [the protocol](../beamplay/ui/PROTOCOL.md).

Guard: socket beam requests go through B's gate. Esc closes an open menu
first; otherwise it leaves playback for the library, where it asks
"Quit beamplay?"; plain-player Esc quits. See `beamplay/internal/player/control_loop.go`,
`controlFilter`; `beamplay/ui/beamplay_ui/overlay_input.py`, `_run_ui`;
`beamplay/ui/beamplay_ui/qml/Main.qml`, `askQuit`;
`beamplay/internal/pipeline/safety.go`, `Safety.Key`.
UI automatic beam-on also waits for `beam_ready` and only restores after
its own transitions, not ordinary watching drops (`beamplay/ui/beamplay_ui/autobeam.py`,
`AutoBeam._on_status`).

## Map of the code

A picture travels `player → media → picture → gpu → present`; `player/plan` chooses
its cadence and geometry first, and the helpers below supply its settings.
A key press travels `present → player/keys.go → player → pipeline`; with the
library connected it goes through `player/control → UI → player/control`
instead. Socket preset/tune requests reach the same named player actions.

Package paths below start at `beamplay/internal/` unless stated otherwise.
Helpers sit beside the stage they support.

| Package | Job |
|---|---|
| `cmd/beamplay` (under `beamplay/`) | Parse commands and wire the player, display and optional services. |
| `config` | Read, layer and validate settings; own the settings key table. |
| `report` | Build a shareable report from log fields, withholding paths and film names. |
| `probe` | Read display/desktop facts before playback, without opening a window. |
| `player` | Own input, picture and refresh workers, media time and named control actions. |
| `media` | Use FFmpeg to read video, decode frames and supply metadata and subtitle packets. |
| `playlist` | Read console playlists and atomically save their resume records. |
| `player/plan` | Choose cadence, upright geometry and picture settings from plain metadata. |
| `clock` | Keep exact panel/tube ratios, frame repeats and beam phase. |
| `pacer` | Estimate the [experimental compositor timing window](pacing.md) for GPU work. |
| `signal` | Fit the tube, calculate scanline/spot geometry and load optional guest hooks. |
| `look` | Supply tube colour, mask/glass values and the CPU deflicker filter. |
| `subs` | Select and render text subtitles through libass before the tube passes. |
| `fontfile` | Find an installed font by filename across distribution-specific folders. |
| `picture` | Turn one decoded frame into a tube picture: textures, the single-frame draw through the look filters, deflicker history. `player` schedules it. |
| `gpu` | Render each prepared picture and each beam refresh through libplacebo/Vulkan. |
| `shaders` (under `beamplay/`) | Embed feature files and assemble GLSL before rendering. |
| `crt` | Expose embedded feature metadata and generated named uniform layouts. |
| `crt/featurefile` | Parse feature-file metadata without a GPU. |
| `budget` | Reserve light for the picture/glow and enforce the 95% peak ceiling. |
| `present` | Present through Wayland or direct mode; return timing feedback and raw input. |
| `pipeline` | Keep beam/pause/quit state and withdraw the beam on miss bursts. |
| `player/control` | Encode/decode UI JSON; the parent player owns sockets and execution. |
| `audio` | Decode sound and own SDL output, restart alignment and slow drift correction. |
| `osd` | Encode bitmap text for the player's overlay and draw offline labels. |
| `panel` | Draw the player’s playback bar, settings form, playlist and playback information. |
| `kmshost` | Relay library playback to a text console and return to the desktop on exit. |
| `calibration` | Build bounded patterns and decay-comparison scenes for diagnostics. |
| `tubedetect` | Estimate vertical detail for `beamplay tube`; automatic playback detection is parked. |
| `beamref` | Provide CPU beam/image references for numerical tests. |
| `testenv` | Make GPU, local-socket and numerical-race test exclusions explicit. |
| `media/mediatest` | Generate small FFmpeg fixtures for media/player tests. |
| `subs/subtest` | Generate the styled-subtitle test fixture. |
| `config/settingsref` | Render the settings key table as documentation. |
| `crt/cmd/generate` | Regenerate feature docs and shared Go/C/GLSL uniform definitions. |

## Words used here

| Term | Meaning here |
|---|---|
| CRT / tube / beam / sweep | Cathode-ray tube / the simulated television / its moving light / one top-to-bottom pass of that light. |
| Frame / packet / container | One decoded picture / a compressed piece of a stream / the file holding streams and their timing. |
| Decode / FFmpeg / filter | Expand compressed media / the library doing that / a processing step such as deinterlacing. |
| Deinterlacing / primaries / white point | Reconstructing full pictures from TV fields / the red, green and blue colours defining a colour space / colour of white. |
| Letterbox / pillarbox / rectangle | Black space above and below / beside the picture / the region into which it is drawn. |
| Field / interlaced / telecine | A field is alternating TV lines; interlacing sends fields at different times; telecine repeats film fields for TV. In the renderer, “field” also names a complete prepared tube picture. |
| bwdif / fieldmatch / decimate | FFmpeg filters to reconstruct full pictures from fields / match film fields / remove repeats. |
| Cadence / fps / Hz / fph / phase | Repetition plan / film frames per second / cycles per second / panel refreshes per tube sweep / position within a sweep. |
| Refresh / vblank / present / miss | One panel update / boundary between updates / request to show a picture / refresh without the expected new picture. |
| Timestamp / generation / mailbox / buffer / history | A recorded time / seek-version number / one-item hand-off / stored picture location / retained pictures for overlapping sweeps. |
| CPU / GPU / Go / C | General processor / graphics processor / player language / language used to call native libraries. |
| Shader / GLSL / pass / texture | GPU program / its language / one drawing step / an image stored for GPU use. |
| libplacebo / SDL3 / Qt / UI | GPU rendering library / window and audio library / library-window toolkit / user interface. |
| Linear light / RGB / BT.2020 / colour tags | Values proportional to light / red-green-blue channels / working colour primaries / metadata describing encoded colour. |
| Gamma / white point / signal / S-video / composite | Brightness curve / colour of white / simulated tube input / separate brightness and colour cable / combined TV cable. |
| SD / sample / pixel / floating point | Standard definition / stored measurement along a line / image or panel point / numbers retaining fractional light values. |
| Scanline / spot / bloom / SVM | Tube's horizontal line / light spread / wider bright spot / scan velocity modulation, shifting light near edges. |
| Diffusion / halation / halo / spill | Fine glass softness / wider glass glow / stored glow image / glow beyond a bright area's own level. |
| Grille / mask / damper wire | Coloured tube pattern / broader name for that pattern / optional dark tube-support wire. |
| Gain / phosphor / decay / tail / flash-peak cap | Flash-energy setting / tube coating that glows after excitation / fading phosphor light / remaining fade / maximum one refresh's full flash intensity. |
| Nit / peak / ceiling / reference white / black lift | Light unit / reported maximum / allowed maximum / brightness used to map output / steady light inside the picture. |
| PQ / HDR / HDR10 / 10-bit / encoding / dither | HDR light-to-code curve / high dynamic range / PQ with 10-bit colour / 1,024 code steps per channel / light converted to stored codes / tiny noise reducing visible steps. |
| Vulkan / driver / swapchain / FIFO | GPU interface / GPU-specific implementation / rotating output images / presentation in submission order. |
| Wayland / compositor / KWin / kernel / direct mode | Desktop protocol / window combiner / this desktop's compositor / OS core controlling hardware / player owning the monitor. |
| Hardware feedback / sequence / regression | Display-timed evidence of a present / refresh counter / fitting rate from many timestamps. |
| Audio pump / buffering / offset / free-run | Sound queue worker / samples waiting to play / alignment adjustment / sound at planned speed with optional slow drift correction. |
| Socket / JSON / process | Local program connection / structured text messages / separately running program. |
