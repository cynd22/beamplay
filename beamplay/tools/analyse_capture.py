#!/usr/bin/env python3
"""Measure camera captures of decay calibration, without claiming to measure comfort.

NumPy is already used by tools/telecine_scan.py. Decoding uses local ffmpeg;
no image libraries, network access, or display are used. See the camera guide.
"""
import argparse
import itertools
import json
import math
from pathlib import Path
import struct
import subprocess
import sys
import tempfile

import numpy as np

STEPS = (0, .10, .18, .25, .35, .50)
FIDUCIALS = np.array(((.04, .10), (.96, .10), (.96, .90), (.04, .90)))
LIMIT = ('This measures time-averaged light as the camera saw it, not comfort. '
         'A repeatable line in a qualified long exposure is evidence of an averaged-light '
         'feature; camera processing can still cause it. No line above noise supports an '
         'eye/timing explanation only at the measured sensitivity; it does not prove one.')


class Refused(ValueError):
    pass


def run(command):
    try:
        result = subprocess.run(command, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                timeout=90, check=True)
    except (OSError, subprocess.CalledProcessError, subprocess.TimeoutExpired) as exc:
        detail = getattr(exc, 'stderr', b'') or b''
        raise Refused(f'decoder failed: {exc}: {detail.decode(errors="replace")[-500:]}') from exc
    return result.stdout


def homography(src, dst):
    """Four point projective map, with h[2,2]=1."""
    a, b = [], []
    for (x, y), (u, v) in zip(src, dst):
        a.extend(((x, y, 1, 0, 0, 0, -u*x, -u*y),
                  (0, 0, 0, x, y, 1, -v*x, -v*y)))
        b.extend((u, v))
    try:
        return np.append(np.linalg.solve(a, b), 1).reshape(3, 3)
    except np.linalg.LinAlgError as exc:
        raise Refused('fiducials do not define a screen plane') from exc


def project(h, points):
    p = np.column_stack((np.asarray(points).reshape(-1, 2), np.ones(len(points)))) @ h.T
    return p[:, :2] / p[:, 2:]


def sample(image, x, y):
    x, y = np.asarray(x), np.asarray(y)
    x0, y0 = np.floor(x).astype(int), np.floor(y).astype(int)
    dx, dy = x-x0, y-y0
    x0, y0 = np.clip(x0, 0, image.shape[1]-2), np.clip(y0, 0, image.shape[0]-2)
    return ((1-dx)*(1-dy)*image[y0, x0] + dx*(1-dy)*image[y0, x0+1]
            + (1-dx)*dy*image[y0+1, x0] + dx*dy*image[y0+1, x0+1])


def rectify(image, h, width=768, height=432):
    yy, xx = np.mgrid[:height, :width]
    p = project(h, np.column_stack(((xx.ravel()+.5)/width, (yy.ravel()+.5)/height)))
    return sample(image, p[:, 0], p[:, 1]).reshape(height, width)


def patch(image, x, y, rx=.004, ry=.006):
    h, w = image.shape
    return image[max(0, int((y-ry)*h)):int((y+ry)*h)+1,
                 max(0, int((x-rx)*w)):int((x+rx)*w)+1]


def components(mask):
    """Flood fill only bright pixels; the search image is capped at 960 wide."""
    mask = mask.copy()
    height, width = mask.shape
    for y, x in zip(*np.nonzero(mask)):
        if not mask[y, x]:
            continue
        stack, count = [(int(y), int(x))], 0
        mask[y, x] = False
        left = right = int(x)
        top = bottom = int(y)
        sx = sy = 0
        while stack:
            yy, xx = stack.pop()
            count += 1
            sx += xx
            sy += yy
            left, right = min(left, xx), max(right, xx)
            top, bottom = min(top, yy), max(bottom, yy)
            for ny, nx in ((yy-1, xx), (yy+1, xx), (yy, xx-1), (yy, xx+1)):
                if 0 <= ny < height and 0 <= nx < width and mask[ny, nx]:
                    mask[ny, nx] = False
                    stack.append((ny, nx))
        yield left, top, right, bottom, count, sx/count, sy/count


