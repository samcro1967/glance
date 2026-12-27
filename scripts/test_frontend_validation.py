import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


class FrontendValidationTests(unittest.TestCase):
    def setUp(self):
        self.directory = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.bin = self.directory / "bin"
        self.bin.mkdir()
        self.trace = self.directory / "trace"
        self.env = dict(os.environ, PATH=f"{self.bin}:{os.environ['PATH']}",
                        MAKEFLAGS="", MAKEOVERRIDES="", GLANCE_TRACE=str(self.trace))
        self.env.pop("FRONTEND_COVERAGE", None)

    def shim(self, name, source):
        path = self.bin / name
        path.write_text(source)
        path.chmod(0o700)

    def test_validate_all_runs_one_instrumented_frontend_pass(self):
        shutil.copy(ROOT / "Makefile", self.directory)
        # The real test environment file enables global Make exports.
        (self.directory / ".env.test").write_text("TEST_ENV_FIXTURE=1\n")
        # Suppress unrelated suites; preserve the real dependency graph and recipes
        # for the frontend targets. No applications or fixtures are started.
        overrides = self.directory / "override.mk"
        overrides.write_text("validate-common: ; @:\n")
        self.shim("bash", '#!/bin/sh\ntest -z "${FRONTEND_COVERAGE+x}" || exit 18\nprintf "%s\\n" "$*" >> "$GLANCE_TRACE"\n')
        skipped = ("check", "check-pr-common", "visual-check", "vuln", "coverage",
                   "benchmark", "lighthouse", "performance-check")
        for target, expected in (
            ("validate-all", ["frontend-coverage", "login-return", "todo-navigation",
                              "todo-navigation-server"]),
            ("validate", ["frontend", "login-return", "todo-navigation", "todo-navigation-server"]),
            ("frontend-check", ["frontend", "login-return", "todo-navigation", "todo-navigation-server"]),
            ("frontend-coverage", ["frontend-coverage"]),
        ):
            with self.subTest(target=target):
                self.trace.unlink(missing_ok=True)
                args = ["make", "--no-print-directory", "-f", "Makefile", "-f", str(overrides)]
                for name in skipped:
                    args.extend(["-o", name])
                result = subprocess.run([*args, target], cwd=self.directory, env=self.env,
                                        capture_output=True, text=True, timeout=15)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual(self.trace.read_text().splitlines(),
                                 [f"testdata/visual/run.sh {mode}" for mode in expected])
                stages = ('frontend-regression', 'login-return-browser', 'todo-navigation-browser')
                lines = [line for line in result.stderr.splitlines() if line.startswith("[validate-timing]")]
                if target == "validate-all":
                    self.assertEqual(len(lines), 2 * len(stages), lines)
                    for index, stage in enumerate(stages):
                        self.assertEqual(lines[2 * index], f"[validate-timing] start stage={stage}")
                        self.assertRegex(lines[2 * index + 1], rf"^\[validate-timing\] end stage={stage} elapsed=\d+s exit=0$")
                else:
                    self.assertEqual(lines, [])

    def run_browser_fixture(self, mode, failure=""):
        visual = self.directory / "testdata/visual"
        visual.mkdir(parents=True, exist_ok=True)
        for name in ("run.sh", "frontend-coverage.js"):
            shutil.copy(ROOT / "testdata/visual" / name, visual)
        source = self.directory / "internal/glance/static/js"
        source.mkdir(parents=True, exist_ok=True)
        (source / "example.js").write_text("function example() {}\n")
        tmp = self.directory / "tmp"
        tmp.mkdir(exist_ok=True)
        self.trace.unlink(missing_ok=True)
        self.shim("make", '#!/bin/sh\nprintf "make %s\\n" "$*" >> "$GLANCE_TRACE"\n')
        self.shim("node", """#!/usr/bin/env python3
import json
import os
import sys
from pathlib import Path
with open(os.environ["GLANCE_TRACE"], "a") as out:
    if sys.argv[1].endswith("frontend-check.js"):
        coverage = next((arg.split("=", 1)[1] for arg in sys.argv[2:] if arg.startswith("--coverage=")), "")
        print("browser " + coverage, file=out)
        if os.environ["GLANCE_FAILURE"] == "browser":
            sys.exit(19)
        if coverage:
            Path(coverage).write_text(json.dumps([{"url": "http://localhost/static/hash/js/example.js",
                "functions": [{"functionName": "example", "ranges": [{"startOffset": 0,
                "endOffset": 20, "count": 1}]}]}]))
    else:
        print("report " + sys.argv[2], file=out)
        if os.environ["GLANCE_FAILURE"] == "report":
            sys.exit(23)
        real = os.environ["GLANCE_REAL_NODE"]
        out.flush()
        os.execv(real, [real, *sys.argv[1:]])
""")
        env = dict(self.env, TMPDIR=str(tmp), GLANCE_FAILURE=failure,
                   GLANCE_REAL_NODE=shutil.which("node"))
        return subprocess.run(["/bin/bash", str(visual / "run.sh"), mode],
                              cwd=self.directory, env=env, capture_output=True, text=True, timeout=15)

    def test_coverage_report_uses_same_pass_and_cleans_private_output(self):
        for failure, status in (("", 0), ("browser", 19), ("report", 23)):
            with self.subTest(failure=failure):
                result = self.run_browser_fixture("frontend-coverage", failure)
                self.assertEqual(result.returncode, status, result.stdout + result.stderr)
                lines = self.trace.read_text().splitlines()
                browser = next(line for line in lines if line.startswith("browser "))
                output = Path(browser.removeprefix("browser "))
                self.assertFalse(output.parent.exists())
                self.assertTrue(output.parent.name.startswith("glance-frontend-coverage."))
                self.assertEqual(lines.count("make test-instance-start"), 1)
                self.assertEqual(lines.count("make test-instance-stop"), 2)
                self.assertEqual(f"report {output}" in lines, failure != "browser")
                self.assertEqual("Named functions: 1/1 100.0%" in result.stdout, not failure)
                self.assertEqual(list((self.directory / "tmp").iterdir()), [])

    def test_ordinary_run_does_not_enable_coverage(self):
        result = self.run_browser_fixture("frontend")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        lines = self.trace.read_text().splitlines()
        self.assertIn("browser ", lines)
        self.assertFalse(any(line.startswith("report ") for line in lines))
        self.assertEqual(list((self.directory / "tmp").iterdir()), [])


if __name__ == "__main__":
    unittest.main()
