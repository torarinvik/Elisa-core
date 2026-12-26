#!/usr/bin/env python3
"""Build, record, and verify a content-bound Go Stage0 compiler receipt."""
from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
import shutil
from pathlib import Path
import signal
import subprocess
import sys
import tempfile

# Other checkouts load this file by path, which does not put its directory on the import path.
if str(Path(__file__).resolve().parent) not in sys.path:
    sys.path.insert(0, str(Path(__file__).resolve().parent))

import rebuild_deadline  # noqa: E402  (the import path is set just above)
# Tests and the self-hosted checkout read the source names below from this module as well.
from stage0_sources import (  # noqa: E402
    ANALYSIS_MAIN_FILES, COMPILE_REUSE_PACKAGE, GO_ENV_CONTEXT_KEYS, GO_LIST_FILE_FIELDS, INPUT_FILES, FileDigest,
    SourceFile, _check_caller_context, _digest_sources, _source_candidates, _validate_go_build_context,
    analysis_source_digest, build_packages, combined_digest, compile_reuse_available, digest_files,
    list_build_inputs, smt_source_digest, source_digest,
)


SCHEMA = "elisa-stage0-provenance-v5"
# What a receipt says about how Go decided to recompile a package. A tree with
# compiler/cmd/compilereuse is built with that program as Go's -toolexec: a package's earlier
# archive is reused when the export data of every package it imports is unchanged, rather than
# Go's whole-archive key deciding. The archive is byte for byte what the compiler would write.
# ELISA_COMPILE_REUSE=0 builds such a tree without the program, and its receipt says none.
COMPILE_REUSE = "export-data keyed (cmd/compilereuse)"
NO_COMPILE_REUSE = "none"


def compile_reuse_enabled(root: Path) -> bool:
    """Whether a build of the tree compiles through the compile-reuse program."""
    return compile_reuse_available(root) and os.environ.get("ELISA_COMPILE_REUSE") != "0"


def compile_reuse_of(root: Path) -> str:
    return COMPILE_REUSE if compile_reuse_enabled(root) else NO_COMPILE_REUSE


def go_build_metadata(binary: Path) -> dict[str, object]:
    try:
        result = subprocess.run(
            ["go", "version", "-m", str(binary)],
            check=False,
            capture_output=True,
            text=True,
            timeout=10,
        )
    except (OSError, subprocess.TimeoutExpired) as error:
        raise RuntimeError(f"cannot read Go build metadata for {binary}: {error}") from error
    if result.returncode != 0:
        raise RuntimeError(f"cannot read Go build metadata for {binary}: {result.stderr.strip()}")

    lines = result.stdout.splitlines()
    if not lines or ": " not in lines[0]:
        raise RuntimeError(f"Go build metadata is missing for {binary}")
    go_version = lines[0].rsplit(": ", 1)[-1]
    package_path = ""
    module_path = ""
    metadata: list[str] = []
    for line in lines[1:]:
        normalized = line.strip()
        if not normalized:
            continue
        metadata.append(normalized)
        fields = normalized.split(maxsplit=1)
        if len(fields) != 2:
            continue
        if fields[0] == "path":
            package_path = fields[1]
        elif fields[0] == "mod":
            module_path = fields[1].split(maxsplit=1)[0]
    if package_path != "elisacore/src" or module_path != "elisacore":
        raise RuntimeError(
            f"{binary} is not an Elisa-core Stage0 compiler "
            f"(package={package_path or 'unknown'}, module={module_path or 'unknown'})"
        )
    return {"go_version": go_version, "metadata": metadata}


def manifest_path(binary: Path) -> Path:
    return binary.with_name(binary.name + ".provenance.json")


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def _receipt(
    binary_sha256: str, source_sha256: str, environment: dict[str, str], go_build: dict[str, object],
    compile_reuse: str,
) -> dict[str, object]:
    return {
        "schema": SCHEMA,
        "binary_sha256": binary_sha256,
        "source_sha256": source_sha256,
        "build_context": {key: environment.get(key, "") for key in GO_ENV_CONTEXT_KEYS},
        "go_build": go_build,
        "compile_output_reuse": compile_reuse,
    }


