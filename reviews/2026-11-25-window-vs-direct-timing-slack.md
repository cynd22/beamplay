# How much timing room the player has: window mode against direct display mode

Measured 2026-11-25 on the reference setup (RX 9060 XT, 4K 240 Hz HDR panel,
KWin on Wayland), with the beam on.

## The idea

The player hands each frame over about three refreshes (12.6 ms) before it
is shown, in both modes. What differs is how much of that lead is really
needed. The spare part is the size of hiccup the picture can absorb without
a missed refresh.

## Why it exists

Direct display mode (no compositor) looked far smoother than a
window under KWin, and the logs could not say why: both showed the same
12.6 ms. This note records the first direct measurement of the difference.

## Where it lives

- The measuring run: `play --slack-sweep-for DURATION`. It delays the
  hand-over in short blocks, past the point where refreshes are missed, in
  repeated cycles, and reports the smallest lead that still made every refresh.
- The offscreen 480 Hz soak: `TestDVDTubeSoak4K` in `internal/player`.
- The raw logs are not published.

## How to run it

Window: `./beamplay play --slack-sweep-for 4m --auto-beam --fullscreen --output DP-1 --look presets/sd480.toml --timing-log LOG FILE`.
Direct, from a text console: `./scripts/kms-play.sh --slack-sweep-for 4m --auto-beam FILE`.
It flashes on purpose near the limit.

## How to tell it worked: the results

Same clip, SD 480 look, beam on in every block, about four minutes per mode.

| | Window (KWin) | Direct |
|---|---|---|
| Normal hand-over lead | 12.60 ms | 12.59 ms |
| Lead that still made every refresh (min / median / max over cycles) | 5.54 / 5.79 / 6.75 ms | 0.53 / 0.79 / 1.03 ms |
| Spare time (min / median / max) | 5.80 / 6.80 / 7.05 ms | 11.55 / 11.80 / 12.05 ms |
| Spare, in 240 Hz refreshes | 1.63 | 2.83 |
| Cycles | 9 of 9 clean | 7 of 8 (the clip ended in the 8th) |
| Missed at normal timing | 2 of 16,230 | 0 of 13,759 |

Known from these runs:

- Direct mode has about 5.0 ms more spare time (1.2 refreshes at 240 Hz).
- Under KWin a frame must be handed over about 5.8 ms before it shows; the
  2026-11-11 estimate of the compositor's lead was 4.45 ms.
- KWin stalls of 1.4 to 5.8 ms were seen on 2026-11-11
 . The smallest spare measured
  under KWin was 5.80 ms, so the largest such stalls sit at the edge in a
  window and are absorbed with about 6 ms to spare in direct mode.

The player's own work, from the offscreen soak (4K, SD 480, beam on, one
minute per rate, whole-device drain after every refresh):

| Paced at | Budget | Median | p99 | Max | Over one refresh | Over three |
|---|---|---|---|---|---|---|
| 240 Hz | 4.17 ms | 0.87 ms | 0.97 | 2.16 | 0 of 14,400 | 0 |
| 480 Hz | 2.08 ms | 0.86 ms | 1.88 | 2.56 | 28 of 28,800 | 0 |

Arithmetic from the above, assuming the lead each mode needs stays the same
number of milliseconds at higher refresh rates (a guess; only 240 Hz was
measured): with a three-refresh queue, KWin would have 2.5 ms spare at
360 Hz, 0.45 ms at 480 Hz and none at about 520 Hz; direct mode would have
7.5 ms and 5.45 ms. In direct mode the limit becomes the graphics card's
work, which the soak puts near 480 Hz at 4K on this card. At 240 Hz, direct
mode could queue one refresh ahead instead of three and keep about 3.4 ms
spare, showing the picture about 8 ms sooner. Later runs with shorter
queues are in [DESIGN.md](../DESIGN.md#window-mode-and-direct-display).

## What is still not known

- One run per mode. A film-length comparison of unprovoked misses has not
  been done.
- In one window cycle a block missed at 3.00 ms of delay while 6.50 ms was
  otherwise clean, and 2 refreshes were missed at normal timing. These may be
  unprovoked compositor misses; the log cannot rule out
  knock-on from the preceding delayed block.
- Whether the needed lead scales with refresh rate, in either mode.
- Whether a real 480 Hz panel would be flipped on time by the driver and
  kernel. The panel here offers 240 Hz at most in every mode.
- Direct mode reads the kernel refresh counter after the flip
  (`beamplay/internal/present/native_kms.h:214`); a late read can invent or
  hide a miss.
