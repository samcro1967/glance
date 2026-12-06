"""Install and run the fork's pinned local CodeQL security gate."""

import argparse
from contextlib import contextmanager
from decimal import InvalidOperation
import fcntl
import hashlib
import json
import os
from fnmatch import fnmatchcase
from pathlib import Path
import platform
import resource
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time

from local_codeql_sarif import classify, read_sarif, require
from pr_security import LANGUAGES

VERSION = "2.27.6"
ASSET = "codeql-bundle-linux64.tar.gz"
URL = f"https://github.com/github/codeql-action/releases/download/codeql-bundle-v{VERSION}/{ASSET}"
ARCHIVE_SHA256 = "89824352b54c92eaff54dfcd27cfada6cb579a4c09d6668eba01a32d5a63745d"
PACKS = {
    "actions": ("actions", "0.6.41"),
    "go": ("go", "1.6.16"),
    "javascript-typescript": ("javascript", "2.5.2"),
    "python": ("python", "1.9.2"),
}
STAGES = tuple(sorted(LANGUAGES))
YAML_PARSER = "third_party/yaml.v3/"
# Each language must extract real project source even if no alert is reported.
ANCHORS = {
    "actions": {".github/workflows/codeql.yaml"},
    "go": {"main.go", "internal/glance/glance.go", YAML_PARSER + "scannerc.go"},
    "javascript-typescript": {"internal/glance/static/js/page.js"},
    "python": {"scripts/pr_security.py"},
}
GIB = 1024 ** 3
SCRIPT_EXTENSIONS = {".js", ".cjs", ".mjs", ".jsx", ".ts", ".tsx", ".cts", ".mts"}
# The pinned default JavaScript extractor omits these three minified dependencies.
DEFAULT_MINIFIED = {
    "internal/glance/static/js/vendor/chartjs/chart.umd.min.js",
    "internal/glance/static/js/vendor/datatables/dataTables.min.js",
    "internal/glance/static/js/vendor/datatables/dataTables.responsive.min.js",
}
NON_LINUX_GO = {
    "internal/glance/config-editor-runtime_other.go",
    "internal/glance/config-inspector-open_other.go",
}
EXTRACTOR_TOOLS = ("make", "git", "cc", "c++", "sh", "bash", "go", "python", "python3",
                   "node", "pkg-config", "taskset")
PRIVATE_PATHS = ("glance*.yml", "glance*.yaml", "test-prod.yml", "test-reddit.yml",
                 ".env*", ".glance-prod-test-config/*", "testdata/visual/node_modules/*",
                 "testdata/visual/screenshots/*", "testdata/visual/docs-staging/*")


class Interrupted(RuntimeError):
    """Exit a scanner subprocess even when Python retries interrupted syscalls."""


def json_file(path):
    return json.loads(path.read_text(encoding="utf-8"))


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def digest_tree(directory):
    entries = []
    for path in sorted(directory.rglob("*")):
        mode = path.lstat().st_mode
        if stat.S_ISDIR(mode):
            continue
        if stat.S_ISLNK(mode):
            value = os.readlink(path)
            require(path.resolve(strict=True).is_relative_to(directory), "External toolchain symlink")
        else:
            require(stat.S_ISREG(mode), f"Unexpected toolchain file {path}")
            value = digest(path)
        entries.append((path.relative_to(directory).as_posix(), mode, value))
    require(entries, f"Empty toolchain directory {directory}")
    return hashlib.sha256(json.dumps(entries).encode()).hexdigest()


def git(root, *args):
    return subprocess.check_output(["git", *args], cwd=root, timeout=60)


def read_source(root, path):
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
    directory = os.open(root, flags | os.O_DIRECTORY)
    try:
        parts = Path(path).parts
        for part in parts[:-1]:
            parent = os.open(part, flags | os.O_DIRECTORY, dir_fd=directory)
            os.close(directory)
            directory = parent
        with os.fdopen(os.open(parts[-1], flags, dir_fd=directory), "rb") as stream:
            require(stat.S_ISREG(os.fstat(stream.fileno()).st_mode), f"Invalid source file {path!r}")
            return stream.read()
    finally:
        os.close(directory)