def build_manifest(
    root: Path,
    binary: Path,
    source_sha256: str | None = None,
    environment: dict[str, str] | None = None,
) -> dict[str, object]:
    root = root.resolve()
    binary = binary.resolve()
    if not root.is_dir():
        raise RuntimeError(f"Stage0 compiler root does not exist: {root}")
    if not binary.is_file() or not os.access(binary, os.X_OK):
        raise RuntimeError(f"Stage0 compiler binary is missing or not executable: {binary}")
    if environment is None:
        environment = _validate_go_build_context(root)
    binary_sha256 = sha256_file(binary)
    go_build = go_build_metadata(binary)
    # Verify the source after reading the binary and its metadata, so this final
    # check also covers files added to the Go build after its initial input listing.
    current_source_sha256 = source_digest(root, environment)
    if source_sha256 is not None and current_source_sha256 != source_sha256:
        raise RuntimeError("Stage0 source inputs changed while the compiler was being built")
    return _receipt(binary_sha256, current_source_sha256, environment, go_build, compile_reuse_of(root))


def _write_manifest(binary: Path, manifest: dict[str, object]) -> Path:
    destination = manifest_path(binary)
    temporary_name = ""
    try:
        with tempfile.NamedTemporaryFile(
            mode="w", encoding="utf-8", dir=destination.parent, prefix=destination.name + ".", suffix=".tmp", delete=False
        ) as stream:
            temporary_name = stream.name
            json.dump(manifest, stream, indent=2, sort_keys=True)
            stream.write("\n")
        os.replace(temporary_name, destination)
    finally:
        if temporary_name and os.path.exists(temporary_name):
            os.unlink(temporary_name)
    return destination


def _keep_for_rollback(source: Path, backup: Path) -> None:
    """Keeps the published file reachable at `backup`. Publishing replaces the directory entry
    and never writes the old file, so a second link to it is as good as a copy."""
    try:
        os.link(source, backup)
    except OSError:
        shutil.copy2(source, backup)


def _publish_pair(staged_binary: Path, staged_receipt: Path, binary: Path) -> Path:
    receipt = manifest_path(binary)
    with tempfile.TemporaryDirectory(prefix=f".{binary.name}.rollback-", dir=binary.parent) as backup_dir:
        backup_root = Path(backup_dir)
        backup_binary = backup_root / "previous-binary"
        backup_receipt = backup_root / "previous-receipt"
        had_binary = binary.is_file()
        had_receipt = receipt.is_file()
        if had_binary:
            _keep_for_rollback(binary, backup_binary)
        if had_receipt:
            _keep_for_rollback(receipt, backup_receipt)
        try:
            os.replace(staged_binary, binary)
            os.replace(staged_receipt, receipt)
        except OSError as error:
            try:
                if had_binary:
                    os.replace(backup_binary, binary)
                else:
                    binary.unlink(missing_ok=True)
                if had_receipt:
                    os.replace(backup_receipt, receipt)
                else:
                    receipt.unlink(missing_ok=True)
            except OSError as rollback_error:
                raise RuntimeError(
                    f"Stage0 receipt publish failed ({error}); previous product rollback failed ({rollback_error})"
                ) from rollback_error
            raise RuntimeError(f"Stage0 receipt publish failed; previous product was restored: {error}") from error
    return receipt


def _source_revision(root: Path) -> dict[str, object]:
    """The Git commit the sources come from, for people who rebuild this compiler. Not compared."""
    def git(*arguments: str) -> subprocess.CompletedProcess[str]:
        return subprocess.run(["git", "-C", str(root), *arguments], capture_output=True, text=True, check=False)
    commit, changes = git("rev-parse", "HEAD"), git("status", "--porcelain", "--", ".")
    return {
        "commit": commit.stdout.strip() if commit.returncode == 0 else "",
        "matches_sources": commit.returncode == 0 and changes.returncode == 0 and not changes.stdout.strip(),
    }


