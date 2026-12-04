"""Maintainer-only publication to the project Wiki; no application Git writes."""
import datetime as dt
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unicodedata
import time
import urllib.request
import urllib.error

REMOTE = 'https://github.com/samcro1967/glance.wiki.git'
URL = 'https://github.com/samcro1967/glance/wiki/'
PLACEHOLDER = 'Replace this placeholder with the announcement body.'
RETURN = '[View all announcements](Announcements)'
HEADER = ['Published (UTC)', 'Title', 'Audience']
AUDIENCES = ('all', 'stable', 'dev')


def require(condition, message):
    if not condition:
        raise ValueError(message)


def slug_ok(slug):
    return len(slug) <= 96 and re.fullmatch(r'[a-z0-9]+(?:-[a-z0-9]+)*', slug)


def title_ok(title):
    return (0 < len(title) <= 240 and title == title.strip()
            and not any(c in '[]<>\\|' or unicodedata.category(c) in
                        ('Cc', 'Cf', 'Zl', 'Zp') for c in title))


def parse_index(raw):
    require(len(raw) <= 128 * 1024, 'Index exceeds size limit')
    lines = raw.decode('utf-8').splitlines(keepends=True)
    state = 0
    rows = {}
    end = None
    for i, line in enumerate(lines):
        s = line.strip()
        require(not s.startswith(('```', '~~~')) and '<!--' not in s and '-->' not in s,
                'Unsupported index markup')
        if '|' not in line:
            require(state != 1 and (state != 2 or not s), 'Malformed index table')
            if state == 2:
                state = 3
            continue
        require(state != 3 and s.startswith('|') and s.endswith('|')
                and not line.startswith(('    ', '\t')), 'Ambiguous index table')
        cells = [c.strip() for c in s[1:-1].split('|')]
        require(len(cells) == 3, 'Invalid table cells')
        if state == 0:
            require(cells == HEADER, 'Invalid index heading')
            state = 1
        elif state == 1:
            require(all(re.fullmatch(r':?-{3,}:?', c) for c in cells), 'Invalid separator')
            state = 2
            end = i + 1
        else:
            stamp, link, audience = cells
            m = re.fullmatch(r'\[([^\[\]]+)\]\(([^()]+)\)', link)
            require(m and title_ok(m[1]) and slug_ok(m[2]) and m[2] not in rows
                    and audience in AUDIENCES and len(rows) < 512, 'Invalid or duplicate row')
            require(re.fullmatch(r'[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,9})?(?:Z|\+00:00)', stamp), 'Invalid UTC timestamp')
            dt.datetime.fromisoformat(stamp.replace('Z', '+00:00'))
            rows[m[2]] = (i, stamp, m[1], audience)
            end = i + 1
    require(end is not None, 'Missing announcement table')
    return lines, rows, end


def run(*args, cwd=None):
    result = subprocess.run(args, cwd=cwd, capture_output=True, timeout=120)
    if result.returncode:
        raise ValueError(f'{args[0]} {args[1]} failed: {result.stderr.decode(errors="replace").strip()}')
    return result.stdout.decode().strip()


def regular(root, name):
    path = root / name
    require(path.is_file() and not path.is_symlink(), f'Missing or unsafe Wiki file: {name}')
    return path


def sidebar_edit(raw, slug, title, publish):
    lines = raw.decode('utf-8').splitlines(keepends=True)
    anchors = [i for i, line in enumerate(lines) if line.strip() == '- [Announcements](Announcements)']
    require(len(anchors) == 1, 'Expected one Announcements sidebar section')
    start = anchors[0] + 1
    end = start
    while end < len(lines) and lines[end].startswith('  - '):
        end += 1
    matches = [i for i, line in enumerate(lines) if re.search(r'\]\(' + re.escape(slug) + r'\)\s*$', line)]
    require(all(start <= i < end for i in matches) and len(matches) <= 1, 'Ambiguous sidebar link')
    if publish:
        require(not matches, 'Sidebar already contains announcement')
        if not lines[start-1].endswith('\n'):
            lines[start-1] += '\n'
        lines.insert(start, f'  - [{title}]({slug})\n')
    elif matches:
        del lines[matches[0]]
    return ''.join(lines).encode()


