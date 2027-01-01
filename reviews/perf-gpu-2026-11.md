# GPU / pipeline performance study (2026-11-07)

Analysis only; no repo code changed. Measurements came from a throwaway copy of
`beamplay/` in a temporary benchmark folder (an extra `bp_texture_create_named` helper,
an opt-in `BP_ROWSKIP` beam variant, and two `zz_*_test.go` benchmarks), run
headless on the RX 9060 XT (RADV GFX1200). Headless means no KWin running
alongside, so these numbers are lower bounds. The in-situ beam pass is p50
0.48 / p99 0.56 ms (local frame-suite measurement).

## The finding that frames the rest

**The remaining misses do not track our per-refresh GPU time.** The suite's
"pre-miss gpu" (0.48 ms) equals the p50, the GPU clock is steady, and the KWin
CSV join with compositor output timing shows each isolated miss is KWin
flipping late or scheduling two vblanks out. Our GPU work matters only through
**head-of-line blocking on the one GFX ring**:

- `amdgpu_top -d`: GFX count 1, **queues 1**. There is no separate
  high-priority gfx pipe. KWin's high-priority EGL context (`kwin_wayland
  cap_sys_nice=ep`) can only jump ahead of jobs still waiting in the drm
  scheduler, not a job already on the ring. Mid-command-buffer preemption is
  `amdgpu.mcbp=-1` (auto); whether it is active on gfx12 bare metal is
  **unverified**.
- So the worst delay we can put on a KWin composite is about the length of our
  longest single submission.

**Hypothesis (verify first):** the render thread calls `pl_gpu_flush` every
refresh. The picture worker shares the same `pl_gpu`, so libplacebo's single
pending command buffer probably carries a whole source frame's chain in one
submit, alongside a beam pass. Measured chain (headless, wall, includes submit
overhead):

| per source frame | ms |
|---|---|
| 4K fp16 clear, once / twice (diffusion) | 0.17 / 0.20 |
| hblur 2432×480 | 0.08 |
| scanline → 4K, fixed beam / brightness spot | 0.25 / 0.44 |
| glass: halation / diffusion+halation | 0.37 / 0.57 |
| S-video + colour | 0.29 |
| **full chain (clears, hblur, spot, glass)** | **1.3** (+ libplacebo render, decode upload) |

That is a burst of about **1.5–2 ms 24–30 times a second**, three times the
beam pass. It is the most likely way our GPU work can push KWin's composite
(~1.3–2 ms, with ~5.6 ms of lead needed) over a vblank. The frame-drop effect
of the per-frame look passes remains unverified on the panel.

**Verify:** run with `BEAMPLAY_VULKAN_SUBMIT_TRACE=1` (the trace is already in
shim.c) to see submit sizes and queues. Then line source-frame submit times up
against misses in `tools/kwin_join.py`. If misses cluster within ~2 ms after a
picture-chain submit, the ranking below holds.

## Ranked opportunities

| # | change | saving | risk | helps KWin contention |
|---|---|---|---|---|
| 1 | **Flush after each per-frame pass** (`pl_gpu_flush` in `bp_look_pass`/scanline dispatch, or once per stage) | 0 GPU ms; caps our longest job at ~0.45 ms instead of ~1.5–2 ms | very low (a few lines; submits go from ~240/s to ~400/s) | **most, per effort** |
| 2 | **Per-frame passes as compute on the async compute ring** (COMPUTE family, 4 queues; libplacebo `async_compute` is on but fragment `PL_SHADER_SIG_COLOR` passes always run on graphics) | 0 GPU ms; takes ~1.5 ms/frame off the GFX ring entirely (the work still shares CUs and memory bandwidth) | medium: rewrite 5 passes as storage-image compute; queue-ownership/semaphore correctness; validation history in this repo is rough | **largest structural** |
| 3 | **Low priority on our queues** (`VK_KHR/EXT_global_priority` are exposed; LOW needs no privilege): at least for the picture worker's work, ideally the whole device | 0 ms; makes the drm scheduler order KWin's jobs first while ours are still waiting | low–medium: the display device is a libplacebo default `pl_vulkan_create`, which takes no per-queue priority, so it needs a `VkDevice` we create and import ourselves; only matters for jobs that are queued, not ones already on the ring | modest; combine with 1/2 |
| 4 | **Row-skip fetches in `beam_emission`** (row-uniform test of which field's `[base, base+fph]` can meet the `[s, s+1]` window; off when `phosphor_decay>0`; widened by `seam_soften/2`) | real-ish content 0.40 → 0.35–0.37 ms (beam only 0.30 → 0.20); noise 0.62 → 0.43 | low: skipped terms are exactly 0; with it on, the scratch copy passed every Offscreen / Mask / Halation / Refresh / Clamp / Dither test | small (−0.03–0.2 ms/refresh) |
| 5 | **Drop redundant 4K clears**: the scanline pass writes every target pixel; with diffusion, compose rewrites the whole field | ~0.1–0.17 ms/frame, one 66 MB write | very low | small |
| 6 | **Cheaper PQ/output**: `output_code` costs ~0.1 ms/refresh (beam 0.20 → 0.31 with PQ on); hoisting the per-pixel `ceiling_code` gave ~0 (the compiler already does it). A 1D LUT or rational fit for `pq_encode` could save ~0.05–0.08 | ~0.05–0.08 ms/refresh | low–medium (parity with the ceiling tests) | small |
| 7 | **Field format** | see below | | small |

### (1) Field format, measured (beam+mask+PQ, fph 2.5, rgb10a2 target)

| content | rgba16hf (today) | rgb10a2 | rgba8 | rgba32f |
|---|---|---|---|---|
| noise (DCC can't compress) | 0.62 | 0.44 | 0.40 | 1.20 |
| 480-line scanlines, 4:3 pillarbox | 0.40 | 0.38 | – | – |
| flat | 0.44 | 0.42 | – | – |

- The "bandwidth-bound 0.6 ms" (shader review §0) holds only for noise. Real
  fields compress well under DCC, and the pass is then ALU-limited (beam
  maths, mask, PQ). The design review's "each extra 4K read costs 0.2 ms"
  overstates it for real content.
- **B10G11R11 is not reachable**: libplacebo 7.360 has no `pl_fmt` for
  `VK_FORMAT_B10G11R11_UFLOAT_PACK32` (I listed every format: only
  `rgb10a2`, `rgba8`, `rgba16hf`, `rgba32f`, ...). Getting it means patching
  libplacebo or using raw `VkImage`s.
- **rgb10a2 stored as linear light is not acceptable.** Steps of 1/1023 slot
  are about 10 % relative at 1 % of a slot (a few nits), which bands visibly
  in shadows. It needs an encode (sqrt: about 2 % at 1 % of a slot, 6 % at
  0.1 %; or PQ-encode the field plus per-frame dither), decoded in the beam
  pass for about 3 extra ALU ops per channel per field.
- **Worth it:** about 0.02 ms on real content, up to ~0.18 ms on noisy or
  grainy sources. Low priority; do it after row-skip fetches.
- **Native-resolution fields (width × 480 rows, scanlines expanded per
  refresh):** DRAM traffic per field drops from 66 MB to ~15 MB. But the
  spot profile is per pixel per channel: 3 lines × 3 ch × 2 erf × 3 fields
  ≈ 54 erf per pixel per refresh, about as much ALU as it saves (the pass is
  already ALU-bound). It also moves diffusion and halation compose into the
  refresh pass, does nothing for HD, and breaks the CPU-reference layering.
  **Not recommended.**

### (2) Compute vs fragment for the per-refresh pass
On the same ring, a compute pass would be within a few % of the fragment
pass, which is already ALU/DCC-limited. A compute version is only worth it to
reach the **async compute ring**. That needs STORAGE usage on the
swapchain image plus a queue handoff to graphics for present: a medium-risk
change, below moving work to the async compute ring for the per-frame passes first.

### (3) Hardware decode, uploads, ReBAR
- Decode is software with `thread_count=2`. The FFmpeg-Vulkan hardware path
  exists, but play doesn't pass a device, and the history records sync
  hazards in it (H264 WAW/RAW, HEVC DPB).
- Uploads are small: SD ~0.5 MB/frame, 1080p ~3 MB, 4K10 ~24 MB. The link is
  PCIe 32 GT/s ×16, so a copy is ≤0.1 ms (SD/1080p) to ~1 ms (4K10). RADV
  exposes no separate transfer family (only GFX and COMPUTE|TRANSFER), so
  libplacebo's async transfer probably uses the compute queue (unverified).
- Hardware decode would move decode to VCN and save CPU on 4K HEVC. It would
  barely change GFX-ring load, because YUV→RGB still renders there. **Not a
  frame-miss lever.**
- **ReBAR (disabled; 256 MB BAR, 223 MB used):** texture uploads go through
  GTT staging and a DMA/compute copy either way (optimal-tiled images can't
  be written by the CPU), so ReBAR would not change our path. It would mainly
  stop the driver's small host-visible VRAM allocations spilling to GTT as
  the BAR fills. Expected effect on beamplay: about zero. It is a reversible
  BIOS setting, outside this performance recommendation.

### (4) VRAM capacity
- **Use today:** 6 field slots × 66 MB = 398 MB; halos 3 MB; per variant
  native + blur + signal + YIQ ≈ 37 MB (compare with 9 presets: ~330 MB);
  diffusion scratch 66 MB; low-res 3 MB. That is **~0.5–0.8 GB of 16 GB**.
  The amdgpu_top idle reading is 3.1 GB used (desktop plus everything else).
- **Deeper buffering:** the handoff is one-deep (`pending` is a single slot;
  the worker publishes one frame ahead). The suites show 0 discards and no
  late fields, so more lookahead would not change current misses. It's cheap
  insurance for decode spikes (4K HEVC software) if they ever show up in
  `slow_refresh`.
- **Precomputing every refresh image per source frame** (24p @ 96 Hz = 10
  images × 33 MB = 332 MB/frame, ~1 GB with double-buffering): the total GPU
  work stays the same and arrives as ~4 ms bursts, worse for KWin unless it
  goes on async compute. The per-refresh cost would still be a ≥0.2 ms copy
  into the swapchain. The only version that removes per-refresh GPU work is
  presenting pre-rendered dmabufs directly (`linux-dmabuf`, no
  `VkSwapchain`). That is a present-layer rewrite, and it gets fiddly after a
  missed vblank or a phase slip. **Not now.**

### (5) Direct scanout and our PQ
- Our 10-bit PQ BT.2020 buffer (33 MB) is already the cheapest input KWin can
  read; scRGB fp16 would double its reads.
- Direct scanout would remove KWin's 4K composite for DP-1 (~1.3–2 ms per
  refresh). That is the single biggest contention cut available, but it's
  KWin-side. It needs our image description to equal the output's (PQ,
  BT.2020, same luminance mapping: no 203↔270 reference scaling, no ICC,
  i.e. not "prefer accuracy"), plus no OSD outside our buffer.
- **Optional experiment (requires an explicit display-setting decision):** colour mode "prefer
  efficiency", then confirm scanout with `sudo cat
  /sys/kernel/debug/dri/1/state` during playback (the plane's FB should be
  ours) and A/B miss rates. Our absolute-PQ calibration (T1) may need
  re-checking if KWin stops remapping.

### (6) Other
- `pl_timer` costs one query pair per refresh: negligible.
- The clamp-counter atomics are already off by default.
- Texture reuse is good: the slot pool is fixed and nothing is allocated per
  frame.
- `halo.Clear` runs per frame when glass is off: tiny (1 MB).

## Recommended order
1. Submit trace and miss-correlation check.
2. Flush per pass (minutes of work).
3. Drop redundant clears.
4. Add row-skip fetches.
5. If misses still correlate with our submits: move to async-compute per-frame
   passes and LOW queue priority.
6. In parallel, the KWin-side scanout experiment (5), which removes the most
   GPU time from KWin's critical path.
