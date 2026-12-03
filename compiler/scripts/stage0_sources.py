#!/usr/bin/env python3
"""The Go inputs of a Stage0 build, and digests of their contents.

A Stage0 receipt binds the compiler to every file Go compiles it from: the module's own
sources, the standard-library sources under GOROOT, and the sources of dependency modules,
together with the sources of the compile-reuse program the build runs as Go's -toolexec.
`go list` names those files; this module checks the Go build context, lists the files and
digests them.

A build digests its inputs before Go runs and again after Go exits, so that a receipt never
describes files that changed in between. The second pass reuses a file's first digest when
the file's status (size, times, inode) is unchanged and the file had not been modified so
shortly before it was read that a later change could carry the same timestamps.
"""
from __future__ import annotations

from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import time
from typing import NamedTuple


INPUT_FILES = ("go.mod", "go.sum")
# The -toolexec program of the build (compiler/cmd/compilereuse). It decides when an earlier
# compile's archive is reused, so its sources are build inputs like the compiler's own.
COMPILE_REUSE_PACKAGE = "./cmd/compilereuse"
GO_ENV_CONTEXT_KEYS = (
    "GOVERSION", "GOOS", "GOARCH", "GOHOSTOS", "GOHOSTARCH", "CGO_ENABLED", "GOEXPERIMENT",
    "GOAMD64", "GOARM", "GO386", "GOMIPS", "GOMIPS64", "GOPPC64", "GORISCV64",
    "GOWASM", "GOTOOLCHAIN", "GO_EXTLINK_ENABLED", "CC", "CXX", "FC", "AR", "LD",
    "PKG_CONFIG", "CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_FFLAGS", "CGO_LDFLAGS",
)
GO_LIST_FILE_FIELDS = (
    "GoFiles", "CgoFiles", "CFiles", "CXXFiles", "MFiles", "HFiles", "FFiles",
    "SFiles", "SwigFiles", "SwigCXXFiles", "SysoFiles", "EmbedFiles",
)
# A file modified this shortly before it was read may be modified again within the same
# timestamp tick, so its status cannot vouch that its contents stayed the same.
RECENT_CHANGE_NANOSECONDS = 3_000_000_000
# Windows reports a file's creation time as st_ctime, so only a POSIX status changes with
# every write.
STATUS_RECORDS_EVERY_CHANGE = os.name == "posix"

SourceFile = tuple[str, Path]
"""A Go build input: its logical name in the digest, and where it is on disk."""


class FileDigest(NamedTuple):
    """What a receipt records about one input file."""
    size: int
    content: bytes
    # The link text when the input is a symbolic link, empty otherwise.
    symlink: bytes
    # The status the file had while it was read, or None when that status cannot vouch for
    # the contents later: the file is a link, changed while it was read, or changed recently.
    status: tuple[int, ...] | None


def _go_environment(root: Path) -> dict[str, str]:
    try:
        result = subprocess.run(
            ["go", "env", "-json", "GOFLAGS", "GOWORK", "GOROOT", "GOCACHE", *GO_ENV_CONTEXT_KEYS],
            cwd=root,
            check=False,
            capture_output=True,
            text=True,
            timeout=10,
        )
    except (OSError, subprocess.TimeoutExpired) as error:
        raise RuntimeError(f"cannot inspect Go build environment: {error}") from error
    if result.returncode != 0:
        raise RuntimeError(f"cannot inspect Go build environment: {result.stderr.strip()}")
    try:
        environment = json.loads(result.stdout)
    except json.JSONDecodeError as error:
        raise RuntimeError("Go returned invalid JSON while reporting its build environment") from error
    if not isinstance(environment, dict):
        raise RuntimeError("Go returned invalid build environment metadata")
    return {str(key): str(value or "") for key, value in environment.items()}


def _module_replacement_path(root: Path) -> str | None:
    go_mod = root / "go.mod"
    try:
        module_lines = go_mod.read_text(encoding="utf-8").splitlines()
    except (OSError, UnicodeDecodeError) as error:
        raise RuntimeError(f"cannot inspect Stage0 module replacements in {go_mod}: {error}") from error
    for line in module_lines:
        directive = line.split("//", 1)[0].strip()
        if "=>" not in directive:
            continue
        replacement_words = directive.split("=>", 1)[1].strip().split(maxsplit=1)
        if not replacement_words:
            continue
        replacement = replacement_words[0].strip('"`')
        if (
            replacement.startswith((".", os.sep))
            or Path(replacement).is_absolute()
            or re.match(r"^[A-Za-z]:[\\/]", replacement)
        ):
            return replacement
    return None


