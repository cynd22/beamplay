# Halation / glow in established CRT shaders: survey for beamplay (2026-11-08)

Scope: how upstream CRT shaders add halation and glow, their default amounts
and radii, and what that suggests for `beamplay/shaders/halo.glsl` (steady or
strobed, Gaussian or ring; currently testing halation 0.04, radius 2.5 % of
picture height, shape 0.2).

## Sources (pinned)

- libretro/slang-shaders at commit `2345ee91602a7404d3a1a6a5df6108d7305fdad4`
  (master on 2026-11-08). In the text below, "SS:" means
  `https://github.com/libretro/slang-shaders/blob/2345ee9/<path>`.
- kokoko3k/koko-aio-slang at `64f3d8338ccaf3bc4024ad01f0e6da4a10da418b` ("KK:").
- blurbusters/crt-beam-simulator at `734786a6c48f954af11cb390e38a9e06107ffdd9`.
  Its `crt-simulator.glsl` is byte-identical (after CRLF strip) to
  `beamplay/testdata/upstream/crt-simulator.reference.glsl`.
- mausimus/ShaderBeam at `5f9eef6ab59a5801b278856f5b47c83254153151`.
- Local: `beamplay/testdata/upstream/crt-guest-advanced-ntsc-anime.glsl`. This is
  an older guest NTSC (mpv port, "libretro slang-shaders @ 5b4c9b2", line 4)
  with anime-oriented tuning (halation 0.12, hmask1 0.5). Its halation formula
  differs from current upstream, so both are described.
- Physics: US4310784A (halo-suppressing faceplate),
  https://patents.google.com/patent/US4310784A/en ; US2517774A,
  https://patents.google.com/patent/US2517774 ; faceplate thickness from a 1975
  TV text, https://gammaelectronics.xyz/basic_tv_1975_10.html .

Unit conversion: "src px" means source pixels/lines. For a 240-line source,
1 src line = 0.42 % of picture height. For 480 lines it is 0.21 %. I give
σ (Gaussian sigma) as a % of picture height (PH), assuming 240p unless the
pass is at an absolute size.

---

## 1. crt-guest-advanced (upstream) and guest-advanced-ntsc (local)

Guest has two separate effects, "glow" and "bloom/halation".

**Where in the pipeline.** Both are in the last pass (deconvergence.slang),
after the mask is applied (`color = color*cmask;` at SS:crt/shaders/guest/advanced/deconvergence.slang:807).
They work in linear light, before `pow(color, 1/gamma_out)` (line 898).
- Halation (lines 842-848) is **added**:
  `color = pow(pow(color, mg/gi) + halation*pow(Bloom, mg/gi), gi/mg)`. That is
  an addition in "mask gamma" space, not plain linear.
- Glow (line 878) is **added**: `color += 0.5*Glow*glow`. Then `min(color,1)`.
- Halation is **partly masked**: `hcmask = mix(1, cmask1, hmask1)` (line 831),
  with hmask1 defaulting to **0.35** (line 129). The local anime file uses 0.5
  (local line 2059).

**Kernel.** Both are separable Gaussians, and the taps step in *source* pixels
(`params.OriginalSize`).
- Glow: radius 6, **σ = 1.2 src px** in both H and V
  (SS:…/gaussian_horizontal.slang:62,65), which is about 0.5 % PH at 240p.
- Bloom/halation: radius 3, **σ_H = 0.75, σ_V = 0.60 src px**
  (SS:…/bloom_horizontal.slang:40,43; bloom_vertical.slang:38,41), which is
  about 0.25-0.3 % PH at 240p.
- The blur buffers are 800×600 (SS:crt/crt-guest-advanced.slangp:51-81), but
  σ is in source pixels.
- So guest's "halation" is in fact a **tight near-field glow**, narrower than
  its glow. It is not a wide faceplate halo.

**Default strength.**
- Upstream: `halation` **0.0** (deconvergence.slang:123) and `glow` **0.08**
  (line 111).
- Local anime preset: halation 0.12 and glow 0.02 (local lines 1777-1781, 2053-2057).

**Brightness shaping.**
- The bloom pass carries max(rgb)³ in alpha (bloom_horizontal, local lines 1670-1683).
- Halation uses `Bloom = 0.5*(Bloom+Bloom²)` and mixes in local brightness `colmx`.
- `(3.0 - colmx - color)` (upstream line 847) makes halation **stronger where
  the pixel itself is dark**, so the glow sits around highlights more than on them.
