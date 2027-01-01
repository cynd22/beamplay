#!/usr/bin/env python3
"""Replay cgo's C commands and fail on instruction or relocation changes.

Run from any directory:
  tools/objcode_compare.py BEFORE --log /tmp/go-build.log --out /tmp/proof
The log must come from `go build -a -p 1 -work -x ./internal/present ./internal/gpu`
with the intended compiler environment. BEFORE is a git revision; AFTER is the
worktree containing this script (not the caller's current directory). Identical
tracked BEFORE/AFTER trees are rejected, including a clean worktree at BEFORE.
native_kms.h is compiled through native.c, just as in cgo.
Strict comparison is the default: all function instructions (including NOPs),
relocations, and allocated data must match. Only libplacebo's embedded shim.c
source-line strings may change; each exception gets a per-function diff.
Requires Python pyelftools and GNU objdump. No GPU or display is used.
"""
import argparse
import difflib
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import tarfile

from elftools.elf.elffile import ELFFile


def run(argv, **kwargs):
    return subprocess.check_output(argv, **kwargs)


def functions(path):
    """Use symbol sizes to exclude inter-function padding, retaining all instructions.

    Only addresses are normalised: branches keep symbol+offset; relocations
    keep type, symbol identity and addend. Compiler-generated constant names
    are resolved to their bytes (and their relocations), never discarded.
    """
    with path.open('rb') as stream:
        elf = ELFFile(stream)
        sections = list(elf.iter_sections())
        symbols = list(elf.get_section_by_name('.symtab').iter_symbols())
        relocs = {}
        for section in sections:
            if section['sh_type'] == 'SHT_RELA':
                symtab = sections[section['sh_link']]
                relocs[section['sh_info']] = [
                    (r['r_offset'], r['r_info_type'], symtab.get_symbol(r['r_info_sym']), r['r_addend'])
                    for r in section.iter_relocations()]

        def target(section_index, offset):
            section = sections[section_index]
            candidates = [s for s in symbols if s['st_shndx'] == section_index
                          and s['st_info']['type'] in ('STT_FUNC', 'STT_OBJECT')
                          and s['st_value'] <= offset < s['st_value'] + s['st_size']]
            if candidates:
                s = min(candidates, key=lambda x: x['st_size'])
                return f"{s.name}+{offset - s['st_value']}"
            data = section.data()
            if 'str' in section.name:
                return repr(data[offset:data.index(b'\0', offset) + 1])
            constants = [s for s in symbols if s['st_shndx'] == section_index
                         and s.name.startswith('.LC') and s['st_value'] == offset]
            if constants:
                width = section['sh_entsize'] or 1
                return f'{section.name}:{data[offset:offset + width].hex()}'
            return f'{section.name}+{offset}'

        def relocation(kind, symbol, addend):
            # x86 PC-relative relocations address the next instruction, four
            # bytes after the relocation field. Keep any remaining addend.
            bias = 4 if kind in (2, 4) else 0
            if isinstance(symbol['st_shndx'], int) and (
                    symbol['st_info']['type'] == 'STT_SECTION' or symbol.name.startswith('.LC')):
                return f"{kind}:{target(symbol['st_shndx'], symbol['st_value'] + addend + bias)}"
            return f'{kind}:{symbol.name}:{addend}'

        raw = run(['objdump', '-drw', '--no-show-raw-insn', str(path)], text=True)
        result = {}
        for s in symbols:
            if s['st_info']['type'] != 'STT_FUNC' or not s['st_size']:
                continue
            start, end = s['st_value'], s['st_value'] + s['st_size']
            match = re.search(r'^([0-9a-f]+) <' + re.escape(s.name) + r'>:\n(.*?)(?=\n[0-9a-f]+ <|\Z)', raw, re.M | re.S)
            if not match:
                raise ValueError(f'no disassembly for {s.name}')
            instructions = []
            for line in match[2].splitlines():
                m = re.match(r'\s*([0-9a-f]+):\s+(.*)', line)
                if not m or not start <= int(m[1], 16) < end:
                    continue
                address = int(m[1], 16)
                instruction = m[2].split('\t')[0].split(' # ')[0].rstrip()
                instruction = re.sub(r'\b[0-9a-f]+ <([^>]+)>', r'<\1>', instruction)
                # For RIP operands the actual referenced identity is retained
                # below in the relocation record. No other immediate is masked.
                # objdump -w prints this instruction's relocations on its line.
                offsets = [int(x, 16) for x in re.findall(r'\b([0-9a-f]+): R_', line)]
                rr = [r for r in relocs.get(s['st_shndx'], []) if r[0] in offsets]
                if rr:
                    instruction = re.sub(r'-?0x[0-9a-f]+\(%rip\)', '<reloc>(%rip)', instruction)
                    # Calls with relocations contain a placeholder branch target.
                    if instruction.startswith(('call ', 'jmp ')):
                        instruction = re.sub(r'<[^>]+>', '<reloc>', instruction)
                elif '(%rip)' in instruction:
                    destination = re.search(r'#\s*([0-9a-f]+) <', m[2])
                    if not destination:
                        raise ValueError(f'unresolved RIP operand: {line}')
                    instruction = re.sub(r'-?0x[0-9a-f]+\(%rip\)',
                                         target(s['st_shndx'], int(destination[1], 16)) + '(%rip)',
                                         instruction)
                instructions.append(instruction)
                instructions.extend('reloc ' + relocation(kind, sym, add) for _, kind, sym, add in rr)
            result[s.name] = instructions
        return result


