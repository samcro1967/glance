import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

import dev_image_policy


ROOT = Path(__file__).resolve().parent.parent
WORKFLOW = dev_image_policy.WORKFLOW


class ImagePolicyTest(unittest.TestCase):
    def setUp(self):
        self.repo = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.git("init", "-q", "-b", "dev")
        self.git("config", "user.name", "Fixture")
        self.git("config", "user.email", "fixture@example.invalid")
        self.write(WORKFLOW, (ROOT / WORKFLOW).read_text())
        for path in ("README.md", "test-instance.yml", "scripts/check_docs.py",
                     "docs/widgets/rss.md", "testdata/visual/editor.js",
                     "internal/glance/widget.go", "internal/glance/widget_test.go"):
            self.write(path, "original")
        self.git("add", ".")
        self.git("commit", "-qm", "base")
        self.base = self.git("rev-parse", "HEAD")
        self.boundaries = self.repo / ".git" / "boundaries"
        self.boundaries.mkdir()
        self.trace = self.boundaries / "trace"

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.repo).decode().strip()

    def write(self, path, contents):
        file = self.repo / path
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(contents)

    def merge(self, changes=(), removals=(), rename=None):
        self.git("switch", "-q", "-c", "feature")
        for path in changes:
            self.write(path, "changed")
        for path in removals:
            self.git("rm", path)
        if rename:
            (self.repo / rename[1]).parent.mkdir(parents=True, exist_ok=True)
            self.git("mv", *rename)
        self.git("add", ".")
        self.git("commit", "-qm", "feature", "--allow-empty")
        self.git("switch", "-q", "dev")
        self.git("merge", "-q", "--no-ff", "-m", "merge PR", "feature")
        return self.git("rev-parse", "HEAD")

    def reset(self):
        self.git("reset", "--hard", self.base)
        self.git("branch", "-D", "feature")

    def decision(self, revision, branch="dev", workflow="344869583"):
        return subprocess.run(
            [sys.executable, str(ROOT / "scripts/dev_image_policy.py"),
             revision, branch, workflow], cwd=self.repo,
            capture_output=True, text=True, timeout=10)

    def assert_decision(self, revision, expected, **kwargs):
        result = self.decision(revision, **kwargs)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), expected)

    def test_checked_in_trigger_matches_policy(self):
        # A workflow change must be accompanied by review of the skip policy.
        self.assert_decision(self.merge(("README.md",)), "skip")

    def test_excluded_changes_and_history_only(self):
        for paths in ((), ("README.md",), ("test-instance.yml",),
                      ("scripts/check_docs.py",), ("docs/widgets/rss.md",),
                      ("testdata/visual/editor.js",),
                      ("docs/new file.md", "testdata/visual/new\nfile.js")):
            with self.subTest(paths=paths):
                self.assert_decision(self.merge(paths), "skip")
                self.reset()

    def test_required_changes_including_test_only_and_mixed(self):
        for paths in (("internal/glance/widget.go",),
                      ("internal/glance/widget_test.go",),
                      ("scripts/test_release_notes.py",), ("Makefile",),
                      ("docs-not-ignored/file.md",),
                      ("testdata/visual-other/file.js",),
                      ("README.md", "internal/glance/widget.go"),
                      (WORKFLOW,)):
            with self.subTest(paths=paths):
                self.assert_decision(self.merge(paths), "watch")
                self.reset()

    def test_renames_and_deletions(self):
        for old, new, expected in (
            ("testdata/visual/editor.js", "scripts/editor.js", "watch"),
            ("internal/glance/widget.go", "docs/widget.go", "watch"),
            ("docs/widgets/rss.md", "docs/widgets/new.md", "skip"),
        ):
            with self.subTest(old=old, new=new):
                self.assert_decision(self.merge(rename=(old, new)), expected)
                self.reset()
        for path, expected in (("internal/glance/widget.go", "watch"),
                               ("testdata/visual/editor.js", "skip")):
            self.assert_decision(self.merge(removals=(path,)), expected)
            self.reset()

    def test_unknown_trigger_requires_watch_even_for_docs(self):
        self.write(WORKFLOW, (ROOT / WORKFLOW).read_text().replace(
            "  push:", "  workflow_dispatch:\n  push:"))
        self.git("add", WORKFLOW)
        self.git("commit", "-qm", "changed trigger")
        self.assert_decision(self.merge(("README.md",)), "watch")

    def test_revision_mismatch_and_unsupported_merge(self):
        self.assert_decision(self.base, "watch")  # not a two-parent merge
        revision = self.merge(("README.md",))
        self.assertNotEqual(self.decision(self.base).returncode, 0)
        self.assertNotEqual(self.decision("null").returncode, 0)
        self.assert_decision(revision, "watch", branch="other")
        self.assert_decision(revision, "watch", workflow="other")

    def shim(self, name, source):
        path = self.boundaries / name
        path.write_text("#!/bin/bash\nset -eu\n" + source)
        path.chmod(0o700)
        return path

    def make(self, target, revision, scan=False, fail_watch=False):
        # Real Makefile recipe; external boundaries are test doubles only.
        self.write("Makefile", (ROOT / "Makefile").read_text())
        self.write("scripts/dev_image_policy.py",
                   (ROOT / "scripts/dev_image_policy.py").read_text())
        self.trace.unlink(missing_ok=True)
        self.shim("gh", 'test "$1 $2" = "pr view"\n'
                  'test "${*: -1}" = ".mergeCommit.oid"\n'
                  'printf "%s\\n" "$MERGE_REVISION"\n')
        recursive = self.shim("make", 'printf "%s\\n" "$*" >> "$TRACE"\n'
                              'if [ "$1" = image-watch ]; then exit "$FAIL_WATCH"; fi\n'
                              'test "$1" = image-vuln\n')
        env = dict(os.environ, PATH=f"{self.boundaries}:{os.environ['PATH']}",
                   TRACE=str(self.trace), MERGE_REVISION=revision,
                   FAIL_WATCH="1" if fail_watch else "0", MAKEFLAGS="", MAKEOVERRIDES="")
        return subprocess.run(
            [shutil.which("make"), "--no-print-directory", target, "PR=123",
             "DEV_BRANCH=dev", "IMAGE_WORKFLOW=344869583",
             f"MAKE={recursive}", f"IMAGE_SCAN={int(scan)}"],
            cwd=self.repo, env=env, capture_output=True, text=True, timeout=15)

    def test_make_skips_only_excluded_push(self):
        revision = self.merge(("testdata/visual/editor.js",))
        result = self.make("image-post-merge", revision, scan=True)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("Skipping development image verification", result.stdout)
        self.assertFalse(self.trace.exists())

    def test_make_watches_and_scans_only_when_required(self):
        revision = self.merge(("internal/glance/widget_test.go",))
        for scan, fail, expected in (
            (True, False, ["image-watch", "image-vuln IMAGE=ghcr.io/samcro1967/glance:dev"]),
            (False, False, ["image-watch"]),
            (True, True, ["image-watch"]),
        ):
            result = self.make("image-post-merge", revision, scan, fail)
            self.assertEqual(result.returncode == 0, not fail, result.stdout + result.stderr)
            self.assertEqual(self.trace.read_text().splitlines(), expected)
        result = self.make("image-post-merge", self.base, scan=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.trace.exists())


    def test_finish_targets_use_shared_policy(self):
        self.write("Makefile", (ROOT / "Makefile").read_text())
        for target, head, expected in (
            ("pr-finish", "feature", "image-post-merge PR=123 IMAGE_SCAN=1"),
            ("sync-finish", "main", "image-post-merge PR=123"),
        ):
            with self.subTest(target=target):
                self.trace.unlink(missing_ok=True)
                self.git("switch", "-q", "dev")
                self.git("update-ref", "refs/remotes/origin/dev", "HEAD")
                if target == "pr-finish":
                    self.git("switch", "-q", "-c", "feature")
                self.shim("gh", 'case "${*: -1}" in\n'
                          '.baseRefName) echo dev ;;\n'
                          '.headRefName) echo "$PR_HEAD" ;;\n'
                          '*) exit 98 ;;\nesac\n')
                self.shim("git", 'if [ "$1" = fetch ]; then exit 0; fi\n'
                          'exec "$REAL_GIT" "$@"\n')
                recursive = self.shim(
                    "make", 'printf "%s\\n" "$*" >> "$TRACE"\n'
                    'case "$1" in\npr-watch|pr-merge|post-merge|image-post-merge|status) ;;\n'
                    '*) exit 99 ;;\nesac\n')
                env = dict(os.environ, PATH=f"{self.boundaries}:{os.environ['PATH']}",
                           TRACE=str(self.trace), REAL_GIT=shutil.which("git"),
                           PR_HEAD=head, MAKEFLAGS="", MAKEOVERRIDES="")
                result = subprocess.run(
                    [shutil.which("make"), "--no-print-directory", target,
                     "PR=123", "DEV_BRANCH=dev", "STABLE_BRANCH=main",
                     f"MAKE={recursive}"], cwd=self.repo, env=env,
                    capture_output=True, text=True, timeout=15)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual(self.trace.read_text().splitlines(), [
                    "pr-watch PR=123", "pr-merge PR=123", "post-merge PR=123",
                    expected, "status",
                ])


if __name__ == "__main__":
    unittest.main()
