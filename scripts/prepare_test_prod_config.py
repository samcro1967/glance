#!/usr/bin/env python3
"""Prepare an isolated production-derived configuration for test-prod."""

from __future__ import annotations

import argparse
import json
import subprocess
import sys
from pathlib import Path
from tempfile import TemporaryDirectory


CONFIG_TOOL = Path(__file__).resolve().parents[1] / ".glance-test-prod-config-tool"


def parse_bool(value: str) -> bool:
    if value == "true":
        return True
    if value == "false":
        return False
    raise ValueError("expected true or false for a Makefile override")


def prepare(
    source: Path,
    destination: Path,
    overlay: Path | None,
    frontend_diagnostics: bool,
    https: bool,
    proxied: bool,
    resource_proxy_origins: list[str],
    allow_replacements: bool = False,
) -> None:
    if source.resolve() == destination.resolve():
        raise ValueError("source and destination must be different files")
    # Preserve byte layout and send private YAML on stdin, outside argv and logs.
    request = {
        "AllowReplacements": allow_replacements,
        "Source": source.read_bytes().decode("utf-8"),
        "Overlay": overlay.read_bytes().decode("utf-8") if overlay is not None else "",
        "HTTPS": https,
        "Proxied": proxied,
        "FrontendDiagnostics": frontend_diagnostics,
        "ResourceProxyOrigins": resource_proxy_origins,
    }
    if not CONFIG_TOOL.is_file():
        raise ValueError("run the Makefile configuration target to build the YAML helper")
    result = subprocess.run(
        [CONFIG_TOOL],
        input=json.dumps(request).encode("utf-8"),
        capture_output=True,
    )
    if result.returncode != 0:
        detail = result.stderr.decode("utf-8").strip() if result.returncode == 1 else ""
        raise ValueError(detail or "YAML helper failed")
    with TemporaryDirectory(prefix=".glance-prepare-", dir=destination.parent) as directory:
        temporary = Path(directory) / destination.name
        temporary.write_bytes(result.stdout)
        temporary.replace(destination)


def main() -> int:
    parser = argparse.ArgumentParser(
        description="Prepare the isolated production-derived test-prod configuration."
    )
    parser.add_argument("--source", type=Path, required=True)
    parser.add_argument("--destination", type=Path, required=True)
    parser.add_argument("--overlay", type=Path)
    parser.add_argument(
        "--allow-replacements",
        action="store_true",
        help="Internal flag for the Makefile's isolated editor preparation.",
    )
    parser.add_argument("--frontend-diagnostics", default="true")
    parser.add_argument("--https", default="false")
    parser.add_argument("--proxied", default="false")
    parser.add_argument(
        "--resource-proxy-origins",
        default="",
        help="Whitespace-separated resource-proxy origins.",
    )
    args = parser.parse_args()

    try:
        prepare(
            source=args.source,
            destination=args.destination,
            overlay=args.overlay,
            frontend_diagnostics=parse_bool(args.frontend_diagnostics),
            https=parse_bool(args.https),
            proxied=parse_bool(args.proxied),
            resource_proxy_origins=args.resource_proxy_origins.split(),
            allow_replacements=args.allow_replacements,
        )
    except (OSError, ValueError) as error:
        print(f"test-prod config preparation failed: {error}", file=sys.stderr)
        return 1

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