def read_step(image):
    values = [float(np.median(patch(image, .40+.04*i, .93))) for i in range(6)]
    ranked = sorted(values)
    if ranked[-1] < max(1e-7, ranked[-2]*2.5):
        raise Refused('step marker unreadable (beam off, changing step, blur, crop or glare)')
    # The five inactive squares must also be present, above their black surrounds.
    surround = float(np.median(patch(image, .38, .93)))
    if ranked[0] <= surround + (ranked[-1]-surround)*.025:
        raise Refused('inactive step squares missing; marker may be cropped or obscured')
    return int(np.argmax(values)), values


def find_screen(image):
    scale = max(1, math.ceil(image.shape[1]/960))
    small = image[::scale, ::scale]
    candidates = []
    # Different exposure levels and brighter room windows need multiple thresholds.
    for threshold in np.unique([float(small.max())*f for f in (.25, .45, .65, .82)]):
        for left, top, right, bottom, count, cx, cy in components(small > threshold):
            w, h = right-left+1, bottom-top+1
            if not (7 <= w <= small.shape[1]*.10 and 7 <= h <= small.shape[0]*.15
                    and .3 < w/h < 4 and .25 < count/(w*h) < .90):
                continue
            centre = small[max(top, int(cy)-1):int(cy)+2, max(left, int(cx)-1):int(cx)+2]
            if centre.size and float(centre.mean()) < threshold*.65:
                point = np.array((cx*scale, cy*scale))
                if all(np.linalg.norm(point-p) > 5*scale for p in candidates):
                    candidates.append(point)
    if len(candidates) < 4:
        raise Refused('four corner rings not found: cropped, out of focus, glare, or marks too small')
    if len(candidates) > 20:
        raise Refused('too many possible fiducials (glare or moiré); use a tighter, focused framing')
    solutions = []
    for group in itertools.combinations(candidates, 4):
        points = np.array(sorted(group, key=lambda p: p[1]))
        top = sorted(points[:2], key=lambda p: p[0])
        bottom = sorted(points[2:], key=lambda p: p[0])
        quad = np.array((top[0], top[1], bottom[1], bottom[0]))
        area = abs(float(np.sum(quad[:, 0]*np.roll(quad[:, 1], -1)
                                - quad[:, 1]*np.roll(quad[:, 0], -1))))/2
        if area < image.size*.15:
            continue
        h = homography(FIDUCIALS, quad)
        corners = project(h, ((0, 0), (1, 0), (1, 1), (0, 1)))
        if (corners[:, 0].min() < 0 or corners[:, 1].min() < 0
                or corners[:, 0].max() >= image.shape[1]-1
                or corners[:, 1].max() >= image.shape[0]-1):
            continue
        rect = rectify(image, h)
        # Validate all rings and their dark centres after rectification.
        valid = True
        for cx, cy in FIDUCIALS:
            border = np.median([np.median(patch(rect, cx+dx, cy+dy, .002, .003))
                                for dx, dy in ((-.010, 0), (.010, 0), (0, -.018), (0, .018))])
            centre = float(np.median(patch(rect, cx, cy, .003, .005)))
            if border < max(1e-7, centre*3):
                valid = False
        if valid:
            try:
                index, values = read_step(rect)
                solutions.append((area, h, index, values))
            except Refused:
                pass
    if not solutions:
        raise Refused('screen/step validation failed: cropped screen, rotated camera, blur, glare or beam off')
    _, h, index, values = max(solutions, key=lambda s: s[0])
    return h, index, values


def linearise(rgb, transfer):
    if transfer == 'linear':
        linear = rgb
    elif transfer == 'gamma22':
        linear = rgb**2.2
    else:
        linear = np.where(rgb <= .04045, rgb/12.92, ((rgb+.055)/1.055)**2.4)
    return linear @ np.array((.2126, .7152, .0722))


