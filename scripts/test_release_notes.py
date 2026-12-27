import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import release_notes


ROOT = Path(__file__).resolve().parent.parent
FORK = "samcro1967"
OLD = f"v0.8.8-{FORK}.r003"
NEW = f"v0.8.8-{FORK}.r004"
NOTES = "## What's new\r\n\r\n- **Éditeur** and `settings`  \r\n\r\n```yaml\r\na: β\r\n```".encode()



class GitHubPaginationTest(unittest.TestCase):
    def test_combined_release_array(self):
        data = b'[{"id":1},{"id":2}]'
        self.assertEqual(
            release_notes.decode_paginated_json(data),
            [[{"id": 1}, {"id": 2}]],
        )

    def test_consecutive_release_arrays(self):
        data = b'[{"id":1}][{"id":2}]'
        self.assertEqual(
            release_notes.decode_paginated_json(data),
            [[{"id": 1}], [{"id": 2}]],
        )

    def test_consecutive_workflow_objects(self):
        data = b'{"workflow_runs":[{"id":1}]}{"workflow_runs":[{"id":2}]}'
        self.assertEqual(
            release_notes.decode_paginated_json(data),
            [{"workflow_runs": [{"id": 1}]},
             {"workflow_runs": [{"id": 2}]}],
        )

    def test_empty_release_array(self):
        self.assertEqual(release_notes.decode_paginated_json(b"[]"), [[]])

    def test_malformed_responses_fail_closed(self):
        for data in (b"", b"null", b"[]{}", b"[]broken", b"{} {", b"123"):
            with self.subTest(data=data):
                with self.assertRaises(ValueError):
                    release_notes.decode_paginated_json(data)

    def test_pagination_does_not_require_slurp(self):
        with patch.object(release_notes, "run") as run:
            run.return_value.stdout = b"[]"
            self.assertEqual(release_notes.github_pages("repos/test/releases"), [[]])
            run.assert_called_once_with(
                "gh", "api", "--paginate", "repos/test/releases", timeout=60
            )


