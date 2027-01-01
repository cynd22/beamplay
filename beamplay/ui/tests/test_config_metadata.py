"""Metadata consumption, recorded pre-change controls, and the UI-policy boundary."""

import ast
import copy
import json
from pathlib import Path
import subprocess
import threading
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from helpers import HERE, UI_DIR, qapp, spin, tmpdir
from beamplay_ui import config_metadata as M
from beamplay_ui import ui_config_policy as P
from beamplay_ui.config_client import ConfigClient, ConfigController, Snapshot
from beamplay_ui.shader_editor import ShaderEditor
from beamplay_ui import custom_shaders as CS
from beamplay_ui import source_fixes as SF

ROOT = Path(UI_DIR) / 'beamplay_ui'
ROWS = json.loads((ROOT / 'config_keys_fallback.json').read_text())
BEFORE = json.loads((Path(HERE) / 'fixtures/ui_fields_before_metadata.json').read_text())
# Extend the recorded editor layout for the two added controls.
next(g[-1] for g in BEFORE['groups'] if g[0] == 'glass').extend([
    ['diffusion_radius', 'Diffusion radius', 'float',
     {'min': 0, 'max': 0.008, 'step': 0.0001, 'unit': '× height',
      'help': 'Width of the near glow. 0 keeps the original blur. Choose 0.001–0.008 of the visible tube height'}],
    ['spot_skirt', 'Spot skirt', 'float',
     {'min': 0, 'max': 0.1, 'step': 0.01, 'help': 'Share of spot light spread over a few panel pixels, 0–0.1'}],
])
# Pin only the added glass/emitter controls and the new kernel choice; all
# other recorded controls keep their pre-migration expectations.
glass_fields = next(g[-1] for g in BEFORE['groups'] if g[0] == 'glass')
kernel_index = next(i for i, f in enumerate(glass_fields) if f[0] == 'halation_kernel')
glass_fields[kernel_index][-1].update(
    options=['gauss', 'ring', 'disc', 'glass'],
    help='gauss = a blob, ring = coated glass (annulus + near haze), disc = plain glass, glass = a ring sized from the glass thickness below',
)
glass_fields[kernel_index + 1:kernel_index + 1] = [
    ['glass_thickness_mm', 'Glass thickness', 'float',
     {'min': 1, 'max': 40, 'step': 0.5, 'unit': 'mm',
      'help': 'With the glass kernel, thicker simulated faceplate glass puts the halo ring further out (1–40 mm)'}],
    ['glass_panel_width_mm', 'Panel width', 'float',
     {'min': 200, 'max': 3000, 'step': 1, 'unit': 'mm',
      'help': "With the glass kernel, your display's active width excluding the bezel sets the halo's scale (200–3000 mm)"}],
]
next(g[-1] for g in BEFORE['groups'] if g[0] == 'colour').extend([
    ['emitter_layout', 'Emitter offsets', 'bool',
     {'help': 'Experimental: place each colour within a panel pixel using the offsets below when scanlines are drawn; off keeps the ordinary picture'}],
    ['emitter_r_x', 'Red emitter X', 'float',
     {'min': -0.5, 'max': 0.5, 'step': 0.01, 'unit': 'panel px',
      'help': 'Red emitter offset from the pixel centre, −0.5 to 0.5; right is positive'}],
    ['emitter_g_x', 'Green emitter X', 'float',
     {'min': -0.5, 'max': 0.5, 'step': 0.01, 'unit': 'panel px',
      'help': 'Green emitter offset from the pixel centre, −0.5 to 0.5; right is positive'}],
    ['emitter_b_x', 'Blue emitter X', 'float',
     {'min': -0.5, 'max': 0.5, 'step': 0.01, 'unit': 'panel px',
      'help': 'Blue emitter offset from the pixel centre, −0.5 to 0.5; right is positive'}],
    ['emitter_r_y', 'Red emitter Y', 'float',
     {'min': -0.5, 'max': 0.5, 'step': 0.01, 'unit': 'panel px',
      'help': 'Red emitter offset from the pixel centre, −0.5 to 0.5; down is positive'}],
    ['emitter_g_y', 'Green emitter Y', 'float',
     {'min': -0.5, 'max': 0.5, 'step': 0.01, 'unit': 'panel px',
      'help': 'Green emitter offset from the pixel centre, −0.5 to 0.5; down is positive'}],
    ['emitter_b_y', 'Blue emitter Y', 'float',
     {'min': -0.5, 'max': 0.5, 'step': 0.01, 'unit': 'panel px',
      'help': 'Blue emitter offset from the pixel centre, −0.5 to 0.5; down is positive'}],
])