def operate(root, action, title='', slug='', audience='all', now=None):
    now = now or dt.datetime.now(dt.timezone.utc)
    index = regular(root, 'Announcements.md')
    lines, rows, end = parse_index(index.read_bytes())
    if action == 'list':
        for key, (_, stamp, name, target) in sorted(rows.items(), key=lambda item: item[1][1], reverse=True):
            print(f'{stamp}  {target:6}  {key}  {name}')
        return [], ''
    if action == 'new':
        require(title_ok(title), 'Invalid or missing TITLE')
        suffix = re.sub(r'[^a-z0-9]+', '-', unicodedata.normalize('NFKD', title).encode('ascii', 'ignore').decode().lower()).strip('-')
        require(suffix, 'TITLE must produce an ASCII slug')
        slug = now.strftime('%Y-%m-%d-') + suffix[:85].rstrip('-')
        name = slug + '.md'
        require(slug not in rows and not (root / name).exists() and not (root / name).is_symlink(), 'Announcement already exists')
        require(not run('git', 'log', '--all', '--format=%H', '--', name, cwd=root), 'Announcement identifier was previously used')
        (root / name).write_bytes(f'# {title}\n\n{PLACEHOLDER}\n\n{RETURN}\n'.encode())
        return [name], slug
    require(slug_ok(slug), 'Invalid or missing SLUG')
    require(audience in AUDIENCES, 'Invalid AUDIENCE')
    if action == 'publish' and slug in rows:
        require(rows[slug][3] == audience,
                f'Announcement already published with audience {rows[slug][3]}; requested {audience}')
        print('Announcement already in requested state; no changes.')
        return [], slug
    if action == 'withdraw' and slug not in rows:
        print('Announcement already in requested state; no changes.')
        return [], slug
    if action == 'publish':
        history = run('git', 'log', '--all', '--format=%H',
                      '--full-history', '--', 'Announcements.md', cwd=root)
        for revision in history.splitlines():
            previous = run('git', 'show', revision + ':Announcements.md', cwd=root)
            _, historical_rows, _ = parse_index(previous.encode())
            require(slug not in historical_rows,
                    'Announcement identifier was previously published and withdrawn')
    sidebar = regular(root, '_Sidebar.md')
    if action == 'publish':
        page = regular(root, slug + '.md').read_text(encoding='utf-8')
        heading, _, body = page.partition('\n')
        require(heading.startswith('# ') and title_ok(heading[2:]), 'Page must start with a valid title heading')
        title = heading[2:]
        require(PLACEHOLDER not in page and RETURN in body and body.replace(RETURN, '').strip(), 'Complete the draft body and retain its return link before publishing')
        stamp = now.strftime('%Y-%m-%dT%H:%M:%SZ')
        if not lines[end-1].endswith('\n'):
            lines[end-1] += '\n'
        lines.insert(end, f'| {stamp} | [{title}]({slug}) | {audience} |\n')
    else:
        page_to_delete = regular(root, slug + ".md")
        del lines[rows[slug][0]]
    replacement = ''.join(lines).encode()
    parse_index(replacement)
    navigation = sidebar_edit(sidebar.read_bytes(), slug, title, action == 'publish')
    index.write_bytes(replacement)
    sidebar.write_bytes(navigation)
    files = ["Announcements.md", "_Sidebar.md"]
    if action == "withdraw":
        page_to_delete.unlink()
        files.append(page_to_delete.name)
    return files, slug