def snapshot(root, destination=None, revision=None):
    """Copy only Git index paths, using current working bytes and no links."""
    entries = git(root, "ls-files", "--stage", "-z")
    commit = git(root, "ls-tree", "-rz", revision) if revision else b""
    if revision:
        require(not git(root, "status", "--porcelain=v1", "--untracked-files=all"),
                "The pre-PR CodeQL gate requires a clean worktree")
    object_format = git(root, "rev-parse", "--show-object-format").decode().strip()
    contents = {}
    tree = {}
    for record in entries.split(b"\0")[:-1]:
        info, name = record.split(b"\t", 1)
        mode, _, stage = info.decode().split()
        path = os.fsdecode(name)
        source = root / path
        require(not any(fnmatchcase(path, pattern) and ("/" in pattern or "/" not in path)
                        for pattern in PRIVATE_PATHS),
                f"Remove private or generated file from the Git index: {path!r}")
        require(stage == "0" and mode in {"100644", "100755"},
                f"Unsupported Git index entry {path!r}. Resolve conflicts and remove links or submodules.")
        if not source.exists() and not source.is_symlink():
            continue
        require(source.resolve(strict=True) == source and source.is_file(),
                f"Source must be a regular file without symbolic links: {path!r}")
        data = read_source(root, path)
        if revision:
            blob = hashlib.new(object_format, f"blob {len(data)}\0".encode() + data).hexdigest()
            tree[name] = f"{mode} blob {blob}".encode()
        executable = mode == "100755" if revision else bool(source.lstat().st_mode & stat.S_IXUSR)
        contents[path] = (hashlib.sha256(data).hexdigest(), executable)
        if destination:
            output = destination / path
            output.parent.mkdir(parents=True, exist_ok=True)
            output.write_bytes(data)
            output.chmod(0o755 if executable else 0o644)
    if revision:
        expected = dict(tuple(reversed(record.split(b"\t", 1))) for record in commit.split(b"\0")[:-1])
        require(tree == expected, "Worktree bytes do not match the exact commit selected for push")
    state = hashlib.sha256(entries + json.dumps(contents, sort_keys=True).encode()).hexdigest()
    return state, set(contents)


def command_path(name, env=None):
    path = shutil.which(name, path=env.get("PATH", os.defpath) if env is not None else None)
    require(path, f"Missing prerequisite: {name}")
    return path


def stop_process_group(process):
    try:
        os.killpg(process.pid, signal.SIGTERM)
        process.wait(timeout=5)
    except (ProcessLookupError, subprocess.TimeoutExpired):
        pass
    finally:
        # An exited leader does not establish that its remaining children exited.
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        process.wait()


def command(args, cwd, env, timeout, log=None):
    started = time.monotonic()
    before = resource.getrusage(resource.RUSAGE_CHILDREN)
    target = log if log else subprocess.PIPE
    with subprocess.Popen(args, cwd=cwd, env=env, stdout=target, stderr=subprocess.STDOUT,
                          start_new_session=True) as process:
        try:
            output, _ = process.communicate(timeout=timeout)
        except BaseException:
            stop_process_group(process)
            raise
        if process.returncode != 0:
            stop_process_group(process)
        require(process.returncode == 0,
                f"{args[0]} exited {process.returncode}"
                + (f"; see {log.name}" if log else f": {output.decode(errors='replace').strip()}"))
    after = resource.getrusage(resource.RUSAGE_CHILDREN)
    if log:
        print(f"Elapsed {time.monotonic() - started:.1f}s, "
              f"CPU {after.ru_utime + after.ru_stime - before.ru_utime - before.ru_stime:.1f}s, "
              f"peak child RSS since start {after.ru_maxrss} KiB", flush=True)
    return output


def private_directory(path):
    path.mkdir(mode=0o700, parents=True, exist_ok=True)
    status = path.lstat()
    require(stat.S_ISDIR(status.st_mode) and status.st_uid == os.getuid()
            and not status.st_mode & 0o077, f"Expected a private directory at {path}")


@contextmanager
def locked(directory):
    private_directory(directory)
    with os.fdopen(os.open(directory / "lock", os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600), "r+") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as error:
            raise ValueError(f"Another CodeQL operation is active at {directory}") from error
        yield


def remove_directory(path):
    if path.exists():
        require(path.is_dir() and not path.is_symlink(), f"Unexpected managed path {path}")
        # The Go module cache stores extracted module directories read-only.
        # Restore write access only on managed directories and never follow links.
        for current, _, _ in os.walk(path, followlinks=False):
            directory = Path(current)
            mode = directory.lstat().st_mode
            require(stat.S_ISDIR(mode), f"Unexpected managed directory {directory}")
            if not mode & stat.S_IWUSR:
                directory.chmod(mode | stat.S_IWUSR)
        shutil.rmtree(path)