def completed(obj, code=0):
    return SimpleNamespace(returncode=code, stdout=json.dumps(obj), stderr='')


def schema_with(**changes):
    rows = copy.deepcopy(ROWS)
    for name, fields in changes.items():
        next(r for r in rows if r['name'] == name).update(fields)
    return rows


def cached(rows):
    cache = M.MetadataCache()
    with patch.object(M.subprocess, 'run', return_value=completed(rows)):
        cache.load('player')
    return cache


class RecordedControls(unittest.TestCase):
    def test_every_settings_and_editor_field_matches_recorded_code(self):
        # Controls were captured before the metadata migration; user/dropped
        # lists also include user keys added since then.
        # Exact extra dictionaries pin limits, steps, options, help and permissions.
        # The editor's groups now come from the feature files (the player's
        # metadata); its per-key fields are still pinned, in the old order.
        editor_fields = [f for g in BEFORE['groups'] for f in g[-1]]
        for layout, old in ((P.SECTIONS, BEFORE['sections']), ([(P.FIELDS,)], [(editor_fields,)])):
            self.assertEqual(len(layout), len(old))
            for group, was in zip(layout, old):
                self.assertEqual(list(group[:-1]), list(was[:-1]))
                for field, before in zip(group[-1], was[-1]):
                    key, label, kind, extra = field
                    with self.subTest(key=key):
                        self.assertEqual([key, label, kind], before[:3])
                        self.assertEqual(M.FALLBACK.field(key, kind, extra), before[-1])
                self.assertEqual(len(group[-1]), len(was[-1]))
        self.assertEqual(M.FALLBACK.source_ranges(), {k: tuple(v) for k,v in BEFORE['custom_ranges'].items()})
        for kind in ('deband', 'deflicker'):
            for strength, numbers in BEFORE[kind].items():
                with self.subTest(kind=kind, strength=strength):
                    self.assertEqual(M.FALLBACK.source_numbers(kind, strength), numbers)
        self.assertEqual(list(M.FALLBACK.class_keys('user')), BEFORE['user_keys'])
        self.assertEqual(list(CS.dropped_keys()), BEFORE['dropped'])
        source = SimpleNamespace(metadata=M.FALLBACK)
        self.assertEqual(SF.SourceController._custom_fields(source), BEFORE['source_fields'])
        self.assertEqual(P.SOURCE_STRENGTH_HELP, BEFORE['source_strength_help'])
        self.assertEqual(json.loads(json.dumps(P.STEP_SPECS)), BEFORE['step_specs'])
        self.assertEqual({name: M.FALLBACK.key(name).default for name in BEFORE['defaults']}, BEFORE['defaults'])

    def test_deliberate_differences_are_exhaustively_named_and_pinned(self):
        self.assertEqual(P.EDITOR_MINIMUMS, {'white_nits': 1, 'gain': 0.01, 'beam_sigma': 0.01})
        self.assertEqual(P.SOURCE_MINIMUMS, {'deflicker': 0.05})
        self.assertEqual(P.NORMAL_DEFLICKER, {'deflicker': 0.8})
        self.assertEqual(P.CHOICE_ORDER, {'pq_mapping': ('absolute', 'relative')})
        self.assertEqual(P.NEVER_COPIED, {'beam'})
        fields = {k: (kind, extra) for k, _l, kind, extra in P.FIELDS}
        differences = {k for k, (kind, _extra) in fields.items()
                       if kind != {'string': 'text'}.get(M.FALLBACK.key(k).kind, M.FALLBACK.key(k).kind)}
        self.assertEqual(differences, {'mask_size', 'damper_wires'})
        self.assertEqual(fields['mask_size'][0], 'int')
        self.assertEqual(fields['damper_wires'][0], 'enum')
        # All light/strong recipe differences have a baseline assertion above.
        for key, value in P.NORMAL_DEFLICKER.items():
            self.assertNotEqual(value, M.FALLBACK.key(key).default)
        for name in P.EDITOR_MINIMUMS:
            with self.subTest(name=name):
                old = next(f for g in BEFORE['groups'] for f in g[-1] if f[0] == name)
                self.assertEqual(P.EDITOR_MINIMUMS[name], old[-1]['min'])

    def test_new_picture_controls_follow_their_own_features(self):
        qapp()
        editor = ShaderEditor(lambda: 'player', sync=True, metadata=cached(ROWS))
        try:
            defaults = M.FALLBACK.defaults(M.FALLBACK.keys)
            editor._snap = Snapshot(values=defaults, defaults=defaults)
            editor._loaded = True
            groups = {g['title']: {f['key']: f for f in g['fields']} for g in editor._groups()}
            expected = {
                'Glass diffusion': {'diffusion_radius'},
                'Spot skirt': {'spot_skirt'},
                'Glass-thickness halo': {'glass_thickness_mm', 'glass_panel_width_mm'},
                'Panel emitter offsets': {'emitter_layout', 'emitter_r_x', 'emitter_g_x',
                                          'emitter_b_x', 'emitter_r_y', 'emitter_g_y', 'emitter_b_y'},
            }
            for title, keys in expected.items():
                with self.subTest(feature=title):
                    self.assertTrue(keys <= groups[title].keys())
                    self.assertTrue(all(not groups[title][k]['readonly'] for k in keys))
        finally:
            editor.shutdown()

    def test_controller_construction_uses_resolved_metadata(self):
        qapp()
        cache = cached(ROWS)
        cfg = ConfigController(lambda: 'player', sync=True, metadata=cache)
        editor = ShaderEditor(lambda: 'player', sync=True, metadata=cache)
        try:
            defaults = M.FALLBACK.defaults(M.FALLBACK.keys)
            for controller in (cfg, editor):
                controller._snap = Snapshot(values=defaults, defaults=defaults,
                                            user_keys=cache.class_keys('user'), live_keys=cache.class_keys('live'))
                controller._loaded = True
            editor._set = set(defaults)
            for sid, _title, fields in BEFORE['sections']:
                self.assertEqual(cfg.fields(sid), [dict(f[-1], key=f[0], label=f[1], kind=f[2]) for f in fields])
            groups = editor._groups()
            self.assertNotIn('other', [g['id'] for g in groups], 'every look key has a feature group')
            shown = {f['key']: f for g in groups for f in g['fields']}
            before = [f for g in BEFORE['groups'] for f in g[-1]]
            self.assertEqual(set(shown), {f[0] for f in before}, 'the same fields as before, regrouped')
            for old in before:
                actual = shown[old[0]]
                with self.subTest(key=old[0]):
                    expected = dict(old[-1], key=old[0], label=old[1], kind=old[2],
                                    readonly=bool(old[-1].get('readonly')),
                                    restart=not old[-1].get('readonly') and old[0] not in cache.class_keys('live'))
                    expected.pop('source', None)
                    self.assertEqual(actual, expected)
        finally:
            cfg.shutdown()
            editor.shutdown()


