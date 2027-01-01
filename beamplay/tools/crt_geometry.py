#!/usr/bin/env python3
"""Physical CRT geometry vs beamplay on the 27" 4K panel.

  python3 tools/crt_geometry.py                     # example displays + TVs
  python3 tools/crt_geometry.py 'name:17:1024:768:4/3:16:0.25' ...

Each display: name:diagonal_in:width_px:height_lines[:aspect[:viewable_in[:mask_pitch_mm]]]
  aspect      w/h as a fraction (default 4/3; 16/9 for the panel)
  viewable_in visible diagonal (CRTs show ~1" less than the tube size; default = diagonal)
  mask_pitch  phosphor triad / grille pitch in mm (horizontal), if known

For each display it prints the physical picture size, pixel and line pitch,
and then two views on the panel:
  same size  the picture drawn at its real physical size on the 27" panel
  full       the picture scaled to the panel's full height (what beamplay does)
giving panel pixels per scanline and the beamplay mask_size whose grille
repeat (2 x mask_size px for the default mg grille, an RGB triad for rgb)
matches the tube's mask pitch.
"""
import math
import sys
from fractions import Fraction

PANEL = dict(diag=27.0, w=3840, h=2160, aspect=16 / 9)
MM = 25.4


def size(diag_in, aspect):
    h = diag_in / math.sqrt(1 + aspect * aspect)
    return h * aspect * MM, h * MM  # width, height in mm


pw_mm, ph_mm = size(PANEL['diag'], PANEL['aspect'])
panel_px = pw_mm / PANEL['w']  # mm per panel pixel

DEFAULTS = [
    # reference monitors (early 2000s PC CRTs; typical 0.25 mm dot pitch)
    '27in 4K panel (ours):27:3840:2160:16/9:27:0',
    '17in PC CRT 1024x768:17:1024:768:4/3:16:0.25',
    '17in PC CRT 1280x1024:17:1280:1024:5/4:16:0.25',
    '19in PC CRT 1024x768:19:1024:768:4/3:18:0.25',
    '19in PC CRT 1280x1024:19:1280:1024:5/4:18:0.25',
    # 480-line TVs for comparison (typical consumer Trinitron grille pitches)
    '14in TV 480 lines:14:640:480:4/3:13:0.60',
    '20in TV 480 lines:20:640:480:4/3:19:0.70',
    '27in TV 480 lines:27:640:480:4/3:25:0.80',
    '32in TV 480 lines:32:640:480:4/3:30:0.85',
]


def parse(spec):
    p = spec.split(':')
    name, diag, w, h = p[0], float(p[1]), int(p[2]), int(p[3])
    aspect = float(Fraction(p[4])) if len(p) > 4 and p[4] else 4 / 3
    viewable = float(p[5]) if len(p) > 5 and p[5] else diag
    mask = float(p[6]) if len(p) > 6 and p[6] else 0
    return name, diag, w, h, aspect, viewable, mask


def row(spec):
    name, diag, w, h, aspect, viewable, mask = parse(spec)
    wmm, hmm = size(viewable, aspect)
    pix, line = wmm / w, hmm / h
    out = {
        'name': name, 'pic': f'{wmm:.0f}x{hmm:.0f}', 'pix': pix, 'line': line,
        'mask': mask,
    }
    # Same physical size on our panel (if it fits).
    fits = wmm <= pw_mm + .5 and hmm <= ph_mm + .5
    out['same_line_px'] = line / panel_px if fits else None
    # Scaled to the panel's full height (beamplay's fill), width by aspect.
    scale = min(ph_mm / hmm, pw_mm / wmm)
    out['full_line_px'] = PANEL['h'] / h if hmm * scale >= ph_mm - .5 else (hmm * scale / panel_px) / h
    out['scale'] = scale
    if mask:
        repeat_same = mask / panel_px
        repeat_full = mask * scale / panel_px
        out['mask_same'] = repeat_same / 2 if fits else None
        out['mask_full'] = repeat_full / 2
    return out


def fmt(v, d=2):
    return '-' if v is None else f'{v:.{d}f}'


specs = sys.argv[1:] or DEFAULTS
print(f'Panel: 27" 16:9 {pw_mm:.0f}x{ph_mm:.0f} mm, {panel_px:.4f} mm per pixel\n')
print(f"{'display':26} {'picture mm':>11} {'pixel mm':>8} {'line mm':>8} {'mask mm':>7} | "
      f"{'same size: px/line':>18} {'mask_size':>9} | {'full height: px/line':>20} {'mask_size':>9} {'scale':>6}")
print('-' * 140)
for s in specs:
    r = row(s)
    print(f"{r['name']:26} {r['pic']:>11} {r['pix']:8.3f} {r['line']:8.3f} {fmt(r['mask'] or None):>7} | "
          f"{fmt(r['same_line_px']):>18} {fmt(r.get('mask_same')):>9} | {fmt(r['full_line_px']):>20} {fmt(r.get('mask_full')):>9} {r['scale']:6.2f}")
print("""
same size   = the tube's picture at its real size on the 27" panel ('-' = bigger than the panel)
full height = scaled up to fill the panel's height, as beamplay draws it (scale = magnification)
mask_size   = beamplay grille size whose repeat (2 x mask_size px) equals the tube's mask pitch
Notes: dot/grille pitches are typical values (0.25 mm for 2000s PC CRTs; 0.6-0.85 mm for
consumer TV grilles); pass your own as the 7th field. CRT viewable size is ~1-2" less than
the tube size. Seen from the same viewing distance, 'same size' is the physically honest view.""")
