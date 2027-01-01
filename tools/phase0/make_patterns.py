"""Phase-0 test clips. Stdlib only. Run:  python3 -I make_patterns.py OUTDIR

Writes raw 16-bit RGB frames, pipes them to ffmpeg, and tags the result as
HDR10 (BT.2020 + PQ) so mpv --target-colorspace-hint passes it to KWin as PQ.
"""
import os, subprocess, sys

W, H = 960, 540

def pq(nits):
    m1, m2 = 2610 / 16384, 2523 / 4096 * 128
    c1, c2, c3 = 3424 / 4096, 2413 / 4096 * 32, 2392 / 4096 * 32
    y = max(nits, 0.0) / 10000.0
    yp = y ** m1
    return ((c1 + c2 * yp) / (1 + c3 * yp)) ** m2

def frame(patches):
    """patches: list of (x0, y0, x1, y1, nits) on a black field -> rgb48be bytes."""
    row = bytearray()
    img = bytearray(W * H * 6)
    for (x0, y0, x1, y1, nits) in patches:
        v = int(round(pq(nits) * 65535)).to_bytes(2, "big") * 3
        line = v * (x1 - x0)
        for y in range(y0, y1):
            o = (y * W + x0) * 6
            img[o:o + len(line)] = line
    return bytes(img)

def encode(path, fps, frames, seconds):
    cmd = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
           "-f", "rawvideo", "-pix_fmt", "rgb48be", "-s", f"{W}x{H}", "-framerate", str(fps), "-i", "-",
           "-vf", "zscale=m=bt2020nc:r=limited:p=bt2020:t=smpte2084:min=gbr:rin=full:pin=bt2020:tin=smpte2084,format=yuv444p10le",
           "-c:v", "ffv1", "-color_primaries", "bt2020", "-color_trc", "smpte2084",
           "-colorspace", "bt2020nc", "-color_range", "tv", path]
    p = subprocess.Popen(cmd, stdin=subprocess.PIPE)
    n = int(fps * seconds)
    for i in range(n):
        p.stdin.write(frames[i % len(frames)])
    p.stdin.close()
    p.wait()
    print("wrote", path)

def grid(values, cols, top=40, gap=20):
    pw = (W - gap * (cols + 1)) // cols
    rows = (len(values) + cols - 1) // cols
    ph = (H - top - gap * (rows + 1)) // rows
    out = []
    for i, v in enumerate(values):
        r, c = divmod(i, cols)
        x0 = gap + c * (pw + gap)
        y0 = top + gap + r * (ph + gap)
        out.append((x0, y0, x0 + pw, y0 + ph, v))
    return out

out = sys.argv[1] if len(sys.argv) > 1 else "."
os.makedirs(out, exist_ok=True)

# T1: luminance steps, row-major (beamplay pattern t1).
steps = [50, 100, 150, 203, 250, 270, 300, 350, 400, 450, 500, 600]
encode(os.path.join(out, "t1_pq_steps.mkv"), 24, [frame(grid(steps, 6))], 20)

# T4: temporal linearity at 240 fps, 4-frame cycle (mimics fph 4).
# Each row: LEFT pulses V on 1 of 4 frames, RIGHT is a steady V/4.
# Rows: V = 200, 400, 675 nits (675 = what the old player requested).
rows = [200, 400, 675]
gap, top = 20, 40
ph = (H - top - gap * (len(rows) + 1)) // len(rows)
pw = (W - 3 * gap) // 2
def t4(k):
    pts = []
    for r, v in enumerate(rows):
        y0 = top + gap + r * (ph + gap)
        pts.append((gap, y0, gap + pw, y0 + ph, v if k == 0 else 0))
        pts.append((2 * gap + pw, y0, 2 * gap + 2 * pw, y0 + ph, v / 4))
    return frame(pts)
encode(os.path.join(out, "t4_temporal_linearity_240.mkv"), 240, [t4(k) for k in range(4)], 20)

# M10: near-black PQ steps (0.05 .. 20 nits), the dimmest region the beam must handle.
nb = [0.05, 0.1, 0.2, 0.5, 1, 2, 3, 5, 8, 12, 16, 20]
encode(os.path.join(out, "m10_pq_nearblack.mkv"), 24, [frame(grid(nb, 6))], 20)