class Cache(unittest.TestCase):
    def test_success_once_shared_across_clients_and_binary_change(self):
        cache = M.MetadataCache()
        rows = schema_with(volume={'max': 0.9, 'default': 0.6123456789}, subtitle_style={'allowed':['file','fansub90s','new']})
        calls = []
        def run(args, **kw):
            calls.append(args)
            if args[-2:] == ['keys', '--json']:
                self.assertEqual(args[-3:], ['config', 'keys', '--json'])
                return completed(rows)
            return completed({'values': {'volume':'0.8', 'subtitle_style':'"file"'}, 'defaults': {'volume':'1'}})
        with patch.object(M.subprocess, 'run', side_effect=run):
            for _ in range(3):
                snap = ConfigClient(['python', 'player'], metadata=cache).get('/tmp/unused')
            self.assertEqual(sum('keys' in args for args in calls), 1)
            cache.load('other-player')
            cache.load(['python', 'player'])
            self.assertEqual(sum('keys' in args for args in calls), 2)
        self.assertEqual(snap.defaults['volume'], '0.6123456789')
        self.assertEqual(cache.field('volume', 'float', {'step':0.05}), {'min':0,'max':0.9,'step':0.05})
        self.assertEqual(cache.field('subtitle_style', 'enum', {})['options'], ['file','fansub90s','new'])
        self.assertTrue(cache.remote)

    def test_failures_and_malformed_tables_fall_back_once(self):
        invalid = [None, {}, [], [{}], [ROWS[0], ROWS[0]], schema_with(gain={'max': '1'}),
                   schema_with(gain={'default': True}), schema_with(gain={'min':2}),
                   schema_with(gain={'live':'yes'}), schema_with(mask_type={'allowed':[]}),
                   schema_with(gain={'min':float('nan')}), schema_with(gain={'default': None}),
                   schema_with(gain={'max':10**400}), schema_with(deflicker={'min':None})]
        outcomes = [completed(v) for v in invalid]
        outcomes += [SimpleNamespace(returncode=0, stdout='{bad json', stderr=''), completed(ROWS, 2),
                     FileNotFoundError(), subprocess.TimeoutExpired('player', 0.01), OSError('no')]
        for result in outcomes:
            with self.subTest(result=str(result)[:100]):
                cache = M.MetadataCache()
                kw = {'side_effect':result} if isinstance(result, Exception) else {'return_value':result}
                with patch.object(M.subprocess, 'run', **kw) as run:
                    cache.load('old-or-broken')
                    cache.load('old-or-broken')
                self.assertEqual(run.call_count, 1)
                self.assertFalse(cache.remote)
                self.assertIs(cache.keys, M.FALLBACK.keys)

    def test_partial_older_table_keeps_missing_controls(self):
        cache = cached([ROWS[0]])
        self.assertEqual(cache.source_ranges(), M.FALLBACK.source_ranges())
        self.assertEqual(cache.key('white_nits'), M.FALLBACK.key('white_nits'))

    def test_immutable_and_no_qt_dependency(self):
        with self.assertRaises(TypeError):
            M.FALLBACK.keys['gain'] = None
        with self.assertRaises(AttributeError):
            M.FALLBACK.key('gain').maximum = 2
        self.assertNotIn('PySide', (ROOT/'config_metadata.py').read_text())

    def test_startup_command_runs_in_config_worker_and_snapshot_stays_plain(self):
        qapp()
        main_thread = threading.get_ident()
        seen = []
        def binary():
            self.assertEqual(threading.get_ident(), main_thread)
            return 'worker-player'
        def run(args, **kw):
            seen.append(threading.get_ident())
            return completed(ROWS if 'keys' in args else {'values': {'volume':'1'}})
        cfg = ConfigController(binary, user_config=Path(tmpdir())/'config.toml')
        try:
            with patch.object(M.subprocess, 'run', side_effect=run):
                cfg.reload()
                self.assertTrue(spin(lambda: cfg.loaded))
                cfg.reload()
                self.assertTrue(spin(lambda: not cfg.loading))
            self.assertTrue(seen)
            self.assertNotIn(main_thread, seen)
            self.assertEqual(cfg.defaultRaw('volume'), '1')
            self.assertEqual(cfg.snapshot.live_keys, list(cfg.metadata.class_keys('live')))
        finally:
            cfg.shutdown()

    def test_new_classes_drive_pages_editor_copy_and_source(self):
        rows = schema_with(gain={'user':True,'look':False,'live':False},
                           deband_threshold={'max':200,'default':50},
                           beam_bloom={'source':True})
        cache = cached(rows)
        cli = ConfigClient('player', metadata=cache)
        snap = cli._snapshot({'values':{'gain':'1','deband_threshold':'48'}, 'user_keys':[], 'live_keys':[]})
        self.assertTrue(snap.is_user('gain'))
        self.assertNotIn('gain', snap.live_keys)
        self.assertIn('gain', CS.dropped_keys(cache))
        text = 'gain = 0.5\nwhite_nits = 120\ndeband_threshold = 40\n'
        self.assertEqual(CS.shader_text(text, metadata=cache), 'white_nits = 120\ndeband_threshold = 40\n')
        self.assertEqual(cache.source_ranges()['deband_threshold'], (0,200,False))
        self.assertEqual(SF.numbers('deband','normal',{},cache)['deband_threshold'], 50)
        self.assertEqual(SF.numbers('deband','custom',{},cache)['deband_threshold'], 50)
        self.assertEqual(SF.numbers('deband','custom',{'deband_threshold':70},cache)['deband_threshold'],70)
        self.assertIn('beam_bloom', SF.player_fields({}, {}, cache))
        self.assertFalse(SF._valid_number('deband_threshold', 201, cache))
        self.assertEqual(SF.numbers('deflicker','normal',{},cache)['deflicker'],0.8)
        without = cached(schema_with(deband_threshold={'source':False}))
        self.assertNotIn('deband_threshold', without.source_ranges())
        self.assertNotIn('deband_threshold', SF.numbers('deband','normal',{},without))
        self.assertNotIn('deband_threshold', SF.numbers('deband','custom',{},without))

    def test_source_controller_uses_shared_ranges_defaults_and_database_values(self):
        from beamplay_ui.backend import Backend
        from beamplay_ui.db import Library
        from beamplay_ui.extras import Extras
        from test_overlay import StubSession
        qapp()
        library = Library(Path(tmpdir())/'library.db')
        backend = Backend(library, binary='player', session_factory=lambda _b: StubSession())
        extras = Extras(backend, config_sync=True)
        try:
            rows = schema_with(deband_threshold={'default':55,'max':180})
            values = M.FALLBACK.defaults(M.FALLBACK.keys)
            with patch.object(M.subprocess, 'run', side_effect=lambda args, **kw:
                              completed(rows if 'keys' in args else {'values':values})):
                extras.config.reload()
            src = extras.source
            self.assertIs(src.metadata, extras.config.metadata)
            self.assertIs(src.metadata, extras.shaderEditor.metadata)
            self.assertEqual(src.customNumbers['deband_threshold'], '55')
            self.assertEqual(src.setCustom('deband_threshold','181'), '0 to 180')
            self.assertEqual(src.setCustom('deband_threshold','75'), '')
            self.assertEqual(src.customNumbers['deband_threshold'], '75')
            self.assertEqual(src.setCustom('deflicker','0'), '0.05 to 1')
            self.assertEqual(src.customNumbers['deflicker'], '0.8')
            hints = {f['key']:f['unit'] for f in src.customFields}
            self.assertEqual(hints['deband_threshold'], '0-180')
            self.assertEqual(hints['deflicker'], '0.05-1')
            # Values already saved in library.db continue to override normal defaults.
            self.assertEqual(SF.numbers('deband','custom',src.custom(),src.metadata)['deband_threshold'],75)
        finally:
            extras.shutdown()
            backend.shutdown()
            library.close()


