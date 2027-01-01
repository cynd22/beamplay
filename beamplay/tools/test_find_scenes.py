#!/usr/bin/env python3
"""Tiny CPU-only fixtures: python3 -I beamplay/tools/test_find_scenes.py."""
import contextlib
import importlib.util
import io
import json
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location('find_scenes', Path(__file__).with_name('find_scenes.py'))
scan = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(scan)


class Rules(unittest.TestCase):
    def test_url_forwarded_and_timeout(self):
        source = 'sftp://host/a folder/film%201.mkv'
        with patch.object(scan.subprocess, 'run', side_effect=subprocess.TimeoutExpired('ffprobe', 0.1)) as run:
            with self.assertRaisesRegex(RuntimeError, 'timed out'):
                scan.probe(source, 0.1)
            self.assertEqual(run.call_args.args[0][-1], source)

    def test_commands_and_nonoverlap(self):
        source = "/tmp/film's $(literal).mkv"
        candidates = [dict(kind='dark-pan', file=source, start=t, duration=4, score=s)
                      for t, s in [(0, 0.7), (1, 0.9), (6, 0.8)]]
        chosen = scan.ranked(candidates, ['dark-pan'], 3)
        self.assertEqual([c['start'] for c in chosen], [1, 6])
        command = shlex.split(chosen[0]['command'])
        self.assertEqual(command[command.index('--clip') + 1], source)
        self.assertEqual(command[-1], 'decay')
        dialogue = dict(kind='dialogue', file=source, start=20, duration=3, seek_back=10)
        command = shlex.split(scan.playback(dialogue))
        self.assertEqual(command[command.index('--start') + 1], '10.000')
        self.assertEqual(command[-1], source)

    def test_passages_and_temporal_spread(self):
        def c(t, score, shot):
            return dict(kind='dark-pan', file='film.mkv', start=t, duration=4, score=score, shot=shot)
        candidates = [c(0, .8, 0), c(4, .9, 0), c(8, .85, 0),
                      c(30, .89, 1), c(300, .86, 2), c(500, .6, 3)]
        chosen = scan.ranked(candidates, ['dark-pan'], 3)
        self.assertEqual([c['start'] for c in chosen], [4, 300, 30])
        self.assertEqual(chosen[0]['passage_start'], 0)
        self.assertEqual(chosen[0]['passage_end'], 12)
        self.assertEqual(len(scan.ranked(candidates[:3], ['dark-pan'], 10)), 1)
        # A detected cut separates even touching qualifying stretches.
        self.assertEqual(len(scan.ranked([c(0,.8,0),c(4,.9,1)], ['dark-pan'], 10)), 2)

    def test_verification_has_regular_coverage_and_merges_seeds(self):
        self.assertEqual(scan.verification_regions([], 0, 250), [(0, 20), (120, 140), (240, 250)])
        seeds = [dict(start=12, duration=20), dict(start=128, duration=20)]
        self.assertEqual(scan.verification_regions(seeds, 0, 250), [(0, 32), (120, 148), (240, 250)])
        self.assertEqual(scan.verification_regions([], 100, 225), [(100, 120), (220, 225)])
        self.assertEqual(scan.verification_regions([], 100, 102), [])

    def test_readable_time_and_filename(self):
        self.assertEqual(scan.timestamp(4219.9), '1:10:19')
        self.assertEqual(scan.file_label('sftp://host/a%20folder/film.mkv'), 'film.mkv')

    def test_refuses_existing_output(self):
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp) / 'source.mkv'
            source.write_bytes(b'precious source')
            with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                scan.main(['--json', str(source), str(source)])
            self.assertEqual(source.read_bytes(), b'precious source')
            with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                scan.main(['--json', str(Path(temp) / 'new.json'), '--window-stats', str(source), str(source)])
            self.assertEqual(source.read_bytes(), b'precious source')

    def test_subtitle_seek_back_and_track_choice(self):
        args = scan.parser().parse_args(['x'])
        metadata = dict(start_time=100, subtitles=[
            dict(index=1, codec_name='hdmv_pgs_subtitle', disposition=dict(default=1)),
            dict(index=2, codec_name='subrip')])
        with patch.object(scan, 'run', return_value=b'1\n00:02:00,000 --> 00:02:03,000\nA line\n') as run:
            candidates, _ = scan.subtitle_candidates('x', metadata, args)
            self.assertEqual(candidates[0]['start'], 20)
            self.assertEqual(candidates[0]['seek_back'], 10)
            self.assertEqual(candidates[0]['metrics']['subtitle_track'], 1)
            self.assertIn('0:2', run.call_args.args[0])
        args.subtitle_track = 0
        self.assertIn('no text subtitle', scan.subtitle_candidates('x', metadata, args)[1])


