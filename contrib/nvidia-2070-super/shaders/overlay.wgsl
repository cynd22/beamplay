// Transport-bar overlay — a minimal, auto-hiding bottom OSC (mpv/Netflix style),
// alpha-blended over the beam output. UI colors are authored in linear light and
// encoded to the surface space so the bar's brightness matches the video on both
// SDR and fp16-scRGB-HDR surfaces.

struct O {
    resolution : vec2<f32>,
    progress   : f32,  // 0..1 played fraction
    alpha      : f32,  // overall fade 0..1
    paused     : f32,  // 1 = paused (draw play glyph), else pause glyph
    out_mode   : f32,  // matches beam.wgsl: 0 sRGB, 1 scRGB-HDR, 2 clamp
    hdr_scale  : f32,
    bar_h      : f32,  // bar height in px
};
@group(0) @binding(0) var<uniform> o : O;

struct VO { @builtin(position) clip : vec4<f32>, @location(0) uv : vec2<f32> };

@vertex
fn vs_main(@builtin(vertex_index) vi : u32) -> VO {
    var p = array<vec2<f32>, 3>(vec2(-1.0, -1.0), vec2(3.0, -1.0), vec2(-1.0, 3.0));
    let c = p[vi];
    var out : VO;
    out.clip = vec4(c, 0.0, 1.0);
    out.uv = vec2(c.x * 0.5 + 0.5, 0.5 - c.y * 0.5);
    return out;
}

fn encode(lin : vec3<f32>) -> vec3<f32> {
    if (o.out_mode == 1.0) { return lin * o.hdr_scale; }
    if (o.out_mode == 2.0) { return clamp(lin, vec3(0.0), vec3(1.0)); }
    let cc = clamp(lin, vec3(0.0), vec3(1.0));
    let lo = cc * 12.92;
    let hi = pow(cc, vec3(1.0 / 2.4)) * 1.055 - vec3(0.055);
    return select(lo, hi, cc > vec3(0.0031308));
}

@fragment
fn fs_main(in : VO) -> @location(0) vec4<f32> {
    let px = in.clip.xy;               // pixel coords, origin top-left
    let w = o.resolution.x;
    let h = o.resolution.y;
    let bar_top = h - o.bar_h;
    if (px.y < bar_top || o.alpha <= 0.0) {
        return vec4(0.0);              // outside the bar → transparent
    }

    var col = vec3(0.02);             // translucent backing strip
    var a = 0.55;

    let left = 64.0;
    let right = w - 24.0;
    let track_y = bar_top + o.bar_h * 0.5;
    let head_x = left + (right - left) * clamp(o.progress, 0.0, 1.0);
    let gh = o.bar_h * 0.26;

    // Progress track.
    if (px.x >= left && px.x <= right && abs(px.y - track_y) <= 2.0) {
        let t = (px.x - left) / max(1.0, right - left);
        col = select(vec3(0.28), vec3(0.95), t <= o.progress);
        a = 0.95;
    }
    // Playhead.
    if (abs(px.x - head_x) <= 2.5 && abs(px.y - track_y) <= gh) {
        col = vec3(1.0);
        a = 1.0;
    }
    // Play/pause glyph at far left.
    let gx = 22.0;
    if (o.paused == 1.0) {
        let lx = px.x - gx;                       // play triangle (points right)
        if (lx >= 0.0 && lx <= 18.0 && abs(px.y - track_y) <= gh * (1.0 - lx / 18.0)) {
            col = vec3(1.0);
            a = 1.0;
        }
    } else {
        let d = px.x - gx;                        // two pause bars
        if (((d >= 0.0 && d <= 5.0) || (d >= 11.0 && d <= 16.0)) && abs(px.y - track_y) <= gh) {
            col = vec3(1.0);
            a = 1.0;
        }
    }

    return vec4(encode(col), a * o.alpha);
}
