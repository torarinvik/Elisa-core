#!/usr/bin/env python3
"""Test Stage0 rebuild deadlines without invoking the compiler."""
from __future__ import annotations

import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest


ROOT = Path(__file__).resolve().parents[1]
RUNNER = ROOT / "scripts" / "run_with_timeout.py"


class RunWithTimeoutTests(unittest.TestCase):
    def test_timeout_terminates_owned_process_group(self) -> None:
        with tempfile.TemporaryDirectory() as temporary:
            marker = Path(temporary) / "child-finished"
            child = (
                "import pathlib,signal,sys,time; signal.signal(signal.SIGTERM, signal.SIG_IGN); "
                "time.sleep(0.6); "
                "pathlib.Path(sys.argv[1]).write_text('alive')"
            )
            parent = (
                "import subprocess,sys,time; "
                "subprocess.Popen([sys.executable,'-c',sys.argv[1],sys.argv[2]]); "
                "time.sleep(10)"
            )
            result = subprocess.run(
                [sys.executable, str(RUNNER), "0.1", "--", sys.executable, "-c", parent, child, str(marker)],
                capture_output=True,
                text=True,
                check=False,
                timeout=5,
            )
            self.assertEqual(result.returncode, 124, result.stderr)
            self.assertIn("timeout: exceeded 0.1s", result.stderr)
            time.sleep(0.7)
            self.assertFalse(marker.exists(), "a descendant survived the process-group timeout")

    def test_parent_signal_terminates_nested_process_group(self) -> None:
        with tempfile.TemporaryDirectory() as temporary:
            marker, ready = Path(temporary) / "nested-child-finished", Path(temporary) / "ready"
            child = (
                "import pathlib,signal,sys,time; signal.signal(signal.SIGTERM, signal.SIG_IGN); "
                "pathlib.Path(sys.argv[2]).write_text('ready'); time.sleep(0.6); "
                "pathlib.Path(sys.argv[1]).write_text('alive')"
            )
            parent = (
                "import subprocess,sys,time; "
                "subprocess.Popen([sys.executable,'-c',*sys.argv[1:]]); "
                "time.sleep(10)"
            )
            wrapper = subprocess.Popen(
                [sys.executable, str(RUNNER), "10", "--", sys.executable, "-c", parent, child, str(marker), str(ready)],
                start_new_session=True,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            while not ready.exists() and wrapper.poll() is None:
                time.sleep(0.02)
            os.killpg(wrapper.pid, signal.SIGTERM)
            stdout, stderr = wrapper.communicate(timeout=5)
            self.assertEqual(wrapper.returncode, 128 + signal.SIGTERM, stderr or stdout)
            time.sleep(0.7)
            self.assertFalse(marker.exists(), "a nested descendant survived the parent signal")

    def outlives(self, *guard: str, interrupt: bool = False) -> bool:
        """Whether a process in a session of its own goes on after `guard` ended the command that
        started it. It ignores SIGTERM, as a second guard's own child can."""
        with tempfile.TemporaryDirectory() as temporary:
            marker, ready = Path(temporary) / "finished", Path(temporary) / "ready"
            child = (
                "import pathlib,signal,sys,time; signal.signal(signal.SIGTERM, signal.SIG_IGN); "
                "pathlib.Path(sys.argv[2]).write_text('ready'); time.sleep(2.5); "
                "pathlib.Path(sys.argv[1]).write_text('alive')"
            )
            parent = (
                "import subprocess,sys,time; "
                "subprocess.Popen([sys.executable,'-c',*sys.argv[1:]], start_new_session=True); "
                "time.sleep(10)"
            )
            wrapper = subprocess.Popen(
                [sys.executable, str(RUNNER), *guard, "--", sys.executable, "-c", parent, child, str(marker), str(ready)],
                stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
            )
            if interrupt:
                while not ready.exists() and wrapper.poll() is None:
                    time.sleep(0.02)
                wrapper.send_signal(signal.SIGTERM)
            _, stderr = wrapper.communicate(timeout=8)
            self.assertEqual(wrapper.returncode, 128 + signal.SIGTERM if interrupt else 124, stderr)
            self.assertTrue(ready.exists(), "the process in another session never started")
            time.sleep(2.7)
            return marker.exists()

    def test_the_deadline_reaches_a_process_in_a_session_of_its_own(self) -> None:
        # The guards of `make build` and of the install hook leave no time after the deadline.
        self.assertFalse(self.outlives("1", "--grace-seconds", "0"))
        self.assertFalse(self.outlives("1", "--grace-seconds", "0.2"))

    def test_an_interruption_reaches_a_process_in_a_session_of_its_own(self) -> None:
        self.assertFalse(self.outlives("20", "--grace-seconds", "0", interrupt=True))
        self.assertFalse(self.outlives("20", "--grace-seconds", "0.2", interrupt=True))

    def test_exit_status_and_missing_command_are_preserved(self) -> None:
        result = subprocess.run(
            [sys.executable, str(RUNNER), "2", "--", sys.executable, "-c", "raise SystemExit(23)"],
            capture_output=True,
            text=True,
            check=False,
            timeout=5,
        )
        self.assertEqual(result.returncode, 23, result.stderr)
        missing = subprocess.run(
            [sys.executable, str(RUNNER), "2", "--", str(Path(tempfile.gettempdir()) / "not-a-command")],
            capture_output=True,
            text=True,
            check=False,
            timeout=5,
        )
        self.assertEqual(missing.returncode, 127, missing.stderr)

    def guard(self, seconds: str, extended: str, program: str) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [sys.executable, str(RUNNER), seconds, "--extended-seconds", extended, "--grace-seconds", "0", "--",
             sys.executable, "-c", program],
            capture_output=True, text=True, check=False, timeout=10,
        )

    def test_a_command_that_asks_for_the_extended_limit_gets_it(self) -> None:
        asks = "import os,signal,time; os.kill(os.getppid(), signal.SIGUSR1); time.sleep(0.8)"
        result = self.guard("0.3", "5", asks)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_without_a_request_the_first_limit_applies(self) -> None:
        result = self.guard("0.3", "5", "import time; time.sleep(3)")
        self.assertEqual(result.returncode, 124, result.stderr)
        self.assertIn("timeout: exceeded 0.3s", result.stderr)

    def test_the_extended_limit_counts_from_the_start_and_still_ends_the_command(self) -> None:
        asks = "import os,signal,time; os.kill(os.getppid(), signal.SIGUSR1); time.sleep(3)"
        started = time.monotonic()
        result = self.guard("0.3", "0.8", asks)
        self.assertEqual(result.returncode, 124, result.stderr)
        self.assertIn("timeout: exceeded 0.8s", result.stderr)
        self.assertLess(time.monotonic() - started, 2.5)

    def test_every_stage0_build_entry_point_takes_the_deadline_of_its_cache_state(self) -> None:
        provenance = (ROOT / "scripts" / "stage0_provenance.py").read_text(encoding="utf-8")
        makefile = (ROOT / "Makefile").read_text(encoding="utf-8")
        hook = (ROOT / "githooks" / "install-elisac.sh").read_text(encoding="utf-8")
        # A build that applies its own deadline decides it with rebuild_deadline.py, and a cold one
        # asks its guard for the longer limit.
        self.assertIn("rebuild_deadline.cold_reason(root, [], packages=build_packages(root))", provenance)
        self.assertIn('with_name("run_with_timeout.py")), str(deadline),', provenance)
        self.assertIn("os.kill(os.getppid(), signal.SIGUSR1)", provenance)
        self.assertEqual(makefile.count('"$(PYTHON_BIN)" "$(ELISA_STAGE0_PROVENANCE_SCRIPT)" build'), 2)
        self.assertIn("ELISA_STAGE0_TIMEOUT_SCRIPT ?= $(CURDIR)/scripts/run_with_timeout.py", makefile)
        self.assertIn("ELISA_STAGE0_DEADLINE_SCRIPT ?= $(CURDIR)/scripts/rebuild_deadline.py", makefile)
        self.assertIn(
            'STAGE0_SUPERVISED_GUARD = "$(PYTHON_BIN)" "$(ELISA_STAGE0_TIMEOUT_SCRIPT)" $(STAGE0_REBUILD_SECONDS) '
            "--extended-seconds $(STAGE0_COLD_BUILD_SECONDS) --grace-seconds 0 -- $(STAGE0_CLEAN_ENVIRONMENT) "
            "ELISA_REBUILD_SUPERVISED=1 ELISA_REBUILD_EXTENDABLE=1",
            makefile,
        )
        self.assertEqual(makefile.count('$(STAGE0_SUPERVISED_GUARD) "$(PYTHON_BIN)" "$(ELISA_STAGE0_PROVENANCE_SCRIPT)" build'), 2)
        self.assertEqual(makefile.count('deadline="$$($(STAGE0_DIRECT_DEADLINE))" &&'), 2)
        self.assertEqual(makefile.count('"$$deadline" --grace-seconds 0 -- go build'), 2)
        self.assertNotIn("_SCRIPT)\" 30 --grace-seconds", makefile)
        # The Makefile's limits are the deadline script's.
        sys.path.insert(0, str(ROOT / "scripts"))
        import rebuild_deadline
        self.assertIn(f"STAGE0_REBUILD_SECONDS := {rebuild_deadline.REBUILD_SECONDS}\n", makefile)
        self.assertIn(f"STAGE0_COLD_BUILD_SECONDS := {rebuild_deadline.COLD_BUILD_SECONDS}\n", makefile)
        # So are the install hook's, unless its caller sets one.
        self.assertIn(
            f"set -- {rebuild_deadline.REBUILD_SECONDS} --extended-seconds {rebuild_deadline.COLD_BUILD_SECONDS} "
            "--grace-seconds 0 -- env ELISA_REBUILD_SUPERVISED=1 ELISA_REBUILD_EXTENDABLE=1\n",
            hook,
        )

    def test_a_stage0_build_sees_every_recorded_tool_setting_of_its_caller(self) -> None:
        # The receipt records these as Go reports them. One that the build does not see differs
        # from what a later check in the caller's own environment finds.
        sys.path.insert(0, str(ROOT / "scripts"))
        from stage0_sources import GO_ENV_CONTEXT_KEYS
        settings = {key for key in GO_ENV_CONTEXT_KEYS if not key.startswith("GO") and key != "CGO_ENABLED"}
        settings |= {"GOTOOLCHAIN", "GO_EXTLINK_ENABLED"}
        environment = {**os.environ, **{key: f"set-{key}" for key in settings}}
        planned = subprocess.run(
            ["make", "-n", "build"], cwd=ROOT, env=environment, capture_output=True, text=True, check=True,
        ).stdout
        for key in settings:
            self.assertIn(f"'{key}=set-{key}'", planned)