def alloc_sections(path):
    with path.open('rb') as stream:
        elf = ELFFile(stream)
        return {s.name: s.data()
                for s in elf.iter_sections() if s['sh_flags'] & 2}



def alloc_relocations(path):
    """Include data pointers, but exclude debug-only relocation records."""
    with path.open('rb') as stream:
        elf = ELFFile(stream)
        result = {}
        for section in elf.iter_sections():
            if section['sh_type'] not in ('SHT_REL', 'SHT_RELA'):
                continue
            if not elf.get_section(section['sh_info'])['sh_flags'] & 2:
                continue
            symbols = elf.get_section(section['sh_link'])
            records = []
            for relocation in section.iter_relocations():
                symbol = symbols.get_symbol(relocation['r_info_sym'])
                index = symbol['st_shndx']
                owner = elf.get_section(index).name if isinstance(index, int) else index
                records.append((relocation['r_offset'], relocation['r_info_type'],
                                symbol.name, owner, symbol['st_value'],
                                relocation.entry.get('r_addend')))
            result[section.name] = records
        return result


def comparison_root(before):
    """Find this script's checkout and reject a comparison with the same tree."""
    root = Path(run(['git', '-C', str(Path(__file__).resolve().parent),
                     'rev-parse', '--show-toplevel'], text=True).strip()).resolve()
    revision = run(['git', '-C', str(root), 'rev-parse', '--verify',
                    '--end-of-options', before + '^{tree}'], text=True).strip()
    # Compare the revision with tracked working files, including uncommitted
    # edits: BEFORE may legitimately be HEAD while the C edits are still dirty.
    status = subprocess.run(['git', '-C', str(root), 'diff', '--quiet',
                             '--no-ext-diff', revision, '--']).returncode
    if status == 0:
        raise ValueError('BEFORE and AFTER resolve to the same tracked tree; refusing self-comparison')
    if status != 1:
        raise subprocess.CalledProcessError(status, ['git', 'diff', '--quiet', revision])
    return root


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('before')
    parser.add_argument('--log', type=Path, required=True)
    parser.add_argument('--out', type=Path, required=True)
    parser.add_argument('--mode', choices=['strict'], default='strict',
                        help='strict: preserve all instructions, padding and allocated data')
    args = parser.parse_args()
    try:
        root = comparison_root(args.before)
    except ValueError as exc:
        parser.error(str(exc))
    out = args.out.resolve()
    out.mkdir(parents=True, exist_ok=True)
    archive = out / 'before.tar'
    archive.write_bytes(run(['git', '-C', str(root), 'archive', args.before]))
    before = out / 'before'
    before.mkdir(exist_ok=True)
    with tarfile.open(archive) as tar:
        tar.extractall(before, filter='data')
    log = args.log.read_text()
    work = re.search(r'^WORK=(.*)$', log, re.M)[1]
    commands = []
    statuses = []
    failed = False
    for pkg, filename in [('present', 'native.c'), ('gpu', 'shim.c')]:
        command = next(x for x in log.splitlines()
                       if re.search(r' -c ' + re.escape(filename) + '$', x))
        argv = shlex.split(command.replace('$WORK', work))
        env = dict(os.environ)
        while '=' in argv[0]:
            name, value = argv.pop(0).split('=', 1)
            env[name] = value
        objects = []
        for label, tree in [('before', before), ('after', root)]:
            package_dir = tree / 'beamplay' / 'internal' / pkg
            sources = sorted(package_dir.glob('*.c')) if filename == 'native.c' else [package_dir / filename]
            objects.append({})
            for source in sources:
                obj = out / f'{pkg}-{label}-{source.stem}.o'
                cmd = argv.copy()
                cmd[cmd.index('-o') + 1] = str(obj)
                cmd[cmd.index('-c') + 1] = source.name
                commands.append({'cwd': str(package_dir), 'argv': cmd,
                                 'CPATH': env.get('CPATH', '')})
                subprocess.run(cmd, cwd=package_dir, env=env, check=True)
                objects[-1][source.name] = obj
        # Keep object identity: local symbols may have the same names in
        # different translation units, and added/removed objects also matter.
        for source in sorted(objects[0].keys() | objects[1].keys()):
            if source not in objects[0] or source not in objects[1]:
                statuses.append(f'{pkg}/{source}: object added or removed: DIFFERS')
                failed = True
                continue
            old, new = [functions(group[source]) for group in objects]
            for name in sorted(old.keys() | new.keys()):
                same = name in old and name in new and old[name] == new[name]
                # libplacebo's pl_*_params macros embed source locations, even
                # though these sources do not explicitly mention __LINE__.
                line_only = (not same and args.mode == 'strict' and name in old and name in new
                             and [re.sub(r'shim\.c:\d+', 'shim.c:<line>', x) for x in old[name]]
                             == [re.sub(r'shim\.c:\d+', 'shim.c:<line>', x) for x in new[name]])
                statuses.append(f'{pkg}/{source}/{name}: {"identical" if same else "line constants only" if line_only else "DIFFERS"}')
                if not same:
                    failed |= not line_only
                    (out / f'{pkg}-{Path(source).stem}-{name}.diff').write_text('\n'.join(difflib.unified_diff(
                        old.get(name, []), new.get(name, []), fromfile='before', tofile='after')) + '\n')
            if args.mode == 'strict':
                a, b = objects[0][source], objects[1][source]
                old_sections, new_sections = alloc_sections(a), alloc_sections(b)
                normalise = lambda n, b: (re.sub(rb'shim\.c:\d+\x00', b'shim.c:<line>\x00', b)
                                          if pkg == 'gpu' and source == 'shim.c' and n.startswith('.rodata.str') else b)
                sections_same = (old_sections.keys() == new_sections.keys() and all(
                    normalise(n, old_sections[n]) == normalise(n, new_sections[n])
                    for n in old_sections))
                # This stronger check also preserves all addresses and relocation
                # names/addends. Only objdump's filename heading is excluded.
                dumps = [run(['objdump', '-dr', '--no-show-raw-insn', str(p)], text=True).splitlines()[2:]
                         for p in (a, b)]
                # Disassembly omits pointers and tables in data sections.
                relocations = [alloc_relocations(p) for p in (a, b)]
                same = sections_same and dumps[0] == dumps[1] and relocations[0] == relocations[1]
                raw_same = old_sections == new_sections
                result = ('identical' if raw_same else 'identical except listed source-line strings') if same else 'DIFFERS'
                statuses.append(f'{pkg}/{source}/allocated-sections-and-relocations: {result}')
                failed |= not same
    (out / 'commands.json').write_text(json.dumps(commands, indent=2) + '\n')
    (out / 'functions.txt').write_text('\n'.join(statuses) + '\n')
    print('\n'.join(statuses))
    print(f'Commands and per-function results: {out}')
    return int(failed)


if __name__ == '__main__':
    raise SystemExit(main())
