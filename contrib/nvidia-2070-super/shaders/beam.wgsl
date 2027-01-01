// CRT Electron Beam Simulator — WGSL port of Blur Busters' crt-simulator.glsl.
//
// CREDIT: Mark Rejhon (@BlurBusters) & Timothy Lottes. Algorithm MIT-licensed
// (github.com/blurbusters/crt-beam-simulator). The reference GLSL is kept in
// beamplay/testdata/upstream/crt-simulator.reference.glsl.
//
// Adaptation for video-in (the "PRODUCTION version" seam the author documents):
//   * The demo's synthetic frame history (a horizontally-shifted texture read)
//     is replaced by a REAL 3-frame ring — curr / prev1 / prev2 — fed from the
//     ffmpeg decode path, one texture per simulated-CRT-Hz cycle.
//   * The host counts FIFO acquisitions and estimates whole missed refreshes.
//     A sweep always has the same length while the beam is on.
//   * Output mode is selectable: linear scRGB for an fp16 HDR surface (the whole
//     point — the beam's bright rolling band blooms into HDR headroom instead of
//     clipping to SDR white), manual sRGB, or clamped-linear for an sRGB surface.

struct U {
    resolution    : vec2<f32>,
    frames_per_hz : f32,  // native refreshes per simulated CRT Hz (>= 2)
    raster_pos    : f32,  // [0,1) beam position within the current CRT Hz
    gamma         : f32,  // 2.4
    gain          : f32,  // GAIN_VS_BLUR (0.7)
    scan_dir      : f32,  // 1 = top->bottom
    out_mode      : f32,  // 0 = manual sRGB, 1 = scRGB HDR (linear*scale), 2 = clamped linear
    hdr_scale     : f32,  // linear multiplier for HDR out (paper_white / 80)
    // --- spatial CRT stage (applied AFTER the beam, per Blur Busters guidance) ---
    spatial_mode      : f32,  // 0 off, 1 aperture-grille (mine), 2 megatron-ish HDR, 3 shadow-mask
    scanline_strength : f32,  // 0..1 vertical scanline depth
    mask_strength     : f32,  // 0..1 mask depth
    scanlines         : f32,  // scanline count (≈ source line height)
    beam_on           : f32,
    _pad0 : f32, _pad1 : f32,
};

const PI : f32 = 3.14159265;

@group(0) @binding(0) var<uniform> u : U;
@group(0) @binding(1) var samp      : sampler;
@group(0) @binding(2) var tex_curr  : texture_2d<f32>;
@group(0) @binding(3) var tex_prev1 : texture_2d<f32>;
@group(0) @binding(4) var tex_prev2 : texture_2d<f32>;

struct VO { @builtin(position) clip : vec4<f32>, @location(0) uv : vec2<f32> };

@vertex
fn vs_main(@builtin(vertex_index) vi : u32) -> VO {
    var p = array<vec2<f32>, 3>(vec2(-1.0, -1.0), vec2(3.0, -1.0), vec2(-1.0, 3.0));
    let c = p[vi];
    var o : VO;
    o.clip = vec4(c, 0.0, 1.0);
    o.uv = vec2(c.x * 0.5 + 0.5, 0.5 - c.y * 0.5);
    return o;
}

fn srgb2linear(c : vec3<f32>) -> vec3<f32> {
    let lo = c / 12.92;
    let hi = pow((c + vec3(0.055)) / 1.055, vec3(u.gamma));
    return select(lo, hi, c > vec3(0.04045));
}
fn linear2srgb(c : vec3<f32>) -> vec3<f32> {
    let cc = clamp(c, vec3(0.0), vec3(1.0));
    let lo = cc * 12.92;
    let hi = pow(cc, vec3(1.0 / u.gamma)) * 1.055 - vec3(0.055);
    return select(lo, hi, cc > vec3(0.0031308));
}

// hz offset back from the current cycle: 0 = curr, 1 = prev1, 2 = prev2.
// Frames older than 2 (or "not yet rendered") contribute nothing — mirrors the
// reference's 3-deep trailing buffer.
fn orig_frame(uv : vec2<f32>, back : i32) -> vec3<f32> {
    if (back == 0) { return textureSampleLevel(tex_curr,  samp, uv, 0.0).rgb; }
    if (back == 1) { return textureSampleLevel(tex_prev1, samp, uv, 0.0).rgb; }
    if (back == 2) { return textureSampleLevel(tex_prev2, samp, uv, 0.0).rgb; }
    return vec3(0.0);
}