def _c_compilers_find_lld(environment: dict[str, str]) -> bool:
    """Whether `-fuse-ld=lld` works for the compilers Go links with. clang looks for ld.lld
    in its own directory first; clang and GCC both look on PATH."""
    directories = []
    for key, default in (("CXX", "g++"), ("CC", "gcc")):
        words = environment.get(key, "").split()
        compiler = shutil.which(words[0] if words else default)
        if compiler:
            directories.append(os.path.dirname(os.path.realpath(compiler)))
    search_path = os.pathsep.join([*directories, os.environ.get("PATH", os.defpath)])
    return shutil.which("ld.lld", path=search_path) is not None


def link_flags(environment: dict[str, str]) -> list[str]:
    """The linker flags of a Stage0 build for the target system in `environment`.

    The executable keeps Go's symbol table, which profiles and stack traces read, and omits
    DWARF, which is most of what the linker would write. With no DWARF to compress, Linux also
    skips the linker's compression probe. On Linux the GNU linker spends long on libLLVM and on
    the large Go object, so the link uses lld whenever the C compilers find it.
    """
    if environment.get("GOOS") == "darwin":
        return ["-w"]
    if environment.get("GOOS") != "linux":
        return []
    return ["-w", "-compressdwarf=false", *(["-extldflags=-fuse-ld=lld"] if _c_compilers_find_lld(environment) else [])]


def _is_supervised() -> bool:
    """Whether a guard already bounds this process and its children (ELISA_REBUILD_SUPERVISED=1)."""
    return os.environ.get("ELISA_REBUILD_SUPERVISED") == "1"


def _guard_extends_on_request() -> bool:
    """Whether the supervising guard is this process's parent and extends its limit to the
    cold-build guard when sent SIGUSR1 (ELISA_REBUILD_EXTENDABLE=1)."""
    return _is_supervised() and os.environ.get("ELISA_REBUILD_EXTENDABLE") == "1"


def _cold_reason(root: Path) -> str | None:
    try:
        return rebuild_deadline.cold_reason(root, [], packages=build_packages(root))
    except (OSError, subprocess.TimeoutExpired) as error:
        raise RuntimeError(f"cannot tell whether the Go build cache is cold: {error}") from error


def _deadline_for(reason: str | None) -> int:
    """The build's limit in seconds. A cold-cache build says so, and asks a guard that extends on
    request for the one-hour limit before Go compiles anything."""
    if reason is None:
        return rebuild_deadline.REBUILD_SECONDS
    print(rebuild_deadline.cold_build_notice(reason), file=sys.stderr)
    if _guard_extends_on_request():
        os.kill(os.getppid(), signal.SIGUSR1)
    return rebuild_deadline.COLD_BUILD_SECONDS


def _bounded(command: list[str], deadline: int | None) -> list[str]:
    """`command`, bounded by `deadline` unless a supervisor already guards this process. A
    supervised Go stays in the supervisor's group, so it cannot outlive the outer deadline."""
    if _is_supervised():
        return command
    return [sys.executable, str(Path(__file__).with_name("run_with_timeout.py")), str(deadline),
            "--grace-seconds", "0", "--", *command]


def compile_reuse_tool(root: Path) -> Path:
    """Where a build of `root` keeps its compile-reuse program."""
    return root / "bin" / "compilereuse"


def compile_reuse_directory(environment: dict[str, str]) -> Path:
    """The cache of reusable archives, beside Go's build cache and outside the repository."""
    go_cache = environment.get("GOCACHE", "")
    if not go_cache or not os.path.isabs(go_cache):
        raise RuntimeError(f"Stage0 compile reuse needs an absolute GOCACHE, not {go_cache!r}")
    return Path(go_cache).parent / "elisa-compile-reuse"


def _build_compile_reuse_tool(root: Path, deadline: int | None) -> Path:
    """Builds the compile-reuse program; Go skips the link when the program is up to date."""
    tool = compile_reuse_tool(root)
    command = _bounded(["go", "build", "-buildvcs=false", "-o", str(tool), COMPILE_REUSE_PACKAGE], deadline)
    try:
        result = subprocess.run(command, cwd=root, check=False, capture_output=True, text=True)
    except OSError as error:
        raise RuntimeError(f"cannot build the Stage0 compile-reuse program: {error}") from error
    if result.returncode != 0:
        raise RuntimeError(f"Stage0 compile-reuse program build failed: {result.stderr.strip() or result.stdout.strip()}")
    return tool


