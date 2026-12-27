"""Reuse only an exact, recently validated race-test tree for internal PRs."""

import argparse
import hashlib
import io
import json
import os
import re
import subprocess
import sys
import zipfile
from datetime import datetime, timedelta, timezone
from pathlib import Path


WORKFLOW = ".github/workflows/pr-validation.yaml"
MAX_AGE = timedelta(hours=24)
MAX_PROOF_SIZE = 16384


def command(*args):
    return subprocess.run(args, check=True, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, timeout=30).stdout


def git(*args):
    return command("git", *args).decode().strip()


def api(repo, path, *args):
    return json.loads(command("gh", "api", f"repos/{repo}/{path}", *args))


def require(condition):
    if not condition:
        raise ValueError("validation evidence does not match")


def sha(value):
    require(isinstance(value, str) and re.fullmatch(r"[0-9a-f]{40}", value))
    return value


def environment():
    keys = ("ImageOS", "ImageVersion", "RUNNER_OS", "RUNNER_ARCH")
    result = {key: os.environ[key] for key in keys}
    require(all(result.values()))
    result["go"] = json.loads(command("go", "env", "-json", "GOVERSION",
                                      "GOOS", "GOARCH", "CGO_ENABLED",
                                      "GOEXPERIMENT", "GOFLAGS", "GOTOOLCHAIN"))
    result["compiler"] = command("cc", "--version").decode().strip()
    return result


def current():
    event = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text())
    repo = os.environ["GITHUB_REPOSITORY"]
    pr = event["pull_request"]
    head, base = sha(pr["head"]["sha"]), sha(pr["base"]["sha"])
    checkout = sha(git("rev-parse", "HEAD"))
    require(checkout == os.environ["GITHUB_SHA"])
    require(git("show", "-s", "--format=%P", checkout).split() == [base, head])
    require(pr["head"]["repo"]["full_name"] == repo == pr["base"]["repo"]["full_name"])
    require(not git("status", "--porcelain"))
    return {
        "repo": repo, "pr": pr["number"], "head": head, "base": base,
        "checkout": checkout, "tree": sha(git("rev-parse", "HEAD^{tree}")),
        "direction": [pr["head"]["ref"], pr["base"]["ref"]],
        "run": int(os.environ["GITHUB_RUN_ID"]),
        "attempt": int(os.environ["GITHUB_RUN_ATTEMPT"]),
        "environment": environment(),
    }


def artifact_name(run, attempt):
    return f"race-proof-{run}-{attempt}"


def load_proof(repo, run):
    name = artifact_name(run["id"], run["run_attempt"])
    artifacts = api(repo, f"actions/runs/{run['id']}/artifacts",
                    "--method", "GET", "-f", f"name={name}")["artifacts"]
    matches = [a for a in artifacts if a["name"] == name and not a["expired"]]
    require(len(matches) == 1)
    artifact = matches[0]
    require(0 < artifact["size_in_bytes"] <= MAX_PROOF_SIZE)
    raw = command("gh", "api", f"repos/{repo}/actions/artifacts/{artifact['id']}/zip")
    require(len(raw) <= MAX_PROOF_SIZE)
    require(artifact["digest"] == "sha256:" + hashlib.sha256(raw).hexdigest())
    with zipfile.ZipFile(io.BytesIO(raw)) as archive:
        require(archive.namelist() == ["race-proof.json"])
        require(archive.getinfo("race-proof.json").file_size <= MAX_PROOF_SIZE)
        return json.loads(archive.read("race-proof.json"))


def run_eligible(run, candidate, now):
    stamp = datetime.fromisoformat(run["updated_at"].replace("Z", "+00:00"))
    return (
        run["id"] != candidate["run"]
        and run["event"] == "pull_request"
        and run["status"] == "completed"
        and run["conclusion"] == "success"
        and run["path"] == WORKFLOW
        and run["head_repository"]["full_name"] == candidate["repo"]
        and timedelta(0) <= now - stamp <= MAX_AGE
    )


def verify(candidate, run, proof, pr, checkout):
    """Bind the uploaded proof to GitHub's successful run and merged PR."""
    require(proof["repo"] == candidate["repo"])
    require(proof["tree"] == candidate["tree"])
    require(proof["environment"] == candidate["environment"])
    require(proof["run"] == run["id"] and proof["attempt"] == run["run_attempt"])
    require(sha(proof["head"]) == run["head_sha"] == pr["head"]["sha"])
    require(proof["pr"] == pr["number"] and proof["pr"] != candidate["pr"])
    require(any(p["number"] == proof["pr"] and p["head"]["sha"] == proof["head"]
                and p["base"]["sha"] == proof["base"] for p in run["pull_requests"]))
    require(pr["merged"] is True)
    require(pr["head"]["repo"]["full_name"] == pr["base"]["repo"]["full_name"] == candidate["repo"])
    require(proof["direction"] == [pr["head"]["ref"], pr["base"]["ref"]])
    require(checkout["sha"] == sha(proof["checkout"]))
    require(checkout["tree"]["sha"] == proof["tree"])
    require([p["sha"] for p in checkout["parents"]] == [sha(proof["base"]), proof["head"]])
    # The prior tested merge must actually have integrated this identical tree.
    merged = sha(pr["merge_commit_sha"])
    require(git("rev-parse", f"{merged}^{{tree}}") == candidate["tree"])
    command("git", "merge-base", "--is-ancestor", merged, candidate["head"])


def find_reuse(candidate):
    require(candidate["direction"] in (["dev", "main"], ["main", "dev"]))
    command("git", "merge-base", "--is-ancestor", candidate["base"], candidate["head"])
    require(git("rev-parse", f"{candidate['head']}^{{tree}}") == candidate["tree"])
    repo = candidate["repo"]
    runs = api(repo, "actions/workflows/pr-validation.yaml/runs", "--method", "GET",
               "-f", "event=pull_request", "-f", "status=success", "-f", "per_page=20")
    for run in runs["workflow_runs"]:
        try:
            if not run_eligible(run, candidate, datetime.now(timezone.utc)):
                continue
            proof = load_proof(repo, run)
            if proof["tree"] != candidate["tree"]:
                continue
            pr_number = proof["pr"]
            require(type(pr_number) is int and pr_number > 0)
            pr = api(repo, f"pulls/{pr_number}")
            checkout = api(repo, f"git/commits/{sha(proof['checkout'])}")
            verify(candidate, run, proof, pr, checkout)
            return run["id"]
        except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError,
                zipfile.BadZipFile):
            continue
    return None


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=("reuse", "record"))
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    try:
        candidate = current()
        if args.mode == "record":
            require(args.output is not None)
            args.output.parent.mkdir(parents=True, exist_ok=True)
            args.output.write_text(json.dumps(candidate, sort_keys=True) + "\n")
            return 0
        run = find_reuse(candidate)
        if run is not None:
            print(f"Reusing Go race-test evidence from successful PR run {run}.")
            return 0
    except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError,
            zipfile.BadZipFile):
        pass
    print("No eligible Go race-test evidence; full validation required.")
    return 1


if __name__ == "__main__":
    sys.exit(main())