def expected_rows(tube_hz, panel_rows):
    # PhaseNumerator cycles through 0..Num-1; hence boundaries every 1/Num
    # of the screen, not merely every 1/FPH (which misses alternate cycles).
    numerator = 5 if tube_hz == 96 else 2
    return [panel_rows*k/numerator for k in range(1, numerator)]


def robust_sigma(values):
    values = np.asarray(values)
    return float(1.4826*np.median(np.abs(values-np.median(values)))) if len(values) else 0.0


def field_scores(rect, tube_hz, panel_rows):
    height, width = rect.shape
    rows = np.arange(height)
    keep = (rows > .17*height) & (rows < .83*height)
    expected = np.array(expected_rows(tube_hz, height))
    away = keep & (np.min(abs(rows[:, None]-expected), axis=1) > .045*height)
    reports, residuals = [], []
    for band in range(3):
        left, right = (band/3+.07)*width, ((band+1)/3-.07)*width
        profile = np.mean(rect[:, int(left):int(right)], axis=1)
        mean = float(np.mean(profile[keep]))
        if mean < 1e-7:
            raise Refused('a field band is too dark to measure')
        # A quadratic removes smooth lens shading, fitting only away from handoffs.
        trend = np.polyval(np.polyfit(rows[away]/height, profile[away], 2), rows/height)
        residual = (profile-trend)/mean
        # Remove remaining broad lens/quantisation shading using a local baseline.
        # This defines the measurement scale: features wider than ~10% of the
        # picture are not isolated seams and are not measured reliably here.
        radius = max(5, round(height*.05))
        baseline = np.median(np.lib.stride_tricks.sliding_window_view(
            np.pad(residual, radius, mode='edge'), 2*radius+1), axis=1)
        residual -= baseline
        residuals.append(residual)
        sigma = max(robust_sigma(residual[away]),
                    float(np.sqrt(np.mean(residual[away]**2))),
                    robust_sigma(np.diff(residual[away]))/math.sqrt(2), 1e-6)
        # Three-row bin reduces isolated sensor noise. Compare at this same scale.
        smooth = np.convolve(residual, np.ones(3)/3, mode='same')
        floor = max(5*sigma, 1e-4)  # conservative feature threshold, not a probability
        peak = int(np.argmax(np.where(keep, abs(smooth), -1)))
        amplitude = float(smooth[peak])
        half = abs(amplitude)/2
        lo = hi = peak
        while lo > .16*height and np.sign(smooth[lo-1]) == np.sign(amplitude) and abs(smooth[lo-1]) >= half:
            lo -= 1
        while hi < .84*height-1 and np.sign(smooth[hi+1]) == np.sign(amplitude) and abs(smooth[hi+1]) >= half:
            hi += 1
        near = min(abs(peak-e) for e in expected) <= .045*height
        reports.append(dict(band=band+1, mean_camera_linear=mean,
                            feature='bump' if amplitude > 0 else 'dip',
                            signed_contrast=amplitude, seam_score=abs(amplitude),
                            width_panel_rows=(hi-lo+1)*panel_rows/height,
                            panel_row=(peak+.5)*panel_rows/height,
                            row_resolution_panel_rows=panel_rows/height,
                            noise_sigma=sigma, detection_threshold=floor,
                            exceeds_noise=bool(abs(amplitude) > floor), near_expected_handoff=bool(near)))
    # Repeated strong peaks with wrong spacing are characteristic of camera bands.
    common = np.median(np.array(residuals), axis=0)
    threshold = max(5*robust_sigma(common[away]), .005)
    peaks = [i for i in range(2, height-2) if keep[i] and abs(common[i]) > threshold
             and abs(common[i]) >= max(abs(common[i-2:i]))
             and abs(common[i]) > max(abs(common[i+1:i+3]))]
    wrong = [i for i in peaks if min(abs(i-e) for e in expected) > .045*height]
    # A periodic pattern may contaminate the away rows and inflate MAD: FFT
    # catches its narrow spectral peak separately, without treating one seam as periodic.
    interior = common[keep]
    spectrum = abs(np.fft.rfft((interior-interior.mean())*np.hanning(len(interior))))
    frequencies = np.fft.rfftfreq(len(interior))
    periodic = (frequencies*height > 6) & (frequencies*height < height/6)
    power = spectrum[periodic]**2
    periodic_banding = bool(len(power) and power.max() > .35*np.sum(spectrum[1:]**2)
                            and np.std(interior) > .003)
    artefact = len(wrong) >= 3 or periodic_banding
    return reports, common, artefact