def storage(path, minimum):
    available = shutil.disk_usage(path).free
    require(available >= minimum * GIB, f"CodeQL needs {minimum} GiB free at {path}")


def bundle_details(directory, env):
    receipt = directory / "receipt.json"
    require(receipt.is_file(), "Pinned CodeQL bundle is missing. Run make codeql-install.")
    require(json_file(receipt) == {"archive": ARCHIVE_SHA256, "files": digest_tree(directory / "codeql")},
            "CodeQL installation differs from its verified bundle. Review the managed install directory.")
    executable = directory / "codeql" / "codeql"
    cli = json.loads(command([executable, "version", "--format=json"], directory, env, 60))
    require(cli["version"] == VERSION, f"CodeQL {VERSION} required, found {cli['version']}")
    for name, version in PACKS.values():
        pack = directory / "codeql" / "qlpacks" / "codeql" / f"{name}-queries"
        require({entry.name for entry in pack.iterdir()} == {version}
                and (pack / version / "qlpack.yml").is_file(), f"Expected codeql/{name}-queries@{version}")
    return executable


def install(base, directory, env):
    if directory.exists():
        bundle_details(directory, env)
        print(f"CodeQL {VERSION} is already installed at {directory}")
        return
    storage(base, 3)
    download = base / "installing"
    remove_directory(download)
    download.mkdir(mode=0o700)
    try:
        archive = download / ASSET
        command([command_path("curl"), "--disable", "--fail", "--location", "--retry", "2",
                 "--proto", "=https", "--proto-redir", "=https", "--output", archive, URL],
                download, env, 1800)
        require(digest(archive) == ARCHIVE_SHA256, "Official CodeQL archive checksum mismatch")
        unpacked = download / "bundle"
        unpacked.mkdir()
        # The archive is authenticated before invoking tar.
        command([command_path("tar"), "-xzf", archive, "--no-same-owner", "-C", unpacked],
                download, env, 600)
        receipt = {"archive": ARCHIVE_SHA256, "files": digest_tree(unpacked / "codeql")}
        (unpacked / "receipt.json").write_text(json.dumps(receipt), encoding="utf-8")
        bundle_details(unpacked, env)
        unpacked.rename(directory)
    finally:
        remove_directory(download)
    print(f"Installed CodeQL {VERSION} at {directory}")


def environment(work, threads):
    # Keep Go, Python and CodeQL settings and credentials from the user's home
    # and test-instance environment out of extractor subprocesses.
    env = {key: value for key, value in os.environ.items() if key.lower() in {
        "path", "http_proxy", "https_proxy", "no_proxy", "ssl_cert_file", "ssl_cert_dir",
    }}
    require(all(Path(entry).is_absolute() for entry in env.get("PATH", os.defpath).split(os.pathsep)),
            "CodeQL requires absolute PATH entries")
    for directory in ("home", "tmp"):
        remove_directory(work / directory)
    for directory in ("home", "tmp", "gocache", "gomod"):
        private_directory(work / directory)
    env.update(HOME=str(work / "home"), TMPDIR=str(work / "tmp"),
               XDG_CONFIG_HOME=str(work / "home" / ".config"),
               XDG_CACHE_HOME=str(work / "home" / ".cache"),
               LC_ALL="C.UTF-8", TZ="UTC", PYTHONDONTWRITEBYTECODE="1",
               GOENV="off", GOWORK="off", GOTOOLCHAIN="local",
               GOFLAGS=f"-p={threads}", GOMAXPROCS=str(threads), GOOS="linux", GOARCH="amd64",
               GOPROXY="https://proxy.golang.org", GOSUMDB="sum.golang.org",
               GOCACHE=str(work / "gocache"), GOMODCACHE=str(work / "gomod"))
    return env


def go_input(root, env):
    required = next(line.split()[1] for line in (root / "go.mod").read_text().splitlines()
                    if line.startswith("go "))
    path = command_path("go", env)
    info = json.loads(command([path, "env", "-json", "GOROOT", "GOVERSION"], root, env, 60))
    require(info["GOVERSION"] == f"go{required}",
            "Go {} from go.mod is required; found {}".format(required, info["GOVERSION"]))
    directory = Path(info["GOROOT"]).resolve(strict=True)
    require(Path(path).resolve(strict=True) == (directory / "bin" / "go").resolve(strict=True),
            "Go executable does not match the selected GOROOT")
    return {"version": info["GOVERSION"], "toolchain": digest_tree(directory)}