- In the older local version, `- 0.5*max(Ref)` does the same job: it subtracts
  the pixel's own brightness (local line 2605).
- Glow is `mix(Glow, 0.25*color, colmx)` (line 863), so on bright pixels it is
  pulled toward a fraction of the pixel itself.

**Avoiding "pasted-on".** Guest uses three things: partial masking (hmask1),
weighting by the pixel's own darkness, and a final clamp. There are no
comments explaining the intent.

**Temporal.** Guest has an *afterglow* (phosphor persistence) pass,
AFTERGLOW_STRENGTH 0.2 (local line 154). It is not halation and is not tied to a beam.

## 2. crt-royale

**Where in the pipeline.**
- **Halation** (SS:crt/shaders/crt-royale/src/crt-royale-scanlines-horizontal-apply-mask.h:209-226)
  is applied **before the mask**, on the scanlined "electron" intensity, as an
  **energy-conserving mix**:
  `electron = lerp(scanline_color, dot(halation_color, 1/3)*auto_dim, halation_weight)`.
  The result is then multiplied by the mask. The comment reads: "electrons flying
  around under the glass and hitting the wrong phosphors (of any color). It
  desaturates, so average the halation electrons to a scalar. Reduce the local
  scanline intensity accordingly to conserve energy."
- **Diffusion** is a **mix after the mask/bloom**:
  `lerp(phosphor_bloom, diffusion_color, diffusion_weight)`
  (…-bloom-horizontal-reconstitute.slang:156-162, or apply-mask.h:304-306 in fake-bloom mode).
- Both work in linear light.

**Kernel.**
- The blur works on BLOOM_APPROX, an absolute **320×240** Gaussian resize
  (SS:crt/crt-royale.slangp:88-94).
- That is followed by blur9fast V and H, with **σ = 1.753 texels**
  (SS:include/blur-functions.h:185, the non-binomial default).
- The total σ is about 1.8/240, or **≈0.75 % PH**, independent of source
  resolution. The resize blur adds a little; I did not compute it exactly.
- The preset comment says 320×240 gives "a larger halation spread (which may be
  a good thing for people who like to crank it up)" (slangp:83-85).
- Royale uses this one blur for both halation and diffusion.

**Default strength.** `halation_weight` **0.0** and `diffusion_weight`
**0.075** (SS:crt/shaders/crt-royale/user-settings.h:141,144;
bind-shader-params.h:160-161).

**Brightness shaping.** None. It is a linear mix.

**Avoiding "pasted-on".** Royale **conserves energy** (the halo light is taken
out of the pixel), **desaturates** halation, and applies the mask *after*
halation, so halation light comes through the mask like normal phosphor light.
Diffusion is a separate, unmasked mix.

**Temporal.** None.

## 3. crt-geom (plain) and crt-geom-deluxe

- Plain `crt-geom.slang` has **no glow or halation** (grep: no matches).
- **geom-deluxe** has halation.
  - It is a **mix** (energy-conserving), done **before the mask**, in linear
    light (`CRTgamma` decode in the texblur, SS:crt/shaders/geom-deluxe/crt-geom-deluxe.slang:149).
  - `mul_res = mix(mul_res, blur, halation)` appears **twice**, at lines 332
    and 337, each time followed by corner and raster-bloom factors. So the
    effective weight is 1−(1−h)² ≈ 0.19 at h = 0.1. This looks like a leftover
    bug rather than intent.
  - Kernel: a 9-tap Gaussian, `exp(-n²/wid²)` with
    `wid = width·srcW/(320·aspect)` (gaussx.slang:17-18). That gives
    σ = wid/√2 ≈ 1.41 px on a 320-wide reference, or **≈0.6 % PH** for 4:3.
  - Defaults: `halation` **0.1** and `width` **2.0**
    (geom-deluxe-params.inc:50-51).
  - No brightness shaping. It also uses a mip-level-9 average for raster bloom.

## 4. crt-lottes (single pass) and crt-lottes-multipass-glow

**Where and how.** `outColor = Tri(pos); outColor += Bloom(pos)*bloomAmount;`
and only then `outColor *= Mask(...)` (SS:crt/shaders/crt-lottes.slang:340-346).
So the bloom is **added before the mask and gets masked**. It works in linear
light (`scaleInLinearGamma` 1).