def edge_profile(rect, scene, previous=None):
    """Track one rising window edge, retaining its identity across nearby frames."""
    if scene == 'vertical':
        rect = rect.T
    height, width = rect.shape
    # Across the window's top frame (for horizontal pans) or side (vertical).
    profile = np.mean(rect[int(.29*height):int(.58*height)], axis=0)
    derivative = np.convolve(np.diff(profile), (.25, .5, .25), mode='same')
    valid = np.arange(len(derivative))
    valid = valid[(valid > width*.08) & (valid < width*.83)]
    if previous is not None:
        valid = valid[abs(valid-previous) < width*.06]
    if not len(valid):
        raise Refused('tracked edge left the measurement region')
    edge = int(valid[np.argmax(derivative[valid])])
    main = float(derivative[edge])
    noise = max(robust_sigma(derivative[valid]), 1e-8)
    if main < 6*noise:
        raise Refused('bright edge unreadable in this frame (beam phase, blur or exposure)')
    # Both pans move in the positive axis, so trailing copies lie to the left.
    offsets = np.arange(max(3, int(width*.002)), max(4, int(width*.04)))
    behind = edge-offsets
    allowed = behind >= 2
    offsets, behind = offsets[allowed], behind[allowed]
    if not len(behind):
        raise Refused('edge too near border to measure a trailing copy')
    k = int(np.argmax(derivative[behind]))
    second = float(max(0, derivative[behind[k]]))
    # Do not report an unresolved shoulder as a separate edge.
    valley = derivative[behind[k]+1:edge-1]
    resolved = bool(len(valley) and valley.min() < second*.7 and second > 5*noise)
    lo, hi = max(0, edge-40), min(width, edge+41)
    return dict(edge_rectified_pixel=edge, second_edge_amplitude=second/main if resolved else None,
                candidate_amplitude=second/main, offset_rectified_pixels=-int(offsets[k]),
                second_edge_resolved=resolved, noise_relative=noise/main,
                profile_origin=lo-edge, luminance_profile=profile[lo:hi].tolist()), edge


def exposure_exif(path):
    """Small bounded TIFF/Exif reader for JPEG, TIFF/DNG and PNG eXIf.

    Exposure is optional; missing metadata always downgrades the result.
    HEIC tags are also checked through ffprobe by decode().
    """
    with open(path, 'rb') as stream:
        data = stream.read(2*1024*1024)
    if data.startswith(b'\xff\xd8'):
        at = data.find(b'Exif\0\0')
        data = data[at+6:] if at >= 0 else b''
    elif data.startswith(b'\x89PNG'):
        at = data.find(b'eXIf')
        data = data[at+4:] if at >= 0 else b''
    if data[:2] not in (b'II', b'MM'):
        # HEIF stores Exif as an item rather than a JPEG APP1 segment. Locate
        # its TIFF header in the bounded metadata prefix; validate offsets below.
        candidates = [data.find(signature) for signature in (b'II*\0', b'MM\0*')]
        candidates = [offset for offset in candidates if offset >= 0]
        if not candidates:
            return None
        data = data[min(candidates):]
    endian = '<' if data[:2] == b'II' else '>'
    try:
        if struct.unpack_from(endian+'H', data, 2)[0] != 42:
            return None
        pending, visited = [struct.unpack_from(endian+'I', data, 4)[0]], set()
        while pending:
            offset = pending.pop()
            if offset in visited or not 0 <= offset < len(data)-2:
                continue
            visited.add(offset)
            count = min(512, struct.unpack_from(endian+'H', data, offset)[0])
            for i in range(count):
                pos = offset+2+i*12
                tag, kind, length, value = struct.unpack_from(endian+'HHII', data, pos)
                if tag == 0x8769:
                    pending.append(value)
                if tag == 0x829a and kind == 5 and length == 1:
                    num, den = struct.unpack_from(endian+'II', data, value)
                    return num/den if den else None
    except (struct.error, ZeroDivisionError):
        pass
    return None