def _toolexec_flag(tool: Path) -> str:
    """The -toolexec flag that runs `tool`. Go splits the flag's value into words and honours
    quotes, so the path is quoted to keep spaces in it."""
    path = str(tool)
    quote = "'" if "'" not in path else '"'
    if quote in path:
        raise RuntimeError(f"cannot quote the compile-reuse program path for -toolexec: {path}")
    return f"-toolexec={quote}{path}{quote}"


def _run_go_build(
    root: Path, ldflags: list[str], output: Path, deadline: int | None, reuse: tuple[Path, Path] | None,
) -> None:
    """Builds the compiler; `reuse` names the compile-reuse program and its cache directory."""
    command = _bounded([
        "go", "build", "-buildvcs=false", *(["-ldflags", " ".join(ldflags)] if ldflags else []),
        *([_toolexec_flag(reuse[0])] if reuse else []), "-o", str(output), "./src",
    ], deadline)
    # The Go compiler spends substantial time collecting its large semantic
    # package. Give that subprocess more headroom without changing the
    # resulting executable or overriding an explicit user/memory setting.
    build_environment = os.environ.copy()
    build_environment.setdefault("GOGC", "500")
    if reuse:
        build_environment["ELISA_COMPILE_REUSE_DIR"] = str(reuse[1])
    try:
        result = subprocess.run(command, cwd=root, check=False, capture_output=True, text=True, env=build_environment)
    except OSError as error:
        raise RuntimeError(f"cannot build Stage0 compiler: {error}") from error
    if result.returncode != 0:
        raise RuntimeError(f"Stage0 build failed: {result.stderr.strip() or result.stdout.strip()}")
    if not output.is_file() or not os.access(output, os.X_OK):
        raise RuntimeError("Stage0 build returned success without producing a fresh executable")


def _fresh_receipt(
    root: Path, binary: Path, environment: dict[str, str], digests_before: dict[Path, FileDigest], source_before: str,
) -> dict[str, object]:
    """The receipt of a binary Go just built from inputs whose digest was `source_before`.

    The inputs are listed and digested again after Go's build metadata is read, so this check
    also covers files added to the build after the first listing. The binary is hashed meanwhile.
    """
    go_build = go_build_metadata(binary)
    with ThreadPoolExecutor(max_workers=2) as pool:
        binary_sha256 = pool.submit(sha256_file, binary)
        revision = pool.submit(_source_revision, root)
        current_files = _source_candidates(root, environment)
        source_after = combined_digest(current_files, digest_files(current_files, digests_before))
    if source_after != source_before:
        raise RuntimeError("Stage0 source inputs changed while the compiler was being built")
    receipt = _receipt(binary_sha256.result(), source_after, environment, go_build, compile_reuse_of(root))
    return {**receipt, "source_revision": revision.result()}


