"""Transport and verify reviewed notes for the existing formal release workflow."""

import argparse
import base64
import binascii
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile
import unicodedata
from urllib.parse import quote


# The pinned GitHub publisher truncates bodies above this byte limit.
MAX_BYTES = 125_000
LAST_HISTORICAL_RELEASE = (0, 8, 8, 3)
ENVELOPE = b"Release notes format: 1"
SHA = re.compile(rb"(?:[0-9a-f]{40}|[0-9a-f]{64})")


def run(*args, input_bytes=None, timeout=None):
    try:
        result = subprocess.run(args, input=input_bytes, capture_output=True, timeout=timeout, check=False)
    except subprocess.TimeoutExpired as error:
        raise ValueError(f"{args[0]} {args[1]} did not respond within {timeout} seconds") from error
    if result.returncode:
        detail = result.stderr.decode(errors="replace").strip()
        raise ValueError(f"{args[0]} {args[1]} failed: {detail or result.returncode}")
    return result


def git(*args, input_bytes=None):
    return run("git", *args, input_bytes=input_bytes).stdout


def version(tag, fork):
    match = re.fullmatch(r"v([0-9]+)\.([0-9]+)\.([0-9]+)-" + re.escape(fork) + r"\.r([0-9]+)", tag)
    if len(tag) > 126 or not match:
        raise ValueError(f"invalid formal fork release tag: {tag!r}")
    parts = tuple(map(int, match.groups()))
    if any(part > 2**63 - 1 for part in parts):
        raise ValueError(f"invalid formal fork release tag: {tag!r}")
    return parts


def validate_bytes(notes):
    if len(notes) > MAX_BYTES:
        raise ValueError(f"reviewed release notes exceed {MAX_BYTES} bytes")
    text = notes.decode("utf-8")
    if not text.strip() or any(unicodedata.category(char) == "Cc" and char not in "\r\n\t" for char in text):
        raise ValueError("reviewed release notes must contain UTF-8 Markdown without control characters")
    return notes


def read_notes(path):
    if not path:
        raise ValueError("RELEASE_NOTES_FILE is required for a new formal release")
    if not stat.S_ISREG(os.stat(path).st_mode):
        raise ValueError("RELEASE_NOTES_FILE must be a regular file")
    with open(path, "rb") as source:
        return validate_bytes(source.read(MAX_BYTES + 1))


def digest(notes):
    return hashlib.sha256(notes).hexdigest().encode("ascii")


def stage(path):
    notes = read_notes(path)
    with tempfile.NamedTemporaryFile(prefix="glance-release-notes.", dir="/tmp", delete=False) as snapshot:
        try:
            snapshot.write(notes)
            snapshot.flush()
        except BaseException:
            Path(snapshot.name).unlink(missing_ok=True)
            raise
    print(snapshot.name)


def create_tag(args):
    parts = version(args.tag, args.fork)
    if args.upstream != "v{}.{}.{}".format(*parts[:3]):
        raise ValueError("upstream release does not match formal tag")
    ref = git("rev-parse", "--verify", "HEAD").strip()
    baseline = args.baseline.encode("ascii")
    if not SHA.fullmatch(baseline) or git("rev-parse", "--verify", f"{args.baseline}^{{commit}}").strip() != baseline:
        raise ValueError("invalid upstream baseline revision")
    if ref.decode() != args.revision:
        raise ValueError("release revision changed before tag creation")
    notes = read_notes(args.file)
    message = b"\n\n".join([
        f"Glance fork release {args.tag}".encode(),
        f"Upstream release: {args.upstream}".encode(),
        b"Upstream baseline: " + baseline,
        b"Fork revision: " + ref,
        b"\n".join([ENVELOPE, b"Release notes SHA-256: " + digest(notes),
                    b"Release notes base64: " + base64.b64encode(notes)]),
    ]) + b"\n"
    git("tag", "-a", "--cleanup=verbatim", "-F", "-", args.tag, args.revision, input_bytes=message)