// CRT rolling-scan with per-pixel variable-MPRT phosphor redistribution.
// Photon budget per channel = brightness * frames_per_hz * gain, emitted as
// early as possible and spilling into later refreshes when it can't fit — the
// interval-overlap of each cycle's emission window against this refresh's slot.
fn simulated_crt(uv : vec2<f32>) -> vec3<f32> {
    let fph = u.frames_per_hz;

    let curr  = srgb2linear(orig_frame(uv, 0));
    let prev1 = srgb2linear(orig_frame(uv, 1));
    let prev2 = srgb2linear(orig_frame(uv, 2));

    let scale = fph * u.gain;
    let lCurr  = curr  * scale;
    let lPrev1 = prev1 * scale;
    let lPrev2 = prev2 * scale;

    var tubePos = 1.0 - uv.y;                 // scan_dir 1: top -> bottom
    if      (u.scan_dir == 0.0) { tubePos = 0.0; }        // global refresh
    else if (u.scan_dir == 2.0) { tubePos = uv.y; }       // bottom -> top
    else if (u.scan_dir == 3.0) { tubePos = uv.x; }       // left -> right
    else if (u.scan_dir == 4.0) { tubePos = 1.0 - uv.x; } // right -> left

    let tubeFrame = tubePos * fph;
    let fStart = u.raster_pos * fph;
    // Each counted refresh owns one slot, even after a missed refresh.
    let fEnd = fStart + 1.0;

    // Three trailing cycles' emission windows (start .. start + brightnessLen).
    let startPrev2 = tubeFrame - fph;
    let startPrev1 = tubeFrame;
    let startCurr  = tubeFrame + fph;         // fixes the top-edge seam

    let oPrev2 = max(vec3(0.0), min(startPrev2 + lPrev2, vec3(fEnd)) - vec3(max(startPrev2, fStart)));
    let oPrev1 = max(vec3(0.0), min(startPrev1 + lPrev1, vec3(fEnd)) - vec3(max(startPrev1, fStart)));
    let oCurr  = max(vec3(0.0), min(startCurr  + lCurr,  vec3(fEnd)) - vec3(max(startCurr,  fStart)));

    return oPrev2 + oPrev1 + oCurr;           // linear-light emission this refresh
}

// Spatial CRT shaping in LINEAR light: scanlines + aperture-grille mask. Runs
// after the beam so the mask sits in screen space over the temporally-scanned
// image (a real tube's grille is bolted to the glass, not the signal). A mild
// brightness compensation keeps the HDR beam headroom from being fully eaten —
// stand-in for phosphor halation until the fluid-diffusion phosphor pass lands.
// RGB stripe/triad selector shared by the mask variants.
fn stripe(phase : i32, depth : f32) -> vec3<f32> {
    var m = vec3(1.0 - depth);
    if (phase == 0) { m.r = 1.0; } else if (phase == 1) { m.g = 1.0; } else { m.b = 1.0; }
    return m;
}

fn apply_spatial(color : vec3<f32>, uv : vec2<f32>, frag : vec2<f32>, mode : f32) -> vec3<f32> {
    var c = color;

    // Mode 1 — mine: sine scanlines + vertical aperture-grille RGB stripe.
    if (mode == 1.0) {
        let s = sin(uv.y * PI * u.scanlines);
        c = c * mix(1.0, s * s, u.scanline_strength);
        c = c * stripe(i32(frag.x) % 3, u.mask_strength);
        return c * (1.0 + (u.scanline_strength + u.mask_strength) * 0.5);
    }

    // Mode 2 — megatron-ish HDR: a gaussian electron-beam scanline that
    // concentrates brightness into the beam centre (bright pixels spike PAST 1.0
    // into HDR headroom, dim ones stay dim — the whole reason to run it in HDR),
    // plus a slot mask (RGB triads, row-staggered).
    if (mode == 2.0) {
        let line = fract(uv.y * u.scanlines) - 0.5;
        let width = mix(0.28, 0.10, u.scanline_strength);        // tighter = punchier
        let beam = exp(-(line * line) / (width * width));
        c = c * beam * (1.0 + u.scanline_strength * 2.0);         // HDR spike
        let row = i32(floor(frag.y / 3.0)) % 2;                   // slot stagger
        c = c * stripe((i32(frag.x) + row) % 3, u.mask_strength);
        return c;
    }

    // Mode 3 — shadow mask: RGB triad dots + gentler scanlines.
    if (mode == 3.0) {
        let s = sin(uv.y * PI * u.scanlines);
        c = c * mix(1.0, s * s, u.scanline_strength * 0.7);
        let col = i32(frag.x) % 3;
        let row = i32(floor(frag.y / 2.0)) % 2;
        c = c * stripe((col + row) % 3, u.mask_strength);
        return c * (1.0 + (u.scanline_strength + u.mask_strength) * 0.5);
    }

    return c;
}

@fragment
fn fs_main(in : VO) -> @location(0) vec4<f32> {
    var lin : vec3<f32>;
    if (u.beam_on == 1.0) {
        lin = simulated_crt(in.uv);
        if (u.spatial_mode >= 1.0) {
            lin = apply_spatial(lin, in.uv, in.clip.xy, u.spatial_mode);
        }
    } else {
        // A steady picture with the beam's mean linear-light budget.
        lin = srgb2linear(orig_frame(in.uv, 0)) * u.gain;
    }
    if (u.out_mode == 1.0) {
        return vec4(lin * u.hdr_scale, 1.0);      // scRGB fp16 HDR surface
    } else if (u.out_mode == 2.0) {
        return vec4(clamp(lin, vec3(0.0), vec3(1.0)), 1.0); // sRGB-auto-encode surface
    }
    return vec4(linear2srgb(lin), 1.0);           // manual sRGB (non-srgb 8-bit surface)
}
