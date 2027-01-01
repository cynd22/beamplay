#!/usr/bin/env python3
"""Small CPU-only fixtures. No display, decoding, GPU or ffmpeg subprocesses.

Run: python3 -I beamplay/tools/test_analyse_capture.py
A tiny Go CPU test exports the real calibration reference into a temporary
folder (no GPU, network, player, or FFmpeg). BEAMPLAY_CAPTURE_FIXTURE can
instead point to a reference exported with TestCaptureReference.
"""
import importlib.util
import json
import os
from pathlib import Path
import struct
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import numpy as np

spec = importlib.util.spec_from_file_location('capture', Path(__file__).with_name('analyse_capture.py'))
c = importlib.util.module_from_spec(spec)
spec.loader.exec_module(c)


def photo(reference, depth=0, row=.5, bands=False, phase=0, noise=.00008):
    height, width = reference.shape
    yy, xx = np.mgrid[:height, :width]
    light = reference.copy()
    interior = (yy > height*.16) & (yy < height*.84)
    seam = 1-depth*np.exp(-.5*((yy-row*height)/1.7)**2)
    light[interior] *= seam[interior]
    if bands:
        light[interior] *= (1+.12*np.sin(2*np.pi*(yy/height*17+phase)))[interior]
    # Gentle quadratic lens shading, already in physical light.
    light *= 1-.12*((xx/width-.5)**2+(yy/height-.5)**2)
    camera = light/6
    corners = np.array(((55, 35), (605, 58), (580, 365), (35, 345)))
    h = c.homography(((0, 0), (1, 0), (1, 1), (0, 1)), corners)
    y, x = np.mgrid[:410, :660]
    uv = c.project(np.linalg.inv(h), np.column_stack((x.ravel(), y.ravel())))
    warped = c.sample(camera, uv[:, 0]*width-.5, uv[:, 1]*height-.5).reshape(y.shape)
    inside = ((uv >= 0) & (uv <= 1)).all(axis=1).reshape(y.shape)
    warped[~inside] = .0001
    rng = np.random.default_rng(193)
    warped = np.maximum(0, warped+rng.normal(0, noise, warped.shape))
    encoded = np.where(warped <= .0031308, 12.92*warped, 1.055*warped**(1/2.4)-.055)
    # Camera JPEG-like 8-bit quantisation after gamma.
    encoded = np.round(np.clip(encoded, 0, 1)*255)/255
    return np.repeat(encoded[:, :, None], 3, axis=2)


