# Getting frames to DP-1 without KWin compositing them

Research note, 2026-11-13. Sources: Wine master (fetched today; latest tag wine-11.21), KWin **v6.8.2** source (git tag, shallow clone), Mesa **26.2.6** `src/vulkan/wsi/wsi_common_wayland.c`, the Proton builds installed on this machine, and read-only checks on this machine (`wayland-info`, `kscreen-doctor -o`, `modetest -p`).
Tags: **[src]** = I read it in the source (file/function given). **[dev]** = a developer or tracker said it. **[local]** = I saw it on this machine. **[inf]** = my inference, not checked.

## In short

- Yes. In KWin 6.8.2 a normal Wayland window can skip compositing: KWin puts the client's own buffer on DP-1's main hardware plane ("direct scanout") **[src]**. Wine does nothing special for this. Games get it the same way any Wayland client does, mostly through Mesa's Vulkan code, which the player already uses.
- **On this machine it cannot happen right now.** DP-1 is set to *Color power preference: prefer accuracy* **[local]**. With HDR on, that forces KWin to draw into its own intermediate buffer every frame (a "shadow buffer"), and with a shadow buffer KWin never does direct scanout **[src]**.
- Even with *prefer efficiency*, KWin 6.8 has the per-plane colour hardware path switched off **[src, dev]**. In HDR mode the player's buffer is then likely scanned out only if it is tagged with **exactly** the image description KWin advertises for DP-1: BT.2020 primaries, gamma 2.2, 0–400 nits, 270 reference **[local+src; that it really works is inf]**. A plain PQ/HDR10 buffer will most likely still be composited **[inf from src]**.
- Direct scanout takes away KWin's own GPU drawing for DP-1. It does **not** fix the second-monitor effect: KWin prepares every output's frame one after another on a single main thread **[src]**.
- The only way to keep the desktop and fully own DP-1 is a DRM lease of that connector. KWin 6.8 only leases connectors the kernel marks "non-desktop", such as VR headsets **[src]**. So for a normal monitor that route is closed without patches.

## Options at a glance

| Technique | What it would give the player | What it needs from KWin / Mesa / kernel | Desktop and HDMI-A-1 stay alive? | Known to work on AMD with HDR today? | Source |
|---|---|---|---|---|---|
| Fullscreen direct scanout (primary plane) | KWin does no GPU drawing for DP-1. Its per-frame work shrinks to checking the plane setup and committing it. The 1.3 ms composite and the ~5 ms DP-1 composite spikes go away, if they were GPU drawing. | Output must not need a shadow buffer (DP-1 is *prefer accuracy* now → it does). Buffer must be dmabuf, opaque, covering the output, with nothing on top except the cursor. Its colour description must match DP-1's blending space, because plane colour pipelines are off in 6.8. | Yes | SDR: yes in general. HDR PQ buffer on AMD: reported working in 6.5 (bug 513895, the fix landed in 6.6). In 6.8.2 the source suggests no unless the buffer uses the gamma-2.2 preferred description **[inf]** | `src/compositor.cpp` `prepareDirectScanout`, `src/scene/workspacescene.cpp` `isCandidate`/`findOverlayCandidates`, `src/backends/drm/drm_egl_layer.cpp` `earlyScanoutChecks`, `drm_output.cpp` `tryKmsColorOffloading` |
| Same, with the plane colour pipeline (`KWIN_DRM_USE_COLOR_PIPELINE=1`) | A PQ/BT.2020 buffer could be scanned out, with the hardware decoding it | KWin env var (needs a KWin restart). Kernel `DRM_CLIENT_CAP_PLANE_COLOR_PIPELINE`. KWin turned it off for 6.8 over "visible color problems" | Yes | Off by default; colour bugs acknowledged | commit 01222b41 "disable color pipelines for 6.8" (2026-10-12), `drm_gpu.cpp:207` |
| Overlay / underlay planes (player on its own plane while other things are visible) | Direct scanout even with a popup or OSD on top | `KWIN_USE_OVERLAYS=1` on amdgpu. Release builds enable overlays only on Intel. amdgpu has format and slow-atomic-test caveats | Yes | Not by default on AMD. Flicker bugs reported (bug 514855) | `drm_output.cpp` `recommendsOverlayUse`, kernel MPO doc |
| Tearing (async flip) | Not useful for a CRT beam that must hit every refresh | wp_tearing_control + KWin "allow tearing" | Yes | n/a | `compositor.cpp` composite() |
| Wine/Proton Wayland driver | Nothing beyond the above. Wine hands presentation to the host Vulkan WSI, and copies of its approach (set colour yourself, `PASS_THROUGH` swapchain) are reusable | — | Yes | Upstream Proton does not ship it | `dlls/winewayland.drv/*`, `dlls/win32u/vulkan.c` |
| DRM lease of DP-1 (like "direct mode" but leased) | The player owns DP-1's CRTC with no compositor, as in direct mode | KWin leases only kernel "non-desktop" connectors. A normal monitor would need a KWin patch or a faked EDID | Yes (HDMI-A-1 stays as the desktop) | No (not offered for DP-1) | `src/wayland/drmlease_v1.cpp:89` |
| Existing direct mode (VT, no compositor) | Already works | — | No (desktop suspended) | Yes (your measurement) | — |