def _check_caller_context(root: Path) -> None:
    """Rejects build settings the caller passes in, before Go runs at all."""
    if os.environ.get("GOFLAGS", "").strip():
        raise RuntimeError("Stage0 provenance build rejects GOFLAGS overrides")
    if os.environ.get("GOWORK", "").strip() not in ("", "off"):
        raise RuntimeError("Stage0 provenance build rejects an explicit GOWORK workspace")
    replacement = _module_replacement_path(root)
    if replacement is not None:
        raise RuntimeError(f"Stage0 provenance build rejects local module replacement: {replacement}")


def _check_go_environment(environment: dict[str, str]) -> dict[str, str]:
    """Rejects build settings that Go's own configuration supplies."""
    if str(environment.get("GOFLAGS", "")).strip():
        raise RuntimeError("Stage0 provenance build rejects GOFLAGS configured by the Go environment")
    workspace = str(environment.get("GOWORK", "")).strip()
    if workspace not in ("", "off"):
        raise RuntimeError(f"Stage0 provenance build rejects active Go workspace: {workspace}")
    target = (environment.get("GOOS", ""), environment.get("GOARCH", ""))
    host = (environment.get("GOHOSTOS", ""), environment.get("GOHOSTARCH", ""))
    if not all(target) or not all(host) or target != host:
        raise RuntimeError(
            f"Stage0 provenance build requires a native Go target (target={target}, host={host})"
        )
    if not environment.get("GOROOT"):
        raise RuntimeError("Go did not report GOROOT while checking Stage0 build inputs")
    return environment


def _validate_go_build_context(root: Path) -> dict[str, str]:
    _check_caller_context(root)
    return _check_go_environment(_go_environment(root))


def compile_reuse_available(root: Path) -> bool:
    """Whether the tree has the compile-reuse program, whose sources are then build inputs."""
    return (root / COMPILE_REUSE_PACKAGE).is_dir()


def build_packages(root: Path) -> list[str]:
    """The packages a Stage0 build compiles: the compiler, and the compile-reuse program."""
    return ["./src", *([COMPILE_REUSE_PACKAGE] if compile_reuse_available(root) else [])]


def _go_list_packages(root: Path, *, with_dependencies: bool) -> list[dict[str, object]]:
    # The full JSON also asks Go for build-cache staleness, which can hash
    # much of the dependency graph before we read its sources ourselves.
    fields = ("Dir", "ImportPath", "Module", "Error", "DepsErrors", "Incomplete", *GO_LIST_FILE_FIELDS)
    if with_dependencies:
        fields += ("Deps",)
    command = ["go", "list", "-deps", "-json=" + ",".join(fields), *build_packages(root)]
    try:
        result = subprocess.run(command, cwd=root, check=False, capture_output=True, text=True, timeout=30)
    except (OSError, subprocess.TimeoutExpired) as error:
        raise RuntimeError(f"cannot enumerate Stage0 Go build inputs: {error}") from error
    if result.returncode != 0:
        raise RuntimeError(f"cannot enumerate Stage0 Go build inputs: {result.stderr.strip()}")

    decoder = json.JSONDecoder()
    packages: list[dict[str, object]] = []
    position = 0
    while position < len(result.stdout):
        while position < len(result.stdout) and result.stdout[position].isspace():
            position += 1
        if position == len(result.stdout):
            break
        try:
            package, position = decoder.raw_decode(result.stdout, position)
        except json.JSONDecodeError as error:
            raise RuntimeError("Go returned invalid package JSON while listing Stage0 inputs") from error
        if not isinstance(package, dict):
            raise RuntimeError("Go returned invalid package metadata while listing Stage0 inputs")
        if package.get("Error") or package.get("DepsErrors") or package.get("Incomplete"):
            detail = package.get("Error") or package.get("DepsErrors") or "incomplete package"
            raise RuntimeError(f"Go package input listing is incomplete: {detail}")
        packages.append(package)
    if not packages:
        raise RuntimeError("Go returned no packages while listing Stage0 inputs")
    return packages


def _relative_inside(directory: str, parent: str) -> str | None:
    """`directory` relative to `parent` with / separators, or None when it lies outside."""
    if directory == parent:
        return ""
    if directory.startswith(parent.rstrip(os.sep) + os.sep):
        return directory[len(parent.rstrip(os.sep)) + 1:].replace(os.sep, "/")
    return None


