"""Regression tests for exact-revision CodeQL readiness."""

import unittest
from unittest.mock import patch

import pr_security as security


class SecurityReadinessTests(unittest.TestCase):
    expected = ("a" * 40, "b" * 40, "c" * 40)

    def setUp(self):
        workflow = patch.object(security, "workflow_ready", return_value=True)
        workflow.start()
        self.addCleanup(workflow.stop)

    def analyses(self):
        return [
            {
                "id": index,
                "ref": "refs/pull/506/merge",
                "commit_sha": self.expected[2],
                "tool": {"name": "CodeQL"},
                "analysis_key": ".github/workflows/codeql.yaml:analyze",
                "category": category,
                "error": "",
            }
            for index, category in enumerate(sorted(security.CATEGORIES), 1)
        ]

    def check(self, analyses):
        with patch.object(security, "revision", return_value=self.expected):
            with patch.object(security, "api", return_value=analyses):
                return security.ready("test/glance", 506, self.expected)

    def test_complete_analysis(self):
        self.assertTrue(self.check(self.analyses()))

    def test_missing_category(self):
        self.assertFalse(self.check(self.analyses()[:-1]))

    def test_no_analyses(self):
        self.assertFalse(self.check([]))

    def test_stale_revision(self):
        analyses = self.analyses()
        analyses[0]["commit_sha"] = "d" * 40
        self.assertFalse(self.check(analyses))

    def test_wrong_ref(self):
        analyses = self.analyses()
        analyses[0]["ref"] = "refs/heads/main"
        self.assertFalse(self.check(analyses))

    def test_wrong_analysis_configuration(self):
        analyses = self.analyses()
        analyses[0]["analysis_key"] = "obsolete"
        self.assertFalse(self.check(analyses))

    def test_wrong_tool(self):
        analyses = self.analyses()
        analyses[0]["tool"]["name"] = "Other"
        self.assertFalse(self.check(analyses))

    def test_failed_analysis(self):
        analyses = self.analyses()
        analyses[0]["error"] = "Analysis failed"
        with self.assertRaises(ValueError):
            self.check(analyses)

    def test_newer_failed_analysis(self):
        analyses = self.analyses()
        analyses.append(dict(analyses[0], id=100, error="Failed rerun"))
        with self.assertRaises(ValueError):
            self.check(analyses)

    def test_changed_revision_before_analysis(self):
        with patch.object(security, "revision", return_value=("d" * 40, *self.expected[1:])):
            with self.assertRaises(ValueError):
                security.ready("test/glance", 506, self.expected)

    def test_changed_revision_after_analysis(self):
        changed = ("d" * 40, *self.expected[1:])
        with patch.object(security, "revision", side_effect=[self.expected, changed]):
            with patch.object(security, "api", return_value=self.analyses()):
                with self.assertRaises(ValueError):
                    security.ready("test/glance", 506, self.expected)

    def test_api_failure(self):
        with patch.object(security, "revision", return_value=self.expected):
            with patch.object(security, "api", side_effect=ValueError("API unavailable")):
                with self.assertRaises(ValueError):
                    security.ready("test/glance", 506, self.expected)


class WorkflowReadinessTests(unittest.TestCase):
    head = "a" * 40

    def run_record(self, **changes):
        return dict({
            "id": 100,
            "run_attempt": 1,
            "head_sha": self.head,
            "event": "pull_request",
            "status": "completed",
            "conclusion": "success",
        }, **changes)

    def jobs(self):
        return [
            {
                "name": f"Analyze ({language})",
                "status": "completed",
                "conclusion": "success",
            }
            for language in sorted(security.LANGUAGES)
        ]

    def check(self, runs, jobs=None):
        if jobs is None:
            jobs = self.jobs()
        with patch.object(security, "api", side_effect=[
            {"workflow_runs": runs},
            {"jobs": jobs},
        ]):
            return security.workflow_ready("test/glance", self.head)

    def test_missing_language_job(self):
        with self.assertRaises(ValueError):
            self.check([self.run_record()], self.jobs()[:-1])

    def test_duplicate_language_job(self):
        jobs = self.jobs()
        jobs[-1] = jobs[0]
        with self.assertRaises(ValueError):
            self.check([self.run_record()], jobs)

    def test_unsuccessful_language_job(self):
        for conclusion in ("failure", "cancelled", "skipped", "timed_out"):
            with self.subTest(conclusion=conclusion):
                jobs = self.jobs()
                jobs[0]["conclusion"] = conclusion
                with self.assertRaises(ValueError):
                    self.check([self.run_record()], jobs)

    def test_successful_workflow(self):
        self.assertTrue(self.check([self.run_record()]))

    def test_missing_workflow(self):
        self.assertFalse(self.check([]))

    def test_stale_workflow(self):
        self.assertFalse(self.check([self.run_record(head_sha="b" * 40)]))

    def test_pending_workflow(self):
        self.assertFalse(self.check([self.run_record(status="in_progress", conclusion=None)]))

    def test_unsuccessful_workflow(self):
        for conclusion in ("failure", "cancelled", "skipped", "timed_out"):
            with self.subTest(conclusion=conclusion):
                with self.assertRaises(ValueError):
                    self.check([self.run_record(conclusion=conclusion)])

    def test_newer_failed_workflow(self):
        with self.assertRaises(ValueError):
            self.check([
                self.run_record(),
                self.run_record(id=101, conclusion="failure"),
            ])


if __name__ == "__main__":
    unittest.main()