# Recognise the field/range declaration forms used by the UI, rather than
# matching numbers in help prose, timings, colours or layout pixel sizes.
def numeric_range_declarations(source):
    bad = []
    for node in ast.walk(ast.parse(source)):
        if isinstance(node, (ast.Tuple, ast.List)) and node.elts:
            first = node.elts[0]
            if isinstance(first, ast.Constant) and first.value in M.FALLBACK.keys:
                # (key, label, kind, {min/max}) or (key, label, ..., lo, hi).
                tail = node.elts[1:]
                literals = [n for n in tail if isinstance(n, (ast.Constant, ast.UnaryOp))
                            and any(type(c.value) in (int,float) for c in ast.walk(n) if isinstance(c,ast.Constant))]
                bound = any(isinstance(n,ast.Constant) and n.value in ('min','max','minimum','maximum')
                            for e in tail for n in ast.walk(e))
                bound |= any(isinstance(n,ast.keyword) and n.arg in ('min','max','minimum','maximum')
                             for e in tail for n in ast.walk(e))
                if bound or len(literals) >= 2:
                    bad.append(node.lineno)
        if isinstance(node, ast.Call):
            key_args = [kw.value for kw in node.keywords if kw.arg in ('key', 'name')]
            if any(isinstance(v,ast.Constant) and v.value in M.FALLBACK.keys for v in key_args):
                if any(kw.arg in ('min','max','minimum','maximum') and
                       any(type(n.value) in (int,float) for n in ast.walk(kw.value) if isinstance(n,ast.Constant))
                       for kw in node.keywords):
                    bad.append(node.lineno)
        if isinstance(node,ast.Dict):
            for key,value in zip(node.keys,node.values):
                if isinstance(key,ast.Constant) and key.value in M.FALLBACK.keys:
                    if isinstance(value,(ast.Tuple,ast.List)) and sum(type(n.value) in (int,float)
                            for n in ast.walk(value) if isinstance(n,ast.Constant)) >= 2:
                        bad.append(node.lineno)
                    if isinstance(value,ast.Dict) and any(isinstance(k,ast.Constant) and k.value in ('min','max') for k in value.keys):
                        bad.append(node.lineno)
    return bad


