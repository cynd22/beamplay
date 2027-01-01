#!/usr/bin/env python3
"""Every public guide can be found, and every link in one works.

Run: python3 -I tools/test_docs_map.py (standard library only, no GPU).
Pages are followed by their links from the two front pages. It works in a
checkout and in an unpacked source archive. It does not fetch web links.
"""
import fnmatch
import html
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parents[2]
SUFFIX = '.md'
# Suffix left off on purpose: test_scoped_check.py takes a quoted page name as
# code that reads that page's content. This test only follows links.
INDEX = 'README' + SUFFIX
START = (INDEX, 'AGENTS' + SUFFIX)
PRIVATE_LIST = 'tools/export-private-paths.txt'
LINK = re.compile(r'\]\(\s*(<[^>\n]*>|(?:[^()\s]|\([^()\s]*\))*)(?:\s+(?:"[^"]*"|\'[^\']*\'))?\s*\)'
                  r'|^ {0,3}\[[^\]\n]+\]:[ \t]*(<[^>\n]*>|\S+)(?:[ \t]+(?:"[^"\n]*"|\'[^\'\n]*\'))?[ \t]*$'
                  r'|<(?:a|img)\b[^>]*?\b(?:href|src)="([^"]*)"', re.M)


def git_files(root, *extra):
    """Files git lists, or None when root is not the top of a checkout."""
    try:
        top = subprocess.run(['git', '-C', str(root), 'rev-parse', '--show-toplevel'],
                             capture_output=True, check=True).stdout
        if Path(os.fsdecode(top.rstrip(b'\n'))).resolve() != root.resolve():
            return None  # an archive unpacked inside some other checkout
        names = subprocess.run(['git', '-C', str(root), 'ls-files', '-z', *extra],
                               capture_output=True, check=True).stdout
    except (OSError, subprocess.CalledProcessError):
        return None
    return {os.fsdecode(n) for n in names.split(b'\0') if n and (root / os.fsdecode(n)).is_file()}


def walk_files(root):
    found = set()
    for folder, dirs, names in os.walk(root):
        dirs[:] = [d for d in dirs if d == '.github' or not d.startswith('.')]
        found.update((Path(folder) / n).relative_to(root).as_posix() for n in names)
    return found


def private_patterns(root):
    path = root / PRIVATE_LIST
    if not path.is_file():
        return []  # the public copy
    lines = (line.strip() for line in path.read_text().splitlines())
    return [line.rstrip('/') for line in lines if line and not line.startswith('#')]


def prose(text):
    """Blank out comments and code blocks, keeping line numbers."""
    def blank(match):
        return '\n' * match.group().count('\n')
    lines, fence = [], None
    for line in text.splitlines():
        mark = re.match(r'[ >]*(`{3,}|~{3,})(.*)', line)
        if fence:
            if mark and mark[1].startswith(fence) and not mark[2].strip():
                fence = None
            line = ''
        elif mark and not (mark[1][0] == '`' and '`' in mark[2]):
            fence, line = mark[1], ''
        lines.append(line)
    return re.sub(r'<!--.*?-->', blank, '\n'.join(lines), flags=re.S)


def links(text):
    """(line number, destination) of each link outside code."""
    text = re.sub(r'(?<!`)(`+)(?!`)((?:(?!\n\s*\n).)*?)(?<!`)\1(?!`)',
                  lambda m: '\n' * m.group().count('\n'), prose(text), flags=re.S)
    for match in LINK.finditer(text):
        target = next(g for g in match.groups() if g is not None)
        yield text.count('\n', 0, match.start()) + 1, html.unescape(target.strip('<>'))


def anchors(text):
    """Heading anchors as GitHub makes them, and explicit HTML ones."""
    text = prose(text)
    found, seen = set(re.findall(r'<\w+\b[^>]*?\b(?:id|name)="([^"]+)"', text)), {}
    for match in re.finditer(r'^ {0,3}#{1,6}[ \t]+(.+?)(?:[ \t]+#+)?[ \t]*$'
                             r'|^ {0,3}(\S.*)\n {0,3}(?:=+|-+)[ \t]*$', text, re.M):
        title = re.sub(r'!?\[([^\]]*)\]\([^)]*\)', r'\1', match[1] or match[2])
        title = html.unescape(re.sub(r'</?[a-zA-Z][^>]*>', '', title))
        slug = re.sub(r'[^\w\- ]', '', title.strip().lower()).replace(' ', '-')
        count = seen.get(slug, 0)
        seen[slug] = count + 1
        found.add(f'{slug}-{count}' if count else slug)
    return found


