#!/usr/bin/env python3
"""Run a command with a hard timeout and kill its whole process group on expiry."""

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
            "the child's process group, waits briefly, then sends SIGKILL if needed."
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


def terminate_process_group(process: subprocess.Popen[object], grace_seconds: float) -> None:
    if grace_seconds:
        signal_group(process, signal.SIGTERM)
        try:
            process.wait(timeout=grace_seconds)
        except subprocess.TimeoutExpired:
            pass

    # The leader may exit on SIGTERM while a descendant stays alive.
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
                f"timeout: exceeded {expired.timeout:g}s; terminating process group "
                f"for pid {process.pid}"
            ),
            file=sys.stderr,
        )
        terminate_process_group(process, args.grace_seconds)
        return TIMEOUT_EXIT_CODE
    except InterruptedBySignal as interruption:
        terminate_process_group(process, args.grace_seconds)
        return 128 + interruption.signum
    except KeyboardInterrupt:
        print("interrupted: terminating child process group", file=sys.stderr)
        terminate_process_group(process, args.grace_seconds)
        return 130
    except BaseException:
        terminate_process_group(process, args.grace_seconds)
        raise

    if return_code >= 0:
        return return_code
    return 128 + abs(return_code)


if __name__ == "__main__":
    raise SystemExit(main())