**Kernel.**
- The weights are `exp2(scale·|d|^shape)` with shape 2 (line 151-153), so σ² = 1/(2·|scale|·ln2).
- hardBloomScan −2.0 gives **σ_y ≈ 0.60 lines**. hardBloomPix −1.5 gives **σ_x ≈ 0.69 px**.
- That is about 0.25 % PH at 240p: a "small bloom" (comment at line 251).
- The vertical weights are **not normalised**. For flat white the bloom sum is
  about 1.5, so 0.15 × 1.5 ≈ +0.23.

**Default.** bloomAmount **0.15** (line 31). The multipass-glow variant uses
**0.40** plus an easymode-style threshold GlowPass, with DIFFUSION 0.0
(scanpass-glow.slang:45-47).

**Shaping.** None beyond the linear-light addition.

## 5. crt-easymode-halation

**Where and how** (SS:crt/shaders/crt-easymode-halation/crt-easymode-halation.slang:256-259):
`col += diff * mask_weight * HALATION; col += diff * DIFFUSION;`. This runs
after the mask and scanlines, in linear light, and is **added**. Halation is
**multiplied by the mask**. Diffusion is the unmasked counterpart.

**Kernel.**
- `exp(-0.35·x²)` with 4 taps per side (blur_params.inc:3-4) gives
  **σ ≈ 1.2 src px**, about 0.5 % PH at 240p. The passes run at source scale.

**The key trick: threshold.slang:35.**
`diff = clamp(blur − original, 0, 1)`. The halo is only the light that
*spills* outside its source. It is zero on a flat field and zero on the
highlight itself.

**Defaults.** HALATION **0.03** and DIFFUSION **0.0** (lines 44-45).

## 6. crt-consumer

- glow0 (SS:crt/shaders/crt-consumer.slang:368-395) is a uniform **7×7 box**
  (±3 src px, `glow` = 3 at line 55) of **squared** gamma-encoded samples,
  scaled by `glow_str` **0.3** (line 57).
- It is **added after the mask and after `pow(1/GAMMA_OUT)`**, so it is
  added in *gamma* space (lines 527-530).
- Box half-width is 3 src px (1.25 % PH at 240p), with σ ≈ 2 px (≈0.8 % PH).
- Squaring the input is the only highlight shaping.
- This is the least physical of the set. It is a look-tuned glow.

## 7. crt-yah (bonus: the most explicit anti-veil logic)

`adjust_halation` (SS:crt/shaders/crt-yah/crt-yah.stage-f.core.h:479-503)
splits halation into two parts:
- `halation − color` clamped ≥ 0: halation "between scanlines", which is spill only.
- `halation × scanline_factor × mask_factor`: halation "above mask".

`HALATION_INFLUENCE` (default **0.5**) blends them. The result is
**luma-weighted** (`HALATION_WEIGHT` 0.75 runs from none up to luma²) and
**added** (lines 520-533).

Defaults: intensity **0.25** and diffusion (radius) 0.5
(SS:crt/shaders/crt-yah/parameters.h:58-61). The radius depends on the integer
screen multiple (blur.stage-v.h). I did not convert it to % PH.

## 8. koko-aio

Koko has two effects.
- **Halo** ("a sort of tight bloom", KK:docs-ng.md:505-535) is off by default
  (DO_HALO 0). Its defaults are power 0.9, sharpness 3, and gamma-in 2 as a
  soft threshold (KK:shaders-ng/config.inc:529-535). It is added **before the
  output gamma** and **multiplied by the mask/grid** unless `HALO_VS_SCAN`
  (default 0) (KK:shaders-ng/final_pass.slang:1107-1111). The docs say that
  "theoretically Halo has to be applied over everything", and that masking it
  is a deliberate cheat to keep scanline gaps visible.