def select_go_toolchain(root, env):
    # Resolve the host-managed toolchain before entering isolated execution.
    discovery = {key: value for key, value in os.environ.items()
                 if key.lower() in {
                     "path", "home", "gopath", "gomodcache", "xdg_config_home",
                     "http_proxy", "https_proxy", "no_proxy",
                     "ssl_cert_file", "ssl_cert_dir",
                 }}
    discovery.update(GOWORK="off", GOENV="off",
                     GOPROXY="https://proxy.golang.org",
                     GOSUMDB="sum.golang.org")
    required = next(line.split()[1] for line in (root / "go.mod").read_text().splitlines()
                    if line.startswith("go "))
    discovery["GOTOOLCHAIN"] = f"go{required}"
    info = json.loads(command([command_path("go"), "env", "-json", "GOROOT", "GOVERSION"],
                              root, discovery, 60))
    require(info["GOVERSION"] == f"go{required}", "Unable to resolve the required Go toolchain")
    directory = Path(info["GOROOT"]).resolve(strict=True)
    executable = directory / "bin" / "go"
    require(executable.is_file() and os.access(executable, os.X_OK),
            "Selected Go toolchain executable is unavailable")
    env["PATH"] = str(directory / "bin") + os.pathsep + env.get("PATH", os.defpath)
    return go_input(root, env)


def local_modules(source, paths, env):
    modules = sorted(Path(path) for path in paths if Path(path).name == "go.mod")
    for manifest in modules:
        directory = source / manifest.parent
        metadata = json.loads(command([command_path("go", env), "mod", "edit", "-json"], directory, env, 60))
        for replacement in metadata.get("Replace") or []:
            target = replacement["New"]
            if target.get("Version"):
                continue
            name = Path(target["Path"])
            resolved = directory / name
            resolved = resolved.resolve()
            require(not name.is_absolute() and resolved.is_relative_to(source)
                    and (resolved / "go.mod").relative_to(source) in modules,
                    f"Local Go replacement in {manifest} must resolve to an indexed module inside the snapshot")
    return modules


def extractor_inputs(env):
    return {name: [path, digest(Path(path))]
            for name in EXTRACTOR_TOOLS if (path := shutil.which(name, path=env.get("PATH")))}


def snapshot_files(source, paths):
    return {path: (hashlib.sha256(read_source(source, path)).hexdigest(),
                   bool((source / path).lstat().st_mode & stat.S_IXUSR)) for path in paths}


def restore_autobuild_modules(source, root, paths, captured, modules, env):
    """Record Go autobuild's module normalization and restore the original snapshot."""
    local_modules(source, paths, env)
    normalized = {}
    for module in modules:
        for name in (module, module.with_name("go.sum")):
            relative = name.as_posix()
            target = source / name
            if not target.exists() and relative not in captured:
                continue
            current = hashlib.sha256(read_source(source, relative)).hexdigest()
            before = captured.get(relative)
            if before is not None and current == before[0]:
                continue
            normalized[relative] = {"before": before[0] if before else None, "after": current}
            if before is not None:
                data = read_source(root, relative)
                require(hashlib.sha256(data).hexdigest() == before[0],
                        "Module input changed in the checkout during CodeQL analysis")
                target.write_bytes(data)
            else:
                target.unlink()
    return normalized


def expected_sources(language, paths):
    required = ANCHORS[language].copy()
    if language == "go":
        # The Linux autobuilder skips tests and these two build-tagged fallbacks.
        required |= {path for path in paths - NON_LINUX_GO if path.endswith(".go")
                     and not path.endswith("_test.go")}
    if language == "javascript-typescript":
        required |= {path for path in paths - DEFAULT_MINIFIED if Path(path).suffix in SCRIPT_EXTENSIONS}
    if language == "python":
        required |= {path for path in paths if path.endswith(".py")}
    if language == "actions":
        required |= {path for path in paths if Path(path).parent == Path(".github/workflows")
                     and Path(path).suffix in {".yml", ".yaml"}}
    return required


def validate_reports(results, source, languages, paths):
    findings = []
    for language in languages:
        name, version = PACKS[language]
        result, coverage = read_sarif(json_file(results / f"{language}.sarif"), language,
                                      VERSION, expected_sources(language, paths), f"codeql/{name}-queries")
        print(f"{language}: {coverage['rules']} rules, {coverage['covered']} extracted paths "
              f"(query pack {version})", flush=True)
        findings.extend(result)
    return classify(findings, json_file(source / "scripts/local_codeql_exceptions.json"), source)


