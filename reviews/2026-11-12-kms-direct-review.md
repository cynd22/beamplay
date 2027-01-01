VERDICT: fix first

Independent review, 2026-11-12, of the first direct-mode implementation
against the code before it. All locations below refer to that implementation.
No production files changed.

## Findings, highest severity first

### 1. High: a split Down-arrow can turn the beam on; other splits quit playback

**Location:** `beamplay/internal/present/native_kms.h:182-205,231-238`.

`tty_decode` treats each `read` as a complete sequence, but a terminal read
does not preserve key boundaries. The 64-byte limit also permits a boundary
inside a sequence even when the terminal queued the whole key together.
For Down (`ESC [ B`), decoding `ESC [` in one poll drops the incomplete
sequence; decoding the remaining `B` next poll produces the beam-toggle
bit, with no quit bit. With qualified timing, a Down-arrow can therefore
enable the beam without a B press. Splitting immediately after `ESC`
instead produces a quit. Function-key fragments can likewise become letters.

**Confidence:** reproduced with the branch's actual static decoder and
`key_bits`, without opening a terminal or display. `ESC [` produced zero
keys; the following `B` produced `beam_toggle=1 quit=0`. A lone first
fragment `ESC` produced an Escape key.

**Smallest fix:** retain parser state between reads, including incomplete
CSI/SS3 sequences. Use a short deadline to distinguish a standalone Esc
from a sequence prefix. Test every split position in arrows, function keys
and unknown sequences; the existing fixture tests only complete reads.

### 2. High: shutdown permits a VT switch before releasing the monitor

**Location:** `beamplay/internal/present/native_kms.h:224-228,362-369`;
`beamplay/internal/present/native.c:344-351`.

`bp_display_close` first calls `kms_stop`, which switches the terminal back
to `VT_AUTO`. Only afterwards does it destroy the swapchain and Vulkan
device. Thus Ctrl+Alt+F1 can return to KWin while Mesa still holds DRM
master. This reopens the very black-desktop handover race that the VT hold
was introduced to prevent. GPU teardown can make the interval longer than
a brief gap between calls.

**Confidence:** reasoned from the shutdown order, corroborated by the local
Mesa 26.2.6 source: `wsi_display_swapchain_destroy` calls
`wsi_display_drop_master` during swapchain destruction. No VT switch was
performed to reproduce the visible symptom.

**Smallest fix:** separate restoring termios from releasing the VT hold.
Keep the hold until the swapchains/device have relinquished display
ownership, then restore VT switching, for example in the final KMS cleanup.

### 3. Medium: terminal restoration is skipped on supported failure exits

**Location:** `beamplay/internal/present/native_kms.h:210-212,224-228,369`;
`beamplay/cmd/beamplay/play.go:459-470`;
the direct-mode launcher script, lines 34–42.

The only restoration of the saved terminal settings is inside native
display destruction. The launcher's existing `SafeToClose()==false` and
four-second worker-timeout paths deliberately skip that destruction. In
KMS mode they consequently also skip restoring canonical input, echo and
signal-generating keys. Direct invocation can return with those settings
still disabled. A fatal signal/SIGKILL similarly bypasses this cleanup;
closing the fd does not itself restore termios. The helper's `stty sane`
rescues the ordinary child-return case, but does not restore the original
settings and has no trap if the helper itself exits on a signal.

**Confidence:** read the retained-owner exits; reproduced termios
persistence after SIGKILL on an isolated pseudoterminal with the same flag
changes. That experiment did not run the player and does not establish
what a particular interactive shell may additionally restore.

**Smallest fix:** provide terminal-input restoration independent of GPU
retirement and call it on every Go exit after KMS open. For uncatchable
child death, have a surviving launcher save `stty -g` and restore it with
exit/signal traps; document that recovery boundary for the bare command.
Keep VT release ordered after display release as in finding 2.

### 4. Medium: sampled refresh counters can hide misses, not just invent them

**Location:** `beamplay/internal/present/native_kms.h:104-108,119-125,152-163`;
`beamplay/internal/present/display.go:405-412`; `docs/kms.md:165-170`.

`vkWaitForPresentKHR` establishes completion, but the subsequent ioctl
returns the **current** refresh counter, not the counter belonging to that
present. The documented claim that lateness can never hide a real miss is
false. Example: the first image actually flips at 100, but its delayed
readback sees 102; the next image flips and is sampled at 103. Refreshes
101 and 102 repeated the old image, yet the accepted samples are 102,103
and report zero misses. Both samples are marked hardware timed and exact
`kms-flip` identities. In a running segment, decreasing sampling delay can
also hide a later gap by moving its counted misses earlier. That matters
to the one-second burst interlock, even when long-run totals compensate.
The summary counter cannot distinguish actual skips from attribution delay.

**Confidence:** reproduced the numeric counterexample by calling the real
`kms_complete` with those samples. The scheduling scenario is reasoned,
not a reproduced hardware miss. The successful short display run does not
exercise it.

**Smallest fix:** correct the code comments and documentation immediately;
describe these as sampled counter identities and their uncertainty. Exact
per-present miss/phase attribution requires the driver's recorded present
timing, such as the advertised `VK_EXT_present_timing`, or another source
that supplies the flip's own sequence. RT priority reduces scheduling
delay; it does not make the attribution conservative.

