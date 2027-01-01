#!/usr/bin/env python3
"""Offscreen fixtures: python3 -I beamplay/tools/test_telecine_scan.py."""
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location('telecine_scan', Path(__file__).with_name('telecine_scan.py'))
scan = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(scan)


class Rules(unittest.TestCase):
    def test_sampling(self):
        self.assertEqual(scan.sample_starts(600, 3, 20, 60), [(60, 20), (290, 20), (520, 20)])
        self.assertEqual(scan.sample_starts(6, 3, 4, 0), [(1, 4)])
        with self.assertRaisesRegex(RuntimeError, 'skipped ends'):
            scan.sample_starts(10, 3, 20, 60)

    def test_aggregate_excludes_stills(self):
        still = dict(informative=False, classification=scan.UNKNOWN, confidence=0)
        film = dict(informative=True, classification=scan.FILM, confidence=0.9)
        video = dict(informative=True, classification=scan.VIDEO, confidence=0.6)
        label, confidence, fractions = scan.aggregate([film, still])
        self.assertEqual(label, scan.FILM)
        self.assertEqual(fractions[scan.FILM], 1)
        self.assertEqual(confidence, 0.45)
        self.assertEqual(scan.aggregate([film, video])[0], scan.MIXED)
        self.assertEqual(scan.aggregate([still])[0], scan.UNKNOWN)

    def test_url_unchanged_and_deadline(self):
        url = 'sftp://host/a folder/episode%201.mkv?x=1'
        self.assertEqual(list(scan.inputs([url])), [url])
        with patch.object(scan.subprocess, 'run', side_effect=subprocess.TimeoutExpired('ffprobe', 0.1)) as run:
            with self.assertRaisesRegex(RuntimeError, 'timed out'):
                scan.probe(url, 0.1)
            self.assertIn(url, run.call_args.args[0])
            self.assertEqual(run.call_args.kwargs['timeout'], 0.1)

    def test_soft_flags(self):
        # Soft telecine flags belong to decoded 24p pictures; no synthetic
        # container here claims to encode them. Exercise the rule explicitly.
        import numpy as np
        frames = np.random.default_rng(7).integers(0, 32, (100, 16 * 16), dtype=np.uint8)
        args = scan.parser().parse_args(['--width', '16', '--height', '16', 'x'])
        result = scan.analyse(frames.tobytes(), dict(repeated=[], single=[], multiple=[]),
                              {'frames': [dict(repeat_pict=i % 2) for i in range(100)]},
                              dict(avg_frame_rate='24000/1001'), args)
        self.assertEqual(result['classification'], scan.FIELDS)