def _package_identity_root(
    package: dict[str, object], directory: str, root: str, goroot: str, module_directories: dict[str, str],
) -> str:
    """The logical directory under which a package's files enter the digest."""
    module_relative = _relative_inside(directory, root)
    if module_relative is not None:
        return "/".join(part for part in ("module", module_relative) if part)
    goroot_relative = _relative_inside(directory, goroot)
    if goroot_relative is not None:
        return "/".join(part for part in ("goroot", goroot_relative) if part)
    module = package.get("Module")
    module = module if isinstance(module, dict) else {}
    module_directory_value = module.get("Dir")
    if not module_directory_value:
        raise RuntimeError(
            f"unsupported Stage0 Go package source root: {package.get('ImportPath', 'unknown')} at {directory}"
        )
    module_directory_key = str(module_directory_value)
    module_directory = module_directories.get(module_directory_key)
    if module_directory is None:
        module_directory = module_directories[module_directory_key] = os.path.realpath(module_directory_key)
    dependency_relative = _relative_inside(directory, module_directory)
    if dependency_relative is None:
        raise RuntimeError(
            f"unsupported Stage0 Go package source root: {package.get('ImportPath', 'unknown')} at {directory}"
        )
    module_path = str(module.get("Path", ""))
    module_version = str(module.get("Version", ""))
    if not module_path or not module_version:
        raise RuntimeError(f"Go dependency has no stable module identity: {package.get('ImportPath', 'unknown')}")
    replacement = module.get("Replace")
    replacement = replacement if isinstance(replacement, dict) else {}
    replacement_identity = ""
    if replacement:
        replacement_identity = "=>" + str(replacement.get("Path", "")) + "@" + str(replacement.get("Version", ""))
    prefix = f"dependency/{module_path}@{module_version}{replacement_identity}"
    return "/".join(part for part in (*prefix.split("/"), dependency_relative) if part)


def _package_files(package: dict[str, object], directory: str, identity_root: str) -> list[SourceFile]:
    """The files Go selected for one package, with their logical names."""
    separators = r"[\\/]" if os.name == "nt" else "/"
    files: list[SourceFile] = []
    for field in GO_LIST_FILE_FIELDS:
        filenames = package.get(field, [])
        if not isinstance(filenames, list) or any(not isinstance(name, str) for name in filenames):
            raise RuntimeError(f"Go returned invalid {field} for {package.get('ImportPath', 'unknown')}")
        for filename in filenames:
            parts = [part for part in re.split(separators, filename) if part not in ("", ".")]
            if Path(filename).is_absolute() or ".." in parts:
                raise RuntimeError(f"Go returned an unsafe {field} path: {filename}")
            path = os.path.join(directory, filename)
            if not os.path.isfile(path) and not os.path.islink(path):
                raise RuntimeError(f"Go-selected Stage0 input is missing: {path}")
            files.append(("/".join((identity_root, *parts)), Path(path)))
    return files


def _source_candidates(
    root: Path, environment: dict[str, str], *, closures: dict[str, set[Path]] | None = None,
    packages: list[dict[str, object]] | None = None,
) -> list[SourceFile]:
    if packages is None:
        packages = _go_list_packages(root, with_dependencies=closures is not None)
    root_text = str(root.resolve())
    goroot_text = os.path.realpath(environment["GOROOT"])
    source_directory = os.path.join(root_text, "src")
    selected: dict[str, Path] = {}
    package_directories: dict[str, Path] = {}
    closure_packages: dict[str, dict[str, object]] = {}
    module_directories: dict[str, str] = {}
    for package in packages:
        directory_value = package.get("Dir")
        if not isinstance(directory_value, str) or not directory_value:
            raise RuntimeError(f"Go package has no source directory: {package.get('ImportPath', 'unknown')}")
        directory = os.path.realpath(directory_value)
        if closures is not None:
            package_directories[str(package["ImportPath"])] = Path(directory)
            if os.path.dirname(directory) == source_directory and os.path.basename(directory) in closures:
                closure_packages[os.path.basename(directory)] = package
        identity_root = _package_identity_root(package, directory, root_text, goroot_text, module_directories)
        for identity, path in _package_files(package, directory, identity_root):
            previous = selected.get(identity)
            if previous is not None and previous != path:
                raise RuntimeError(f"ambiguous Stage0 Go input identity: {identity}")
            selected[identity] = path

    for entry in (*INPUT_FILES, "vendor/modules.txt"):
        path = root / entry
        if path.is_file() or path.is_symlink():
            selected[entry] = path
    if not any(identity.startswith("module/src/") and path.suffix == ".go" for identity, path in selected.items()):
        raise RuntimeError(f"Stage0 source tree has no Go files under {root / 'src'}")
    if closures is not None:
        for name, package in closure_packages.items():
            dependencies = package.get("Deps", [])
            if not isinstance(dependencies, list) or any(
                not isinstance(dep, str) or dep not in package_directories for dep in dependencies
            ):
                raise RuntimeError(f"Go returned incomplete Stage0 {name} dependency metadata")
            closures[name].update(package_directories[dep] for dep in dependencies)
            closures[name].add(package_directories[str(package["ImportPath"])])
    return sorted(selected.items(), key=lambda item: item[0])