## 1. What winewayland.drv and Proton actually do

**Protocols Wine binds** **[src]** (the protocol XML files in `dlls/winewayland.drv/`, Wine master today): xdg-shell, viewporter, fractional-scale-v1, color-management-v1 (its copy is `wp_color_manager_v1` **version 3**), alpha-modifier, cursor-shape, pointer-constraints, relative-pointer, pointer-warp, text-input-v3, xdg-output, xdg-toplevel-icon, wlr-data-control.
**Not used by Wine itself:** presentation-time, tearing-control, fifo, commit-timing, content-type, linux-dmabuf feedback, linux-drm-syncobj. Wine never touches those; Mesa's WSI does (below).

**Fullscreen** **[src]** `window.c`:
- Wine decides "fullscreen" from the Win32 window's position and style (`data->is_fullscreen`, set from `WINE_SWP_FULLSCREEN`).
- It then calls `xdg_toplevel_set_fullscreen(surface->xdg_toplevel, NULL)` and lets the compositor pick the output (`window.c` ~line 280).
- Exclusive fullscreen and borderless fullscreen end up as the same Wayland request; Wayland has no "exclusive" state.
- `wayland_surface_config_is_compatible()` accepts any size in the fullscreen state. If the game window is bigger than what the compositor configured, `wayland_surface_reconfigure_geometry()` uses `xdg_surface_set_window_geometry` to expose only the visible part.

**Where the game's pixels go** **[src]** `wayland_surface.c`:
- The GL/Vulkan content lives on a separate `wl_surface`: a **desynchronised subsurface** (`wl_subsurface_set_desync`) placed above the toplevel. It has its own `wp_viewport` whose destination is the window's client rectangle (`wayland_surface_reconfigure_client`).
- So a 1920×1080 swapchain in a 4K fullscreen window is scaled by the compositor through viewporter.
- **Mode changes:** win32u emulates them **[src]**. With `EmulateModeset` set, or when the driver reports one host mode, `add_modes()`/`get_virtual_modes()` in `dlls/win32u/sysparams.c` invent a list of virtual modes. Nothing is mode-set on the real display; the scaling happens through the viewport.

**Vulkan** **[src]**:
- `winewayland.drv/vulkan.c` `wayland_vulkan_surface_create` calls the host `vkCreateWaylandSurfaceKHR` on that client `wl_surface`.
- `win32u/vulkan.c` `win32u_vkCreateSwapchainKHR` passes the game's swapchain to the host (Mesa) driver, with two changes:
  - **HDR:** if the game asks for `VK_COLOR_SPACE_HDR10_ST2084_EXT` or `EXTENDED_SRGB_LINEAR`, Wine sets the colour itself. It attaches a `wp_color_management_surface_v1` with KWin's `create_windows_bt2100` / `create_windows_scrgb` description (`wayland_client_surface_set_color_space`). It then creates the **host** swapchain with `VK_COLOR_SPACE_PASS_THROUGH_EXT`, so Mesa does not also tag the surface.
  - **Scaling:** it adds `VkSwapchainPresentScalingCreateInfoEXT` (stretch) when the image size differs from the window and the host supports it. Mesa's Wayland WSI reports **no** present-scaling support **[src, Mesa `wsi_common_wayland.c` ~line 2024]**, so on Mesa this path is not taken; scaling is the viewport's job.