class Boundary(unittest.TestCase):
    def test_no_ui_numeric_range_declarations_outside_named_policy(self):
        for path in ROOT.rglob('*.py'):
            if path.name == 'ui_config_policy.py':
                continue
            with self.subTest(path=path.name):
                self.assertEqual(numeric_range_declarations(path.read_text()), [])
        # QML field models must also get numeric limits from the controller.
        import re
        for path in (ROOT/'qml').rglob('*.qml'):
            for obj in re.findall(r'\{[^{}]*\}', path.read_text()):
                if re.search(r'key\s*:\s*["\'](?:'+'|'.join(re.escape(k) for k in M.FALLBACK.keys)+r')["\']',obj):
                    self.assertNotRegex(obj, r'\b(?:min|max|from|to)\s*:\s*-?\d')

    def test_guard_detects_common_accidental_copies(self):
        for text in ('FIELDS = [("gain", "Gain", "float", dict(min=0, max=1))]',
                     'FIELDS = [("gain", "Gain", "float", {"min": 0, "max": 1})]',
                     'RANGES = {"gain": (0, 1, False)}',
                     'RANGES = {"gain": {"min":0,"max":1}}',
                     'FIELDS = [("volume", "Volume", "", 0, 1)]',
                     'field(key="gain", min=0, max=1)'):
            with self.subTest(text=text):
                self.assertTrue(numeric_range_declarations(text))


if __name__ == '__main__':
    unittest.main()