@unittest.skipUnless(shutil.which('ffmpeg') and shutil.which('ffprobe'), 'ffmpeg/ffprobe missing; synthetic video tests skipped')
class Clips(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory(prefix='telecine-scan-')
        cls.root = Path(cls.temp.name)
        cls.args = scan.parser().parse_args(['--skip-ends', '0', '--seconds', '4', '--windows', '1', 'x'])
        cls.results = {}
        cases = {
            'film': ('24000/1001', '', scan.FILM),
            'fields': ('24000/1001', 'telecine=pattern=23', scan.FIELDS),
            'fields_bff': ('24000/1001', 'telecine=pattern=23:first_field=bottom', scan.FIELDS),
            # Averaging adjacent source lines blends the two fields. Expanding
            # again gives the usual progressive, ghosted telecine frames.
            'blends': ('24000/1001', 'telecine=pattern=23,scale=iw:ih/2:flags=area,scale=iw:ih*2:flags=neighbor,setfield=prog', scan.BLEND),
            'repeats': ('24000/1001', 'fps=30000/1001', scan.REPEAT),
            'shifted_repeats': ('24000/1001', 'fps=30000/1001,trim=start_frame=2,setpts=PTS-STARTPTS', scan.REPEAT),
            'video': ('30000/1001', '', scan.VIDEO),
            'video60': ('60000/1001', '', scan.VIDEO),
            'still': ('30000/1001', '', scan.UNKNOWN),
            'variable': ('30', "setpts='if(lt(N,60),N/(30*TB),(2*N-60)/(30*TB))'", scan.MIXED),
        }
        for name, (rate, filters, expected) in cases.items():
            source = f'testsrc2=size=192x128:rate={rate}:duration=4'
            if name == 'still':
                source = 'color=c=gray:size=192x128:rate=30000/1001:duration=4'
            path = cls.root / f'{name}.mkv'
            command = ['ffmpeg', '-v', 'error', '-nostdin', '-threads', '1', '-filter_threads', '1',
                       '-f', 'lavfi', '-i', source]
            if filters:
                command += ['-vf', filters]
            command += ['-an', '-fps_mode', 'passthrough', '-c:v', 'ffv1', '-threads', '1', str(path)]
            scan.run(command, 30)
            cls.results[name] = (scan.scan(str(path), cls.args), expected)
        lossy = cls.root / 'lossy_blends.mkv'
        scan.run(['ffmpeg', '-v', 'error', '-nostdin', '-threads', '1', '-i', str(cls.root / 'blends.mkv'),
                  '-an', '-c:v', 'mpeg4', '-q:v', '3', '-threads', '1', str(lossy)], 30)
        cls.results['lossy_blends'] = (scan.scan(str(lossy), cls.args), scan.BLEND)

    @classmethod
    def tearDownClass(cls):
        cls.temp.cleanup()

    def test_classifications(self):
        for name, (result, expected) in self.results.items():
            with self.subTest(clip=name):
                self.assertNotIn('error', result)
                self.assertEqual(result['classification'], expected, json.dumps(result, indent=2))
                if name == 'still':
                    self.assertEqual(result['informative_windows'], 0)
                    self.assertTrue(all(v == 0 for v in result['pattern_fractions'].values()))
                else:
                    self.assertEqual(result['informative_windows'], 1)

    def test_json_cli_continues_after_error(self):
        completed = subprocess.run([sys.executable, '-I', str(Path(scan.__file__)), '--json',
                                    '--skip-ends', '0', '--windows', '1', '--seconds', '4',
                                    str(self.root / 'missing.mkv'), str(self.root / 'film.mkv')],
                                   capture_output=True, text=True, timeout=30)
        self.assertEqual(completed.returncode, 1)
        first, second = map(json.loads, completed.stdout.splitlines())
        self.assertIn('error', first)
        self.assertEqual(second['classification'], scan.FILM)

    def test_folder(self):
        self.assertEqual(len(list(scan.inputs([str(self.root)]))), len(self.results))

    def test_mixed_and_still_windows(self):
        for first, expected, excluded in [('repeats', scan.MIXED, 0), ('still', scan.VIDEO, 1)]:
            with self.subTest(first=first):
                path = self.root / 'joined.mkv'
                scan.run(['ffmpeg', '-y', '-v', 'error', '-nostdin', '-threads', '1', '-filter_complex_threads', '1',
                          '-i', str(self.root / f'{first}.mkv'), '-i', str(self.root / 'video.mkv'),
                          '-filter_complex', '[0:v][1:v]concat=n=2:v=1:a=0', '-an',
                          '-fps_mode', 'passthrough', '-c:v', 'ffv1', '-threads', '1', str(path)], 30)
                args = scan.parser().parse_args(['--skip-ends', '0', '--seconds', '3', '--windows', '2', str(path)])
                result = scan.scan(str(path), args)
                self.assertNotIn('error', result)
                self.assertEqual(result['classification'], expected, json.dumps(result, indent=2))
                self.assertEqual(result['excluded_windows'], excluded)
                self.assertEqual(result['pattern_fractions'][scan.VIDEO], 1 if excluded else 0.5)
                path.unlink()

    def test_table_evidence(self):
        result = subprocess.run([sys.executable, '-I', scan.__file__, '--skip-ends', '0', '--windows', '1',
                                 '--seconds', '4', str(self.root / 'fields.mkv')],
                                capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('FIELD_ORDER', result.stdout)
        self.assertIn('interlaced_3_2', result.stdout)
        self.assertIn('rpic=', result.stdout)
        self.assertIn('PHASE@STABILITY', result.stdout)


if __name__ == '__main__':
    if not (shutil.which('ffmpeg') and shutil.which('ffprobe')):
        print('ffmpeg/ffprobe missing; synthetic video tests skipped', file=sys.stderr)
    unittest.main()