- **Bloom/Halation** is off by default (DO_BLOOM 0).
  - Bloom mix 0.45, radius 4, gamma-in 8 (a strong threshold).
  - Halation mix **0.3** (config.inc:541-552).
  - The halation kernel is **mip level 6** of the source-resolution colour pass
    (1 texel = 64 src px, about 27 % PH at 240p), sampled as a 4-tap cross,
    then **pow 4** (highlights only)
    (KK:shaders-ng/bloom_pass_4.slang:55-83).
  - It is **scaled down where the surrounding area is bright**:
    `BLOOM_HALATION_MIX * mix(1.0, 0.125, sqrt(max-rgb of mip 7))` (line 82).
    Bloom also has "eye adaptation" (`BLOOM_EYE_ADPT_SRT` 0.45, "Reduce bloom
    strength on wide bright areas").
  - The two are combined as `max(bloom, halation)`, then **added after output
    gamma** with `mix(bloom·(1−pixel), bloom, BLOOM_OVER_WHITE=0.5)`
    (final_pass.slang:1116-1121), a half "screen" blend to avoid clipping on
    already-bright areas.
- The docs say halation is "heavily tweaked and so not accurate" (docs-ng.md:566-568).

## 9. Sony Megatron (HDR)

There is effectively **no glow**.
- `hcrt_bloom_strength` is declared with default **0.0**
  (SS:hdr/shaders/include/parameters_v2.h:67) and defined in
  crt-sony-megatron-v2.slang:85.
- No code under `hdr/` reads `HCRT_BLOOM_STRENGTH` (grep across the fetched
  hdr sources).
- The design relies on HDR peak brightness and the real mask instead of glow.

## 10. Blur Busters CRT beam simulator, and ShaderBeam

- **No glow, halation or bloom at all**: zero matches for
  glow/halat/bloom in `crt-simulator.glsl` and in ShaderBeam's
  `CRTBeamSimulator.hlsl`.
- They only simulate the temporal rolling scan and phosphor fade.
- So **no surveyed shader modulates glow with a simulated beam or strobe.**
  - The nearest things are koko's *temporally smoothed* average luminance for
    bloom exposure ("Modulate exposure over time too", bloom_pass_4.slang) and
    guest's afterglow. Neither is a beam-locked strobe.
  - Beamplay's `halation_strobe` has no upstream precedent to compare against.

## 11. Physics of faceplate halation

- **Mechanism.** Phosphor light that hits the outer glass surface beyond the
  critical angle (≈41° for n ≈ 1.52) is totally internally reflected back onto
  the phosphor and rescattered (US2517774; US4310784).
- **Size.** "The 41° limit defines the outside diameter of the halo to be 3.5
  times the thickness of the glass face plate" (US4310784). So the halo radius
  is ≈ 1.75 × glass thickness t, which matches 2·t·tan 41°.
- **Shape.** On plain glass, "the halo is a nearly uniformly illuminated area
  with a clearly defined outer edge". With an anti-reflection coating it changes
  "from a nearly uniformly illuminated disc to a sharply defined ring"
  (US4310784). So **a disc with a sharp edge, or a ring on AR-coated tubes.
  Neither is a Gaussian blob.**
- **Filters.** US4310784 says front contrast filters do not reduce the halo,
  and that "the visibility of the halo is actually enhanced by such filters".
  A tinted faceplate is a different matter. The halo light crosses the glass
  about 3 times (US4310784 discussion; EP0266154 cites ≥3.67·t path), against
  1 time for direct light. So body-tinted glass should weaken it relatively.
  This is **my inference; I found no measured ratio.**
- **Radius estimate (rough).**
  - Faceplate ≈ ½ inch (12.7 mm) on a large TV (1975 text).
  - A 25" 4:3 tube has a picture height of about 380 mm.
  - So the halo radius ≈ 22 mm ≈ **6 % PH**.
  - A smaller set with similar glass would give a larger fraction, plausibly
    7-9 %. That is a guess: I found no thickness datasheet.
- **Brightness.** I found **no** source giving halo brightness relative to the
  spot. US4310784 only plots it against diameter (its FIG. 3). I am not quoting
  a number.

---

## Summary table

| Shader | Where | Combine | Kernel σ (≈ % PH @240p) | Default | Shaping / anti-veil |
|---|---|---|---|---|---|
| guest adv. halation | after mask, linear-ish | add, 35 % masked | 0.6-0.75 src px (≈0.3 %) | **0.0** | Bloom², stronger where pixel dark |
| guest adv. glow | after mask, linear | add | 1.2 src px (≈0.5 %) | 0.08 | mix toward 0.25·color on brights |
| royale halation | **before mask** | **mix (energy-cons.)**, desaturated | ≈1.8/240 (≈0.75 %) | **0.0** | masked by construction |
| royale diffusion | after mask | mix | same blur | 0.075 | — |
| geom-deluxe | before mask, linear | mix (applied twice) | ≈0.6 % | 0.1 (≈0.19 eff.) | none |
| lottes | before mask | add | 0.6 × 0.69 src px (≈0.25 %) | 0.15 (0.40 multipass) | none |
| easymode-halation | after mask, linear | add, **fully masked** | 1.2 src px (≈0.5 %) | 0.03 | **spill only: max(blur−orig,0)** |
| crt-consumer | after mask, **gamma space** | add | 7×7 box (≈0.8 %) | 0.3 | squared input |
| crt-yah | after mask | add | screen-multiple dependent | 0.25 | spill-only + mask-weighted, luma² |
| koko halation | after gamma | max with bloom, half-screen add | mip 6 (very wide, ~25 % PH) | off (0.3) | pow 4; ×0.125-1 by local area brightness |
| Megatron | — | — | — | none | — |
| Blur Busters / ShaderBeam | — | — | — | none | — |

---

## What this suggests for beamplay

Current state, for reference:
- `halo.glsl` adds `R × halo_level(h)` steady, **unmasked**, after the mask.
- `h` is normalised so **flat white = 1**, which means a full-white field gets
  the whole reserve R as a uniform veil.
- The kernel is a Gaussian (σ = halation_radius × PH) or a DoG ring
  (`internal/look/look.go:320-354`).
- Config default radius is 0.06 (`internal/config/config.go:149`).

1. **Make halation spill-only, so it vanishes on the highlight and on flat fields.**
   - Use `h_eff = max(blur(field) − field_lowres, 0)` (easymode threshold.slang:35;
     crt-yah `halation − color`). Guest's `(3 − colmx − color)` weighting is a
     softer version.
   - This is the clearest evidence-backed fix for "pasted-on". With today's
     normalisation, white text on grey or a bright sky gets a uniform lift
     that reads as a veil, not glow.
   - The budget reserve stays a valid upper bound, since spill ≤ blur.
   - Default to try: keep 0.04 at first. Spill-only alone lowers the visible
     amount on big bright areas.

2. **Lower the default strength. Most mature shaders ship halation off or tiny.**
   - Guest 0.0, royale 0.0, koko off, Megatron none.
   - Where it is on: easymode **0.03** (spill-only, masked), geom-deluxe 0.1
     mix, crt-yah 0.25 luma-weighted.
   - The mpv comparison value of 0.12 was guest's halation, which is a 0.3 %-PH near glow.
     It is not comparable to a 2.5-6 % PH halo at the same number.
   - Try **0.02-0.03** with spill-only. Treat 0.04 as the top of the range,
     not the middle.

3. **Mask part of the halo, or take it from mask-dimmed light.**
   - Every upstream shader with a visible glow masks it at least partly: guest
     hmask1 0.35, easymode and Lottes fully, royale fully via
     halation-before-mask, koko halo by default.
   - Ours is fully unmasked, which may be part of why it floats above the
     grille like an overlay.
   - Try a `halo_mask` mix of **0.35-0.5** (guest's 0.35 upstream, 0.5 in
     the comparison anime preset).
   - Caveat, and the sources disagree here: physically, TIR light is
     rescattered by the phosphor and black-matrix layer, so it is partly but
     not fully mask-structured. Royale's choice to desaturate halation models
     electrons, not light. For optical halation, keep its colour.

4. **For the Gaussian-vs-ring test, physics says disc or ring, at a larger radius, and dimmer.**
   - US4310784: a uniform disc with a sharp edge at diameter ≈ 3.5 × glass
     thickness (plain glass), or a sharp ring (AR-coated).
   - That puts the radius at roughly **6 % PH** for a 25" set with ½" glass (my estimate).
   - At **2.5 % PH**, a Gaussian sits between the shaders' near glows (0.25-0.8 %)
     and the physical halo. It may be the worst of both: wide enough to read as
     a blob, too narrow to read as glass.
   - Try a **ring or disc at 5-6 % PH at ~half today's amplitude**, plus the
     existing diffusion (0.8 % PH) for the near glow.
   - This radius is my inference from patents, not something any shader does.
     Koko (very wide) and royale (0.75 %) are the only shaders near either end.

5. **Highlight shaping.** Shape 0.2 (nearly quadratic) matches guest's `Bloom²`
   and crt-consumer's squaring, so keep it. Koko goes much harder (pow 4).
   - If spill-only still glows on large bright areas, koko's area adaptation is
     the evidence-backed hack: scale by `mix(1, 0.125, sqrt(local area max))`
     (bloom_pass_4.slang:82).
   - It is explicitly not physical (koko docs: "heavily tweaked and so not accurate").

6. **Steady vs strobed has no precedent either way.**
   - No surveyed shader modulates glow with the beam. Blur Busters and
     ShaderBeam have no glow at all.
   - Physically, the halo light is phosphor light, so a strobed halo is the
     more faithful option.
   - Steady is a budget and comfort choice. Judge visible flicker and comfort in a brief viewing check.
   - This survey cannot settle it.
