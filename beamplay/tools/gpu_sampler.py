#!/usr/bin/env python3
"""Read-only amdgpu sampler for the frame suite (no root).

  python3 -I tools/gpu_sampler.py OUT.tsv [seconds=120] [interval_ms=50]

Rows: CLOCK_MONOTONIC ns (the presentation-feedback clock), current
SCLK/MCLK/FCLK, gpu_busy %, mem_busy %, CPU-visible VRAM MB. Each pp_dpm_*
read asks the SMU, so the interval stays at 50 ms; it is the same in every
suite run, so runs stay comparable.
"""
import glob, os, sys, time

out = sys.argv[1]
dur = float(sys.argv[2]) if len(sys.argv) > 2 else 120
iv = (float(sys.argv[3]) if len(sys.argv) > 3 else 50) / 1000
dev = next((d for d in glob.glob('/sys/class/drm/card*/device') if os.path.exists(d + '/pp_dpm_sclk')), None)
if dev is None:
    sys.exit('no amdgpu pp_dpm_sclk found')


def cur(name):
    try:
        for line in open(f'{dev}/{name}'):
            if '*' in line:
                return line.split(':', 1)[1].replace('*', '').strip().replace(' ', '').lower().removesuffix('mhz')
    except OSError:
        pass
    return ''


def rd(name):
    try:
        return open(f'{dev}/{name}').read().strip()
    except OSError:
        return ''


with open(out, 'w') as f:
    f.write('t_mono_ns\tsclk_mhz\tmclk_mhz\tfclk_mhz\tgpu_busy\tmem_busy\tvisvram_mb\n')
    end = time.monotonic() + dur
    while time.monotonic() < end:
        t = time.monotonic_ns()
        vis = rd('mem_info_vis_vram_used')
        vis = str(int(vis) >> 20) if vis else ''
        f.write('\t'.join([str(t), cur('pp_dpm_sclk'), cur('pp_dpm_mclk'), cur('pp_dpm_fclk'),
                           rd('gpu_busy_percent'), rd('mem_busy_percent'), vis]) + '\n')
        f.flush()
        time.sleep(max(0.0, iv - (time.monotonic_ns() - t) / 1e9))