- **Frame pacing, tearing, dmabuf format choice and explicit sync** are therefore all Mesa's WSI, the same code the player already runs through SDL3/libplacebo.

**Mesa 26.2.6 Wayland WSI** **[src]**:
- Uses `wp_fifo_v1` for FIFO (`set_barrier` + `wait_barrier`), and commit-timing if the compositor offers it. KWin 6.8.2 does not offer it by default, so it is unused here.
- Uses `wp_tearing_control_v1` (ASYNC hint for IMMEDIATE), `wp_presentation`, `linux-drm-syncobj` explicit sync, and per-surface dmabuf feedback.
- In `surface_dmabuf_feedback_done`, if the compositor's preferred modifiers for the chosen format change, Mesa marks the swapchain `suboptimal`. The app sees `VK_SUBOPTIMAL_KHR` and should recreate it. That is how a client gets moved onto a scanout-capable modifier.
- `PASS_THROUGH` is always listed as a supported colour space.

**Proton today**:
- **[local]** The installed "Proton - Experimental" (`experimental-11.0-20261001`) and "Proton Hotfix" (`hotfix-20260828`) ship only `winex11.so` in `files/lib/wine/x86_64-unix/`, with no `winewayland`. Their `proton` scripts have no Wayland or HDR switches. So upstream Valve Proton runs games through **XWayland**.
- **[dev/community]** Forks expose the Wayland driver: GE-Proton10-1 and later (`PROTON_ENABLE_WAYLAND=1`, plus `PROTON_ENABLE_HDR=1`, which also sets `DXVK_HDR=1`), Proton-EM and proton-cachyos. Steam overlay and Steam Input are reported not to work with it. Source: GE-Proton changelog and release notes (links at the end); not checked further.

**Why "most of their Wayland work is what we need" is only partly true** **[inf]**:
- The useful part of Wine is small: fullscreen through xdg_toplevel, scaling through viewport, and setting the colour description yourself while the swapchain runs `PASS_THROUGH`. The last one is the bit that matters for HDR scanout (section 5).
- Borderless games do not avoid an "extra compositor frame" through anything in Wine. They avoid it because KWin direct-scans their buffer, under the conditions in section 2.

## 2. When KWin 6.8.2 stops compositing and scans the buffer out

The call chain **[src]**:
- `Compositor::composite()` (`src/compositor.cpp`)
- → `WorkspaceScene::layerCandidates()` (`src/scene/workspacescene.cpp`)
- → `assignLayers` / `setupLayers`
- → `prepareDirectScanout()`
- → `EglGbmLayer::earlyScanoutChecks()` and `importScanoutBuffer()` (`src/backends/drm/drm_egl_layer.cpp`)
- → an atomic test commit. If the test fails, KWin falls back to compositing.

Conditions, all **[src]** unless marked:

1. **No effect blocks it.** `effects->blocksDirectScanout()`: for example Show FPS and Show Compositing block it (`showcompositing.cpp` `blocksDirectScanout`). An item with an effect on it (blur, an animation) also forces compositing (`item->hasEffects()`).
2. **The surface uses a dmabuf** (not shm). Its opacity is 1.0, and nothing visible is above it except the cursor, which goes on the cursor plane.
   - Other windows, popups, OSDs and notifications on DP-1 force compositing. The exception is overlay planes, which are off on AMD.
   - The surface must be **opaque**: either the buffer format has no alpha channel (KWin treats it as fully opaque, `wayland/surface.cpp` ~line 678) or the client set an opaque region covering it.
   - Fullscreen state is not checked as such, but in practice you need it: it hides panels and decorations.
3. **"Updates quickly"** (frame time under 50 ms, i.e. more than 20 fps). Such an item is a candidate in any format. A slow-updating item qualifies only if it is opaque, ≤32 bits per pixel and covers the whole output (`isCandidate`).
4. **Subsurfaces are allowed** (the search recurses), but only one surface can be the primary-plane buffer. If an opaque subsurface covers the screen, what is under it is ignored. A 1×1 black single-pixel-buffer background behind a smaller video also counts as "nothing" (`checkForBlackBackground`).
5. **Same GPU.** The buffer's `dmabufAttributes()->device` must be DP-1's GPU, or its compatible render device.
6. **Hardware limits.**
   - The source rect must be whole pixels (`sourceRect() != sourceRect().toRect()` rejects fractional crops).
   - No rotation on amdgpu without modifier support (`KWIN_ENABLE_HW_ROTATION`).
   - No pending modeset.
   - The (format, modifier) pair must be in the plane's `IN_FORMATS`.
   - If any of that fails, KWin sends the client a **scanout tranche** in dmabuf feedback (`SurfaceItemWayland::setScanoutHint`), so Mesa can reallocate.