def report(findings, obsolete, languages):
    blocking = 0
    for item, exception in findings:
        if exception is None and item.blocking:
            blocking += 1
        state = f"ACCEPTED #{exception}" if exception is not None else "BLOCK" if item.blocking else "REPORT"
        message = " ".join(item.message.split())
        print(f"{state} {item.language} {item.rule} [{item.severity}] {item.path}:{item.line}: {message}")
    if obsolete and languages == STAGES:
        print(f"Unmatched local exception(s) for review: {', '.join(map(str, obsolete))}")
    print(f"CodeQL findings: {blocking} blocking, {len(findings)} total")
    return blocking


def permission_budget(threads):
    available = sorted(os.sched_getaffinity(0))
    require(threads <= len(available) and threads > 0, f"Choose 1 to {len(available)} CodeQL threads")
    return [command_path("taskset"), "--cpu-list", ",".join(map(str, available[:threads]))]


def analyze(root, work, bundle, languages, revision, threads, ram, timeout, retain, env):
    executable = bundle_details(bundle, env)
    cpu = permission_budget(threads)
    active = work / "in-progress"
    remove_directory(active)
    active.mkdir(mode=0o700)
    source = active / "source"
    source.mkdir()
    results = active / "reports"
    results.mkdir()
    cache = work / ("complete" if languages == STAGES else f"focused-{languages[0]}")
    try:
        state, paths = snapshot(root, source, revision)
        captured = snapshot_files(source, paths)
        toolchain = select_go_toolchain(source, env) if "go" in languages else None
        tools = extractor_inputs(env)
        modules = local_modules(source, paths, env) if toolchain else []
        inputs = {"source": state, "bundle": json_file(bundle / "receipt.json"),
                  "languages": list(languages), "go": toolchain, "threads": threads,
                  "ram": ram, "tools": tools, "runner": digest(Path(__file__)),
                  "policy": digest(Path(__file__).with_name("local_codeql_sarif.py")),
                  "settings": {key: env[key] for key in
                               ("PATH", "GOFLAGS", "GOARCH", "GOOS", "GOPROXY", "GOSUMDB")}}
        previous = cache / "provenance.json"
        if previous.is_file() and not retain:
            receipt = json_file(previous)
            names = [f"{language}.sarif" for language in languages]
            cached_reports = {name: digest(cache / name) for name in names if (cache / name).is_file()}
            if receipt.get("inputs") == inputs and len(cached_reports) == len(names) \
                    and receipt.get("reports") == cached_reports:
                if toolchain:
                    for module in modules:
                        command([command_path("go", env), "mod", "verify"], source / module.parent, env, timeout)
                print("Rechecking SARIF for identical analysis inputs.", flush=True)
                findings, obsolete = validate_reports(cache, source, languages, paths)
                require(snapshot(root, revision=revision)[0] == state
                        and snapshot_files(source, paths) == captured and extractor_inputs(env) == tools
                        and (not toolchain or go_input(source, env) == toolchain),
                        "Source or extraction inputs changed during CodeQL verification")
                return int(report(findings, obsolete, languages) > 0)

        remove_directory(cache)
        storage(work, 3)
        normalization = {}
        for language in languages:
            require(snapshot_files(source, paths) == captured, "Indexed source changed inside the CodeQL snapshot")
            database = active / language
            sarif = results / f"{language}.sarif"
            mode = "autobuild" if language == "go" else "none"
            limits = [f"--threads={threads}", f"--ram={ram}"]
            print(f"Running CodeQL {VERSION} for {language} ({mode}).", flush=True)
            log_path = results / f"{language}.log"
            with log_path.open("wb") as log:
                command(cpu + [executable, "database", "create", database, f"--language={language}",
                               f"--source-root={source}", f"--build-mode={mode}", *limits],
                        source, env, timeout, log)
                require((database / "src.zip").is_file(), f"Missing {language} CodeQL source archive")
                if language == "go":
                    normalization = restore_autobuild_modules(source, root, paths, captured, modules, env)
                command(cpu + [executable, "database", "analyze", database, "--format=sarifv2.1.0",
                               f"--output={sarif}", f"--sarif-category=/language:{language}",
                               "--no-download", "--no-sarif-group-rules-by-pack", *limits],
                        source, env, timeout, log)
            if not retain:
                remove_directory(database)
        bundle_details(bundle, env)
        findings, obsolete = validate_reports(results, source, languages, paths)
        require(snapshot(root, revision=revision)[0] == state and snapshot_files(source, paths) == captured
                and extractor_inputs(env) == tools
                and (not toolchain or go_input(source, env) == toolchain),
                "Source or extraction inputs changed during CodeQL analysis")
        blocking = report(findings, obsolete, languages)
        if retain:
            retained = work / "databases"
            remove_directory(retained)
            retained.mkdir(mode=0o700)
            for language in languages:
                (active / language).rename(retained / language)
        if blocking:
            remove_directory(cache)
            return 1
        metadata = {"inputs": inputs, "goAutobuildNormalization": normalization, "reports": {item.name: digest(item) for item in results.glob("*.sarif")}}
        (results / "provenance.json").write_text(json.dumps(metadata, indent=2), encoding="utf-8")
        remove_directory(cache)
        results.rename(cache)
        print(f"Verified SARIF and provenance available at {cache}", flush=True)
        return 0
    finally:
        if results.exists() and any(results.iterdir()):
            diagnostics = work / "last-diagnostics"
            remove_directory(diagnostics)
            results.rename(diagnostics)
            print(f"Reports and logs from the unsuccessful run: {diagnostics}", file=sys.stderr)
        remove_directory(active)