def decode(path, transfer, max_frames):
    meta = json.loads(run(['ffprobe', '-v', 'error', '-select_streams', 'v:0',
                           '-show_streams', '-show_format', '-of', 'json', str(path)]))
    if not meta.get('streams'):
        raise Refused('no decodable image/video stream')
    stream = meta['streams'][0]
    # Only known still extensions: image2's nominal 25 fps is not a video.
    still = Path(path).suffix.lower() in ('.jpg', '.jpeg', '.png', '.heic', '.heif', '.dng', '.tif', '.tiff', '.webp')
    is_raw = Path(path).suffix.lower() == '.dng'
    if is_raw and transfer != 'linear':
        raise Refused('RAW requires --transfer linear and a verified linear decoder/developed export; extension alone is no guarantee')
    if stream.get('color_transfer') in ('smpte2084', 'arib-std-b67'):
        raise Refused('HDR camera encoding needs a documented linear export; PQ/HLG is not sRGB')
    width, height = int(stream['width']), int(stream['height'])
    factor = min(1, (4096 if still else 1920)/max(width, height))
    width, height = int(width*factor)//2*2, int(height*factor)//2*2
    # Explicit scale handles auto-rotated phone images without guessing raw byte size.
    command = ['ffmpeg', '-v', 'error', '-nostdin', '-threads', '1', '-filter_threads', '1',
               '-i', str(path), '-an', '-sn', '-vf', f'scale={width}:{height}:flags=area',
               '-frames:v', str(1 if still else max_frames), '-pix_fmt', 'rgb48le',
               '-f', 'rawvideo', 'pipe:1']
    def frames():
        # Stream one frame at a time; long clips must not allocate gigabytes.
        with tempfile.TemporaryFile() as errors:
            try:
                process = subprocess.Popen(command, stdout=subprocess.PIPE, stderr=errors)
            except OSError as exc:
                raise Refused(f'cannot start ffmpeg: {exc}') from exc
            try:
                size = width*height*3*2
                while True:
                    raw = process.stdout.read(size)
                    if not raw:
                        break
                    if len(raw) != size:
                        raise Refused('incomplete decoded frame')
                    yield np.frombuffer(raw, dtype='<u2').reshape(height, width, 3).astype(float)/65535
                if process.wait(timeout=30):
                    errors.seek(0)
                    raise Refused('ffmpeg could not decode capture: '+errors.read(1000).decode(errors='replace'))
            finally:
                process.stdout.close()
                if process.poll() is None:
                    process.terminate()
                    try:
                        process.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        process.kill()
                        process.wait()
    exposure = exposure_exif(path) if still else None
    if exposure is None:
        tags = {**meta.get('format', {}).get('tags', {}), **stream.get('tags', {})}
        for key in ('ExposureTime', 'exposure_time'):
            try:
                value = tags[key].split('/')
                exposure = float(value[0])/(float(value[1]) if len(value) == 2 else 1)
            except (KeyError, ValueError, ZeroDivisionError):
                pass
    return frames(), still, exposure, stream