def build(root: Path, binary: Path) -> Path:
    root = root.resolve()
    binary = binary.expanduser().resolve()
    if not root.is_dir():
        raise RuntimeError(f"Stage0 compiler root does not exist: {root}")
    binary.parent.mkdir(parents=True, exist_ok=True)
    # The caller's Go settings are rejected before any Go command runs, the cache query included.
    _check_caller_context(root)
    closures: dict[str, set[Path]] = {"semantic": set(), "smt": set()}
    uses_compile_reuse = compile_reuse_enabled(root)
    # A build that applies its own deadline asks whether its cache is cold while it lists and reads
    # its inputs. Neither compiles anything, so the answer describes the cache Go is about to use.
    # It asks its guard for more time as soon as it knows: on a machine that has read none of these
    # files yet, listing them alone can outlast the limit of a rebuild.
    # Under a supervisor the compile-reuse program builds meanwhile; on its own, the build bounds
    # that program's build by its deadline, which it knows only after the cache answers.
    with ThreadPoolExecutor(max_workers=2) as pool:
        applies_deadline = not _is_supervised() or _guard_extends_on_request()
        decided_deadline = pool.submit(lambda: _deadline_for(_cold_reason(root))) if applies_deadline else None
        reuse_tool = pool.submit(_build_compile_reuse_tool, root, None) if uses_compile_reuse and _is_supervised() else None
        environment, source_files = list_build_inputs(root, closures)
        # The stamps and receipt describe the same pre-build contents. The final
        # receipt check reads the sources again after Go exits.
        digests_before = digest_files(source_files)
        deadline = decided_deadline.result() if decided_deadline is not None else None
        if uses_compile_reuse and reuse_tool is None:
            reuse_tool = pool.submit(_build_compile_reuse_tool, root, deadline)
        reuse = (reuse_tool.result(), compile_reuse_directory(environment)) if reuse_tool is not None else None
    source_before = combined_digest(source_files, digests_before)
    contents = {path: file_digest.content for path, file_digest in digests_before.items()}

    with tempfile.TemporaryDirectory(prefix=f".{binary.name}.stage0-", dir=binary.parent) as staging_dir:
        staged_binary = Path(staging_dir) / binary.name
        analysis_stamp = analysis_source_digest(root, environment, files=source_files, directories=closures["semantic"], file_digests=contents)
        smt_stamp = smt_source_digest(root, environment, files=source_files, directories=closures["smt"], file_digests=contents)
        ldflags = link_flags(environment)
        if analysis_stamp:
            ldflags.append(f"-X main.analysisSourceStamp={analysis_stamp}")
        if smt_stamp:
            ldflags.append(f"-X main.smtSourceStamp={smt_stamp}")
        _run_go_build(root, ldflags, staged_binary, deadline, reuse)
        staged_receipt = _write_manifest(
            staged_binary, _fresh_receipt(root, staged_binary, environment, digests_before, source_before)
        )
        return _publish_pair(staged_binary, staged_receipt, binary)


def check(root: Path, binary: Path) -> None:
    binary = binary.expanduser().resolve()
    sidecar = manifest_path(binary)
    try:
        recorded = json.loads(sidecar.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as error:
        raise RuntimeError(f"Stage0 provenance receipt is missing or invalid: {sidecar}") from error
    if not isinstance(recorded, dict) or recorded.get("schema") != SCHEMA:
        raise RuntimeError(f"unsupported Stage0 provenance receipt: {sidecar}")
    environment = _validate_go_build_context(root)
    current = build_manifest(root, binary, environment=environment)
    # A tree with the compile-reuse program builds the same bytes with the program turned off.
    if compile_reuse_available(root) and recorded.get("compile_output_reuse") in (COMPILE_REUSE, NO_COMPILE_REUSE):
        current["compile_output_reuse"] = recorded["compile_output_reuse"]
    recorded = {key: value for key, value in recorded.items() if key != "source_revision"}
    if recorded != current:
        changed: list[str] = []
        for field, description in (
            ("binary_sha256", "binary contents"),
            ("source_sha256", "Go-selected compiler inputs or module metadata"),
            ("build_context", "Go compiler build context"),
            ("go_build", "embedded Go build or dependency metadata"),
            ("compile_output_reuse", "compile-reuse setting"),
        ):
            if recorded.get(field) != current[field]:
                changed.append(description)
        raise RuntimeError("Stage0 provenance mismatch: " + ", ".join(changed or ["receipt fields"]))


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)
    for command in ("build", "check"):
        subparser = subparsers.add_parser(command)
        subparser.add_argument("--root", required=True, type=Path, help="Elisa-core compiler module root")
        subparser.add_argument("--binary", required=True, type=Path, help="Go Stage0 compiler binary")
    args = parser.parse_args(argv)
    try:
        if args.command == "build":
            receipt = build(args.root, args.binary)
            print(f"built Stage0 with current provenance: {receipt}")
        else:
            check(args.root, args.binary)
            print(f"Stage0 provenance is current: {args.binary}")
    except (OSError, RuntimeError, ValueError) as error:
        print(error, file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