def verify_public(root, files, slug):
    raw_url = "https://raw.githubusercontent.com/wiki/samcro1967/glance/"
    deleted_page = slug + ".md"
    withdrawing = deleted_page in files and not (root / deleted_page).exists()
    destinations = [(raw_url + name, (root / name).read_bytes())
                    for name in files if not withdrawing or name != deleted_page]
    if not withdrawing:
        destinations.append((URL + slug, None))
    last_error = None

    for attempt in range(6):
        try:
            for url, expected in destinations:
                request = urllib.request.Request(
                    url, headers={"Cache-Control": "no-cache",
                                  "User-Agent": "Glance-announcement-tool"})
                with urllib.request.urlopen(request, timeout=15) as response:
                    require(response.status == 200 and response.geturl() == url,
                            f"Unexpected public destination: {url}")
                    if expected is not None:
                        require(response.read(len(expected) + 1) == expected,
                                f"Public content not yet current: {url}")
            if withdrawing:
                deleted_url = raw_url + deleted_page
                request = urllib.request.Request(
                    deleted_url, headers={"Cache-Control": "no-cache",
                                          "User-Agent": "Glance-announcement-tool"})
                try:
                    with urllib.request.urlopen(request, timeout=15):
                        raise ValueError(f"Withdrawn page remains public: {deleted_url}")
                except urllib.error.HTTPError as error:
                    require(error.code == 404 and error.geturl() == deleted_url,
                            f"Unexpected deleted page response: {error}")
            return
        except (OSError, ValueError) as error:
            last_error = error
            if attempt < 5:
                time.sleep(10)

    raise ValueError(
        f"Wiki Git push succeeded, but public verification remains incomplete: "
        f"{last_error}. Inspect the public Wiki before retrying")


def workflow(action, title='', slug='', audience='all', remote=REMOTE, identity=None):
    if action == 'new':
        require(title_ok(title), 'Invalid or missing TITLE')
    elif action != 'list':
        require(slug_ok(slug), 'Invalid or missing SLUG')
        require(audience in AUDIENCES, 'Invalid AUDIENCE')
    with tempfile.TemporaryDirectory(prefix='glance-announcements-') as directory:
        root = Path(directory) / 'wiki'
        run('git', 'clone', '--', remote, str(root))
        files, slug = operate(root, action, title, slug, audience)
        if not files:
            return
        if identity is None:
            user = json.loads(run('gh', 'api', 'user'))
            identity = (user['login'], f"{user['id']}+{user['login']}@users.noreply.github.com")
        run('git', 'add', '--', *files, cwd=root)
        run('git', '-c', 'user.name=' + identity[0], '-c', 'user.email=' + identity[1],
            'commit', '-m', f'{action.capitalize()} announcement {slug}', cwd=root)
        head = run('git', 'rev-parse', 'HEAD', cwd=root)
        branch = run('git', 'symbolic-ref', 'HEAD', cwd=root)
        run('git', 'push', 'origin', f'HEAD:{branch}', cwd=root)
        remote_head = run('git', 'ls-remote', 'origin', branch, cwd=root).split()
        require(remote_head and remote_head[0] == head, 'Push completed but remote verification differs; inspect Wiki before retrying')
        if remote == REMOTE:
            verify_public(root, files, slug)
        destination = URL + ("Announcements" if action == "withdraw" else slug)
        print(f"{action.capitalize()} complete: {destination}")
        if action == 'new':
            print(f'Edit: {URL}{slug}/_edit\nPublish: make announcement-publish SLUG={slug}')


def main():
    try:
        require(len(sys.argv) == 2 and sys.argv[1] in ('new', 'publish', 'list', 'withdraw'), 'Unknown announcement operation')
        workflow(sys.argv[1], os.environ.get('TITLE', ''), os.environ.get('SLUG', ''), os.environ.get('AUDIENCE', 'all'))
    except (ValueError, OSError, subprocess.TimeoutExpired, KeyError) as error:
        print(f'Announcement operation failed: {error}. Inspect the Wiki before retrying; no force push was attempted.', file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
