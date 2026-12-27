import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


class GoValidationTests(unittest.TestCase):
    def setUp(self):
        self.directory = Path(self.enterContext(tempfile.TemporaryDirectory()))
        shutil.copy(ROOT / "Makefile", self.directory)
        (self.directory / ".env.test").write_text("TEST_ENV_FIXTURE=1\n")
        self.overrides = self.directory / "overrides.mk"
        self.overrides.write_text("validate-common: ; @:\n")
        self.trace = self.directory / "trace"
        scripts = self.directory / "scripts"
        scripts.mkdir()
        (scripts / "local_race_validation.py").write_text("""import os
with open(os.environ["GLANCE_TRACE"], "a") as out:
    print("race", file=out)
assert "GO_COVERAGE" not in os.environ
assert "FRONTEND_COVERAGE" not in os.environ
assert not any(key in os.environ for key in ("VALIDATION_TIMING", "stage_timing", "shipping_timing", "validation_stage", "go_coverage"))
""")
        binary = self.directory / "bin"
        binary.mkdir()
        shim = binary / "go"
        shim.write_text("""#!/usr/bin/env python3
import os
import sys
from pathlib import Path
assert "GO_COVERAGE" not in os.environ
assert "FRONTEND_COVERAGE" not in os.environ
assert not any(key in os.environ for key in ("VALIDATION_TIMING", "stage_timing", "shipping_timing", "validation_stage", "go_coverage"))
args = sys.argv[1:]
with open(os.environ["GLANCE_TRACE"], "a") as out:
    print(" ".join(args), file=out)
profile = next((a.split("=", 1)[1] for a in args if a.startswith("-coverprofile=")), None)
if profile:
    Path(profile).write_text("mode: set\\n")
    if os.environ.get("GLANCE_FAILURE") == "test":
        sys.exit(19)
if args[:2] == ["tool", "cover"]:
    assert Path(args[2].split("=", 1)[1]).read_text() == "mode: set\\n"
    if os.environ.get("GLANCE_FAILURE") == "report":
        sys.exit(23)
    print("fixture coverage report")
""")
        shim.chmod(0o700)
        self.env = dict(os.environ, PATH=f"{binary}:{os.environ['PATH']}",
                        MAKEFLAGS="", MAKEOVERRIDES="", GLANCE_TRACE=str(self.trace))
        for variable in ("GO_COVERAGE", "FRONTEND_COVERAGE", "COVERAGE_FILE", "GLANCE_FAILURE"):
            self.env.pop(variable, None)

    def make(self, target, *args, failure=""):
        self.trace.unlink(missing_ok=True)
        # Use the actual dependency graph, bypassing only unrelated expensive
        # suites. The Go test, race, coverage, YAML and benchmark recipes run.
        skipped = ("build", "fmt-check", "diff-check", "staged-check", "docs-check",
                   "lint", "frontend-audit", "frontend-unit", "release-engineering-check",
                   "project-announcement-tooling-check", "pr-security-check", "codeql-check",
                   "frontend-check", "visual-check", "vuln", "lighthouse", "performance-check")
        command = ["make", "--no-print-directory", "-f", "Makefile", "-f", str(self.overrides)]
        for name in skipped:
            command.extend(["-o", name])
        return subprocess.run([*command, target, *args], cwd=self.directory,
                              env=dict(self.env, GLANCE_FAILURE=failure),
                              capture_output=True, text=True, timeout=15)

    def test_validate_all_runs_ordinary_go_suite_once_with_coverage(self):
        for target, expected in (
            ("validate-all", ["test -count=1 gopkg.in/yaml.v3",
                              "test ./... -coverprofile=coverage.out",
                              "tool cover -func=coverage.out", "race",
                              "test ./... -run=^$ -bench=. -benchmem"]),
            ("validate", ["test -count=1 gopkg.in/yaml.v3", "test ./...", "race"]),
            ("check", ["test -count=1 gopkg.in/yaml.v3", "test ./...", "race"]),
            ("test", ["test ./..."]),
            ("coverage", ["test ./... -coverprofile=coverage.out", "tool cover -func=coverage.out"]),
        ):
            with self.subTest(target=target):
                result = self.make(target)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual(self.trace.read_text().splitlines(), expected)
                self.assertFalse((self.directory / "coverage.out").exists())
                stages = ('yaml-parser', 'go-test-coverage', 'go-coverage-report', 'go-race', 'go-benchmarks')
                lines = [line for line in result.stderr.splitlines() if line.startswith("[validate-timing]")]
                if target == "validate-all":
                    self.assertEqual(len(lines), 2 * len(stages), lines)
                    for index, stage in enumerate(stages):
                        self.assertEqual(lines[2 * index], f"[validate-timing] start stage={stage}")
                        self.assertRegex(lines[2 * index + 1], rf"^\[validate-timing\] end stage={stage} elapsed=\d+s exit=0$")
                else:
                    self.assertEqual(lines, [])

    def test_coverage_failure_propagates_and_cleans_profile(self):
        for failure in ("test", "report"):
            for target in ("coverage", "validate-all"):
                with self.subTest(failure=failure, target=target):
                    result = self.make(target, "COVERAGE_FILE=profile with spaces.out", failure=failure)
                    self.assertNotEqual(result.returncode, 0)
                    lines = self.trace.read_text().splitlines()
                    self.assertIn("test ./... -coverprofile=profile with spaces.out", lines)
                    self.assertEqual("tool cover -func=profile with spaces.out" in lines,
                                     failure == "report")
                    self.assertNotIn("race", lines)
                    if target == "validate-all":
                        stage, status = ("go-test-coverage", 19) if failure == "test" else ("go-coverage-report", 23)
                        self.assertRegex(result.stderr, rf"\[validate-timing\] end stage={stage} elapsed=\d+s exit={status}")
                        self.assertNotIn("start stage=go-race", result.stderr)
                        self.assertNotIn("start stage=go-benchmarks", result.stderr)
                    else:
                        self.assertNotIn("[validate-timing]", result.stderr)
                    self.assertFalse((self.directory / "profile with spaces.out").exists())

    def test_existing_coverage_profile_is_never_overwritten_or_removed(self):
        path = self.directory / "coverage.out"
        path.write_text("keep existing contents")
        result = self.make("coverage")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Refusing to overwrite existing Go coverage profile", result.stderr)
        self.assertEqual(path.read_text(), "keep existing contents")
        self.assertFalse(self.trace.exists())
        path.unlink()
        path.symlink_to(self.directory / "missing-target")
        result = self.make("coverage")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue(path.is_symlink())
        self.assertFalse((self.directory / "missing-target").exists())


if __name__ == "__main__":
    unittest.main()
