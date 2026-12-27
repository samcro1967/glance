"""Decide whether the merged dev push can safely omit image verification."""

import re
import subprocess
import sys


WORKFLOW = ".github/workflows/build-image.yaml"
# Deliberately narrow contract: if the workflow's trigger changes, require
# verification until this policy and its tests are reviewed together.
IGNORED_FILES = (b"README.md", b"test-instance.yml", b"scripts/check_docs.py")
IGNORED_PREFIXES = (b"docs/", b"testdata/visual/")
EXPECTED_TRIGGER = b"""on:
  push:
    branches:
      - dev
    paths-ignore:
      - 'docs/**'
      - 'README.md'
      - 'test-instance.yml'
      - 'scripts/check_docs.py'
      - 'testdata/visual/**'
"""


def git(*args):
    return subprocess.check_output(["git", *args])


def known_trigger(revision):
    try:
        workflow = git("show", f"{revision}:{WORKFLOW}")
    except subprocess.CalledProcessError:
        return False
    blocks = re.findall(rb"(?m)^on:\n(?:[ \t][^\n]*\n|\n)*", workflow)
    return len(blocks) == 1 and blocks[0].rstrip() == EXPECTED_TRIGGER.rstrip()


def needs_image(revision, branch, workflow_id):
    if not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("Missing or invalid PR merge revision")
    if git("rev-parse", "HEAD").decode().strip() != revision:
        raise ValueError("Current checkout is not the exact PR merge revision")
    # A nonstandard branch, workflow or merge shape is not eligible to skip.
    if branch != "dev" or workflow_id != "344869583":
        return True
    parents = git("rev-list", "--parents", "-n", "1", revision).decode().split()
    if len(parents) != 3 or not known_trigger(revision):
        return True
    # Two-dot comparison is the net push diff, not the feature merge base
    # or the local dev tree (which may already contain parked commits).
    paths = git("diff", "--no-renames", "--name-only", "-z",
                parents[1], revision, "--").split(b"\0")
    return any(path and path not in IGNORED_FILES
               and not path.startswith(IGNORED_PREFIXES) for path in paths)


def main():
    try:
        revision, branch, workflow_id = sys.argv[1:]
        print("watch" if needs_image(revision, branch, workflow_id) else "skip")
    except (ValueError, subprocess.CalledProcessError, OSError) as exc:
        print(f"Cannot determine development image requirement: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
