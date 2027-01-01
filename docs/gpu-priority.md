# Experimental GPU queue priority

`gpu_priority = "default"` keeps normal Vulkan device creation. `"high"` and
`"realtime"` ask for elevated graphics and compute queues at the next player
start, in window or direct mode. This is an experiment: no reduction in
missed refreshes has been measured. Shader pictures and safety gates do not
change. Set it in `~/.config/beamplay/config.toml`, or use:

```sh
beamplay/beamplay config set 'gpu_priority="high"'
```

This user setting stays across shader changes. Changing it while playing
needs a restart. Decoder-only and transfer-only queues keep normal priority.

An elevated request needs `CAP_SYS_NICE` (the operating system's scheduling
permission), advertised queue support and Vulkan's strict-priority feature.
If support is missing, creation is refused, or a successful request cannot
be trusted, startup uses default priority and keeps playing. It does not
try HIGH after REALTIME fails: the fallback is always default.

One `event=gpu_priority` line on stderr names the request, grant, permission,
strict feature, whether an elevated creation was attempted, its Vulkan
result and the fallback reason. An opt-in run with `--timing-log` also writes
one startup JSON row with that result. `attempted=0` means the priority was
not advertised or another prerequisite failed; `vk_result` then records the
local refusal, rather than a failed driver call. Default runs add no log row.

Vulkan cannot read the effective priority back from an existing queue. The
implementation enables `globalPriorityQuery`, which makes acceptance strict.
It only reports an elevated grant when strict creation succeeds and the
process has `CAP_SYS_NICE`. A possibly lowered success is destroyed and
recreated with default priority.

## Offscreen checks

From `beamplay/`, after `. ./scripts/env.sh`:

```sh
go test ./internal/gpu -run '^TestPriority' -count=1 -v
BEAMPLAY_GOLDEN_GPU_PRIORITY=high go test ./internal/player -run '^TestGoldenRenders$' -count=1
BEAMPLAY_GOLDEN_FULL=1 BEAMPLAY_GOLDEN_GPU_PRIORITY=high go test ./internal/player -run '^TestGoldenRenders$' -count=1
```

Use `default`, `high` or `realtime` with the same checked-in golden tables.
`TestPriorityQueueFamilies` prints process-visible queue counts and permitted
priorities. The GPU-free negotiation checks inject both explicit rejection
and silent success, missing extensions/features, and strict permitted success.
The ordinary worker check remains `sh scripts/check.sh --cpu-only`.

For a permission test, build standalone test executables, then
copy them so capabilities are applied only to disposable copies:

```sh
# From beamplay/, with env.sh sourced:
go build -o /tmp/beamplay-priority ./cmd/beamplay
go test -c -o /tmp/beamplay-priority-gpu.test ./internal/gpu
go test -c -o /tmp/beamplay-priority-picture.test ./internal/player
mkdir -p $HOME/.local/share/beamplay/priority-test
cp /tmp/beamplay-priority $HOME/.local/share/beamplay/priority-test/beamplay
cp /tmp/beamplay-priority-gpu.test $HOME/.local/share/beamplay/priority-test/gpu.test
cp /tmp/beamplay-priority-picture.test $HOME/.local/share/beamplay/priority-test/picture.test
```

Run these with administrative permission;
they have not been run yet:

```sh
setcap cap_sys_nice=ep $HOME/.local/share/beamplay/priority-test/beamplay
setcap cap_sys_nice=ep $HOME/.local/share/beamplay/priority-test/gpu.test
setcap cap_sys_nice=ep $HOME/.local/share/beamplay/priority-test/picture.test
```

Then, from `beamplay/`, run the copies in their package directories (tests
use relative fixtures):

```sh
(cd internal/gpu && $HOME/.local/share/beamplay/priority-test/gpu.test -test.run '^TestPriority' -test.v)
(cd internal/player && BEAMPLAY_GOLDEN_GPU_PRIORITY=high $HOME/.local/share/beamplay/priority-test/picture.test -test.run '^TestGoldenRenders$')
```

Run the picture command once for each priority; add `BEAMPLAY_GOLDEN_FULL=1`
for the full table. The copied player can later be used for ordinary watching
with the chosen config and `--timing-log ./logs/priority-high.jsonl`. Compare normal-session misses per minute and
KWin's render times, retaining the startup priority row. Remove the copies
afterwards. No capability is needed for ordinary fallback.

## What this machine reports (2026-11-14)

RX 9060 XT / RADV GFX1200, Mesa 26.2.7-arch1.1, Linux 7.3.4-arch1-1:

| Family | Work | Queues | Advertised priorities without CAP_SYS_NICE |
|---|---|---:|---|
| 0 | graphics, compute, transfer, sparse binding | 1 | LOW, MEDIUM |
| 1 | compute, transfer, sparse binding | 4 | LOW, MEDIUM |
| 2 | video decode | 1 | LOW, MEDIUM |
| 3 | video encode | 1 | LOW, MEDIUM |
| 4 | sparse binding | 1 | LOW, MEDIUM |

Both global-priority extensions, EXT's query extension and the strict feature
are advertised. HIGH and REALTIME both fell back without trying an unsupported
priority; validation reported no errors. Their grant with permission is
unverified. Advertised support can depend on permission and does not describe
how many physical graphics paths exist.

The installed kernel header (`/usr/src/linux/include/uapi/drm/amdgpu_drm.h`)
says above-normal context priority requires `CAP_SYS_NICE` or DRM master.
`modinfo amdgpu` describes `async_gfx_ring` as graphics rings that can have
different **or equal** priorities; its loaded value is 1. A libdrm hardware-IP
query reports graphics 12.0 `available_rings=0x1` (one exported graphics ring),
compute `0xf` (four). Kernel implementation sources are not installed, and
GPU debugfs is not accessible without root. These observations do **not**
establish a separate high-priority graphics pipe on this GPU. That remains
unknown; enabling permission alone would not prove a performance benefit.

## Implementation

`internal/gpu/priority.c` uses libplacebo's public `get_proc_addr` hook to
supply `vkCreateDevice`. It copies the negotiated queue request and adds
KHR (preferred) or EXT priority structures. libplacebo still chooses features,
extensions, families and queue counts and owns cleanup; its existing native
submission hooks remain installed. The default path calls the original
`pl_vulkan_create` with the original parameter pointer before any probing.

The installed `pl_vulkan_params` has no direct queue-priority field, but its
resolver can pass the request. This avoids replacing device negotiation or
using `pl_vulkan_import` (whose caller must supply required features and own
the imported device's lifetime).