def analyse_frame(rgb, scene='field', tube_hz=96, panel=(3840, 2160), transfer='srgb',
                  exposure=None, still=True, previous_edge=None):
    image = linearise(rgb, transfer)
    h, index, _ = find_screen(image)
    ends = project(h, ((1, .5), (0, .5)))
    width = min(3840, int(np.linalg.norm(ends[0]-ends[1])))
    width = max(384, width)
    height = max(216, round(width*panel[1]/panel[0]))
    rect = rectify(image, h, width, height)
    index, values = read_step(rect)
    issues = []
    # Use encoded RGB for sensor/output clipping, restricted to screen interior.
    encoded_max = np.max(rgb, axis=2)
    encoded_rect = rectify(encoded_max, h, width, height)
    clipped = float(np.mean(encoded_rect > .995))
    if clipped > .001:
        raise Refused('clipped highlights in screen region; reduce exposure/ISO')
    if still and exposure is None:
        issues.append('exposure unknown: cannot establish averaging over several tube cycles')
    if still and exposure is not None and exposure*tube_hz < 5:
        issues.append('short exposure: fewer than five tube cycles; rolling-shutter bands may be CAMERA artefacts')
    if transfer != 'linear':
        issues.append(f'{transfer} inverse transfer assumed; camera tone mapping/denoising can change seam contrast')
    ring_levels = []
    acutance = []
    for cx, cy in FIDUCIALS:
        ring = patch(rect, cx, cy+.018, .003, .002)
        ring_levels.append(float(np.median(ring)))
        strip = patch(rect, cx, cy, .018, .002).mean(axis=0)
        acutance.append(float(np.max(abs(np.diff(strip)))/max(np.max(strip), 1e-9)))
    if min(acutance) < .12:
        raise Refused('corner edges too blurred to establish focus')
    if min(acutance) < .35:
        issues.append('soft focus: narrow seams/second edges may be unresolved')
    region = rect[int(height*.17):int(height*.83), int(width*.08):int(width*.25)]
    # High spatial frequency energy is a conservative moiré/noise warning.
    hf = float(np.std(region[:, 1:-1]-(region[:, :-2]+region[:, 2:])/2)
               /max(float(np.mean(region)), 1e-9))
    if hf > .08:
        issues.append('high-frequency texture: possible pixel-grid moiré or sensor noise')
    result = dict(status='unusable' if still and exposure is not None and exposure*tube_hz < 5 else
                  ('qualified' if not issues else 'limited'), scene=scene, step=index+1,
                  decay=STEPS[index], exposure_seconds=exposure, warnings=issues,
                  fiducial_brightness=float(np.median(ring_levels)),
                  fiducial_levels=ring_levels, clipped_fraction=clipped,
                  focus_acutance=min(acutance), high_frequency_fraction=hf,
                  screen_corners=project(h, ((0, 0), (1, 0), (1, 1), (0, 1))).tolist(),
                  panel_size=list(panel), rectified_size=[width, height], marker_values=values)
    if max(ring_levels)/max(min(ring_levels), 1e-9) > 1.5:
        issues.append('corner illumination uneven: glare or strong lens shading')
    if scene == 'field':
        bands, residual, artefact = field_scores(rect, tube_hz, panel[1])
        result.update(bands=bands, expected_handoff_panel_rows=expected_rows(tube_hz, panel[1]),
                      row_residual=residual.tolist())
        if artefact:
            issues.append('camera artefact suspected: repeated banding has wrong hand-off spacing')
            result['status'] = 'unusable'
    else:
        edge, _ = edge_profile(rect, scene, previous_edge)
        # Rectified pixels differ for horizontal and vertical tracking.
        scale = panel[0]/width if scene == 'horizontal' else panel[1]/height
        edge['offset_panel_pixels'] = edge['offset_rectified_pixels']*scale
        edge['minimum_resolved_separation_panel_pixels'] = 3*scale
        result['edge'] = edge
        issues.append('slow-motion frames sample beam phase and rolling shutter; second edges are candidates, not panel-only trails')
    if issues and result['status'] == 'qualified':
        result['status'] = 'limited'
    return result