7. **No shadow buffer** (`earlyScanoutChecks` → `drmOutput()->needsShadowBuffer()`). This is the one that bites here. In `DrmOutput::tryKmsColorOffloading()`:
   - KWin blends in **gamma 2.2**.
   - In HDR mode the panel wants PQ, so the gamma-2.2 → PQ conversion must be done by the CRTC's colour hardware, or KWin needs a shadow buffer pass.
   - With **`ColorPowerTradeoff::PreferAccuracy`** KWin does not even try the hardware path. It sets `m_needsShadowBuffer = usesICC || TF != gamma22 || …`, which is true for an HDR (PQ) output.
   - **[local]** `kscreen-doctor -o` shows DP-1: HDR enabled, *Color power preference: prefer accuracy*. The default, per `outputconfigurationstore.cpp:760`, is PreferEfficiency.
   - **So direct scanout is impossible on DP-1 in the current configuration, whatever the player does [inf from src, high confidence].**
   - `earlyScanoutChecks` also rejects any non-identity layer colour pipeline when PreferAccuracy is set.
8. **Colour match.** KWin builds a pipeline from the client's image description to the output's *layer blending colour* (`ColorPipeline::create(candidate->colorDescription(), backendOutput->layerBlendingColor(), …)`).
   - If that is not the identity, a plane colour pipeline must implement it.
   - In 6.8.2, plane colour pipelines are **off unless `KWIN_DRM_USE_COLOR_PIPELINE=1`** (`drm_gpu.cpp:207`; commit 01222b41, 2026-10-12: "Until they're figured out, efficiency is less important than visible color problems in games and videos").
   - The "single fullscreen layer post-blend offload" (commit 9ca199df, 2026-08-28) is also disabled without colour pipelines (commit 8c5bd6e6, 2026-10-23).
   - **Consequence [inf]:** in HDR with stock 6.8.2 settings, a PQ/BT.2020 (HDR10) buffer is not the identity of the gamma-2.2 blend space, so it will be composited. A buffer tagged with the output's own blending description could be the identity.
   - KWin hands exactly that description to clients as the "preferred" one: `Window::updatePreferredColorDescription()` → `m_moveResizeOutput->blendingColor()` (`src/window.cpp`).
   - **[local]** `wayland-info` shows DP-1's description: primaries BT.2020, `tf_named: gamma22`, luminances min 0 / max 400 / reference 270; target (EDID) primaries R 0.6855,0.3047 G 0.25,0.7148 B 0.1475,0.0615; max_cll 400, max_fall 277.
9. **HDR history.** **[dev]** KDE bug 513895 (Plasma 6.5.4, RX 6900 XT, kernel 6.18): an HDR PQ mpv `dmabuf-wayland` video **was** direct-scanned on AMD. It looked too bright because luminance limiting was skipped. Fixed by commit ed12505a "core/colorpipeline: add a clamping operation" (2026-02-10, in 6.6). So PQ scanout on AMD worked at some point. I did not trace which later change moved blending to gamma 2.2. Treat item 8 as the 6.8.2 situation and verify by experiment.
10. **VRR / tearing.** Not relevant: DP-1 reports `Vrr: incapable` **[local]**. With tearing, only the primary plane may change and other planes are disabled (`shouldDisableNonPrimaryPlanes`).
11. **Multiple outputs.** Each output is decided separately per frame. The second monitor does not disqualify DP-1.

**How to tell whether it is active:**
- **Best, [src]:** the `wp_presentation_feedback.presented` event's `flags` includes **`ZERO_COPY` (0x8)** only when the surface was directly scanned out (`surfaceitem_wayland.cpp:263` → `presentationIsZeroCopy` → `layer()->presentedDirectScanoutItem()`).
  - With `WAYLAND_DEBUG=client` on the player, look at `wp_presentation_feedback#N.presented(…, flags)`.
  - Flags 0x7 (vsync|hw_clock|hw_completion) means composited; 0xf means zero-copy.
  - **This needs someone to request presentation feedback on the player's surface.** Mesa does so when present-id/present-wait is used **[inf, not traced]**. If no feedback events appear, the player can request one feedback itself on SDL's `wl_surface`.
