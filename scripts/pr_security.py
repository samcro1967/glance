"""Verify exact-revision CodeQL analysis readiness before merging."""

import argparse
import json
import subprocess
import sys
import time

from urllib.parse import urlencode

LANGUAGES = {"go", "javascript-typescript", "python", "actions"}
CATEGORIES = {f"/language:{language}" for language in LANGUAGES}


def api(endpoint, paginate=False):
    command = ["gh", "api"]
    if paginate:
        command.append("--paginate")
    command.append(endpoint)
    result = subprocess.run(command, capture_output=True, text=True, timeout=60, check=True)
    if not paginate:
        return json.loads(result.stdout)
    decoder = json.JSONDecoder()
    remaining = result.stdout.strip()
    pages = []
    if not remaining:
        raise ValueError("Empty paginated API response")
    while remaining:
        page, end = decoder.raw_decode(remaining)
        if not isinstance(page, list):
            raise ValueError("Invalid paginated API response")
        pages.extend(page)
        remaining = remaining[end:].strip()
    return pages


def revision(repo, pr):
    data = api(f"repos/{repo}/pulls/{pr}")
    if data["state"] != "open":
        raise ValueError("Pull request is not open")
    if data["base"]["ref"] not in {"main", "dev"}:
        raise ValueError("Unexpected pull request destination")
    return data["head"]["sha"], data["base"]["sha"], data["merge_commit_sha"]


def workflow_ready(repo, head):
    query = urlencode({
        "event": "pull_request",
        "head_sha": head,
        "per_page": 100,
    })
    response = api(
        f"repos/{repo}/actions/workflows/codeql.yaml/runs?{query}"
    )
    runs = [
        run for run in response["workflow_runs"]
        if run["head_sha"] == head
        and run["event"] == "pull_request"
    ]
    if not runs:
        return False
    latest = max(runs, key=lambda run: run["id"])
    if latest["status"] != "completed":
        return False
    if latest["conclusion"] != "success":
        raise ValueError(
            f"CodeQL workflow concluded: {latest['conclusion']}"
        )
    run_id = latest["id"]
    attempt = latest["run_attempt"]
    response = api(
        f"repos/{repo}/actions/runs/{run_id}/attempts/{attempt}/jobs?per_page=100"
    )
    expected_jobs = {f"Analyze ({language})" for language in LANGUAGES}
    jobs = [
        job for job in response["jobs"]
        if job["name"] in expected_jobs
    ]
    if len(jobs) != len(expected_jobs) or {job["name"] for job in jobs} != expected_jobs:
        raise ValueError("Incomplete CodeQL language job inventory")
    if any(job["status"] != "completed" or job["conclusion"] != "success" for job in jobs):
        raise ValueError("One or more CodeQL language jobs did not succeed")
    return True


def ready(repo, pr, expected):
    if revision(repo, pr) != expected:
        raise ValueError("Pull request revision changed during security verification")
    head, base, merge = expected
    if not merge:
        return False
    ref = f"refs/pull/{pr}/merge"
    query = urlencode({"ref": ref, "per_page": 100})
    analyses = api(f"repos/{repo}/code-scanning/analyses?{query}", paginate=True)
    latest = {}
    for analysis in analyses:
        if (analysis["ref"] != ref or analysis["commit_sha"] != merge
                or analysis["tool"]["name"] != "CodeQL"
                or analysis["analysis_key"] != ".github/workflows/codeql.yaml:analyze"):
            continue
        category = analysis["category"]
        if category not in CATEGORIES:
            continue
        if category not in latest or analysis["id"] > latest[category]["id"]:
            latest[category] = analysis
    if any(item["error"] for item in latest.values()):
        raise ValueError("CodeQL reported an analysis error")
    if set(latest) != CATEGORIES:
        return False
    if not workflow_ready(repo, head):
        return False
    if revision(repo, pr) != expected:
        raise ValueError("Pull request revision changed after security verification")
    return True


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", required=True)
    parser.add_argument("--pr", required=True, type=int)
    parser.add_argument("--head", required=True)
    parser.add_argument("--timeout", type=int, default=3600)
    args = parser.parse_args()
    try:
        expected = revision(args.repo, args.pr)
        if expected[0] != args.head:
            raise ValueError("Unexpected pull request head revision")
        deadline = time.monotonic() + args.timeout
        while True:
            if ready(args.repo, args.pr, expected):
                print("All four exact-revision CodeQL analyses are available.")
                return 0
            if time.monotonic() >= deadline:
                raise ValueError("Timed out waiting for complete CodeQL analysis")
            print("Waiting for exact-revision CodeQL analysis...", flush=True)
            time.sleep(15)
    except (ValueError, KeyError, TypeError, subprocess.SubprocessError) as error:
        print(f"Security verification failed: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
