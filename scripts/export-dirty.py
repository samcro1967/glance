"""Export tracked and non-ignored working-tree files without changing Git state."""

import os
import stat
import subprocess
import sys
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile


def main():
    destination = Path(sys.argv[1]).absolute()
    prefix = sys.argv[2]
    root = Path(subprocess.check_output(
        ["git", "rev-parse", "--show-toplevel"], text=True
    ).strip())
    os.chdir(root)
    inventory = subprocess.check_output([
        "git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"
    ])
    paths = sorted(set(os.fsdecode(inventory).split("\0")) - {""})
    created = False
    count = 0
    try:
        with destination.open("xb") as output:
            created = True
            with ZipFile(output, "w", ZIP_DEFLATED) as archive:
                for name in paths:
                    path = root / name
                    if path == destination:
                        continue
                    try:
                        mode = path.lstat().st_mode
                    except FileNotFoundError:
                        continue
                    if stat.S_ISLNK(mode):
                        raise RuntimeError(f"Refusing to follow symlink: {name}")
                    if not stat.S_ISREG(mode):
                        raise RuntimeError(f"Unsupported file type: {name}")
                    archive.write(path, f"{prefix}/{name}")
                    count += 1
    except BaseException:
        if created:
            destination.unlink(missing_ok=True)
        raise
    print(f"Exported {count} working-tree files to {destination}")


if __name__ == "__main__":
    main()