- **[src]** A **scanout tranche** (`tranche_flags(1)`) in per-surface dmabuf feedback means KWin *tried* and the format or modifier was wrong. If none appears, either it worked or it never got that far (shadow buffer, colour mismatch, something on top).
- **[src]** KWin's perf CSV (`KWIN_LOG_PERFORMANCE_DATA`) has no scanout column, and "render start/end" include CPU time even for scanout frames (`totalTimeQuery`). A drop in render duration toward ~0.1 ms is suggestive, not proof **[inf]**.
- **Root, read-only:** `sudo cat /sys/kernel/debug/dri/1/state` shows the primary plane's framebuffer size, format and modifier. If it matches the player's swapchain format and not KWin's, that is scanout **[inf]**.
- **[src]** `KWIN_DRM_NO_DIRECT_SCANOUT=1` disables it, which is useful for A/B.
- The "Show Compositing" effect cannot be used: it blocks scanout itself.

## 3. Does one output wait on the other?

- **[src]** Each output has its own `RenderLoop` and its own **`DrmCommitThread`**, one per `DrmPipeline`, created in `drm_pipeline.cpp:42`. Page-flip commits for DP-1 and HDMI-A-1 are submitted independently.
- **[src]** But `Compositor::composite(renderLoop)` runs on the **main thread** for every output (`handleFrameRequested` → `composite`; there are thread asserts in `drm_commit.cpp` / `drm_gpu.cpp`).
  - If HDMI-A-1's composite, an effect, a Wayland client storm or a slow atomic **test** commit occupies the main thread for 5 ms, DP-1's composite timer fires late.
  - DP-1 then misses its commit deadline (target flip − safety margin), whether or not DP-1 is scanned out.
  - This matches your second-monitor observation **[inf]**.
- **[src]** Direct scanout does shrink DP-1's per-frame cost: KWin does no drawing, and `renderJournal` falls so the timer can start later. It also removes KWin's DP-1 drawing from the GPU queue. KWin's HDMI drawing and the player's own rendering still share the GPU.
- **[src]** The commit thread also waits for the **client's** buffer to finish on the GPU (`DrmAtomicCommit::isReadyFor` → `areBuffersReadable()`). With scanout, the player's frame must be GPU-complete before the commit deadline. That is about vblank time + `KWIN_DRM_OVERRIDE_SAFETY_MARGIN` before the flip; that variable is set to 2000 µs in your `environment.d` **[local]**.
- I found **no** setting in 6.8.2 that gives one output priority or moves compositing off the main thread. KWin env vars in the drm backend include `KWIN_DRM_OVERRIDE_SAFETY_MARGIN`, `KWIN_DRM_NO_DIRECT_SCANOUT`, `KWIN_USE_OVERLAYS`, `KWIN_DRM_USE_COLOR_PIPELINE`, `KWIN_DRM_NO_AMS`, `KWIN_DRM_USE_MODIFIERS`, `KWIN_DRM_PREFER_COLOR_DEPTH`, `KWIN_DRM_FORCE_SCALING_MODE` and `KWIN_ENABLE_HW_ROTATION`; none is a per-output priority **[src, grep]**.
- **Kernel side [inf, not verified]:** amdgpu's atomic check can take global locks for bandwidth validation on "full updates", for example when a plane's format or modifier changes. Switching DP-1 between composited and scanned-out buffers could then briefly couple the two CRTCs. Unconfirmed.
- **Commit-timing:** **[src]** KWin 6.8.2 itself turned it off by default (commit c74b9d2a, 2026-10-25: "pretty much exclusively causing problems"). `wayland-info` here shows no `wp_commit_timing_manager_v1` **[local]**. That matches your earlier finding; leave it off.

## 4. Overlay and underlay planes