def interrupted(signum, _frame):
    raise Interrupted(f"Received signal {signum}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("install", "status", "analyze", "clean"))
    parser.add_argument("--full", action="store_true", help="Always require all languages")
    parser.add_argument("--revision", help="Verify the committed candidate and require all languages")
    args = parser.parse_args()
    signal.signal(signal.SIGTERM, interrupted)
    os.umask(0o077)
    try:
        require(platform.system() == "Linux" and platform.machine() == "x86_64", "CodeQL requires Linux x86-64")
        root = Path(git(Path.cwd(), "rev-parse", "--show-toplevel").decode().strip()).resolve()
        cache_root = Path(os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache")
        base = cache_root.resolve() / "glance-local-codeql"
        bundle = base / VERSION
        work = base / ("worktree-" + hashlib.sha256(os.fsencode(root)).hexdigest())
        if args.action == "install":
            with locked(base):
                install(base, bundle, os.environ.copy())
            return 0

        language = "" if args.revision or args.full else os.environ.get("GLANCE_CODEQL_LANGUAGE", "")
        require(not language or language in LANGUAGES, f"Unsupported CodeQL language: {language!r}")
        languages = (language,) if language else STAGES
        threads = int(os.environ.get("CODEQL_THREADS", "2"))
        ram = int(os.environ.get("CODEQL_RAM", "3072"))
        timeout = int(os.environ.get("CODEQL_TIMEOUT", "3600"))
        retain_option = os.environ.get("CODEQL_KEEP_DATABASES", "0")
        require(retain_option in {"0", "1"}, "CODEQL_KEEP_DATABASES must be 0 or 1")
        retain = retain_option == "1"
        private_directory(base)
        with locked(work):
            if args.action == "clean":
                for path in work.iterdir():
                    if path.name != "lock":
                        remove_directory(path)
                print(f"Removed analysis artifacts at {work}")
                return 0
            env = environment(work, threads)
            require(ram >= 2048 and timeout > 0, "CodeQL needs at least 2048 MiB and a positive timeout")
            if args.action == "status":
                print(f"Pinned CodeQL {VERSION}, Linux x86-64; {threads} threads, {ram} MiB, "
                      f"{timeout}s per command; {shutil.disk_usage(work).free // GIB} GiB free")
                print(f"Analysis directory: {work}")
                permission_budget(threads)
                bundle_details(bundle, env)
                print("Query packs: " + ", ".join(f"codeql/{name}-queries@{version}"
                                                   for name, version in PACKS.values()))
                print(f"Go toolchain: {select_go_toolchain(root, env)['version']}")
                return 0
            revision = args.revision
            if revision:
                require(git(root, "rev-parse", "HEAD").decode().strip() == revision, "Pre-PR revision changed")
            return analyze(root, work, bundle, languages, revision, threads, ram, timeout, retain, env)
    except (ValueError, TypeError, AttributeError, KeyError, IndexError, StopIteration, OSError, InvalidOperation,
            Interrupted, KeyboardInterrupt, subprocess.SubprocessError) as error:
        print(f"Local CodeQL could not verify analysis: {error}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
