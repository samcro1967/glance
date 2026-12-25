"""Record local race-test evidence and reuse it only at formal release validation."""

import hashlib
import json
import os
import platform
import stat
import subprocess
import sys
import tempfile
import time
from pathlib import Path


MAX_AGE = 24 * 60 * 60
# These describe the Make invocation or shipping metadata, not Go test inputs.
WORKFLOW_ENV = {
    "_", "SHLVL", "OLDPWD", "MAKEFLAGS", "MAKEOVERRIDES", "MAKELEVEL", "MFLAGS",
    "BASE_REF", "BRANCH", "NEW_BRANCH", "PR", "PR_BASE", "TITLE", "BODY_FILE",
    "RELEASE_NOTES_FILE", "RELEASE_NOTES_TAG",
}


def command(*args):
    return subprocess.run(args, check=True, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, timeout=30).stdout.decode().strip()


def git(*args):
    return command("git", *args)


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


def receipt_path():
    return Path(git("rev-parse", "--absolute-git-dir")) / "glance-local-race-validation.json"


def capture():
    if os.environ.get("GITHUB_ACTIONS") == "true":
        raise ValueError("local evidence is not recorded in GitHub Actions")
    root = Path(git("rev-parse", "--show-toplevel")).resolve()
    if root != Path.cwd().resolve() or git("status", "--porcelain", "--untracked-files=all"):
        raise ValueError("working tree is not clean")
    # Reject hidden index modifications, submodules, symlinks and ignored Go sources.
    if any(not line.startswith("H ") for line in git("ls-files", "-v").splitlines()):
        raise ValueError("nonstandard index flags")
    if any(line.startswith(("120000 ", "160000 ")) for line in git("ls-files", "--stage").splitlines()):
        raise ValueError("indirect source content")
    if git("ls-files", "--others", "--ignored", "--exclude-standard", "--",
           "*.go", "go.mod", "go.sum", "go.work", "internal/glance", "pkg", "third_party"):
        raise ValueError("ignored source inputs")
    state = json.loads(command("go", "env", "-json"))
    if state["GOFLAGS"] or state["GOWORK"] not in ("", "off"):
        raise ValueError("nonstandard Go test selection or workspace")
    if Path(state["GOMOD"]).resolve() != root / "go.mod":
        raise ValueError("unexpected Go module")
    # Every local replacement must be contained in the clean tracked source tree.
    modules = command("go", "list", "-m", "-json", "all")
    decoder = json.JSONDecoder()
    while modules.strip():
        module, end = decoder.raw_decode(modules.lstrip())
        modules = modules.lstrip()[end:]
        replacement = module.get("Replace")
        if replacement and not replacement.get("Version"):
            directory = Path(replacement["Dir"]).resolve()
            if not directory.is_relative_to(root):
                raise ValueError("external module replacement")
            if not git("ls-files", "--", str(directory.relative_to(root))):
                raise ValueError("untracked module replacement")
    command("go", "mod", "verify")
    identity = {
        "tree": git("rev-parse", "HEAD^{tree}"),
        "root": str(root),
        "boot": Path("/proc/sys/kernel/random/boot_id").read_text().strip(),
        "platform": list(platform.uname()),
        "go": state,
        "compiler": command(state["CC"], "--version"),
        "environment": {k: v for k, v in os.environ.items() if k not in WORKFLOW_ENV},
    }
    if git("status", "--porcelain", "--untracked-files=all"):
        raise ValueError("the Go input inspection changed the working tree")
    return {"revision": git("rev-parse", "HEAD"), "fingerprint": digest(identity)}


def snapshot():
    try:
        return capture()
    except (ValueError, KeyError, OSError, subprocess.SubprocessError):
        return None


def write_receipt(path, state):
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(mode="w", dir=path.parent, delete=False) as stream:
            temporary = Path(stream.name)
            json.dump(dict(state, recorded_at=time.time()), stream)
        os.replace(temporary, path)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)


def run():
    path = None
    before = None
    try:
        path = receipt_path()
    except (OSError, subprocess.SubprocessError):
        pass
    if path is not None:
        try:
            path.unlink(missing_ok=True)
        except OSError:
            print("Cannot invalidate old race-test evidence; refusing a stale receipt.", file=sys.stderr)
            return 1
        before = snapshot()
    result = subprocess.run(["go", "test", "-race", "./..."]).returncode
    if result == 0 and before is not None and before == snapshot():
        try:
            write_receipt(path, before)
            print("Recorded local race-test evidence for clean source tree.")
        except OSError:
            print("Local race-test evidence could not be saved; release will validate normally.")
    elif result == 0 and os.environ.get("GITHUB_ACTIONS") != "true":
        print("Local race-test evidence not recorded; release will validate normally.")
    return result if result >= 0 else 128 - result


def reusable(receipt, candidate, now):
    if candidate is None or receipt["fingerprint"] != candidate["fingerprint"]:
        return False
    age = now - receipt["recorded_at"]
    if not 0 <= age <= MAX_AGE:
        return False
    revision = receipt["revision"]
    if not isinstance(revision, str) or len(revision) != 40 or any(c not in "0123456789abcdef" for c in revision):
        return False
    command("git", "merge-base", "--is-ancestor", revision, candidate["revision"])
    return True


def verify():
    try:
        path = receipt_path()
        metadata = path.lstat()
        if (not stat.S_ISREG(metadata.st_mode) or metadata.st_uid != os.getuid()
                or metadata.st_mode & 0o077 or metadata.st_size > 4096):
            raise ValueError("unsafe local evidence")
        receipt = json.loads(path.read_text())
        candidate = snapshot()
        if reusable(receipt, candidate, time.time()):
            print(f"Reusing local Go race-test evidence from {receipt['revision'][:12]}.")
            return 0
    except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError):
        pass
    print("No eligible local race-test evidence; full release validation required.")
    return 1


if __name__ == "__main__":
    if sys.argv[1:] == ["run"]:
        sys.exit(run())
    if sys.argv[1:] == ["verify"]:
        sys.exit(verify())
    sys.exit(2)