@unittest.skipUnless(shutil.which('ffmpeg') and shutil.which('ffprobe'), 'ffmpeg/ffprobe missing')
class Clips(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory(prefix='find-scenes-')
        cls.root = Path(cls.temp.name)
        cls.args = scan.parser().parse_args(['x'])
        cls.args.kinds = list(scan.KINDS)
        cls.results = {}
        dark = "28+20*mod(X+N,48)/48+30*lt(mod(X+N,48),6)"
        static = dark.replace('X+N', 'X')
        colour = lambda a, b: f'if(lt(mod(X+N,64),32),{a},{b})'
        cases = {
            'dark': f"nullsrc=s=192x108:r=12:d=6,geq=lum='{dark}':cb=128:cr=128",
            'twos': f"nullsrc=s=192x108:r=3:d=6,geq=lum='{dark.replace('X+N', 'X+2*floor(N/2)')}':cb=128:cr=128",
            'threes': f"nullsrc=s=192x108:r=3:d=6,geq=lum='{dark.replace('X+N', 'X+3*floor(N/3)')}':cb=128:cr=128",
            'slow': f"nullsrc=s=192x108:r=12:d=6,geq=lum='{dark.replace('X+N', 'X+floor(N/6)')}':cb=128:cr=128",
            'still': f"nullsrc=s=192x108:r=12:d=6,geq=lum='{static}':cb=128:cr=128",
            'colour': "nullsrc=s=192x108:r=12:d=6,format=rgb24,geq=" +
                      f"r='{colour(230, 30)}':g='{colour(100, 70)}':b='{colour(20, 220)}'",
            'bright': "nullsrc=s=192x108:r=12:d=6,geq=lum='150+70*mod((X+N)*13+Y*29+mod((X+N)*Y,17)*7,71)/71':cb=128:cr=128",
            'cut': f"nullsrc=s=192x108:r=12:d=6,geq=lum='if(lt(N,36),{static},100+60*mod(Y,24)/24)':cb=128:cr=128",
            'letterbox': f"nullsrc=s=192x108:r=12:d=6,geq=lum='{dark}':cb=128:cr=128,pad=192:144:0:18:black",
            'reverse': "nullsrc=s=192x108:r=12:d=6,geq=lum='" + dark.replace('X+N', 'X+if(lt(N,36),N,72-N)') + "':cb=128:cr=128",
            'local': f"nullsrc=s=192x108:r=12:d=6,geq=lum='{static}+30*lt(abs(X-20-N),5)*lt(abs(Y-50),5)':cb=128:cr=128",
            'card': "color=c=black:s=192x108:r=12:d=6,drawbox=x=70:y=48:w=50:h=10:color=gray:t=2",
            'credits': "color=c=black:s=192x108:r=12:d=6,drawgrid=w=30:h=12:t=1:c=gray,scroll=vertical=0.01",
        }
        for name, source in cases.items():
            path = cls.root / f'{name}.mkv'
            scan.run(['ffmpeg', '-v', 'error', '-nostdin', '-threads', '1', '-filter_threads', '1',
                      '-f', 'lavfi', '-i', source, '-an', '-c:v', 'ffv1', '-threads', '1', str(path)], 20)
            metadata = scan.probe(str(path), 20)
            cls.results[name], _ = scan.visual_candidates(str(path), metadata, cls.args)
        cls.srt = cls.root / 'lines.srt'
        cls.srt.write_text('1\n00:00:01,500 --> 00:00:03,500\nFirst line\n\n'
                          '2\n00:00:04,750 --> 00:00:05,950\nSecond line\n', encoding='utf-8')
        cls.subbed = cls.root / 'dialogue.mkv'
        scan.run(['ffmpeg', '-v', 'error', '-nostdin', '-i', str(cls.root / 'dark.mkv'),
                  '-f', 'lavfi', '-i', 'sine=frequency=440:sample_rate=8000:duration=6',
                  '-i', str(cls.srt), '-map', '0:v', '-map', '1:a', '-map', '2:s',
                  '-c:v', 'copy', '-c:a', 'pcm_s16le', '-c:s', 'srt', str(cls.subbed)], 20)

    @classmethod
    def tearDownClass(cls):
        cls.temp.cleanup()

    def test_ranking(self):
        all_candidates = [c for candidates in self.results.values() for c in candidates]
        ranked = scan.ranked(all_candidates, scan.KINDS, 10)
        expected = {'slow': 'dark-pan', 'twos': 'dark-pan', 'threes': 'dark-pan', 'dark': 'dark-pan', 'still': 'dark-still', 'colour': 'saturated-pan',
                    'bright': 'bright-motion', 'letterbox': 'dark-pan'}
        for fixture, kind in expected.items():
            with self.subTest(fixture=fixture):
                candidates = [c for c in ranked if Path(c['file']).stem == fixture]
                self.assertIn(kind, [c['kind'] for c in candidates], json.dumps(self.results, indent=2))
                self.assertGreaterEqual(candidates[0]['start'], 0)
                self.assertLessEqual(candidates[0]['start'] + candidates[0]['duration'], 6.34)
        pans = {'dark-pan', 'saturated-pan', 'bright-motion'}
        for fixture in ('twos', 'threes'):
            self.assertTrue(any(c['metrics']['held_fraction'] > 0 for c in self.results[fixture]))
        self.assertFalse(any(c['kind'] in pans for c in self.results['cut']))
        self.assertFalse(any(c['kind'] in pans for c in self.results['reverse']))
        self.assertFalse(any(c['kind'] in pans for c in self.results['local']))
        self.assertEqual(self.results['card'], [])
        self.assertEqual(self.results['credits'], [])
        self.assertEqual({c['kind'] for c in self.results['still']}, {'dark-still'})
        self.assertEqual({c['kind'] for c in self.results['bright']}, {'bright-motion'})
        self.assertAlmostEqual(self.results['dark'][0]['metrics']['mean'],
                               self.results['letterbox'][0]['metrics']['mean'], delta=0.01)
        colours = next(c for c in ranked if c['kind'] == 'saturated-pan')['metrics']
        self.assertGreater(colours['orange'], scan.COLOUR_FRACTION)
        self.assertGreater(colours['blue'], scan.COLOUR_FRACTION)

    def test_coarse_seeking_and_verification(self):
        path = str(self.root / 'dark.mkv')
        metadata = scan.probe(path, 20)
        regions, count = scan.coarse_regions(path, metadata, self.args)
        self.assertGreater(count, 1)
        self.assertEqual(regions, [(0, 6)])
        args = scan.parser().parse_args(['x', '--start-seconds', '1', '--limit-seconds', '5'])
        args.kinds = list(scan.KINDS)
        regions, _ = scan.coarse_regions(path, metadata, args)
        self.assertEqual(regions, [(1, 6)])
        found, _ = scan.scan_region(path, metadata, args)
        self.assertTrue(found)
        self.assertEqual(found[0]['start'], 1)
        self.assertTrue(all(c['start'] + c['duration'] <= 6 for c in found))

    def test_two_tracks_and_flags(self):
        signs = self.root / 'signs.srt'
        signs.write_text('1\n00:00:00,000 --> 00:00:01,000\nSign\n')
        path = self.root / 'two-tracks.mkv'
        scan.run(['ffmpeg', '-v', 'error', '-nostdin', '-i', str(self.root / 'dark.mkv'),
                  '-i', str(signs), '-i', str(self.srt), '-map', '0:v', '-map', '1:s', '-map', '2:s',
                  '-c', 'copy', '-metadata:s:s:0', 'title=English Signs/Song',
                  '-metadata:s:s:1', 'title=English Subtitles', '-disposition:s:0', 'default+forced',
                  '-disposition:s:1', '0', str(path)], 20)
        metadata = scan.probe(str(path), 20)
        candidates, note = scan.subtitle_candidates(str(path), metadata, self.args)
        self.assertTrue(candidates)
        self.assertEqual({c['metrics']['subtitle_track'] for c in candidates}, {1})
        self.assertIn('2 cues, 2 lasting', note)
        # Without a title, actual cue evidence still beats the default flag.
        metadata['subtitles'][0]['tags'].pop('title')
        self.assertIn('text subtitle track 1', scan.subtitle_candidates(str(path), metadata, self.args)[1])
        args = scan.parser().parse_args(['x', '--subtitle-track', '0'])
        self.assertIn('text subtitle track 0', scan.subtitle_candidates(str(path), metadata, args)[1])
        # With identical evidence, default and non-forced flags break ties.
        metadata['subtitles'][0]['index'] = metadata['subtitles'][1]['index']
        self.assertIn('text subtitle track 0', scan.subtitle_candidates(str(path), metadata, self.args)[1])
        metadata['subtitles'][1]['disposition']['default'] = 1
        self.assertIn('text subtitle track 1', scan.subtitle_candidates(str(path), metadata, self.args)[1])
        metadata['subtitles'] = metadata['subtitles'][:1]
        metadata['subtitles'][0]['tags']['title'] = 'Signs'
        self.assertIn('text subtitle track 0', scan.subtitle_candidates(str(path), metadata, self.args)[1])

    def test_subtitle_times_and_origin(self):
        metadata = scan.probe(str(self.subbed), 20)
        candidates, note = scan.subtitle_candidates(str(self.subbed), metadata, self.args)
        self.assertIn('text subtitle track 0', note)
        self.assertEqual([c['text'] for c in candidates], ['First line', 'Second line'])
        self.assertAlmostEqual(candidates[0]['start'], 1.5, delta=0.05)
        self.assertAlmostEqual(candidates[1]['start'], 4.75, delta=0.05)
        self.assertEqual(candidates[0]['seek_back'], 0)
        self.assertAlmostEqual(candidates[0]['duration'], 2, delta=0.05)
        shifted = self.root / 'shifted.mkv'
        scan.run(['ffmpeg', '-v', 'error', '-nostdin', '-i', str(self.subbed), '-map', '0',
                  '-c', 'copy', '-output_ts_offset', '20', str(shifted)], 20)
        shifted_meta = scan.probe(str(shifted), 20)
        shifted_candidates, _ = scan.subtitle_candidates(str(shifted), shifted_meta, self.args)
        self.assertAlmostEqual(shifted_candidates[0]['start'], 1.5, delta=0.05)
        self.assertEqual(scan.subtitle_candidates(str(self.root / 'dark.mkv'),
                         scan.probe(str(self.root / 'dark.mkv'), 20), self.args)[1], 'no text subtitle track')

    def test_video_offset_is_relative_to_container_origin(self):
        delayed = self.root / 'delayed.mkv'
        scan.run(['ffmpeg', '-v', 'error', '-nostdin', '-itsoffset', '1', '-i', str(self.root / 'dark.mkv'),
                  '-f', 'lavfi', '-i', 'anullsrc=r=8000:cl=mono:d=6', '-map', '0:v', '-map', '1:a',
                  '-c:v', 'copy', '-c:a', 'pcm_s16le', str(delayed)], 20)
        metadata = scan.probe(str(delayed), 20)
        candidates, _ = scan.visual_candidates(str(delayed), metadata, self.args)
        self.assertTrue(candidates)
        self.assertAlmostEqual(candidates[0]['start'], 1, delta=1 / scan.FPS)

    def test_json_cli_and_copy_preserve_streams(self):
        output, clips = self.root / 'results.json', self.root / 'clips'
        completed = subprocess.run([sys.executable, '-I', str(Path(scan.__file__)), '--json', str(output),
                                    '--kinds', 'dialogue', '--top', '1', '--cut', str(clips), str(self.subbed)],
                                   capture_output=True, text=True, timeout=20)
        self.assertEqual(completed.returncode, 0, completed.stderr + completed.stdout)
        result = json.loads(output.read_text())
        chosen = result['candidates'][0]
        self.assertIn('NUMBERS', completed.stdout)
        self.assertIn('keyframe', completed.stdout)
        self.assertEqual(chosen['kind'], 'dialogue')
        self.assertNotIn('error', chosen['cut'])
        copied = json.loads(scan.run(['ffprobe', '-v', 'error', '-show_streams', '-of', 'json', chosen['cut']['file']], 20))
        self.assertEqual({s['codec_type'] for s in copied['streams']}, {'video', 'audio', 'subtitle'})
        original_bytes = self.subbed.read_bytes()
        # The same output path is refused, with no change to source or existing JSON.
        again = subprocess.run(completed.args, capture_output=True, timeout=20)
        self.assertNotEqual(again.returncode, 0)
        self.assertEqual(self.subbed.read_bytes(), original_bytes)

    def test_cli_continues_after_missing_input_and_hdr_warning(self):
        output = self.root / 'hdr-results.json'
        hdr = self.root / 'tagged-hdr.mkv'
        scan.run(['ffmpeg', '-v', 'error', '-nostdin', '-i', str(self.root / 'dark.mkv'),
                  '-c', 'copy', '-color_trc', 'smpte2084', str(hdr)], 20)
        completed = subprocess.run([sys.executable, '-I', str(Path(scan.__file__)), '--json', str(output),
                                    '--kinds', 'dark-pan', str(self.root / 'missing.mkv'), str(hdr)],
                                   capture_output=True, text=True, timeout=20)
        self.assertEqual(completed.returncode, 1, completed.stderr)
        result = json.loads(output.read_text())
        self.assertIn('error', result['files'][0])
        self.assertTrue(result['files'][1]['warnings'])
        self.assertIn('HDR PQ/HLG', completed.stdout)
        self.assertTrue(result['candidates'])


if __name__ == '__main__':
    unittest.main()