def compare(results, scene):
    valid = [r for r in results if r['status'] != 'refused']
    warnings = []
    if len(valid) > 1:
        brightness = [r['fiducial_brightness'] for r in valid]
        if max(brightness)/max(min(brightness), 1e-9) > 1.15:
            warnings.append('fiducial brightness changed by >15%: auto-exposure, lighting or framing changed; comparisons limited')
        if scene == 'field':
            for a, b in zip(valid, valid[1:]):
                pa, pb = np.asarray(a['row_residual']), np.asarray(b['row_residual'])
                grid = np.linspace(0, 1, min(len(pa), len(pb)))
                pa = np.interp(grid, np.linspace(0, 1, len(pa)), pa)
                pb = np.interp(grid, np.linspace(0, 1, len(pb)), pb)
                lo, hi = int(.16*len(grid)), int(.84*len(grid))
                ia = int(np.argmax(abs(pa[lo:hi])))+lo
                ib = int(np.argmax(abs(pb[lo:hi])))+lo
                expected = np.array(a['expected_handoff_panel_rows'])/a['panel_size'][1]
                off_grid = (min(abs(ia/len(grid)-expected)) > .045
                            or min(abs(ib/len(grid)-expected)) > .045)
                if ((a['step'] == b['step'] or off_grid)
                        and min(abs(pa[ia]), abs(pb[ib])) > .01
                        and abs(ia-ib) > .04*len(grid)):
                    warnings.append('feature moves between consecutive stills: CAMERA banding suspected; repeat with longer exposure')
                    a['status'] = b['status'] = 'unusable'
    table = []
    for step in range(1, 7):
        group = [r for r in valid if r['step'] == step and r['status'] != 'unusable']
        if not group:
            continue
        if scene == 'field':
            score = max(b['seam_score'] for r in group for b in r['bands'])
            within = all(not b['exceeds_noise'] for r in group for b in r['bands'])
            table.append(dict(step=step, decay=STEPS[step-1], captures=len(group),
                              seam_score=score, within_noise=within,
                              threshold=max(b['detection_threshold'] for r in group for b in r['bands'])))
        else:
            edges = [r['edge'] for r in group if r['edge']['second_edge_resolved']]
            table.append(dict(step=step, decay=STEPS[step-1], frames=len(group),
                              resolved_frames=len(edges),
                              median_second_edge_amplitude=float(np.median([e['second_edge_amplitude'] for e in edges])) if edges else None,
                              median_offset_panel_pixels=float(np.median([e['offset_panel_pixels'] for e in edges])) if edges else None))
    smallest = next((row['decay'] for row in table if row.get('within_noise')), None)
    confidence = 'limited: synthetic validation only; real camera bias is uncalibrated'
    if len(table) < 6:
        confidence += '; incomplete six-step series'
    if warnings:
        confidence += '; capture quality changed'
    return dict(table=table, smallest_tested_decay_within_noise=smallest,
                confidence=confidence, warnings=warnings)


def summary(report):
    lines = [LIMIT]
    for result in report['captures']:
        label = f"{result['file']} frame {result.get('frame', 0)}"
        if result['status'] == 'refused':
            lines.append(f"{label}: REFUSED: {result['reason']}")
        else:
            lines.append(f"{label}: step {result['step']}, decay {result['decay']:.2f}, {result['status']}")
            lines.extend('  '+w for w in result['warnings'])
    comparison = report['comparison']
    if report['scene'] == 'field':
        lines.append('step  decay  strongest contrast  within noise')
        for row in comparison['table']:
            lines.append(f"{row['step']:4}  {row['decay']:.2f}   {100*row['seam_score']:7.3f}%           {row['within_noise']}")
        smallest = comparison['smallest_tested_decay_within_noise']
        lines.append('No usable tested decay is within noise.' if smallest is None else
                     f'Smallest tested decay within noise: {smallest:.2f} (not a comfort recommendation).')
    else:
        lines.append('step  decay  resolved/usable frames  second edge/main  offset (panel px)')
        for row in comparison['table']:
            lines.append(f"{row['step']:4}  {row['decay']:.2f}   {row['resolved_frames']}/{row['frames']}  "
                         f"{row['median_second_edge_amplitude']}  {row['median_offset_panel_pixels']}")
    lines.append('Confidence: '+comparison['confidence'])
    lines.extend(comparison['warnings'])
    return '\n'.join(lines)+'\n'