class ReleaseWorkflowTest(unittest.TestCase):
    def setUp(self):
        working_directory = os.getcwd()
        self.repo = Path(self.enterContext(tempfile.TemporaryDirectory()))
        os.chdir(self.repo)
        self.addCleanup(os.chdir, working_directory)
        self.git("init", "-q", "-b", "main")
        self.git("config", "user.name", "Test")
        self.git("config", "user.email", "fixture@example.invalid")
        self.base = self.commit("previous formal release")
        self.git("tag", "-a", OLD, "-m", "Historical tag")
        self.git("tag", "v0.8.8")
        self.git("update-ref", "refs/remotes/upstream/main", self.base)
        self.git("update-ref", "refs/remotes/origin/dev", self.base)
        shutil.copy(ROOT / "Makefile", self.repo)
        (self.repo / "scripts").mkdir()
        shutil.copy(ROOT / "scripts/release_notes.py", self.repo / "scripts")
        self.git("add", "Makefile", "scripts")
        self.revision = self.commit("release engineering")
        self.git("branch", "dev")
        self.git("update-ref", "refs/remotes/origin/main", self.revision)
        self.notes = self.repo / ".git" / "approved notes.md"
        self.notes.write_bytes(NOTES)
        self.boundaries = self.repo / ".git" / "boundaries"
        self.boundaries.mkdir()
        self.trace = self.boundaries / "trace"
        self.real_git = shutil.which("git")
        self.shim("git", """
if [ "$1" = fetch ]; then
    printf '%s\n' 'fetch' >> "$GLANCE_TRACE"
elif [ "$1" = push ]; then
    printf 'push %s\n' "$*" >> "$GLANCE_TRACE"
elif [ "$1" = ls-remote ]; then
    exit 2
else
    exec "$GLANCE_REAL_GIT" "$@"
fi
""")
        self.shim("go", """test -f "${@: -1}" && grep -q "What's new" "${@: -1}"
""")
        self.shim("docker", 'printf "%s\\n" docker >> "$GLANCE_TRACE"\nexit 91\n')

    def git(self, *args, input_bytes=None):
        return subprocess.check_output(["git", *args], input=input_bytes, stderr=subprocess.PIPE).decode().strip()

    def commit(self, subject):
        self.git("commit", "-qm", subject, "--allow-empty")
        return self.git("rev-parse", "HEAD")

    def shim(self, name, source):
        path = self.boundaries / name
        path.write_text("#!/bin/bash\n" + source)
        path.chmod(0o700)

    def make(self, *args, overrides=""):
        env = dict(os.environ, PATH=f"{self.boundaries}:{os.environ['PATH']}",
                   GLANCE_TRACE=str(self.trace), GLANCE_REAL_GIT=self.real_git,
                   RELEASE_NOTES_TAG="", RELEASE_NOTES_FILE="", MAKEFLAGS="", MAKEOVERRIDES="")
        invocation = [shutil.which("make"), "--no-print-directory"]
        if overrides:
            file = self.boundaries / "overrides.mk"
            file.write_text(overrides)
            invocation += ["-f", "Makefile", "-f", str(file)]
        return subprocess.run([*invocation, *args], text=True, capture_output=True, env=env, timeout=25)

    def create(self):
        release_notes.create_tag(type("Inputs", (), dict(
            tag=NEW, fork=FORK, upstream="v0.8.8", baseline=self.base,
            revision=self.revision, file=str(self.notes),
        ))())

    def test_history_uses_formal_stable_baseline_across_upstream_transition(self):
        self.git("switch", "-q", "-c", "upstream-transition", self.base)
        self.commit("substantive upstream release")
        self.git("tag", "v0.9.0")
        self.git("update-ref", "refs/remotes/upstream/main", "HEAD")
        self.git("switch", "-q", "main")
        self.git("merge", "-q", "--no-commit", "upstream-transition", "--no-ff")
        (self.repo / "merge-resolution.txt").write_text("A change recorded only by the merge.\n")
        self.git("add", "merge-resolution.txt")
        self.commit("internal upstream merge")
        self.commit("already promoted but unreleased")
        self.git("tag", "-a", f"v0.9.0-{FORK}.r001", "-m", "unpublished formal tag")
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")
        self.git("switch", "-q", "dev")
        self.commit("unpublished parked commit")
        self.git("tag", "-a", f"v0.9.0-{FORK}.r100", "-m", "unreachable tag")
        self.git("switch", "-q", "-c", "feature/wip")
        self.commit("feature with substantive change")
        self.git("switch", "-q", "upstream-transition")
        self.commit("pending upstream commit")
        self.git("update-ref", "refs/remotes/upstream/main", "HEAD")
        self.git("switch", "-q", "feature/wip")
        (self.repo / "staged.go").write_text("initial staged content\n")
        self.git("add", "staged.go")
        (self.repo / "staged.go").write_text("unstaged change to a staged file\n")
        (self.repo / "new source.go").write_text("untracked source candidate\n")
        (self.repo / ".gitignore").write_text("generated-build/\n")
        self.git("add", ".gitignore")
        (self.repo / "generated-build").mkdir()
        (self.repo / "generated-build/generated.bin").write_bytes(b"ignored")
        (self.repo / "dist").mkdir()
        (self.repo / "dist/release-metadata.json").write_text("{}")
        (self.repo / ".glance-editor-browser.interrupted").mkdir()
        (self.repo / ".glance-editor-browser.interrupted/glance.yml").write_text("generated fixture")
        self.shim("gh", f"""printf '%s\n' '{json.dumps([
            dict(tag_name=OLD, draft=False, prerelease=False, published_at="2026-11-22T12:00:00Z"),
            dict(tag_name=f"v0.9.0-{FORK}.r001", draft=True, prerelease=False, published_at=None),
        ])}'
""")
        result = self.make("release-notes-next")
        self.assertEqual(result.returncode, 0, result.stderr)
        for expected in (OLD, "v0.9.0", "version transition", "substantive upstream release",
                         "already promoted but unreleased", "unpublished parked commit",
                         "feature with substantive change", "merge-resolution.txt"):
            self.assertIn(expected, result.stdout)
        self.assertNotIn("internal upstream merge", result.stdout)
        self.assertNotIn(".r100", result.stdout)
        committed, pending = result.stdout.split("Pending upstream commits outside all inspected candidate refs")
        self.assertNotIn("pending upstream commit", committed)
        self.assertNotIn("substantive upstream release", pending)
        self.assertIn("pending upstream commit", pending)
        self.assertIn("Previously promoted but unreleased commits on remote stable:", committed)
        self.assertIn("Local dev parked commits outside remote dev and remote stable:", committed)
        self.assertIn("Current staged changes:\nA\t.gitignore\nA\tstaged.go", committed)
        self.assertIn("Current unstaged changes:\nM\tstaged.go", committed)
        self.assertIn("Current untracked source candidates (ignored and generated paths excluded):\nnew source.go", committed)
        self.assertNotIn("generated.bin", result.stdout)
        self.assertNotIn("dist/release-metadata.json", result.stdout)
        self.assertNotIn(".glance-editor-browser.interrupted", result.stdout)

    def test_deployment_health_readiness(self):
        self.shim("curl", """
echo "${@: -1}" >> "$GLANCE_TRACE"
cat "$(dirname "$0")/http-code"
exit "$(cat "$(dirname "$0")/http-exit")"
""")
        recipe = (
            "test-deploy-health:\n"
            "\t@set -euo pipefail; $(deploy_http_ready); "
            "test \"$$http_ok\" -eq 1\n"
        )
        for status, curl_exit, expected, attempts in (
            ("200", 0, True, 1),
            ("302", 0, False, 2),
            ("303", 0, False, 2),
            ("503", 0, False, 2),
            ("000", 7, False, 2),
            ("200", 18, False, 2),
        ):
            with self.subTest(status=status, curl_exit=curl_exit):
                self.trace.unlink(missing_ok=True)
                (self.boundaries / "http-code").write_text(status)
                (self.boundaries / "http-exit").write_text(str(curl_exit))
                result = self.make(
                    "test-deploy-health",
                    "DEPLOY_RETRIES=2",
                    "DEPLOY_RETRY_DELAY=0",
                    overrides=recipe,
                )
                self.assertEqual(
                    result.returncode == 0,
                    expected,
                    result.stdout + result.stderr,
                )
                self.assertEqual(
                    self.trace.read_text().splitlines(),
                    ["http://127.0.0.1:8092/api/healthz"] * attempts,
                )

    def test_invalid_inputs_are_rejected_before_fetch_or_branch_switch(self):
        self.git("switch", "-q", "dev")
        body = self.repo / ".git" / "PR description.md"
        body.write_text("Detailed PR body")
        for notes in (None, b"", b"\xff", b"\x00 body", b"x" * 125001, b"<!-- hidden -->"):
            with self.subTest(notes=None if notes is None else notes[:16]):
                if notes is None:
                    self.notes.unlink(missing_ok=True)
                else:
                    self.notes.write_bytes(notes)
                for target in ("ship", "release", "release-check"):
                    result = self.make(target, "TITLE=Test", f"BODY_FILE={body}", f"RELEASE_NOTES_FILE={self.notes}")
                    self.assertNotEqual(result.returncode, 0)
                    self.assertFalse(self.trace.exists())
                    self.assertEqual(self.git("branch", "--show-current"), "dev")
                    self.assertEqual(body.read_text(), "Detailed PR body")

    def test_tag_recovery_ignores_changed_or_deleted_notes_and_guards_deploy(self):
        self.create()
        self.assertEqual(release_notes.tag_notes(NEW, self.revision, FORK), NOTES)
        self.assertIsNone(release_notes.tag_notes(OLD, self.base, FORK))
        self.notes.write_text("unapproved replacement")
        self.notes.unlink()
        tag_object = self.git("rev-parse", NEW)
        self.shim("gh", f"""
case "$1 $2" in
  'api --paginate') cat "$(dirname "$0")/workflows.json" ;;
  'run list') printf '%s\n' 100 ;;
  'run view') if [[ "$*" = *conclusion* ]]; then echo failure; else echo completed; fi ;;
  'run rerun') printf '%s\n' 'rerun 100' >> "$GLANCE_TRACE" ;;
  'run watch') exit 0 ;;
  'api repos/test/glance/git/ref/tags/{NEW}')
    printf '%s\n' '{json.dumps({"ref": f"refs/tags/{NEW}", "object": {"sha": tag_object, "type": "tag"}})}' ;;
  'api repos/test/glance/releases/tags/{NEW}') cat "$(dirname "$0")/published.json" ;;
  *) exit 98 ;;
esac
""")
        retry = self.make("release-retry", "REPO=test/glance", "CI_RUN_RETRIES=1")
        self.assertEqual(retry.returncode, 0, retry.stderr)
        self.assertIn("rerun 100", self.trace.read_text())
        finish = self.make("release-finish", "REPO=test/glance", "CI_RUN_RETRIES=1")
        self.assertNotEqual(finish.returncode, 0)
        self.assertIn("Release notes:", finish.stderr + finish.stdout)
        self.assertNotIn("docker", self.trace.read_text())
        for body in (None, "wrong", None):
            if body is None and (self.boundaries / "published.json").exists():
                (self.boundaries / "published.json").unlink()
            else:
                (self.boundaries / "published.json").write_text(json.dumps(dict(
                    tag_name=NEW, draft=False, prerelease=False, published_at="2026-12-03T12:00:00Z", body=body,
                )))
            for target in ("deploy", "deploy-finish"):
                result = self.make(target, "REPO=test/glance", f"DEPLOY_DIR={self.repo}")
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("docker", self.trace.read_text())
                self.assertEqual(self.git("branch", "--show-current"), "main")
        (self.boundaries / "published.json").write_text(json.dumps(dict(
            tag_name=NEW, draft=False, prerelease=False, published_at="2026-12-03T12:00:00Z", body=NOTES.decode(),
        )))
        workflow = dict(head_sha=self.revision, head_branch=NEW, event="push", status="completed", conclusion="failure")
        workflows = self.boundaries / "workflows.json"
        for incomplete in ([], [workflow], [dict(workflow, conclusion="success", head_sha=self.base)]):
            workflows.write_text(json.dumps({"workflow_runs": incomplete}))
            for target in ("release-finish", "deploy", "deploy-finish"):
                result = self.make(target, "REPO=test/glance", "CI_RUN_RETRIES=1", f"DEPLOY_DIR={self.repo}")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("no successful formal release workflow", result.stderr)
                self.assertNotIn("docker", self.trace.read_text())
        workflows.write_text(json.dumps({"workflow_runs": [dict(workflow, conclusion="success")]}))
        result = self.make("deploy", "REPO=test/glance", f"DEPLOY_DIR={self.repo}")
        self.assertIn("Verified published release notes", result.stdout)
        self.assertIn("docker", self.trace.read_text())
        self.assertNotEqual(result.returncode, 0)  # Mock stops before any daemon action.

    def test_release_tags_exact_snapshot_even_if_original_changes(self):
        (self.repo / ".git" / "snapshot-expected").write_bytes(NOTES)
        self.shim("make", """
test "$1" = release-check || exit 91
approved="${2#RELEASE_NOTES_FILE=}"
cmp "$approved" .git/snapshot-expected || exit 92
printf '%s\n' "$approved" > .git/snapshot-path
printf '%s\n' 'edited during validation' > '.git/approved notes.md'
""")
        result = self.make("release", f"MAKE={self.boundaries / 'make'}", f"RELEASE_NOTES_FILE={self.notes}")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(release_notes.tag_notes(NEW, self.revision, FORK), NOTES)
        self.assertEqual(self.notes.read_text(), "edited during validation\n")
        self.assertFalse(Path((self.repo / ".git/snapshot-path").read_text().strip()).exists())
        self.assertIn(f"push push origin {NEW}", self.trace.read_text())

    def test_tag_metadata_fails_closed(self):
        self.create()
        old_body = self.git("for-each-ref", "--format=%(contents)", f"refs/tags/{NEW}").encode()
        for annotation in (b"no metadata", old_body.replace(b"SHA-256: ", b"SHA-256: f"),
                           old_body.replace(b"base64: ", b"base64: !"), old_body + b"\nRelease notes format: 1"):
            self.git("tag", "-f", "-a", "-F", "-", NEW, input_bytes=annotation)
            with self.assertRaises(ValueError):
                release_notes.tag_notes(NEW, self.revision, FORK)
        self.git("tag", "-f", NEW)
        with self.assertRaises(ValueError):
            release_notes.tag_notes(NEW, self.revision, FORK)

    def test_existing_draft_and_published_notes_must_match_exactly(self):
        payload = dict(name=NEW, tag_name=NEW, draft=True, prerelease=False, body=NOTES.decode())
        with patch.object(release_notes, "github_pages", return_value=[[]]), patch.object(release_notes, "github", return_value=payload) as api:
            self.assertEqual(release_notes.prepare_draft("test/glance", NEW, NOTES), "draft")
            self.assertEqual(api.call_args.kwargs["payload"]["body"].encode(), NOTES)
        with patch.object(release_notes, "github_pages", return_value=[[payload]]) as api:
            self.assertEqual(release_notes.prepare_draft("test/glance", NEW, NOTES), "draft")
            api.assert_called_once()
        payload.update(draft=False, published_at="2026-12-03T12:00:00Z")
        with patch.object(release_notes, "github_pages", return_value=[[payload]]):
            self.assertEqual(release_notes.prepare_draft("test/glance", NEW, NOTES), "published")
            payload["body"] += "\n"
            with self.assertRaisesRegex(ValueError, "differ"):
                release_notes.prepare_draft("test/glance", NEW, NOTES)

    def test_published_recovery_requires_successful_publisher_from_prior_attempt(self):
        self.create()
        payload = dict(name=NEW, tag_name=NEW, draft=False, prerelease=False, body=NOTES.decode(),
                       published_at="2026-12-03T12:00:00Z")
        job = dict(name="release", run_id=100, head_sha=self.revision, conclusion="failure", steps=[
            dict(name="Run GoReleaser", status="completed", conclusion="success"),
            dict(name="Verify published release notes", status="completed", conclusion="failure"),
        ])
        self.shim("gh", """
case "$*" in
  *'/git/ref/tags/'*) cat "$(dirname "$0")/tag.json" ;;
  *'/attempts/1/jobs'*) cat "$(dirname "$0")/jobs.json" ;;
  *'/releases?'*) cat "$(dirname "$0")/releases.json" ;;
  *) exit 99 ;;
esac
""")
        (self.boundaries / "releases.json").write_text(json.dumps([payload]))
        (self.boundaries / "tag.json").write_text(json.dumps({
            "ref": f"refs/tags/{NEW}", "object": {"sha": self.git("rev-parse", NEW), "type": "tag"},
        }))
        env = dict(os.environ, PATH=f"{self.boundaries}:{os.environ['PATH']}", GLANCE_REAL_GIT=self.real_git)
        command = [sys.executable, "scripts/release_notes.py", "prepare", NEW, self.revision,
                   FORK, "test/glance", "--run-id", "100", "--attempt"]
        for name, attempt, jobs in (
            ("no prior attempt", "1", [job]),
            ("publisher failed after publishing", "2", [dict(job, steps=[
                dict(name="Run GoReleaser", status="completed", conclusion="failure")
            ])]),
            ("publisher skipped", "2", [dict(job, steps=[
                dict(name="Run GoReleaser", status="completed", conclusion="skipped")
            ])]),
            ("different revision", "2", [dict(job, head_sha=self.base)]),
            ("missing jobs", "2", []),
        ):
            with self.subTest(name=name):
                (self.boundaries / "jobs.json").write_text(json.dumps({"jobs": jobs}))
                result = subprocess.run([*command, attempt], env=env, capture_output=True, text=True, timeout=10)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stdout, "")
        (self.boundaries / "jobs.json").write_text(json.dumps({"jobs": [job]}))
        result = subprocess.run([*command, "2"], env=env, capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "published\n")
        self.assertIn("Verified GoReleaser completion", result.stderr)

    def test_shipping_timing_preserves_arguments_status_and_output(self):
        recipe = (
            "timing-fixture:\n"
            "\t@set -euo pipefail; $(shipping_timing); "
            "stage_time fixture bash -c 'printf \"%s\\n\" \"$$1\"; exit \"$$2\"' "
            "fixture 'private value' $(STATUS); printf 'continued\\n'\n"
        )
        for status in (0, 17):
            with self.subTest(status=status):
                result = self.make("timing-fixture", f"STATUS={status}", overrides=recipe)
                self.assertEqual(result.returncode == 0, status == 0, result.stderr)
                self.assertIn("private value\n", result.stdout)
                self.assertNotIn("private value", result.stderr)
                self.assertEqual("continued\n" in result.stdout, status == 0)
                self.assertRegex(result.stderr, r"\[ship-timing\] start stage=fixture\n")
                self.assertRegex(result.stderr, rf"\[ship-timing\] end stage=fixture elapsed=\d+s exit={status}\n")

    def test_shipping_timing_reports_early_guard_failures(self):
        for target in ("ship", "ship-nonruntime"):
            with self.subTest(target=target):
                result = self.make(target, "TITLE=")
                self.assertNotEqual(result.returncode, 0)
                self.assertRegex(result.stderr, rf"\[ship-timing\] total workflow={target} elapsed=\d+s exit=2\n")
                self.assertFalse(self.trace.exists())

    def test_shipping_timing_total_preserves_cleanup_and_status(self):
        recipe = (
            "timing-total-fixture:\n"
            "\t@set -euo pipefail; $(shipping_timing); "
            "ship_started=$$SECONDS; "
            "trap 'ship_finish \"$$?\" fixture \"$(TEMP_FILE)\"' EXIT; "
            "exit $(STATUS)\n"
        )
        for status in (0, 17):
            with self.subTest(status=status):
                temp = self.boundaries / "timing fixture"
                temp.write_text("temporary")
                result = self.make("timing-total-fixture", f"STATUS={status}",
                                   f"TEMP_FILE={temp}", overrides=recipe)
                self.assertEqual(result.returncode == 0, status == 0, result.stderr)
                self.assertFalse(temp.exists())
                self.assertRegex(result.stderr, rf"\[ship-timing\] total workflow=fixture elapsed=\d+s exit={status}\n")

    def test_ship_keeps_pr_body_and_notes_independent_and_stops_on_release_failure(self):
        self.git("update-ref", "refs/remotes/origin/dev", self.revision)
        self.git("switch", "-q", "dev")
        self.commit("parked feature")
        body = self.repo / ".git" / "PR body.md"
        body.write_text("Detailed changes for reviewers")
        self.shim("gh", 'exit 0\n')
        (self.repo / ".git" / "snapshot-expected").write_bytes(NOTES)
        self.shim("make", """
printf '%s\n' "$*" >> "$GLANCE_TRACE"
case " $* " in
  *' release-notes-preview '*)
    file="${@: -1}"
    cmp "${file#RELEASE_NOTES_FILE=}" .git/snapshot-expected ;;
  *' push '*|*' promote-finish '*|*' test-all-stop '*) ;;
  *' pr-create '*) file="${@: -1}"; grep -Fxq 'Detailed changes for reviewers' "${file#BODY_FILE=}" ;;
  *' pr-finish '*|*' promote-create '*) ;;
  *' release-finish '*)
    file="${@: -1}"
    cmp "${file#RELEASE_NOTES_FILE=}" .git/snapshot-expected || exit 92
    printf '%s\n' "${file#RELEASE_NOTES_FILE=}" > .git/snapshot-path
    exit 93 ;;
  *) exit 94 ;;
esac
""")
        # Existing PRs bypass PR creation and no PR resolver touches GitHub.
        self.shim("gh", """
if [ "$1 $2" = 'pr list' ] && [[ "$*" = *'--base main'* ]]; then
    echo 102
fi
""")
        (self.repo / "scripts/resolve_pr.py").write_text('print("101")\n')
        self.git("add", "scripts/resolve_pr.py")
        self.commit("isolated PR resolver")
        result = self.make("ship", f"MAKE={self.boundaries / 'make'}", "TITLE=Test",
                           f"BODY_FILE={body}", f"RELEASE_NOTES_FILE={self.notes}")
        self.assertNotEqual(result.returncode, 0)
        trace = self.trace.read_text()
        self.assertIn("BODY_FILE=" + str(body), trace)
        self.assertIn("release-finish RELEASE_NOTES_FILE=/tmp/glance-release-notes.", trace)
        self.assertNotIn("deploy-finish", trace)
        self.assertRegex(result.stderr, r"\[ship-timing\] end stage=formal-release-finish elapsed=\d+s exit=93\n")
        self.assertRegex(result.stderr, r"\[ship-timing\] total workflow=ship elapsed=\d+s exit=93\n")
        self.assertNotIn("start stage=deployment-and-synchronization", result.stderr)
        self.assertTrue(body.exists())
        self.assertEqual(self.notes.read_bytes(), NOTES)
        self.assertFalse(Path((self.repo / ".git/snapshot-path").read_text().strip()).exists())


if __name__ == "__main__":
    unittest.main()