def check(root):
    """(problems, counts) for the public pages under root."""
    tracked = git_files(root)
    # A new file not yet added may be a link target; only tracked pages must be reached.
    files = (walk_files(root) if tracked is None else
             git_files(root, '--cached', '--others', '--exclude-standard'))
    if tracked is None:
        tracked = files
    patterns = private_patterns(root)
    private = {f for f in files for p in patterns if fnmatch.fnmatchcase(f, p) or f.startswith(p + '/')}
    public = files - private
    folders = {p.as_posix() for f in public for p in Path(f).parents}
    pages = {f for f in public & tracked if f.endswith(SUFFIX)}
    texts, headings, graph, problems, checked = {}, {}, {}, [], 0

    def text(page):
        if page not in texts:
            texts[page] = (root / page).read_text(encoding='utf-8', errors='replace')
        return texts[page]

    todo = sorted(pages)
    while todo:
        page = todo.pop()
        if page in graph:
            continue
        graph[page] = set()
        for line, link in links(text(page)):
            if re.match(r'[a-zA-Z][a-zA-Z0-9+.-]*:|//', link):
                continue
            checked += 1
            path, _, anchor = link.partition('#')
            path, anchor = unquote(path.partition('?')[0]), unquote(anchor)
            base = '' if path.startswith('/') else Path(page).parent.as_posix()
            target = os.path.normpath(os.path.join(base, path.lstrip('/'))) if path else page
            where = f'{page}:{line}: link to {link}'
            if target not in public and target not in folders:
                why = ('which is private and absent from the public copy; remove the link'
                       if target in private or any(f.startswith(target + '/') for f in private)
                       else 'which is not there; correct the path or remove the link')
                problems.append(f'{where}, {why}')
                continue
            if target in folders:  # a folder link shows that folder's index page
                target = os.path.normpath(os.path.join(target, INDEX))
            if target not in public or not target.endswith(SUFFIX):
                continue
            graph[page].add(target)
            todo.append(target)
            if anchor:
                if target not in headings:
                    headings[target] = anchors(text(target))
                if anchor not in headings[target]:
                    problems.append(f'{where}, but {target} has no heading for #{anchor}; '
                                    'use the heading as it is now')

    reached, todo = set(), [p for p in START if p in pages]
    while todo:
        page = todo.pop()
        if page not in reached:
            reached.add(page)
            todo.extend(graph[page])
    wanted = {p for p in pages if not p.startswith('.github/')}  # GitHub finds those itself
    for page in sorted(wanted - reached):
        problems.append(f'{page}: no chain of links leads here from {" or ".join(START)}; '
                        'add it to docs/' + INDEX + ' or to the guide whose reader needs it')
    return sorted(problems), {'pages': len(wanted), 'reached': len(wanted & reached), 'links': checked}


class DocsMap(unittest.TestCase):
    def test_public_docs_are_reachable_and_links_work(self):
        problems, counts = check(ROOT)
        print('Docs map: {reached} of {pages} public pages reached, {links} local links checked.'
              .format(**counts), flush=True)
        self.assertGreater(counts['pages'], 1, 'found no guides to check')
        if problems:
            self.fail(f'{len(problems)} documentation problem(s):\n' + '\n'.join(problems))


class Checker(unittest.TestCase):
    """The checker itself, on small made-up trees."""
    def tree(self, **pages):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        for name, text in {'README': '[g](docs/guide.md#a-b)', 'docs/guide': '# A `b`!', **pages}.items():
            path = root / (name if '.' in Path(name).name else name + SUFFIX)
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text)
        return root

    def problems(self, **pages):
        return check(self.tree(**pages))[0]

    def assert_one(self, problems, *parts):
        self.assertEqual(len(problems), 1, problems)
        for part in parts:
            self.assertIn(part, problems[0])

    def test_good_tree_passes_without_git(self):
        self.assertEqual(self.problems(), [])

    def test_broken_anchor(self):
        self.assert_one(self.problems(README='\n[g](docs/guide.md#a-c)'), 'README', ':2:', '#a-c')

    def test_missing_page(self):
        self.assert_one(self.problems(AGENTS='[x](gone.txt)'), 'AGENTS', 'gone.txt', 'not there')

    def test_orphans_linked_only_to_each_other(self):
        found = self.problems(**{'docs/one': '[two](two.md)', 'docs/two': '[one](one.md)'})
        self.assertEqual([p.split(':')[0] for p in found], ['docs/one' + SUFFIX, 'docs/two' + SUFFIX])
        self.assertIn('add it to docs/', found[0])

    def test_folder_link_reaches_its_index_and_what_that_lists(self):
        self.assertEqual(self.problems(AGENTS='[notes](notes)', **{
            'notes/README': '- [old](old.md)', 'notes/old': 'x'}), [])

    def test_templates_need_no_link(self):
        self.assertEqual(self.problems(**{'.github/pull_request_template': 'x'}), [])

    def test_private_pages_are_skipped_but_not_linkable(self):
        secret = {PRIVATE_LIST: '# why\nnotes\nlog-*' + SUFFIX + '\n', 'notes/a': '[x](gone)', 'log-1': 'x'}
        self.assertEqual(self.problems(**secret), [])
        self.assert_one(self.problems(AGENTS='[n](notes/a.md)', **secret), 'private')

    def test_code_is_not_a_link_and_repeated_headings_are_numbered(self):
        self.assertEqual(self.problems(AGENTS='`[x](no)`\n```\n[x](no)\n# T\n```\n# T\n# T\n[t](#t-1)'), [])
        self.assert_one(self.problems(AGENTS='```\n# T\n```\n[t](#t)'), '#t')

    def test_untracked_page_is_a_target_but_not_an_orphan(self):
        root = self.tree(AGENTS='[new](new.md)', new='x', report='x', ignored='x', **{'.gitignore': 'ignored*'})
        try:
            subprocess.run(['git', 'init', '-q', str(root)], check=True, capture_output=True)
        except FileNotFoundError:
            self.skipTest('git is not installed')
        subprocess.run(['git', '-C', str(root), 'add', 'AGENTS' + SUFFIX, INDEX, 'docs'], check=True)
        self.assertEqual(check(root)[0], [])


if __name__ == '__main__':
    unittest.main()