def list_build_inputs(root: Path, closures: dict[str, set[Path]]) -> tuple[dict[str, str], list[SourceFile]]:
    """The checked Go environment and the build's input files. Go lists the packages while
    its environment is checked; neither changes anything."""
    _check_caller_context(root)
    with ThreadPoolExecutor(max_workers=1) as pool:
        listing = pool.submit(_go_list_packages, root, with_dependencies=True)
        environment = _check_go_environment(_go_environment(root))
        packages = listing.result()
    return environment, _source_candidates(root, environment, closures=closures, packages=packages)


def _status_fields(status: os.stat_result) -> tuple[int, ...]:
    return (status.st_mode, status.st_size, status.st_mtime_ns, status.st_ctime_ns, status.st_ino, status.st_dev)


def _read_regular_file(path: Path, flags: int) -> tuple[bytes, os.stat_result, os.stat_result] | None:
    """The contents of `path` with its status before and after the read, or None when `path`
    cannot be opened with `flags` or is not a regular file."""
    try:
        descriptor = os.open(path, os.O_RDONLY | flags)
    except OSError:
        return None
    try:
        before = os.fstat(descriptor)
        if not stat.S_ISREG(before.st_mode):
            return None
        chunks = []
        while chunk := os.read(descriptor, max(before.st_size + 1, 1 << 16)):
            chunks.append(chunk)
        return b"".join(chunks), before, os.fstat(descriptor)
    finally:
        os.close(descriptor)


# Opening without following links reads a regular file in one open; links take the slower path.
# A non-blocking open keeps a FIFO among the inputs from stalling the digest, and a binary open
# keeps Windows from translating line endings.
_NO_FOLLOW = getattr(os, "O_NOFOLLOW", None)
_OPEN_FLAGS = getattr(os, "O_NONBLOCK", 0) | getattr(os, "O_BINARY", 0)


def _digest_file(path: Path, changed_recently_after: int) -> FileDigest:
    """Reads and digests one input; a missing or non-regular input digests as empty."""
    read = _read_regular_file(path, _NO_FOLLOW | _OPEN_FLAGS) if _NO_FOLLOW is not None else None
    if read is not None:
        data, before, after = read
        status = _status_fields(before)
        vouches = (
            STATUS_RECORDS_EVERY_CHANGE and status == _status_fields(after)
            and max(before.st_mtime_ns, before.st_ctime_ns) < changed_recently_after
        )
        return FileDigest(len(data), hashlib.sha256(data).digest(), b"", status if vouches else None)
    try:
        is_link = stat.S_ISLNK(os.lstat(path).st_mode)
    except OSError:
        is_link = False
    symlink = os.readlink(path).encode("utf-8", errors="surrogateescape") if is_link else b""
    read = _read_regular_file(path, _OPEN_FLAGS)
    data = read[0] if read is not None else b""
    return FileDigest(len(data), hashlib.sha256(data).digest(), symlink, None)


def _redigest_file(path: Path, earlier: FileDigest | None, changed_recently_after: int) -> FileDigest:
    """The digest of `path` now: `earlier` when the file's status still vouches for it."""
    if earlier is not None and earlier.status is not None:
        try:
            if _status_fields(os.lstat(path)) == earlier.status:
                return earlier
        except OSError:
            pass
    return _digest_file(path, changed_recently_after)


def digest_files(
    files: list[SourceFile], earlier: dict[Path, FileDigest] | None = None,
) -> dict[Path, FileDigest]:
    """Digests every input, reusing the `earlier` digests whose status still vouches for them."""
    changed_recently_after = time.time_ns() - RECENT_CHANGE_NANOSECONDS
    earlier = earlier or {}
    return {path: _redigest_file(path, earlier.get(path), changed_recently_after) for _, path in files}


def combined_digest(files: list[SourceFile], digests: dict[Path, FileDigest]) -> str:
    """The receipt's source digest: every input's logical name, size, contents and link text."""
    digest = hashlib.sha256()
    for identity, path in files:
        file_digest = digests[path]
        for value in (identity.encode("utf-8"), str(file_digest.size).encode("ascii"), file_digest.content,
                      file_digest.symlink):
            digest.update(len(value).to_bytes(8, "big"))
            digest.update(value)
    return digest.hexdigest()