class Capture(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        provided = os.environ.get('BEAMPLAY_CAPTURE_FIXTURE')
        if provided:
            path = Path(provided)
        else:
            directory = tempfile.TemporaryDirectory(prefix='beamplay-capture-test-')
            cls.addClassCleanup(directory.cleanup)
            path = Path(directory.name)/'reference.json'
            env = dict(os.environ, BEAMPLAY_CAPTURE_FIXTURE=str(path), GOPROXY='off', GOSUMDB='off')
            subprocess.run(['sh', '-c', '. ./scripts/env.sh && go test ./internal/calibration '
                            '-run TestCaptureReference -count=1'],
                           cwd=Path(__file__).resolve().parents[1], env=env,
                           stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True, timeout=60)
        data = json.loads(path.read_text())
        cls.reference = np.array(data['Nits']).reshape(data['Height'], data['Width'])

    def test_perspective_gamma_noise_and_seam(self):
        r = c.analyse_frame(photo(self.reference, depth=.08), tube_hz=120, exposure=.25)
        self.assertEqual(r['step'], 4)
        self.assertEqual(r['decay'], .25)
        for b in r['bands']:
            self.assertLess(abs(b['panel_row']-1080), 15)
            self.assertLess(abs(b['seam_score']-.08), .025)
            self.assertTrue(b['exceeds_noise'])
            self.assertTrue(b['near_expected_handoff'])
        print('8% injected seam: '+str([(round(b['panel_row'], 2), round(b['seam_score'], 5), round(b['detection_threshold'], 5)) for b in r['bands']]))

    def test_no_seam_is_within_noise(self):
        r = c.analyse_frame(photo(self.reference), exposure=.25)
        self.assertTrue(all(not b['exceeds_noise'] for b in r['bands']), r['bands'])
        print('No seam: '+str([(round(b['seam_score'], 5), round(b['detection_threshold'], 5)) for b in r['bands']]))

    def test_camera_bands(self):
        r = c.analyse_frame(photo(self.reference, bands=True), exposure=.01)
        self.assertEqual(r['status'], 'unusable')
        self.assertTrue(any('camera artefact' in w for w in r['warnings']))
        self.assertTrue(any('short exposure' in w for w in r['warnings']))

    def test_crop_refused(self):
        with self.assertRaisesRegex(c.Refused, 'cropped|crop'):
            c.analyse_frame(photo(self.reference)[:, 110:])

    def test_exposure_focus_clip_and_missing_marker(self):
        rgb = photo(self.reference)
        r = c.analyse_frame(rgb, exposure=None)
        self.assertTrue(any('exposure unknown' in w for w in r['warnings']))
        over = rgb.copy()
        over[150:180, 200:300] = 1
        with self.assertRaisesRegex(c.Refused, 'clipped'):
            c.analyse_frame(over, exposure=.25)
        with self.assertRaises(c.Refused):
            c.analyse_frame(np.full_like(rgb, .2), exposure=.25)

    def test_other_handoff_and_all_steps(self):
        r = c.analyse_frame(photo(self.reference, depth=.10, row=.4), tube_hz=96, exposure=.25)
        self.assertTrue(all(abs(b['panel_row']-864) < 15 for b in r['bands']))
        height, width = self.reference.shape
        yy, xx = np.mgrid[:height, :width]
        # Reuse geometry from the Go reference and change only which square is lit.
        for step in range(6):
            reference = self.reference.copy()
            for i in range(6):
                square = (abs((xx+.5)/width-(.4+.04*i)) < .01) & (abs((yy+.5)/height-.93) < .016)
                reference[square] = 3 if i == step else .4
            captured = photo(reference)
            h, index, _ = c.find_screen(c.linearise(captured, 'srgb'))
            self.assertEqual(index, step)

    def test_focus_blur(self):
        rgb = photo(self.reference)
        # Broad synthetic defocus; blur on encoded pixels is conservative here.
        padded = np.pad(rgb, ((5, 5), (5, 5), (0, 0)), mode='edge')
        blur = np.zeros_like(rgb)
        for y in range(11):
            for x in range(11):
                blur += padded[y:y+rgb.shape[0], x:x+rgb.shape[1]]/121
        with self.assertRaises(c.Refused):
            c.analyse_frame(blur, exposure=.25)

    def test_short_exposure_and_moving_band(self):
        short = c.analyse_frame(photo(self.reference), exposure=.001)
        self.assertEqual(short['status'], 'unusable')
        a = c.analyse_frame(photo(self.reference, depth=.1, row=.5), exposure=.25)
        b = c.analyse_frame(photo(self.reference, depth=.1, row=.6), exposure=.25)
        result = c.compare([a, b], 'field')
        self.assertTrue(any('moves' in warning for warning in result['warnings']))
        self.assertEqual(a['status'], 'unusable')

    def test_expected_positions(self):
        self.assertEqual(c.expected_rows(96, 2160), [432, 864, 1296, 1728])
        self.assertEqual(c.expected_rows(120, 2160), [1080])

    def test_comparison_and_autoexposure(self):
        a = c.analyse_frame(photo(self.reference), exposure=.25)
        b = dict(a, step=5, decay=.35, fiducial_brightness=a['fiducial_brightness']*1.3)
        comparison = c.compare([a, b], 'field')
        self.assertEqual(comparison['smallest_tested_decay_within_noise'], .25)
        self.assertTrue(any('auto-exposure' in w for w in comparison['warnings']))
        self.assertIn('incomplete', comparison['confidence'])

    def test_tracked_second_edge_and_clean_edge(self):
        def edge(second):
            rect = np.zeros((270, 480))+.01
            rect[:, 200:] += .3
            rect[:, 190:] += second
            return rect
        r, position = c.edge_profile(edge(.03), 'horizontal')
        self.assertTrue(r['second_edge_resolved'])
        self.assertAlmostEqual(r['second_edge_amplitude'], .1, places=5)
        self.assertEqual(r['offset_rectified_pixels'], -10)
        clean, _ = c.edge_profile(edge(0), 'horizontal', position)
        self.assertFalse(clean['second_edge_resolved'])

    def test_beam_off_marker_refused_and_linear_transfer(self):
        reference = self.reference.copy()
        height, width = reference.shape
        yy, xx = np.mgrid[:height, :width]
        reference[(yy/height > .89) & (xx/width > .36) & (xx/width < .64) & (reference > 2)] = .4
        with self.assertRaises(c.Refused):
            c.analyse_frame(photo(reference), exposure=.25)
        samples = np.array([[[.01, .02, .03]]])
        self.assertAlmostEqual(c.linearise(samples, 'linear')[0, 0], .018596)

    def test_json_and_text_cli_without_decoding(self):
        rgb = photo(self.reference)
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory)/'new'/'report.json'
            decoded = (iter([rgb]), True, .25, {'avg_frame_rate': '25/1'})
            with patch.object(c, 'decode', return_value=decoded), patch('builtins.print'):
                code = c.main(['--output', str(output), 'synthetic.jpg'])
            self.assertEqual(code, 0)
            report = json.loads(output.read_text())
            self.assertEqual(report['captures'][0]['step'], 4)
            self.assertEqual(report['panel_to_tube_ratio'], '5/2')
            self.assertIn('Smallest tested decay within noise: 0.25', output.with_suffix('.txt').read_text())

    def test_exif_rational(self):
        # TIFF IFD with ExposureTime = 1/4, no image data needed by metadata reader.
        data = b'II'+struct.pack('<HI', 42, 8)+struct.pack('<H', 1)
        data += struct.pack('<HHII', 0x829a, 5, 1, 26)+struct.pack('<I', 0)
        data += struct.pack('<II', 1, 4)
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)/'exif.tiff'
            path.write_bytes(data)
            self.assertEqual(c.exposure_exif(path), .25)

    def test_existing_outputs_are_preserved(self):
        for existing in ('report.json', 'report.txt', 'photo.jpg'):
            with self.subTest(existing=existing), tempfile.TemporaryDirectory() as directory:
                output = Path(directory)/('photo.jpg' if existing == 'photo.jpg' else 'report.json')
                protected = Path(directory)/existing
                protected.write_bytes(b'original image or report')
                decoded = (iter([]), True, .25, {})
                with patch.object(c, 'decode', return_value=decoded):
                    with self.assertRaisesRegex(SystemExit, 'Cannot create report.*File exists'):
                        c.main(['--output', str(output), 'synthetic.jpg'])
                self.assertEqual(protected.read_bytes(), b'original image or report')
                if existing == 'report.txt':
                    self.assertFalse(output.exists(), 'failed reservation left a partial JSON report')
                else:
                    self.assertFalse(output.with_suffix('.txt').exists())


if __name__ == '__main__':
    unittest.main()
