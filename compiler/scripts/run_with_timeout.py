#!/usr/bin/env python3
"""Run a command with a hard timeout and kill it on expiry, with everything it started.

What the command started stops with it, in whatever process group or session it runs."""

from __future__ import annotations

import argparse
import os
import signal
import subprocess
import sys
import time
from typing import Sequence


DEFAULT_GRACE_SECONDS = 2.0
TIMEOUT_EXIT_CODE = 124


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description=(
            "Run a command with a timeout. On expiry the wrapper sends SIGTERM to "
            "the child's process group, waits briefly, then sends SIGKILL to whatever it "
            "started that still runs, also in another process group or session."
        )
    )
    parser.add_argument(
        "--cwd",
        default=None,
        help="Working directory for the command (defaults to current directory)",
    )
    parser.add_argument(
        "--grace-seconds",
        type=float,
        default=DEFAULT_GRACE_SECONDS,
        help="How long to wait after SIGTERM before SIGKILL (default: 2)",
    )
    parser.add_argument(
        "--extended-seconds",
        type=float,
        default=None,
        help=(
            "Allow this many seconds from the start instead, once the command sends SIGUSR1 "
            "to this process (a build that finds its caches cold asks for this)"
        ),
    )
    return parser


def parse_cli(argv: Sequence[str]) -> tuple[float, argparse.Namespace, list[str]]:
    if len(argv) < 2:
        raise SystemExit("run_with_timeout.py: missing timeout seconds")

    try:
        seconds = float(argv[1])
    except ValueError as exc:
        raise SystemExit(f"run_with_timeout.py: invalid timeout seconds: {argv[1]}") from exc

    remainder = list(argv[2:])
    command: list[str]
    option_argv: list[str]
    if "--" in remainder:
        split_index = remainder.index("--")
        option_argv = remainder[:split_index]
        command = remainder[split_index + 1 :]
    else:
        option_argv = []
        command = remainder

    parser = build_parser()
    args = parser.parse_args(option_argv)
    if not command:
        raise SystemExit("run_with_timeout.py: missing command after --")
    return seconds, args, command


def signal_group(process: subprocess.Popen[object], signum: int) -> None:
    try:
        os.killpg(process.pid, signum)
    except ProcessLookupError:
        pass
    except PermissionError:
        # macOS can report EPERM for a vanished group after its leader exits.
        if process.poll() is None:
            raise


def running_processes() -> dict[int, tuple[int, int]]:
    """The parent and the process group of every process; empty when they cannot be listed."""
    try:
        listed = subprocess.run(["ps", "-A", "-o", "pid=,ppid=,pgid="], capture_output=True, text=True, check=True).stdout
    except (OSError, subprocess.CalledProcessError):
        return {}
    rows = [[int(number) for number in line.split()] for line in listed.splitlines()]
    return {pid: (parent, group) for pid, parent, group in rows}


def with_descendants(roots: set[int], running: dict[int, tuple[int, int]]) -> set[int]:
    """`roots`, what they started directly or through others, and the groups these processes lead."""
    found = set(roots)
    while new := {pid for pid, (parent, group) in running.items() if pid not in found and (parent in found or group in found)}:
        found |= new
    return found


def kill_started(process: subprocess.Popen[object], known: dict[int, int]) -> None:
    """Kill what the command started, wherever it runs. The command itself still stands, so that
    nothing has lost its parent. `known` gives the groups of processes that ran earlier: one that
    lost its parent since is no longer found through it. Another look finds what started meanwhile."""
    for _ in range(3):
        running = running_processes()
        remaining = {pid for pid, group in known.items() if pid in running and running[pid][1] == group}
        started = with_descendants({process.pid} | remaining, running) - {process.pid}
        if not started:
            return
        for pid in started:
            try:
                os.kill(pid, signal.SIGKILL)
            except (ProcessLookupError, PermissionError):
                pass


def terminate_command(process: subprocess.Popen[object], grace_seconds: float) -> None:
    known: dict[int, int] = {}
    if grace_seconds:
        running = running_processes()
        known = {pid: running[pid][1] for pid in with_descendants({process.pid}, running) - {process.pid}}
        signal_group(process, signal.SIGTERM)
        try:
            process.wait(timeout=grace_seconds)
        except subprocess.TimeoutExpired:
            pass

    # A stopped command starts nothing more while the others are looked for.
    signal_group(process, signal.SIGSTOP)
    kill_started(process, known)
    signal_group(process, signal.SIGKILL)
    process.wait()


class InterruptedBySignal(Exception):
    def __init__(self, signum: int) -> None:
        self.signum = signum


def interrupt(signum: int, _frame: object) -> None:
    raise InterruptedBySignal(signum)


class ExtensionRequest:
    """Whether the command has asked for the extended limit with SIGUSR1."""

    def __init__(self) -> None:
        self.received = False

    def receive(self, _signum: int, _frame: object) -> None:
        self.received = True


def wait_within_limit(
    process: subprocess.Popen[object], started: float, seconds: float, extended_seconds: float | None,
    extension: ExtensionRequest,
) -> int:
    """The command's return code. Raises TimeoutExpired, with the limit that ran out, when the
    command outlives `seconds`, or `extended_seconds` once the command has asked for them."""
    limit = seconds
    while True:
        try:
            return process.wait(timeout=max(started + limit - time.monotonic(), 0))
        except subprocess.TimeoutExpired as expired:
            if extension.received and extended_seconds is not None and extended_seconds > limit:
                limit = extended_seconds
                continue
            expired.timeout = limit
            raise


def main() -> int:
    seconds, args, command = parse_cli(sys.argv)
    parser = build_parser()

    if seconds <= 0:
        parser.error("seconds must be greater than 0")
    if args.grace_seconds < 0:
        parser.error("--grace-seconds must be non-negative")
    if args.extended_seconds is not None and args.extended_seconds <= 0:
        parser.error("--extended-seconds must be greater than 0")

    # The handler is in place before the command starts, so an early request cannot end this process.
    extension = ExtensionRequest()
    if args.extended_seconds is not None:
        signal.signal(signal.SIGUSR1, extension.receive)
    started = time.monotonic()
    try:
        process = subprocess.Popen(command, cwd=args.cwd, start_new_session=True)
    except FileNotFoundError:
        print(f"run_with_timeout.py: command not found: {command[0]}", file=sys.stderr)
        return 127

    for signum in (signal.SIGTERM, signal.SIGHUP):
        signal.signal(signum, interrupt)

    try:
        return_code = wait_within_limit(process, started, seconds, args.extended_seconds, extension)
    except subprocess.TimeoutExpired as expired:
        print(
            (
                f"timeout: exceeded {expired.timeout:g}s; terminating pid {process.pid} "
                "and what it started"
            ),
            file=sys.stderr,
        )
        terminate_command(process, args.grace_seconds)
        return TIMEOUT_EXIT_CODE
    except InterruptedBySignal as interruption:
        terminate_command(process, args.grace_seconds)
        return 128 + interruption.signum
    except KeyboardInterrupt:
        print("interrupted: terminating the command and what it started", file=sys.stderr)
        terminate_command(process, args.grace_seconds)
        return 130
    except BaseException:
        terminate_command(process, args.grace_seconds)
        raise

    if return_code >= 0:
        return return_code
    return 128 + abs(return_code)


if __name__ == "__main__":
    raise SystemExit(main())