def source_digest(root: Path, environment: dict[str, str] | None = None) -> str:
    root = root.resolve()
    if not (root / "go.mod").is_file():
        raise RuntimeError(f"Stage0 Go module file is missing: {root / 'go.mod'}")
    if environment is None:
        environment = _validate_go_build_context(root)
    return _digest_sources(_source_candidates(root, environment))


def _digest_sources(files: list[SourceFile], *, file_digests: dict[Path, bytes] | None = None) -> str:
    digests = digest_files(files)
    if file_digests is not None:
        file_digests.update((path, file_digest.content) for path, file_digest in digests.items())
    return combined_digest(files, digests)


# Main-package files that build, restore or replay the semantic analysis state.
# Together with the packages ./src/semantic depends on and the module metadata
# they are every Go input that can change analysis results or the saved state.
ANALYSIS_MAIN_FILES = (
    "analysis_command_status.go", "analysis_disk_build.go", "analysis_disk_cache.go",
    "analysis_disk_family.go", "analysis_disk_payload_other.go", "analysis_disk_payload_unix.go",
    "analysis_disk_prepare.go", "retained_autoserver.go", "retained_server.go",
    "main_main_to_aggregatestateplaceholders.go", "program_input.go",
)


def analysis_source_digest(
    root: Path, environment: dict[str, str] | None = None, *, files: list[SourceFile] | None = None,
    directories: set[Path] | None = None, file_digests: dict[Path, bytes] | None = None,
) -> str | None:
    """None when the tree lacks the analysis packages (not the full compiler); the
    build then embeds no stamp and the analysis cache keys on the executable."""
    return _closure_digest(root, environment, "semantic", ANALYSIS_MAIN_FILES, b"stage0-analysis-source-v1", files, directories, file_digests)


def smt_source_digest(
    root: Path, environment: dict[str, str] | None = None, *, files: list[SourceFile] | None = None,
    directories: set[Path] | None = None, file_digests: dict[Path, bytes] | None = None,
) -> str | None:
    """Digest of the code that turns an SMT query into a verdict (./src/smt and its
    dependencies). Unsat proof records key on it, so analyzer changes keep them."""
    return _closure_digest(root, environment, "smt", (), b"stage0-smt-source-v1", files, directories, file_digests)


def _closure_digest(
    root: Path, environment: dict[str, str] | None, package: str, main_files: tuple[str, ...], tag: bytes,
    files: list[SourceFile] | None,
    directories: set[Path] | None,
    file_digests: dict[Path, bytes] | None,
) -> str | None:
    root = root.resolve()
    main_dir = (root / "src").resolve()
    if not (main_dir / package).is_dir() or any(not (main_dir / name).is_file() for name in main_files):
        return None
    if environment is None:
        environment = _validate_go_build_context(root)
    if not directories:
        try:
            result = subprocess.run(
                ["go", "list", "-deps", "-f", "{{.Dir}}", f"./src/{package}"],
                cwd=root, check=False, capture_output=True, text=True, timeout=30,
            )
        except (OSError, subprocess.TimeoutExpired) as error:
            raise RuntimeError(f"cannot enumerate Stage0 analysis inputs: {error}") from error
        if result.returncode != 0:
            raise RuntimeError(f"cannot enumerate Stage0 analysis inputs: {result.stderr.strip()}")
        directories = {Path(line).resolve() for line in result.stdout.splitlines() if line.strip()}
    digest = hashlib.sha256()
    digest.update(tag + b"\0")
    digest.update(environment.get("GOVERSION", "").encode("utf-8") + b"\0")
    count = 0
    # Only embedded subdirectories need resolution after Go lists the packages.
    parent_paths = {directory: directory for directory in directories}
    parent_paths[main_dir] = main_dir
    for identity, path in files if files is not None else _source_candidates(root, environment):
        directory = path.parent
        parent = parent_paths.get(directory)
        if parent is None:
            parent = parent_paths[directory] = directory.resolve()
        selected = parent in directories or (parent == main_dir and path.name in main_files) or identity in INPUT_FILES
        if not selected:
            continue
        count += 1
        if file_digests is None:
            data = path.read_bytes() if path.is_file() else b""
            content_digest = hashlib.sha256(data).digest()
        else:
            content_digest = file_digests[path]
        for value in (identity.encode("utf-8"), content_digest):
            digest.update(len(value).to_bytes(8, "big"))
            digest.update(value)
    if count == 0:
        return None
    return digest.hexdigest()
