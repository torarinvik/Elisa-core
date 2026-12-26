#!/usr/bin/env python3
"""The wall-clock deadline of a Stage0 build: 30 seconds after edits, an hour from a cold cache.

A rebuild after edits recompiles only the edited packages and the packages that import them,
and must finish in 30 seconds. A cold-cache build compiles much more and may take minutes,
so it runs under a one-hour guard against hangs instead. A build is cold when this tree has
not been built here yet (compiler/bin/elisac is missing), or when Go would recompile a package
outside this module: after a Go upgrade, a new C compiler, or a cleared or trimmed cache.

Prints the deadline in seconds, and says on standard error why a build counts as cold. Run it
in the environment the build runs in, since Go's cache keys cover the cgo flags and compilers.
The default `make build` and `make install` do not run this script first: their build calls
`cold_reason` itself while it lists its inputs, and asks its guard for the one-hour limit
before Go compiles anything.
"""
from __future__ import annotations

import argparse
import subprocess
import sys
from pathlib import Path


REBUILD_SECONDS = 30
COLD_BUILD_SECONDS = 3600
# Listing packages reads sources and the cache without compiling; a hang is a broken toolchain.
QUERY_SECONDS = 120
# One line per stale package that does not belong to this module: standard-library packages
# have no module, and dependencies belong to modules other than the main one.
STALE_OUTSIDE_MODULE = (
    "{{if .Stale}}{{with .Module}}{{if not .Main}}{{$.ImportPath}}{{end}}"
    "{{else}}{{.ImportPath}}{{end}}{{end}}"
)


def stale_outside_module(root: Path, go_flags: list[str], packages: list[str] | None = None) -> list[str]:
    """The packages outside this module that building `packages` (./src) would compile."""
    command = ["go", "list", *go_flags, "-deps", "-f", STALE_OUTSIDE_MODULE, *(packages or ["./src"])]
    listed = subprocess.run(command, cwd=root, capture_output=True, text=True, timeout=QUERY_SECONDS, check=False)
    if listed.returncode != 0:
        raise RuntimeError(f"go list failed: {listed.stderr.strip() or listed.returncode}")
    return [line for line in listed.stdout.splitlines() if line]


def cold_reason(root: Path, go_flags: list[str], packages: list[str] | None = None) -> str | None:
    """Why a build of `packages` (./src) in this tree starts from a cold cache, or None for a
    rebuild after edits."""
    if not (root / "bin" / "elisac").is_file():
        return "this tree has not been built here yet"
    stale = stale_outside_module(root, go_flags, packages)
    return f"Go would recompile {len(stale)} packages outside this module, {stale[0]} among them" if stale else None


def cold_build_notice(reason: str) -> str:
    return f"cold-cache Stage0 build ({reason}): the one-hour guard applies instead of the {REBUILD_SECONDS}-second limit"


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--root", required=True, type=Path, help="Elisa-core compiler module root")
    parser.add_argument("go_flags", nargs="*", help="build flags the build passes to Go, after --, such as -tags")
    arguments = parser.parse_args(argv)
    try:
        reason = cold_reason(arguments.root.resolve(), arguments.go_flags)
    except (OSError, RuntimeError, subprocess.TimeoutExpired) as error:
        print(f"rebuild_deadline.py: {error}", file=sys.stderr)
        return 2
    if reason:
        print(cold_build_notice(reason), file=sys.stderr)
    print(COLD_BUILD_SECONDS if reason else REBUILD_SECONDS)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