### 5. Medium: one failed counter read disables the beam for the whole session

**Location:** `beamplay/internal/present/native_kms.h:93-107,127-129,176`.

Every failed sequence sample sets `sequence_failed=1`; no successful
sample clears it. A transient ioctl failure, or the initial connector/CRTC
not being resolvable immediately after the first flip, permanently makes
`kms_timing_ready` false. Later valid hardware feedback can qualify the Go
clock, but B still cannot enable the beam. This contradicts the comment
that qualification can recover. Exhausting the 200 attachment attempts is
a separate permanent failure, since attachment is never attempted again.

**Confidence:** reproduced the latch with real `kms_complete` calls:
failed sample followed by a valid increasing sample left
`sequence_failed=1 timing_ready=0`, with a non-null wait function. Clearing
the latch in the same fixture restored backend readiness.

**Smallest fix:** clear the transient failure on valid sampling and let
the Go clock's existing requalification keep the beam off until stable.
If attachment is intentionally abandoned, report a restart-required reason
rather than implying recovery.

### 6. Medium: taking the display succeeds even when keyboard setup fails

**Location:** `beamplay/internal/present/native_kms.h:207-222,355-358`.

Failure to open `/dev/tty`, read its settings, enter raw mode or install
the VT hold only produces a log message. Display initialization still
succeeds. Without a controlling terminal, Esc cannot leave at all; in
canonical mode it is not delivered immediately. If VT holding fails,
switching back to the desktop while the player owns the display is again
possible. Requiring SIGTERM from another session is inconsistent with the
stated Esc invariant for this mode.

**Confidence:** read the unconditional success path; no terminal/display
failure was induced.

**Smallest fix:** make keyboard/VT setup return success or failure and
unwind startup unless raw input and the VT hold were established. An
explicitly designed noninteractive mode could have a different contract.

## Scope, verification and remaining limits

No style findings. Read the complete diff, the KMS guide, both native
backends' shared paths, Go launch/feedback handling, launcher and spike.
I did not find a new window-mode behavior change when `kms_owner` is null
and `d->kms` is zero. The new hook lookup then falls through to the old
hooks, and the Go probe/watch branches retain their old behavior.

The three condition waits are reached with one acquisition of
`feedback_lock` in the inspected call paths: the render thread calls
swapchain acquisition/recreation outside that lock; the feedback thread
releases it around the Vulkan wait. I did not establish a recursive-lock
deadlock. Close normally joins the feedback thread before destroying its
swapchain; its Vulkan waits use 20 ms slices. Those observations are from
reading, not a concurrent driver stress test. A hung driver, real VT
handover, physical brightness and recovery after disconnect were not tested.

Brightness remains bounded by **0.95 times the configured peak**, not an
independently measured panel capability. `play.go:330-337` only requires
positive values; the KMS HDR metadata is also built from that same peak.
For example, a mistaken 1000-nit value permits a 950-nit encoded ceiling
on a panel configured for a 400-nit limit. The panel decides the actual
emitted light; software does not verify it here. This is a calibration trust
boundary, also present in explicit window-mode overrides, rather than a
new bypass of the shader clamp. It should not be presented as a measured
physical-panel guarantee.

Tests used an isolated export of that implementation. Paths below use the generic
example folder `/tmp/beamplay-review`:

```text
cd /tmp/beamplay-review/beamplay
. ./scripts/env.sh && GOPROXY=off go test ./internal/present
ok  beamplay/internal/present  0.175s
. ./scripts/env.sh && GOPROXY=off go test ./cmd/beamplay
ok  beamplay/cmd/beamplay  1.738s
```

An initial presenter-test attempt without `env.sh` failed before running
tests because the default Go build cache was read-only; the sourced-env
retry above passed. No network access, full check, UI suite, player, sound
or display operation was used.

The standalone C harness includes the branch's `native.c` and calls only
the decoder, key-bit mapping and completion helpers. Reproduce with:

```sh
cc -O0 -ffunction-sections -fdata-sections /tmp/beamplay-review/harness.c \
  -o /tmp/beamplay-review/harness \
  $(pkg-config --cflags --libs sdl3 libplacebo vulkan wayland-client libdrm) \
  -lpthread -lm -Wl,--gc-sections
/tmp/beamplay-review/harness
```

```text
split arrow first read: count=1 key_is_Esc=1
split arrow second read: count=2 beam_toggle=1
split down at ESC[: first read count=0
split down trailing B: beam_toggle=1 quit=0
actual flips 100,103; readback 102,103: actual_missed=2 reported_skipped=0 discarded=0,0
after failed then successful sequence read: sequence_failed=1 timing_ready=0
same fixture with latch cleared: timing_ready=1
```

Isolated pseudoterminal experiment, using the same raw-mode flag changes
(`python3 /tmp/beamplay-review/pty_repro.py`):

```text
isolated PTY after child SIGKILL: restored=False ICANON=False ECHO=False ISIG=False
```

The review identified terminal parsing, cleanup and sampled-timing limits
that require follow-up; offscreen presenter and CLI tests passed.
