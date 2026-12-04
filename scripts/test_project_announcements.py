import json
import os
import subprocess
import sys
import contextlib
import datetime as dt
import io
from pathlib import Path
import tempfile
import unittest
from unittest.mock import MagicMock, patch

import project_announcements as tool


class PublishingTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name) / 'wiki'
        self.root.mkdir()
        self.remote = str(Path(self.temp.name) / 'remote.git')
        tool.run('git', 'init', '--bare', self.remote)
        tool.run('git', 'init', cwd=self.root)
        tool.run('git', 'config', 'user.name', 'Test', cwd=self.root)
        tool.run('git', 'config', 'user.email', 'test@example.invalid', cwd=self.root)
        self.index = self.root / 'Announcements.md'
        self.sidebar = self.root / '_Sidebar.md'
        self.index.write_text('# Notices\n\n| Published (UTC) | Title | Audience |\n| --- | --- | --- |\n| 2026-12-03T22:00:00Z | [Welcome](welcome) | all |\n')
        self.sidebar.write_text('- [Home](Home)\n- [Announcements](Announcements)\n  - [Welcome](welcome)\n- [Other](Other)\n')
        (self.root / 'welcome.md').write_text('Welcome\n')
        self.commit()
        tool.run('git', 'remote', 'add', 'origin', self.remote, cwd=self.root)
        tool.run('git', 'push', 'origin', 'HEAD', cwd=self.root)
        self.now = dt.datetime(2026, 12, 4, tzinfo=dt.timezone.utc)

    def commit(self):
        tool.run('git', 'add', '.', cwd=self.root)
        tool.run('git', 'commit', '-m', 'Fixture', cwd=self.root)

    def draft(self):
        return tool.operate(self.root, 'new', title='New – notice', now=self.now)[1]

    def complete(self, slug):
        (self.root / (slug + '.md')).write_text('# New notice\n\nBody.\n\n' + tool.RETURN + '\n')

    def test_lifecycle(self):
        before = self.index.read_bytes(), self.sidebar.read_bytes()
        slug = self.draft()
        self.assertEqual(slug, '2026-12-04-new-notice')
        self.assertEqual(before, (self.index.read_bytes(), self.sidebar.read_bytes()))
        with self.assertRaises(ValueError):
            tool.operate(self.root, 'publish', slug=slug)
        self.complete(slug)
        tool.operate(self.root, 'publish', slug=slug, audience='dev', now=self.now)
        self.assertIn('| dev |', self.index.read_text())
        self.assertIn('  - [New notice](' + slug + ')\n  - [Welcome]', self.sidebar.read_text())
        published = self.index.read_bytes()
        self.assertEqual(tool.operate(self.root, 'publish', slug=slug, audience='dev')[0], [])
        with self.assertRaisesRegex(ValueError, 'already published with audience'):
            tool.operate(self.root, 'publish', slug=slug, audience='stable')
        self.assertEqual(published, self.index.read_bytes())
        self.commit()
        tool.operate(self.root, 'withdraw', slug=slug)
        self.commit()
        with self.assertRaisesRegex(ValueError, 'previously published and withdrawn'):
            tool.operate(self.root, 'publish', slug=slug)
        self.assertEqual(before, (self.index.read_bytes(), self.sidebar.read_bytes()))
        self.assertFalse((self.root / (slug + ".md")).exists())
        self.assertTrue(tool.run("git", "log", "--all", "--format=%H",
                                 "--", slug + ".md", cwd=self.root))
        self.assertEqual(tool.operate(self.root, 'withdraw', slug=slug)[0], [])
        with self.assertRaises(ValueError):
            self.draft()

    def test_withdraw_last_announcement(self):
        files, slug = tool.operate(self.root, "withdraw", slug="welcome")
        self.assertEqual(set(files), {"Announcements.md", "_Sidebar.md", "welcome.md"})
        self.assertFalse((self.root / "welcome.md").exists())
        self.assertEqual(tool.parse_index(self.index.read_bytes())[1], {})
        self.assertEqual(self.sidebar.read_text(),
                         "- [Home](Home)\n- [Announcements](Announcements)\n- [Other](Other)\n")
        with contextlib.redirect_stdout(io.StringIO()) as output:
            tool.operate(self.root, "list")
        self.assertEqual(output.getvalue(), "")
        self.assertEqual(tool.operate(self.root, "withdraw", slug=slug)[0], [])

    def test_withdraw_preserves_unpublished_draft(self):
        slug = self.draft()
        page = self.root / (slug + ".md")
        before = page.read_bytes()
        self.assertEqual(tool.operate(self.root, "withdraw", slug=slug)[0], [])
        self.assertEqual(page.read_bytes(), before)

    def test_withdraw_rejects_unsafe_page(self):
        page = self.root / "welcome.md"
        page.unlink()
        page.symlink_to(self.index)
        before = self.index.read_bytes(), self.sidebar.read_bytes()
        with self.assertRaisesRegex(ValueError, "Missing or unsafe Wiki file"):
            tool.operate(self.root, "withdraw", slug="welcome")
        self.assertEqual(before, (self.index.read_bytes(), self.sidebar.read_bytes()))
        self.assertTrue(page.is_symlink())

    def test_invalid_inputs(self):
        for title in ('', 'Bad | title', 'Bad [title]', 'x'*241, 'bad\nline'):
            with self.assertRaises(ValueError):
                tool.operate(self.root, 'new', title=title)
        for slug in ('../other', 'bad--slug', 'UPPER'):
            with self.assertRaises(ValueError):
                tool.operate(self.root, 'publish', slug=slug)
        with self.assertRaises(ValueError):
            tool.operate(self.root, 'publish', slug='welcome', audience='bad')

    def test_invalid_index(self):
        self.index.write_bytes(self.index.read_bytes() + b'| invalid | row | all |\n')
        with self.assertRaises(ValueError):
            self.draft()

    def test_real_local_push_and_cleanup(self):
        with contextlib.redirect_stdout(io.StringIO()) as output:
            tool.workflow('new', title='Local test', remote=self.remote, identity=('Test', 'test@example.invalid'))
        self.assertIn('Publish:', output.getvalue())
        tool.run('git', 'pull', '--ff-only', 'origin', 'HEAD', cwd=self.root)
        pages = list(self.root.glob('*local-test.md'))
        self.assertEqual(len(pages), 1)
        self.assertNotIn('Local test', self.index.read_text())
        self.complete(pages[0].stem)
        self.commit()
        tool.run('git', 'push', 'origin', 'HEAD', cwd=self.root)
        tool.workflow('publish', slug=pages[0].stem, remote=self.remote, identity=('Test', 'test@example.invalid'))
        tool.run('git', 'pull', '--ff-only', 'origin', 'HEAD', cwd=self.root)
        self.assertIn(pages[0].stem, self.index.read_text())
        before = tool.run("git", "rev-parse", "HEAD", cwd=self.root)
        tool.workflow("withdraw", slug=pages[0].stem, remote=self.remote,
                      identity=("Test", "test@example.invalid"))
        tool.run("git", "pull", "--ff-only", "origin", "HEAD", cwd=self.root)
        self.assertFalse(pages[0].exists())
        self.assertNotIn(pages[0].stem, self.index.read_text())
        self.assertNotIn(pages[0].stem, self.sidebar.read_text())
        self.assertEqual(tool.run("git", "rev-list", "--count",
                                  before + "..HEAD", cwd=self.root), "1")
        self.assertEqual(set(tool.run("git", "diff", "--name-only",
                                      before, "HEAD", cwd=self.root).splitlines()),
                         {"Announcements.md", "_Sidebar.md", pages[0].name})

    def test_concurrent_push_rejected(self):
        original = tool.run
        def racing(*args, **kwargs):
            if args[:2] == ('git', 'push') and kwargs.get('cwd') != self.root:
                (self.root / 'Other.md').write_text('Concurrent edit')
                self.commit()
                original('git', 'push', 'origin', 'HEAD', cwd=self.root)
            return original(*args, **kwargs)
        with patch.object(tool, 'run', side_effect=racing), self.assertRaises(ValueError):
            tool.workflow('new', title='Race', remote=self.remote, identity=('Test', 'test@example.invalid'))
        self.assertEqual(original('git', 'ls-remote', self.remote, 'HEAD').split()[0], original('git', 'rev-parse', 'HEAD', cwd=self.root))



    def public_response(self, url, content):
        response = MagicMock()
        response.status = 200
        response.geturl.return_value = url
        response.read.return_value = content
        response.__enter__.return_value = response
        return response

    def test_public_verification_success(self):
        def fetch(request, timeout):
            url = request.full_url
            content = self.index.read_bytes() if url.endswith("Announcements.md") else b""
            return self.public_response(url, content)

        with patch.object(tool.urllib.request, "urlopen", side_effect=fetch) as fetcher:
            tool.verify_public(self.root, ["Announcements.md"], "welcome")
            self.assertEqual(fetcher.call_count, 2)

    def test_public_verification_stale_then_current(self):
        url = "https://raw.githubusercontent.com/wiki/samcro1967/glance/Announcements.md"
        responses = [
            self.public_response(url, b"stale"),
            self.public_response(url, self.index.read_bytes()),
            self.public_response(tool.URL + "welcome", b""),
        ]
        with patch.object(tool.urllib.request, "urlopen", side_effect=responses):
            with patch.object(tool.time, "sleep") as delay:
                tool.verify_public(self.root, ["Announcements.md"], "welcome")
                delay.assert_called_once_with(10)

    def test_public_verification_redirect_rejected(self):
        response = self.public_response(tool.URL + "Home", b"")
        with patch.object(tool.urllib.request, "urlopen", return_value=response) as fetcher:
            with patch.object(tool.time, "sleep"):
                with self.assertRaisesRegex(ValueError, "Git push succeeded"):
                    tool.verify_public(self.root, [], "welcome")
            self.assertEqual(fetcher.call_count, 6)

    def test_public_verification_persistent_stale_content(self):
        url = "https://raw.githubusercontent.com/wiki/samcro1967/glance/Announcements.md"
        response = self.public_response(url, b"stale")
        with patch.object(tool.urllib.request, "urlopen", return_value=response):
            with patch.object(tool.time, "sleep"):
                with self.assertRaisesRegex(ValueError, "public verification remains incomplete"):
                    tool.verify_public(self.root, ["Announcements.md"], "welcome")

    def test_public_verification_withdrawal(self):
        files, slug = tool.operate(self.root, "withdraw", slug="welcome")
        raw = "https://raw.githubusercontent.com/wiki/samcro1967/glance/"

        def fetch(request, timeout):
            url = request.full_url
            if url == raw + "welcome.md":
                raise tool.urllib.error.HTTPError(url, 404, "Not Found", {}, None)
            self.assertIn(url, (raw + "Announcements.md", raw + "_Sidebar.md"))
            return self.public_response(url, (self.root / url.rsplit("/", 1)[1]).read_bytes())

        with patch.object(tool.urllib.request, "urlopen", side_effect=fetch) as fetcher:
            tool.verify_public(self.root, files, slug)
            self.assertEqual(fetcher.call_count, 3)

    def test_public_verification_rejects_remaining_page(self):
        files, slug = tool.operate(self.root, "withdraw", slug="welcome")

        def fetch(request, timeout):
            url = request.full_url
            name = url.rsplit("/", 1)[1]
            content = b"stale page" if name == "welcome.md" else (self.root / name).read_bytes()
            return self.public_response(url, content)

        with patch.object(tool.urllib.request, "urlopen", side_effect=fetch):
            with patch.object(tool.time, "sleep"):
                with self.assertRaisesRegex(ValueError, "Withdrawn page remains public"):
                    tool.verify_public(self.root, files, slug)

    def test_authentication_failure_and_cleanup(self):
        original = tool.run
        clones = []
        before = original("git", "ls-remote", self.remote, "HEAD")

        def fail_auth(*args, **kwargs):
            if args[:2] == ("git", "clone"):
                clones.append(Path(args[-1]).parent)
            if args[:2] == ("gh", "api"):
                raise ValueError("Authentication failed")
            return original(*args, **kwargs)

        with patch.object(tool, "run", side_effect=fail_auth):
            with self.assertRaisesRegex(ValueError, "Authentication failed"):
                tool.workflow("new", title="Authentication test", remote=self.remote)

        self.assertEqual(len(clones), 1)
        self.assertFalse(clones[0].exists())
        self.assertEqual(before, original("git", "ls-remote", self.remote, "HEAD"))



    def test_makefile_argument_transport(self):
        with tempfile.TemporaryDirectory() as directory:
            mock = Path(directory) / "python3"
            marker = Path(directory) / "unexpected-execution"

            mock.write_text(
                "#!" + sys.executable + "\n"
                "import json, os\n"
                "print(json.dumps(dict(os.environ)))\n"
            )
            mock.chmod(0o755)

            env = dict(os.environ)
            for key in ("TITLE", "SLUG", "AUDIENCE", "MAKEFLAGS",
                        "MAKEOVERRIDES", "MFLAGS"):
                env.pop(key, None)
            env["PATH"] = directory + os.pathsep + env["PATH"]

            cases = [
                ("announcement-new", "TITLE", "Upcoming Glance Release"),
                ("announcement-new", "TITLE", "Maintainer\x27s announcement"),
                ("announcement-new", "TITLE", "Glance \"Release Preview\""),
                ("announcement-new", "TITLE", "Glance & Docker"),
                ("announcement-new", "TITLE", "Glance \u2013 Configuration Editor"),
                ("announcement-new", "TITLE", "Glance costs $5"),
                ("announcement-new", "TITLE", "Literal $(example) text"),
                ("announcement-new", "TITLE", "Literal `example` text"),
                ("announcement-new", "TITLE", "$(shell touch " + str(marker) + ")"),
                ("announcement-publish", "AUDIENCE", "all"),
                ("announcement-publish", "AUDIENCE", "stable"),
                ("announcement-publish", "AUDIENCE", "dev"),
                ("announcement-publish", "AUDIENCE", ""),
                ("announcement-publish", "SLUG", "2026-12-04-example"),
            ]

            for target, key, expected in cases:
                with self.subTest(target=target, key=key, value=expected):
                    result = subprocess.run(
                        ["make", "--no-print-directory", target,
                         key + "=" + expected],
                        env=env, capture_output=True, text=True,
                        timeout=30
                    )
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(json.loads(result.stdout).get(key), expected)

            result = subprocess.run(
                ["make", "--no-print-directory", "announcement-publish",
                 "SLUG=2026-12-04-example"],
                env=env, capture_output=True, text=True, timeout=30
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(json.loads(result.stdout).get("AUDIENCE"), "all")
            self.assertFalse(marker.exists(), "Make expression was executed")


if __name__ == '__main__':
    unittest.main()
