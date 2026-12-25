import contextlib
import io
import json
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import local_race_validation as policy


ROOT = Path(__file__).resolve().parents[1]


class LocalRaceTests(unittest.TestCase):
    def setUp(self):
        self.directory = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.path = self.directory / "receipt.json"
        self.original = {"revision": "a" * 40, "fingerprint": "first"}
        self.promoted = dict(self.original, revision="b" * 40)

    def test_reuse_requires_same_fingerprint_recent_ancestral_revision(self):
        receipt = dict(self.original, recorded_at=100)
        with patch.object(policy, "command") as command:
            self.assertTrue(policy.reusable(receipt, self.promoted, 101))
            command.assert_called_once_with("git", "merge-base", "--is-ancestor",
                                            self.original["revision"], self.promoted["revision"])
            for candidate, now in ((None, 101), (dict(self.promoted, fingerprint="changed"), 101),
                                   (self.promoted, 100 + policy.MAX_AGE + 1), (self.promoted, 99)):
                self.assertFalse(policy.reusable(receipt, candidate, now))
            command.side_effect = subprocess.CalledProcessError(1, "git")
            with self.assertRaises(subprocess.CalledProcessError):
                policy.reusable(receipt, self.promoted, 101)

    def test_full_race_always_runs_and_records_only_unchanged_success(self):
        for status, after, recorded in ((0, self.original, True), (1, self.original, False),
                                        (0, self.promoted, False), (0, None, False)):
            with self.subTest(status=status, after=after):
                self.path.write_text("old evidence")
                with patch.object(policy, "receipt_path", return_value=self.path), \
                     patch.object(policy, "snapshot", side_effect=[self.original, after]), \
                     patch.object(policy.subprocess, "run", return_value=subprocess.CompletedProcess([], status)) as run:
                    self.assertEqual(policy.run(), status)
                    run.assert_called_once_with(["go", "test", "-race", "./..."])
                self.assertEqual(self.path.exists(), recorded)
                if recorded:
                    proof = json.loads(self.path.read_text())
                    self.assertEqual(proof["fingerprint"], self.original["fingerprint"])
                    self.assertEqual(self.path.stat().st_mode & 0o777, 0o600)

    def test_dirty_or_unavailable_snapshot_still_tests(self):
        self.path.write_text("old evidence")
        with patch.object(policy, "receipt_path", return_value=self.path), \
             patch.object(policy, "snapshot", return_value=None), \
             patch.object(policy.subprocess, "run", return_value=subprocess.CompletedProcess([], 0)) as run:
            self.assertEqual(policy.run(), 0)
            run.assert_called_once()
        self.assertFalse(self.path.exists())

    def test_go_environment_normalizes_only_generated_build_suffix(self):
        flags = "-fPIC -ffile-prefix-map=/tmp/go-build111=/tmp/go-build -gno-record-gcc-switches"
        original = {"GOGCCFLAGS": flags, "CGO_CFLAGS": "-O2"}
        changed_suffix = dict(original, GOGCCFLAGS=flags.replace("go-build111", "go-build222"))
        normalized = policy.normalize_go_environment(original)
        self.assertEqual(normalized, policy.normalize_go_environment(changed_suffix))
        self.assertEqual(original["GOGCCFLAGS"], flags)
        for changed in (
            dict(original, GOGCCFLAGS=flags.replace("/tmp/go-build111", "/var/tmp/go-build111")),
            dict(original, GOGCCFLAGS=flags.replace("=/tmp/go-build ", "=/custom/build ")),
            dict(original, GOGCCFLAGS=flags.replace("-fPIC", "-fPIE")),
            dict(original, GOGCCFLAGS=flags.replace("go-build111", "go-build-custom")),
            dict(original, CGO_CFLAGS="-O3"),
        ):
            self.assertNotEqual(normalized, policy.normalize_go_environment(changed))

    def test_snapshot_diagnostics_do_not_expose_exception_details(self):
        for failure, expected in (
            (policy.EvidenceUnavailable("ignored source inputs"), "ignored source inputs"),
            (ValueError("private sentinel"), "input inspection failed (ValueError)"),
            (subprocess.TimeoutExpired(["private sentinel"], 30), "input inspection failed (TimeoutExpired)"),
        ):
            with self.subTest(expected=expected), patch.dict(os.environ, {"GITHUB_ACTIONS": "false"}), \
                 patch.object(policy, "capture", side_effect=failure), contextlib.redirect_stdout(io.StringIO()) as output:
                self.assertIsNone(policy.snapshot("before race tests"))
                self.assertIn(expected, output.getvalue())
                self.assertNotIn("private sentinel", output.getvalue())

    def test_verification_fails_closed_and_uses_private_receipt(self):
        with patch.object(policy, "receipt_path", return_value=self.path), \
             patch.object(policy, "snapshot", return_value=self.promoted), \
             patch.object(policy, "command"):
            self.assertEqual(policy.verify(), 1)
            policy.write_receipt(self.path, self.original)
            self.assertEqual(policy.verify(), 0)
            self.path.chmod(0o644)
            self.assertEqual(policy.verify(), 1)
            self.path.chmod(0o600)
            self.path.write_text("malformed")
            self.assertEqual(policy.verify(), 1)

    def test_capture_binds_tree_environment_and_clean_index(self):
        old = Path.cwd()
        os.chdir(self.directory)
        self.addCleanup(os.chdir, old)
        policy.git("init", "-q")
        policy.git("config", "user.name", "Fixture")
        policy.git("config", "user.email", "fixture@example.invalid")
        (self.directory / "go.mod").write_text("module example.test/fixture\n")
        (self.directory / ".gitignore").write_text("ignored.go\n")
        policy.git("add", ".")
        policy.git("commit", "-qm", "fixture")
        actual_command = policy.command
        go_state = {"GOFLAGS": "", "GOWORK": "", "GOMOD": str(self.directory / "go.mod"),
                    "CC": "cc", "GOVERSION": "go-fixture",
                    "GOGCCFLAGS": "-fPIC -ffile-prefix-map=/tmp/go-build123=/tmp/go-build"}
        modules = {"Path": "example.test/fixture", "Main": True}

        def command(*args):
            if args[:3] == ("go", "env", "-json"):
                return json.dumps(go_state)
            if args[:3] == ("go", "list", "-m"):
                return json.dumps(modules)
            if args == ("go", "mod", "verify") or args == ("cc", "--version"):
                return "fixture"
            return actual_command(*args)

        with patch.object(policy, "command", side_effect=command), \
             patch.dict(os.environ, {"GITHUB_ACTIONS": "false"}):
            original = policy.capture()
            go_state["GOGCCFLAGS"] = go_state["GOGCCFLAGS"].replace("go-build123", "go-build456")
            self.assertEqual(original, policy.capture())
            go_state["GOGCCFLAGS"] += " -g"
            self.assertNotEqual(original["fingerprint"], policy.capture()["fingerprint"])
            go_state["GOGCCFLAGS"] = go_state["GOGCCFLAGS"].removesuffix(" -g")
            policy.git("commit", "--allow-empty", "-qm", "identical tree")
            promoted = policy.capture()
            self.assertNotEqual(original["revision"], promoted["revision"])
            self.assertEqual(original["fingerprint"], promoted["fingerprint"])
            with patch.dict(os.environ, {"GLANCE_TEST_FIXTURE": "changed"}):
                self.assertNotEqual(policy.capture()["fingerprint"], promoted["fingerprint"])
            (self.directory / "ignored.go").write_text("package fixture")
            self.assertIsNone(policy.snapshot())
            (self.directory / "ignored.go").unlink()
            policy.git("update-index", "--assume-unchanged", "go.mod")
            self.assertIsNone(policy.snapshot())
            policy.git("update-index", "--no-assume-unchanged", "go.mod")
            go_state["GOFLAGS"] = "-run=TestOne"
            self.assertIsNone(policy.snapshot())
            go_state["GOFLAGS"] = ""
            modules["Replace"] = {"Dir": str(self.directory.parent)}
            self.assertIsNone(policy.snapshot())

    def test_release_target_selects_full_gate_unless_proof_verified(self):
        shutil.copy(ROOT / "Makefile", self.directory)
        scripts = self.directory / "scripts"
        scripts.mkdir()
        shim = self.directory / "make-shim"
        shim.write_text("#!/bin/sh\nprintf '%s\\n' \"$1\"\nexit 17\n")
        shim.chmod(0o700)
        verifier = scripts / "local_race_validation.py"
        for status, target in ((0, "validate-common"), (1, "validate"), (2, "validate")):
            with self.subTest(status=status):
                verifier.write_text(f"raise SystemExit({status})\n")
                result = subprocess.run(["make", "--no-print-directory", "validate-release",
                                         f"MAKE={shim}"], cwd=self.directory,
                                        env=dict(os.environ, MAKEFLAGS="", MAKEOVERRIDES=""),
                                        capture_output=True, text=True, timeout=10)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stdout.strip(), target)
        makefile = (ROOT / "Makefile").read_text()
        self.assertIn("validate: check validate-common", makefile)
        self.assertIn("validate-common: check-pr-common frontend-check visual-check vuln", makefile)
        self.assertIn('$(MAKE) validate-release BASE_REF=origin/$(STABLE_BRANCH)', makefile)


if __name__ == "__main__":
    unittest.main()
