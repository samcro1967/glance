import copy
import hashlib
import io
import json
import subprocess
import unittest
import zipfile
from datetime import datetime, timedelta, timezone
from pathlib import Path
from unittest.mock import patch

import pr_race_reuse as policy


class RaceReuseTests(unittest.TestCase):
    def setUp(self):
        self.repo = "owner/glance"
        self.now = datetime.now(timezone.utc)
        self.proof = {
            "repo": self.repo, "pr": 12, "head": "a" * 40, "base": "b" * 40,
            "checkout": "c" * 40, "tree": "d" * 40,
            "direction": ["ship/example", "dev"], "run": 100, "attempt": 2,
            "environment": {"ImageVersion": "runner1", "go": {"GOVERSION": "go1.27.5"}},
        }
        self.current = dict(self.proof, pr=13, head="e" * 40, base="f" * 40,
                            direction=["dev", "main"], run=101, attempt=1)
        ref = lambda name, commit: {"ref": name, "sha": commit,
                                    "repo": {"full_name": self.repo}}
        self.pr = {"number": 12, "merged": True, "merge_commit_sha": "1" * 40,
                   "head": ref("ship/example", self.proof["head"]),
                   "base": ref("dev", self.proof["base"])}
        self.run = {"id": 100, "run_attempt": 2, "event": "pull_request",
                    "status": "completed", "conclusion": "success",
                    "path": policy.WORKFLOW, "head_repository": {"full_name": self.repo},
                    "head_sha": self.proof["head"], "pull_requests": [self.pr],
                    "updated_at": self.now.isoformat()}
        self.checkout = {"sha": self.proof["checkout"], "tree": {"sha": self.proof["tree"]},
                         "parents": [{"sha": self.proof["base"]}, {"sha": self.proof["head"]}]}

    def test_only_recent_successful_same_repository_workflow_runs(self):
        self.assertTrue(policy.run_eligible(self.run, self.current, self.now))
        for key, value in {
            "id": 101, "event": "push", "status": "in_progress", "conclusion": "failure",
            "path": "other.yml", "head_repository": {"full_name": "fork/glance"},
            "updated_at": (self.now - timedelta(hours=25)).isoformat(),
        }.items():
            with self.subTest(key=key):
                self.assertFalse(policy.run_eligible(dict(self.run, **{key: value}),
                                                     self.current, self.now))

    def test_proof_matches_actual_checkout_and_merged_ancestry(self):
        with patch.object(policy, "git", return_value=self.current["tree"]), \
             patch.object(policy, "command") as command:
            policy.verify(self.current, self.run, self.proof, self.pr, self.checkout)
            command.assert_called_once_with("git", "merge-base", "--is-ancestor",
                                            self.pr["merge_commit_sha"], self.current["head"])
            command.side_effect = subprocess.CalledProcessError(1, "git")
            with self.assertRaises(subprocess.CalledProcessError):
                policy.verify(self.current, self.run, self.proof, self.pr, self.checkout)

    def test_mismatch_is_never_reusable(self):
        cases = [
            (0, "tree", "0" * 40), (0, "environment", {}), (0, "repo", "foreign/glance"),
            (1, "head_sha", "0" * 40), (1, "pull_requests", []), (1, "run_attempt", 1),
            (2, "base", "0" * 40), (2, "checkout", "0" * 40), (2, "pr", 99),
            (3, "merged", False), (3, "head", {"sha": self.proof["head"],
                                               "repo": {"full_name": "fork/glance"}}),
            (4, "tree", {"sha": "0" * 40}), (4, "parents", []),
        ]
        for number, key, value in cases:
            with self.subTest(number=number, key=key):
                inputs = copy.deepcopy([self.current, self.run, self.proof, self.pr, self.checkout])
                inputs[number][key] = value
                with patch.object(policy, "git", return_value=self.current["tree"]), \
                     patch.object(policy, "command"), self.assertRaises(ValueError):
                    policy.verify(*inputs)
        with patch.object(policy, "git", return_value="0" * 40), self.assertRaises(ValueError):
            policy.verify(self.current, self.run, self.proof, self.pr, self.checkout)

    def test_lookup_reuses_only_internal_ancestral_promotion(self):
        responses = [{"workflow_runs": [self.run]}, self.pr, self.checkout]
        for direction in (["dev", "main"], ["main", "dev"]):
            with self.subTest(direction=direction), \
                 patch.object(policy, "git", return_value=self.current["tree"]), \
                 patch.object(policy, "command"), \
                 patch.object(policy, "api", side_effect=responses), \
                 patch.object(policy, "load_proof", return_value=self.proof):
                self.assertEqual(policy.find_reuse(dict(self.current, direction=direction)), 100)
        with patch.object(policy, "api") as api, self.assertRaises(ValueError):
            policy.find_reuse(dict(self.current, direction=["feature", "dev"]))
        api.assert_not_called()
        with patch.object(policy, "api") as api, \
             patch.object(policy, "command", side_effect=subprocess.CalledProcessError(1, "git")), \
             self.assertRaises(subprocess.CalledProcessError):
            policy.find_reuse(self.current)
        api.assert_not_called()

    def test_missing_or_invalid_evidence_falls_back(self):
        with patch.object(policy, "git", return_value=self.current["tree"]), \
             patch.object(policy, "command"), \
             patch.object(policy, "api", return_value={"workflow_runs": [self.run]}), \
             patch.object(policy, "load_proof", side_effect=ValueError("missing")):
            self.assertIsNone(policy.find_reuse(self.current))

    def test_artifact_digest_and_exact_archive_entry(self):
        def archive(name):
            buffer = io.BytesIO()
            with zipfile.ZipFile(buffer, "w") as z:
                z.writestr(name, json.dumps(self.proof))
            return buffer.getvalue()

        for name, valid_digest, expected in (
            ("race-proof.json", True, True), ("race-proof.json", False, False),
            ("../race-proof.json", True, False),
        ):
            with self.subTest(name=name, digest=valid_digest):
                raw = archive(name)
                artifact = {"id": 1, "name": "race-proof-100-2", "expired": False,
                            "size_in_bytes": len(raw),
                            "digest": "sha256:" + (hashlib.sha256(raw).hexdigest()
                                                   if valid_digest else "0" * 64)}
                with patch.object(policy, "api", return_value={"artifacts": [artifact]}), \
                     patch.object(policy, "command", return_value=raw):
                    if expected:
                        self.assertEqual(policy.load_proof(self.repo, self.run), self.proof)
                    else:
                        with self.assertRaises(ValueError):
                            policy.load_proof(self.repo, self.run)

    def test_workflow_reuse_never_creates_fresh_evidence(self):
        root = Path(__file__).resolve().parents[1]
        workflow = (root / policy.WORKFLOW).read_text()
        makefile = (root / "Makefile").read_text()
        self.assertIn("if timeout 60s python3 scripts/pr_race_reuse.py reuse; then", workflow)
        self.assertIn("if: steps.race.outputs.reused != 'true'\n        run: make check ", workflow)
        self.assertIn("if: steps.race.outputs.reused == 'true'\n        run: make check-pr-common ", workflow)
        self.assertIn("if: steps.race.outputs.reused != 'true'\n        id: race-proof", workflow)
        self.assertIn("if: steps.race-proof.outputs.recorded == 'true'", workflow)
        self.assertIn("check: test-yaml-parser test test-race check-pr-common", makefile)
        self.assertIn("validate: check ", makefile)


if __name__ == "__main__":
    unittest.main()