def tag_notes(tag, revision, fork, require_notes=False):
    parts = version(tag, fork)
    ref = f"refs/tags/{tag}"
    if not SHA.fullmatch(revision.encode()) or git("rev-parse", "--verify", f"{ref}^{{commit}}").strip().decode() != revision:
        raise ValueError(f"{tag} does not resolve to expected revision {revision}")
    kind = git("cat-file", "-t", ref).strip()
    if kind == b"tag":
        # %(contents:body) excludes the subject and any Git tag signature.
        body = git("for-each-ref", "--format=%(contents:body)", ref).rstrip(b"\n")
    else:
        body = b""
    if b"Release notes " not in body and not require_notes and fork == "samcro1967" and parts <= LAST_HISTORICAL_RELEASE:
        if not git("ls-tree", "--name-only", revision, "--", "scripts/release_notes.py"):
            return None
    fields = dict(re.findall(rb"(?m)^([^:\n]+): ([^\n]+)$", body))
    expected_upstream = "v{}.{}.{}".format(*parts[:3]).encode()
    lines = body.splitlines()
    expected_keys = {b"Upstream release", b"Upstream baseline", b"Fork revision",
                     b"Release notes format", b"Release notes SHA-256", b"Release notes base64"}
    expected_header = f"object {revision}\ntype commit\ntag {tag}\n".encode()
    if (kind != b"tag" or not git("cat-file", "tag", ref).startswith(expected_header) or
            len([line for line in lines if line]) != len(expected_keys) or
            fields.keys() != expected_keys or fields[b"Release notes format"] != b"1" or
            fields[b"Upstream release"] != expected_upstream or fields[b"Fork revision"] != revision.encode() or
            not SHA.fullmatch(fields[b"Upstream baseline"])):
        raise ValueError(f"{tag} lacks valid reviewed release notes metadata")
    git("merge-base", "--is-ancestor", fields[b"Upstream baseline"].decode(), revision)
    payload = fields[b"Release notes base64"]
    if len(payload) > 4 * ((MAX_BYTES + 2) // 3):
        raise ValueError(f"{tag} has an oversized release notes payload")
    notes = validate_bytes(base64.b64decode(payload, validate=True))
    if digest(notes) != fields[b"Release notes SHA-256"] or payload != base64.b64encode(notes):
        raise ValueError(f"{tag} release notes checksum or encoding does not match")
    return notes


def github(*args, payload=None):
    data = None if payload is None else json.dumps(payload, ensure_ascii=False).encode()
    return json.loads(run("gh", "api", *args, input_bytes=data, timeout=60).stdout)



def decode_paginated_json(data):
    """Decode combined arrays or consecutive JSON response pages."""
    decoder = json.JSONDecoder()
    text = data.decode("utf-8")
    pages = []
    position = 0
    while position < len(text):
        while position < len(text) and text[position].isspace():
            position += 1
        if position == len(text):
            break
        page, position = decoder.raw_decode(text, position)
        if not isinstance(page, (list, dict)):
            raise ValueError("invalid paginated GitHub response")
        if pages and type(page) is not type(pages[0]):
            raise ValueError("inconsistent paginated GitHub response")
        pages.append(page)
    if not pages:
        raise ValueError("empty paginated GitHub response")
    return pages


def github_pages(endpoint):
    result = run("gh", "api", "--paginate", endpoint, timeout=60)
    return decode_paginated_json(result.stdout)


def verify_ref(repo, tag):
    tag_object = git("rev-parse", "--verify", f"refs/tags/{tag}").strip().decode()
    ref = github(f"repos/{repo}/git/ref/tags/{tag}")
    if ref.get("ref") != f"refs/tags/{tag}" or ref.get("object", {}).get("type") != "tag" or ref["object"].get("sha") != tag_object:
        raise ValueError(f"GitHub tag {tag} does not match the local annotated tag")


def require_body(release, tag, notes, draft):
    if (release.get("tag_name") != tag or release.get("draft") is not draft or
            release.get("prerelease") is not False or
            (draft and release.get("name") != tag) or (not draft and not release.get("published_at"))):
        raise ValueError(f"GitHub did not return the expected {'draft' if draft else 'published'} release for {tag}")
    body = release.get("body")
    if not isinstance(body, str) or body.encode() != notes:
        raise ValueError(f"GitHub release notes for {tag} are missing or differ from the approved tag content")


def prepare_draft(repo, tag, notes):
    pages = github_pages(f"repos/{repo}/releases?per_page=100")
    matches = []
    for page in pages:
        for release in page:
            if release.get("draft") and release.get("name") == tag and release.get("tag_name") != tag:
                raise ValueError(f"another GitHub draft already uses release name {tag}")
            if release.get("tag_name") == tag:
                matches.append(release)
    if len(matches) > 1:
        raise ValueError(f"multiple GitHub releases correspond to {tag}")
    if matches:
        release = matches[0]
        draft = release.get("draft") is True
        require_body(release, tag, notes, draft)
        return "draft" if draft else "published"
    release = github("--method", "POST", f"repos/{repo}/releases", "--input", "-", payload={
        "tag_name": tag, "name": tag, "body": notes.decode(), "draft": True, "prerelease": False,
    })
    require_body(release, tag, notes, True)
    return "draft"


def require_prior_publisher(repo, tag, revision, run_id, attempt):
    if not run_id or not run_id.isascii() or not run_id.isdecimal() or attempt < 2:
        raise ValueError(f"{tag} is published without a prior GoReleaser attempt to verify")
    # A run can fail after publishing, including inside GoReleaser. Only a
    # completed publisher step proves its asset and image stages finished.
    for prior in range(attempt - 1, 0, -1):
        pages = github_pages(
                       f"repos/{repo}/actions/runs/{run_id}/attempts/{prior}/jobs?per_page=100")
        for page in pages:
            for job in page["jobs"]:
                if (job.get("name") == "release" and str(job.get("run_id")) == run_id
                        and job.get("head_sha") == revision
                        and any(step.get("name") == "Run GoReleaser" and step.get("status") == "completed"
                                and step.get("conclusion") == "success" for step in job.get("steps", []))):
                    print(f"Verified GoReleaser completion for {tag} in run {run_id}, attempt {prior}.", file=sys.stderr)
                    return
    raise ValueError(f"{tag} is published but no prior attempt completed GoReleaser successfully. "
                     "Review the original workflow's asset and image stages before recovery.")


def require_successful_workflow(repo, workflow, tag, revision):
    if not workflow or workflow in (".", ".."):
        raise ValueError("missing release workflow ID or filename")
    workflow = quote(workflow, safe="")
    pages = github_pages(
                   f"repos/{repo}/actions/workflows/{workflow}/runs?event=push&head_sha={revision}&per_page=100")
    if any(run.get("head_sha") == revision and run.get("head_branch") == tag
           and run.get("event") == "push" and run.get("status") == "completed" and run.get("conclusion") == "success"
           for page in pages for run in page["workflow_runs"]):
        return
    raise ValueError(f"{tag} has no successful formal release workflow for revision {revision}")


def next_report(stable, dev, fork, repo):
    stable_ref = f"refs/remotes/origin/{stable}"
    # The published fork history is on stable. The local dev and current
    # feature tips can each contain work absent from the other.
    tags = git("tag", "--merged", stable_ref, "--list", f"v*-{fork}.r*").decode().splitlines()
    published = {
        release["tag_name"]
        for page in github_pages(f"repos/{repo}/releases?per_page=100")
        for release in page
        if release.get("draft") is False and release.get("prerelease") is False
        and release.get("published_at") and isinstance(release.get("tag_name"), str)
    }
    candidates = []
    for tag in tags:
        try:
            parts = version(tag, fork)
        except ValueError:
            continue
        if tag in published and git("cat-file", "-t", f"refs/tags/{tag}").strip() == b"tag":
            candidates.append((parts, tag))
    if not candidates:
        raise ValueError(f"no published formal annotated fork release reachable from {stable_ref}")
    parts, previous = max(candidates)
    upstream_tags = git("tag", "--merged", "upstream/main", "--list", "v*", "--sort=-version:refname").decode().splitlines()
    upstream = next((tag for tag in upstream_tags if re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", tag)), None)
    if upstream is None:
        raise ValueError("no formal upstream release reachable from upstream/main")
    print(f"Previous formal release: {previous}")
    print(f"Current upstream release: {upstream}")
    if upstream != "v{}.{}.{}".format(*parts[:3]):
        print("Upstream version transition since the previous formal fork release.")
    base = f"refs/tags/{previous}^{{commit}}"
    remote_dev = f"refs/remotes/origin/{dev}"
    local_dev = f"refs/heads/{dev}"
    tips = [stable_ref, remote_dev, local_dev, "HEAD"]
    log = ("log", "--no-merges", "--topo-order", "--format=%h %s")

    def section(title, *command):
        contents = git(*command).decode(errors="replace").rstrip("\n")
        print(f"\n{title}:\n{contents or '(none)'}")

    section("Committed substantive changes since the previous release (merge subjects omitted)",
            *log, *tips, f"^{base}", "--")
    section("Previously promoted but unreleased commits on remote stable", *log, stable_ref, f"^{base}", "--")
    section("Local dev parked commits outside remote dev and remote stable",
            *log, local_dev, f"^{remote_dev}", f"^{stable_ref}", f"^{base}", "--")
    # The tree comparisons also cover changes made only while resolving merges.
    seen = set()
    for tip in tips:
        revision = git("rev-parse", "--verify", tip).strip()
        if revision in seen:
            continue
        seen.add(revision)
        section(f"Net changes since {previous} at {tip}", "diff", "--stat", base, tip, "--")

    section("Current staged changes", "diff", "--cached", "--name-status", "--")
    section("Current unstaged changes", "diff", "--name-status", "--")
    # Respect Git ignores and the output directories of the release and editor runners.
    section("Current untracked source candidates (ignored and generated paths excluded)",
            "ls-files", "--others", "--exclude-standard", "--exclude=/dist/", "--exclude=/.glance-editor-browser.*/")
    section("Pending upstream commits outside all inspected candidate refs (not included)",
            *log, "upstream/main", *(f"^{tip}" for tip in tips), "--")
    pending = git("rev-list", "--count", "upstream/main", *(f"^{tip}" for tip in tips), "--").strip()
    if pending != b"0":
        print(f"Pending upstream commits including merges: {pending.decode()}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("stage").add_argument("file")
    report = commands.add_parser("next")
    report.add_argument("stable")
    report.add_argument("dev")
    report.add_argument("fork")
    report.add_argument("repo")
    create = commands.add_parser("tag")
    for name in ("tag", "revision", "fork", "upstream", "baseline", "file"):
        create.add_argument(name)
    for action in ("check-tag", "extract", "prepare", "verify"):
        command = commands.add_parser(action)
        for name in ("tag", "revision", "fork"):
            command.add_argument(name)
        if action in ("prepare", "verify"):
            command.add_argument("repo")
        if action == "extract":
            command.add_argument("output")
        if action == "prepare":
            command.add_argument("--run-id")
            command.add_argument("--attempt", type=int, default=1)
        if action == "verify":
            command.add_argument("--require-workflow")
    args = parser.parse_args()
    if args.command == "stage":
        stage(args.file)
    elif args.command == "next":
        next_report(args.stable, args.dev, args.fork, args.repo)
    elif args.command == "tag":
        create_tag(args)
    else:
        notes = tag_notes(args.tag, args.revision, args.fork, require_notes=args.command in ("extract", "prepare"))
        if notes is None:
            print(f"Historical release {args.tag}: approved notes verification is not applicable.")
        elif args.command == "extract":
            Path(args.output).write_bytes(notes)
        elif args.command != "check-tag":
            verify_ref(args.repo, args.tag)
            if args.command == "prepare":
                state = prepare_draft(args.repo, args.tag, notes)
                if state == "published":
                    require_prior_publisher(args.repo, args.tag, args.revision, args.run_id, args.attempt)
                print(state)
            else:
                release = github(f"repos/{args.repo}/releases/tags/{args.tag}")
                require_body(release, args.tag, notes, False)
                if args.require_workflow:
                    require_successful_workflow(args.repo, args.require_workflow, args.tag, args.revision)
                print(f"Verified published release notes for {args.tag}.")


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError, binascii.Error, TypeError, KeyError, AttributeError) as error:
        sys.exit(f"Release notes: {error}")