class RebuildDeadlineTests(unittest.TestCase):
    """The deadline script, with a stand-in `go` that lists the given stale packages."""

    def deadline(self, *, built: bool, stale: str = "", go_status: int = 0) -> subprocess.CompletedProcess[str]:
        with tempfile.TemporaryDirectory() as temporary:
            tree, tools = Path(temporary) / "compiler", Path(temporary) / "tools"
            (tree / "bin").mkdir(parents=True)
            tools.mkdir()
            if built:
                (tree / "bin" / "elisac").write_text("built")
            go = tools / "go"
            go.write_text(f"#!/bin/sh\nprintf '%s' '{stale}'\nexit {go_status}\n")
            go.chmod(0o755)
            environment = {**os.environ, "PATH": f"{tools}{os.pathsep}{os.environ['PATH']}"}
            return subprocess.run([sys.executable, str(ROOT / "scripts" / "rebuild_deadline.py"), "--root", str(tree)],
                                  capture_output=True, text=True, env=environment, check=False, timeout=10)

    def test_a_rebuild_after_edits_gets_30_seconds(self) -> None:
        result = self.deadline(built=True)
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, "30\n", ""))

    def test_the_first_build_of_a_tree_is_a_cold_build(self) -> None:
        result = self.deadline(built=False, stale="runtime\n")
        self.assertEqual((result.returncode, result.stdout), (0, "3600\n"))
        self.assertIn("this tree has not been built here yet", result.stderr)

    def test_a_cache_without_the_standard_library_is_a_cold_build(self) -> None:
        result = self.deadline(built=True, stale="\ninternal/goarch\n\nruntime\n")
        self.assertEqual((result.returncode, result.stdout), (0, "3600\n"))
        self.assertIn("Go would recompile 2 packages outside this module, internal/goarch among them", result.stderr)

    def test_a_failing_package_query_fails_the_deadline(self) -> None:
        result = self.deadline(built=True, go_status=1)
        self.assertEqual((result.returncode, result.stdout), (2, ""))
        self.assertIn("go list failed", result.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=2)