def parser():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('files', nargs='+', type=Path)
    p.add_argument('--scene', choices=('field', 'horizontal', 'vertical'), default='field')
    p.add_argument('--tube-hz', type=int, choices=(96, 120), default=96)
    p.add_argument('--panel-width', type=int, default=3840)
    p.add_argument('--panel-rows', type=int, default=2160)
    p.add_argument('--transfer', choices=('srgb', 'gamma22', 'linear'), default='srgb')
    p.add_argument('--exposure', type=float, help='verified exposure in seconds, overrides missing/incorrect EXIF')
    p.add_argument('--max-frames', type=int, default=240, help='consecutive frames decoded per clip, no temporal resampling')
    p.add_argument('--output', type=Path, default=Path('capture-report.json'))
    return p


def main(argv=None):
    args = parser().parse_args(argv)
    if (min(args.panel_width, args.panel_rows, args.max_frames) <= 0
            or args.max_frames > 2000 or args.exposure is not None and args.exposure <= 0):
        raise SystemExit('positive dimensions/exposure and 1..2000 frames required')
    results = []
    for path in args.files:
        previous = None
        try:
            frames, still, exposure, stream = decode(path, args.transfer, args.max_frames)
            if not still and args.scene == 'field':
                raise Refused('field analysis needs long-exposure stills; short video frames do not average the beam')
            for number, rgb in enumerate(frames):
                try:
                    r = analyse_frame(rgb, args.scene, args.tube_hz, (args.panel_width, args.panel_rows),
                                      args.transfer, args.exposure if args.exposure is not None else exposure,
                                      still, previous)
                    if 'edge' in r:
                        previous = r['edge']['edge_rectified_pixel']
                    r.update(file=str(path), frame=number, frame_rate=stream.get('avg_frame_rate'))
                except Refused as exc:
                    r = dict(file=str(path), frame=number, status='refused', reason=str(exc))
                    previous = None
                results.append(r)
        except (Refused, OSError, ValueError) as exc:
            results.append(dict(file=str(path), status='refused', reason=str(exc)))
    report = dict(version=1, limits=LIMIT, scene=args.scene, tube_hz=args.tube_hz,
                  panel_to_tube_ratio='5/2' if args.tube_hz == 96 else '2',
                  transfer_assumption=args.transfer, captures=results,
                  comparison=compare(results, args.scene))
    args.output.parent.mkdir(parents=True, exist_ok=True)
    text = summary(report)
    # Reserve both names before writing either report. Exclusive creation also
    # protects a photo accidentally named by --output, including symlinks.
    try:
        output = args.output.open('x', encoding='utf-8')
    except OSError as exc:
        raise SystemExit(f'Cannot create report {args.output}: {exc}') from exc
    with output:
        text_path = args.output.with_suffix('.txt')
        try:
            text_output = text_path.open('x', encoding='utf-8')
        except OSError as exc:
            args.output.unlink()  # remove only the empty file just reserved
            raise SystemExit(f'Cannot create report {text_path}: {exc}') from exc
        with text_output:
            output.write(json.dumps(report, indent=2, allow_nan=False)+'\n')
            text_output.write(text)
    print(text, end='')
    return 0 if any(r['status'] not in ('refused', 'unusable') for r in results) else 2


if __name__ == '__main__':
    sys.exit(main())
