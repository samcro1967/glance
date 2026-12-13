"""Offline regressions for the local CodeQL gate."""

import copy
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

import local_codeql as local
from local_codeql_sarif import Finding, classify, flow_digest, read_sarif, severity


def document(language="go"):
    path = {"artifactLocation": {"uri": "main.go", "uriBaseId": "%SRCROOT%"},
            "region": {"startLine": 7}}
    rule = {"id": "go/example", "defaultConfiguration": {"level": "warning"},
            "properties": {"tags": ["security"], "security-severity": "4.0"}}
    notes = [
        {"level": "none", "descriptor": {"id": "cli/build-mode"},
         "properties": {"attributes": {"buildMode": "autobuild"}}},
        {"level": "none", "descriptor": {"id": "go/diagnostics/successfully-extracted-files"},
         "locations": [{"physicalLocation": path}]},
    ]
    return {"version": "2.1.0", "runs": [{
        "automationDetails": {"id": f"/language:{language}/"},
        "tool": {"driver": {"name": "CodeQL", "semanticVersion": local.VERSION, "rules": [rule]},
                 "extensions": [{"name": "codeql/go-queries"}]},
        "invocations": [{"executionSuccessful": True, "toolExecutionNotifications": notes}],
        "results": [{"ruleIndex": 0, "ruleId": "go/example", "message": {"text": "Example"},
                     "locations": [{"physicalLocation": path}],
                     "partialFingerprints": {"primaryLocationLineHash": "signature"}}],
    }]}


def parse(data):
    return read_sarif(data, "go", local.VERSION, {"main.go"}, "codeql/go-queries")


class SarifTests(unittest.TestCase):
    def test_security_scores_use_rule_metadata(self):
        for score, expected in [("0.1", ("low", False)), ("3.9", ("low", False)),
                                ("4.0", ("medium", True)), ("7", ("high", True)),
                                ("9", ("critical", True)), ("10", ("critical", True))]:
            with self.subTest(score=score):
                rule = {"properties": {"tags": ["security"], "security-severity": score}}
                self.assertEqual(severity(rule, {"level": "error"}), expected)

    def test_historical_rule_classifications(self):
        for rule_id, score in [("go/incorrect-integer-conversion", "7.8"),
                               ("go/path-injection", "7.5"), ("go/request-forgery", "5.0"),
                               ("js/xss-through-dom", "7.8"), ("go/unvalidated-url-redirection", "6.1")]:
            with self.subTest(rule=rule_id):
                rule = {"id": rule_id, "properties": {"tags": ["security"], "security-severity": score}}
                self.assertTrue(severity(rule, {"level": "warning"})[1])

    def test_nonsecurity_error_and_unknown_security_metadata(self):
        self.assertEqual(severity({"properties": {"problem.severity": "error"}},
                                  {"level": "warning"}), ("error", True))
        self.assertEqual(severity({}, {"level": "note"}), ("note", False))
        with self.assertRaises(KeyError):
            severity({"properties": {"tags": ["security"]}}, {"level": "warning"})
        with self.assertRaises(ValueError):
            severity({"properties": {"security-severity": "NaN"}}, {"level": "warning"})

    def test_complete_result_and_zero_findings(self):
        data = document()
        findings, coverage = parse(data)
        self.assertTrue(findings[0].blocking)
        self.assertEqual(coverage, {"rules": 1, "covered": 1})
        data["runs"][0]["results"] = []
        self.assertEqual(parse(data)[0], [])

    def test_incomplete_invalid_or_incompatible_reports(self):
        data = document()
        for mutation in (
            lambda report: report.update(runs=[]),
            lambda report: report["runs"][0].pop("results"),
            lambda report: report["runs"][0]["tool"]["driver"].update(semanticVersion="0.0"),
            lambda report: report["runs"][0]["tool"]["driver"].update(rules=[]),
            lambda report: report["runs"][0]["tool"].update(extensions=[]),
            lambda report: report["runs"][0]["invocations"][0].update(executionSuccessful=False),
            lambda report: report["runs"][0]["invocations"][0]["toolExecutionNotifications"].pop(),
            lambda report: report["runs"][0]["results"][0].update(ruleIndex=-1),
            lambda report: report["runs"][0].update(automationDetails={"id": "/language:actions/"}),
        ):
            with self.subTest(mutation=mutation):
                invalid = copy.deepcopy(data)
                mutation(invalid)
                with self.assertRaises((KeyError, ValueError)):
                    parse(invalid)

    def test_flow_identity_uses_source_positions(self):
        result = document()["runs"][0]["results"][0]
        result["codeFlows"] = [{"threadFlows": [{"locations": [{"location": result["locations"][0]}]}]}]
        baseline = flow_digest(result)
        result["locations"][0]["physicalLocation"]["region"]["startLine"] = 8
        self.assertNotEqual(flow_digest(result), baseline)

    def test_exceptions_fail_closed_on_new_or_changed_context(self):
        item = Finding("go", "go/example", "medium", "main.go", 7, "Example", "hash:1", True)
        other = Finding("go", "go/example", "medium", "main.go", 35, "New", "other:1", True)
        with tempfile.TemporaryDirectory() as scratch:
            source = Path(scratch)
            (source / "main.go").write_text("original")
            (source / "input.go").write_text("validated")
            reviewed = {"alert": 1, "language": item.language, "rule": item.rule,
                        "path": item.path, "fingerprint": item.fingerprint, "rationale": "Specific reason", "flow": "",
                        "sources": {name: local.digest(source / name) for name in ("main.go", "input.go")}}
            self.assertEqual(classify([item, other], [reviewed], source),
                             ([(item, 1), (other, None)], []))
            self.assertEqual(classify([item, item], [reviewed], source),
                             ([(item, None), (item, None)], [1]))
            self.assertEqual(classify([], [reviewed], source), ([], [1]))
            changed_flow = Finding(item.language, item.rule, item.severity, item.path, item.line,
                                   item.message, item.fingerprint, True, "f" * 64)
            self.assertEqual(classify([changed_flow], [reviewed], source),
                             ([(changed_flow, None)], [1]))
            (source / "input.go").write_text("changed")
            self.assertEqual(classify([item], [reviewed], source), ([(item, None)], [1]))


class WorkspaceTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.base = Path(self.directory.name)
        self.repo = self.base / "checkout"
        self.repo.mkdir()
        subprocess.run(["git", "init", "-q", "-b", "feature/test"], cwd=self.repo, check=True,
                       env={**os.environ, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null"})
        (self.repo / ".gitignore").write_text(".env.test\n/private/\n__pycache__/\n")
        (self.repo / "main.go").write_text("package main\n")
        local.git(self.repo, "add", ".gitignore", "main.go")

    def commit(self):
        local.git(self.repo, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture",
                  "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-qm", "fixture")
        return local.git(self.repo, "rev-parse", "HEAD").decode().strip()

    def test_private_configuration_and_staged_new_source(self):
        (self.repo / ".env.test").write_text("private")
        (self.repo / "private").mkdir()
        (self.repo / "private/deploy.yml").write_text("private")
        (self.repo / "draft.py").write_text("# unstaged")
        (self.repo / "new.py").write_text("# staged")
        local.git(self.repo, "add", "new.py")
        target = self.base / "scan"
        state, paths = local.snapshot(self.repo, target)
        self.assertEqual(paths, {".gitignore", "main.go", "new.py"})
        self.assertFalse((target / ".env.test").exists())
        self.assertFalse((target / "private").exists())
        self.assertFalse((target / ".git").exists())
        (self.repo / "new.py").write_text("# working copy")
        self.assertNotEqual(local.snapshot(self.repo)[0], state)
        local.git(self.repo, "add", "new.py")
        self.assertNotEqual(local.snapshot(self.repo)[0], state)

    def test_unstaged_executable_mode_changes_source_state(self):
        before, _ = local.snapshot(self.repo)
        (self.repo / "main.go").chmod(0o755)
        output = self.base / "snapshot"
        after, _ = local.snapshot(self.repo, output)
        self.assertNotEqual(after, before)
        self.assertTrue((output / "main.go").stat().st_mode & 0o100)

    def test_commit_binding_and_unstaged_changes(self):
        revision = self.commit()
        self.assertEqual(local.snapshot(self.repo)[0], local.snapshot(self.repo, revision=revision)[0])
        (self.repo / "main.go").write_text("package changed\n")
        with self.assertRaisesRegex(ValueError, "clean worktree"):
            local.snapshot(self.repo, revision=revision)
        self.commit_after_stage()
        with self.assertRaisesRegex(ValueError, "exact commit"):
            local.snapshot(self.repo, revision=revision)

    def commit_after_stage(self):
        local.git(self.repo, "add", "main.go")
        return self.commit()

    def test_refuses_symbolic_link(self):
        (self.repo / "main.go").unlink()
        (self.repo / "main.go").symlink_to(self.base / "private")
        (self.base / "private").write_text("private")
        with self.assertRaisesRegex(ValueError, "symbolic links"):
            local.snapshot(self.repo)

    def test_extractor_environment_excludes_private_settings_and_bytecode(self):
        work = self.base / "work"
        with patch.dict(os.environ, {"GLANCE_OIDC_CLIENT_SECRET": "fixture", "GOFLAGS": "-tags=custom"}):
            env = local.environment(work, 2)
        self.assertNotIn("GLANCE_OIDC_CLIENT_SECRET", env)
        self.assertEqual(env["GOFLAGS"], "-p=2")
        self.assertEqual(env["PYTHONDONTWRITEBYTECODE"], "1")
        self.assertEqual(env["HOME"], str(work / "home"))
        stale_config = Path(env["HOME"]) / "stale"
        stale_config.touch()
        module_cache = Path(env["GOMODCACHE"]) / "retained"
        module_cache.touch()
        local.environment(work, 2)
        self.assertFalse(stale_config.exists())
        self.assertTrue(module_cache.exists())

    def test_select_go_toolchain_uses_verified_executable(self):
        (self.repo / "go.mod").write_text("module fixture\ngo 1.27.4\n")
        toolchain = self.base / "toolchain"
        executable = toolchain / "bin" / "go"
        executable.parent.mkdir(parents=True)
        executable.write_text("fixture")
        executable.chmod(0o700)
        env = local.environment(self.base / "work", 2)
        info = json.dumps({"GOROOT": str(toolchain), "GOVERSION": "go1.27.4"}).encode()

        with patch.dict(os.environ, {"GLANCE_OIDC_CLIENT_SECRET": "private",
                                     "GOFLAGS": "-tags=custom"}):
            with patch.object(local, "command", return_value=info) as command:
                result = local.select_go_toolchain(self.repo, env)

        self.assertEqual(result["version"], "go1.27.4")
        self.assertEqual(result["toolchain"], local.digest_tree(toolchain))
        self.assertEqual(local.command_path("go", env), str(executable))
        self.assertEqual(env["GOTOOLCHAIN"], "local")
        discovery = command.call_args_list[0].args[2]
        self.assertEqual(discovery["GOTOOLCHAIN"], "go1.27.4")
        self.assertNotIn("GLANCE_OIDC_CLIENT_SECRET", discovery)
        self.assertNotIn("GOFLAGS", discovery)
        self.assertEqual(command.call_args_list[1].args[0][0], str(executable))

    def test_select_go_toolchain_rejects_wrong_version(self):
        (self.repo / "go.mod").write_text("module fixture\ngo 1.27.4\n")
        env = local.environment(self.base / "work", 2)
        with patch.object(local, "command_path", return_value="go"):
            with patch.object(local, "command",
                              return_value=b"{\"GOVERSION\":\"go1.24.6\"}"):
                with self.assertRaisesRegex(ValueError, "required Go toolchain"):
                    local.select_go_toolchain(self.repo, env)

    def test_storage_lock_and_cleanup(self):
        work = self.base / "work"
        with local.locked(work):
            with self.assertRaisesRegex(ValueError, "Another CodeQL"):
                with local.locked(work):
                    self.fail("concurrent scan obtained the lock")
        managed = work / "in-progress"
        managed.mkdir()
        module = managed / "gomod" / "example.org" / "dependency@v1.0.0"
        module.mkdir(parents=True)
        (module / "go.mod").touch()
        module.chmod(0o500)
        outside = self.repo / "outside"
        outside.mkdir()
        outside.chmod(0o500)
        (managed / "external").symlink_to(outside, target_is_directory=True)
        local.remove_directory(managed)
        self.assertFalse(managed.exists())
        self.assertEqual(outside.stat().st_mode & 0o777, 0o500)
        self.assertTrue((self.repo / "main.go").exists())

    def test_missing_bundle_version_and_wrong_archive(self):
        with self.assertRaisesRegex(ValueError, "make codeql-install"):
            local.bundle_details(self.base, {})
        with patch.object(local, "storage"), patch.object(local, "command_path", return_value="curl"):
            def download(args, _cwd, _env, _timeout):
                Path(args[-2]).write_bytes(b"wrong bundle")
            with patch.object(local, "command", side_effect=download):
                with self.assertRaisesRegex(ValueError, "checksum mismatch"):
                    local.install(self.base, self.base / "bundle", {})
        self.assertFalse((self.base / "installing").exists())

        scanner = self.base / "codeql"
        scanner.mkdir()
        (scanner / "codeql").write_text("fixture")
        files = local.digest_tree(scanner)
        (self.base / "receipt.json").write_text(json.dumps({"archive": local.ARCHIVE_SHA256, "files": files}))
        with patch.object(local, "command", return_value=b'{"version":"1.0.0"}'):
            with self.assertRaisesRegex(ValueError, "required, found 1.0.0"):
                local.bundle_details(self.base, {})
        (scanner / "codeql").write_text("replacement")
        with self.assertRaisesRegex(ValueError, "differs from its verified bundle"):
            local.bundle_details(self.base, {})

    def test_external_go_replacement_is_rejected(self):
        (self.repo / "dependency").mkdir()
        paths = {"go.mod", "dependency/go.mod"}
        def module(path):
            return json.dumps({"Replace": [{"New": {"Path": path}}]}).encode()

        with patch.object(local, "command_path", return_value="go"), patch.object(local, "command") as command:
            command.side_effect = [b"{}", module("./dependency")]
            self.assertEqual(len(local.local_modules(self.repo, paths, {})), 2)
            command.side_effect = [b"{}", module("../outside")]
            with self.assertRaisesRegex(ValueError, "indexed module inside the snapshot"):
                local.local_modules(self.repo, paths, {})

    def test_autobuild_module_normalization_is_recorded_and_restored(self):
        (self.repo / "go.mod").write_text("original")
        scan = self.base / "scan"
        scan.mkdir()
        (scan / "go.mod").write_text("normalized")
        (scan / "go.sum").write_text("generated")
        with patch.object(local, "local_modules"):
            result = local.restore_autobuild_modules(
                scan, self.repo, {"go.mod"}, {"go.mod": (local.digest(self.repo / "go.mod"), False)},
                [Path("go.mod")], {})
        self.assertEqual(set(result), {"go.mod", "go.sum"})
        self.assertEqual((scan / "go.mod").read_text(), "original")
        self.assertFalse((scan / "go.sum").exists())

    def test_typescript_coverage_requires_indexed_first_party_source(self):
        vendor = next(iter(local.DEFAULT_MINIFIED))
        paths = {"new.ts", "vendor/first-party.min.js", vendor}
        actual = local.expected_sources("javascript-typescript", paths)
        self.assertIn("new.ts", actual)
        self.assertIn("vendor/first-party.min.js", actual)
        self.assertNotIn(vendor, actual)

    def test_process_timeout_and_interrupt(self):
        args = [sys.executable, "-c", "import time; time.sleep(5)"]
        with self.assertRaises(subprocess.TimeoutExpired):
            local.command(args, self.repo, os.environ.copy(), 0.05)
        ready = self.base / "ready"
        child = f"from pathlib import Path; import time; Path({str(ready)!r}).touch(); time.sleep(20)"
        code = (
            "import os, signal, sys; "
            "from pathlib import Path; import local_codeql as m; "
            "signal.signal(signal.SIGTERM, m.interrupted); "
            f"m.command([sys.executable, '-c', {child!r}], Path.cwd(), os.environ, 25)"
        )
        tools = str(Path(local.__file__).resolve().parent)
        with subprocess.Popen([sys.executable, "-c", code], cwd=self.repo,
                              env={**os.environ, "PYTHONPATH": tools},
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as process:
            for _ in range(300):
                if ready.exists() or process.poll() is not None:
                    break
                time.sleep(0.01)
            process.send_signal(signal.SIGTERM)
            output, _ = process.communicate(timeout=6)
        self.assertTrue(ready.exists(), output.decode())
        self.assertIn("Received signal 15", output.decode())

    def test_make_push_and_pr_create_fail_before_external_operations(self):
        self.commit()
        project = Path(local.__file__).resolve().parents[1]
        for name in ("Makefile", "scripts/local_codeql.py", "scripts/local_codeql_sarif.py",
                     "scripts/pr_security.py"):
            target = self.repo / name
            target.parent.mkdir(exist_ok=True)
            shutil.copyfile(project / name, target)
        local.git(self.repo, "add", ".")
        revision = self.commit()
        body = self.base / "body"
        body.write_text("local test")
        # A local-only remote, with its branch seeded without a push.
        remote = self.base / "origin.git"
        subprocess.run(["git", "clone", "-q", "--bare", self.repo, remote], check=True)
        local.git(self.repo, "remote", "add", "origin", str(remote))
        local.git(self.repo, "fetch", "-q", "origin")
        local.git(self.repo, "branch", "--set-upstream-to", "origin/feature/test")
        marker = self.base / "operation"
        hooks = self.base / "hooks"
        hooks.mkdir()
        hook = hooks / "pre-push"
        hook.write_text(f"#!/bin/sh\n touch '{marker}'\n")
        hook.chmod(0o700)
        local.git(self.repo, "config", "core.hooksPath", str(hooks))
        gh = hooks / "gh"
        gh.write_text(f"#!/bin/sh\n touch '{marker}'\n")
        gh.chmod(0o700)
        env = {**os.environ, "XDG_CACHE_HOME": str(self.base / "cache"), "LANGUAGE": "go",
               "PATH": f"{hooks}:{os.environ['PATH']}"}
        for target in ("push", "pr-create"):
            result = subprocess.run(["make", target, "TITLE=Fixture", f"BODY_FILE={body}"],
                                    cwd=self.repo, env=env, capture_output=True, text=True, timeout=20)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("Pinned CodeQL bundle is missing", result.stdout + result.stderr)
            self.assertFalse(marker.exists())
        self.assertEqual(local.git(self.repo, "rev-parse", "origin/feature/test").decode().strip(), revision)