- **[src]** 6.8 can put surfaces on overlay planes *and* underlays: `findOverlayCandidates` pushes items into `overlays` or `underlays`.
- **[src]** `DrmOutput::recommendsOverlayUse()` enables generic overlay planes in release builds only on i915/xe. amdgpu is excluded ("really slow atomic tests when overlays are involved"). `KWIN_USE_OVERLAYS=1` overrides this.
- **[dev]** Bug 514855 reports MPO flicker on an AMD APU.
- **[dev]** The amdgpu kernel MPO doc lists format restrictions for overlay planes (ARGB8888/XRGB8888 at the time of that doc).
- **[local]** The GPU exposes 3 overlay-capable planes (`modetest -p`: planes 260/316/372, possible_crtcs 0xff).
- **Verdict:** possible, not default on AMD, and risky for a flicker-sensitive use. The full-screen primary-plane path is the one to aim for.

## 5. Checklist for the player's window

Each item: what to do, and how to check it without changing settings.

1. **System side first:** DP-1 *Color power preference* must be **prefer efficiency**, otherwise nothing below matters in HDR.
   - Check: `kscreen-doctor -o | grep -i "power preference"`.
   - Changing it is a settings change (System Settings → Display, or `kscreen-doctor output.DP-1.colorPowerTradeoff.preferEfficiency`, a value name found in the binary's strings). It is reversible, and it is your call.
2. **xdg_toplevel fullscreen on DP-1** (SDL fullscreen desktop mode is fine), with no other window, OSD or notification on DP-1, and the cursor hidden or on the cursor plane. Check: presentation feedback ZERO_COPY.
3. **dmabuf buffers** (any Vulkan WSI swapchain is). Same GPU (only one here).
4. **Opaque.** Use an opaque swapchain (`VK_COMPOSITE_ALPHA_OPAQUE_BIT_KHR`). Mesa then picks an X (no alpha) DRM format **[inf]**, or set `wl_surface.set_opaque_region` to the whole surface. Check: `WAYLAND_DEBUG=client 2>&1 | grep -E "set_opaque_region|zwp_linux_buffer_params_v1.*(add|create)"`, and look at the fourcc.
5. **Exactly 3840×2160 buffer, no fractional crop, no transform.**
   - DP-1 is at **scale 1.45** **[local]**, and 3840/1.45 is not a whole number.
   - The buffer should be native size: SDL high-pixel-density, with fractional-scale plus a viewport destination.
   - I could not confirm that KWin's rounding gives an exact full-screen target rect at 1.45 **[not known]**. Test it, and compare at scale 1.0 or 1.5 if it fails.
6. **No visible child surfaces** above the content (SDL's own subsurfaces, if any, must be hidden). One opaque full-screen content surface.
7. **Colour description equal to KWin's preferred one** (HDR mode, colour pipelines off):
   - Create the Vulkan swapchain with `VK_COLOR_SPACE_PASS_THROUGH_EXT`, so Mesa does not attach its own colour surface (`needs_color_surface` returns false for it **[src]**).
   - On SDL's `wl_surface`: `wp_color_manager_v1.get_surface_feedback` → `get_preferred` (or `get_preferred_parametric`), then `get_surface` → `set_image_description(<that description>, perceptual)`.
   - Render in that space: BT.2020 container, gamma 2.2 encoding where 1.0 = 400 nits, SDR white at 270 nits.
   - Re-render on `preferred_changed2` (for example when the SDR brightness slider moves).
   - This is the Wine pattern from section 1, with the preferred description instead of `windows_bt2100`.
   - Whether KWin's identity test then really passes is **[inf]**; experiment 3 checks it.
   - Caveat: a `wl_surface` may have only one `wp_color_management_surface_v1`. If SDL3 3.4.18 already creates one on its surface, that is a protocol error. I did not check SDL's code; check with `WAYLAND_DEBUG` for `wp_color_manager_v1.get_surface` **[not known]**.
8. **Present mode FIFO** (not IMMEDIATE, which requests tearing). Mesa uses `wp_fifo_v1` here.
9. **Handle `VK_SUBOPTIMAL_KHR` by recreating the swapchain.** That is how Mesa reacts to KWin's scanout tranche. Check that libplacebo does it in your path **[not verified]**.
10. **Content-type hint:** not needed for scanout. KWin only forwards it to the connector's content-type property for the active fullscreen window (`compositor.cpp:879`). That can change how the *monitor* processes the image, so leave it unset unless tested.
11. **Effects:** no Show FPS, zoom, Night Light or idle dimming active. Dimming and Night Light change the colour pipeline **[src]**; the bug reports say Night Light can stop scanout **[dev]**.

## Cheap experiments

1. **Is scanout possible at all on DP-1?** Read-only first: run the player windowed and fullscreen with `WAYLAND_DEBUG=client`, and grep `presented(`.
   - Expected now: flags never include 0x8, because of the shadow buffer. That confirms the baseline.
2. **Remove the shadow buffer** (your decision; settings change, reversible): switch DP-1 to prefer efficiency and repeat experiment 1 with:
   - (a) a plain SDR sRGB swapchain;
   - (b) HDR10 (`HDR10_ST2084`);
   - (c) `PASS_THROUGH` plus the preferred description.

   What the results mean:
   - 0x8 in (c) only → item 7 is the way.
   - 0x8 in (b) → PQ scanout works in 6.8.2 after all, and my item-8 inference is wrong.
   - No 0x8 anywhere → something else blocks it. Check for a scanout tranche (format) and the scale-1.45 rounding.
3. **Same as 2, plus KWin's perf CSV:** compare DP-1 render durations and miss counts with and without ZERO_COPY over your normal miss-watch period.
   - Misses gone → it was KWin GPU composite time.
   - Misses still correlated with HDMI-A-1 repaints → it is main-thread serialization (section 3), and scanout alone will not fix it.
4. **A/B without code:** with prefer efficiency on, set `KWIN_DRM_NO_DIRECT_SCANOUT=1` (needs a KWin restart). Same frames, with or without scanout.
5. **Scale check:** if (c) fails only at 1.45, try DP-1 at scale 1.5 for one run.

## Not known

- Whether a buffer tagged with KWin's preferred gamma-2.2 description really gives an identity pipeline and scanout in 6.8.2. This is inferred from source, not run.
- Which KWin change moved HDR blending to gamma 2.2 relative to bug 513895's 6.5 behaviour.
- Whether amdgpu (DCN4, RX 9060 XT) couples atomic commits on two CRTCs when DP-1 flips between composited and scanned-out buffers.
- Whether Mesa sends presentation feedback for libplacebo's presents (needed for the ZERO_COPY check without adding code).
- Whether SDL3 3.4.18 creates its own colour-management surface on Wayland.
- KWin rounding at fractional scale 1.45 for a full-screen target rect.
- Upstream Valve plans for the Wayland driver in Proton 11. I found none; only forks ship it.

## Sources

- Wine master, fetched 2026-11-13: `dlls/winewayland.drv/{wayland_surface.c, window.c, vulkan.c, display.c, color-management-v1.xml}`, `dlls/win32u/{vulkan.c, sysparams.c}` (https://gitlab.winehq.org/wine/wine).
- KWin v6.8.2: `src/compositor.cpp`, `src/scene/workspacescene.cpp`, `src/scene/scene.cpp`, `src/scene/surfaceitem_wayland.cpp`, `src/backends/drm/{drm_egl_layer.cpp, drm_output.cpp, drm_gpu.cpp, drm_commit_thread.cpp, drm_commit.cpp, drm_pipeline.cpp}`, `src/core/renderloop.cpp`, `src/wayland/{colormanagement_v1.cpp, drmlease_v1.cpp, presentationtime.cpp}`, `src/window.cpp`, `src/wayland_server.cpp`. Commits 01222b41, 9ca199df, 8c5bd6e6, c74b9d2a, 6783f961 (https://invent.kde.org/plasma/kwin).
- Mesa 26.2.6 `src/vulkan/wsi/wsi_common_wayland.c` (https://gitlab.freedesktop.org/mesa/mesa).
- KDE bugs 513895 (HDR direct scanout luminance), 514855 (AMD MPO flicker): https://bugs.kde.org/show_bug.cgi?id=513895, https://bugs.kde.org/show_bug.cgi?id=514855
- KWin MR 6202 (overlay planes for direct scanout): https://invent.kde.org/plasma/kwin/-/merge_requests/6202
- amdgpu MPO doc: https://docs.kernel.org/next/gpu/amdgpu/display/mpo-overview.html
- GE-Proton 10 changelog (PROTON_ENABLE_WAYLAND / PROTON_ENABLE_HDR): https://newreleases.io/project/github/GloriousEggroll/proton-ge-custom/release/GE-Proton10-1 ; Proton-EM notes: https://newreleases.io/project/github/Etaash-mathamsetty/Proton/release/EM-10.0-34
