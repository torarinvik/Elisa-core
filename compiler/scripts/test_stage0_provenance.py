"""Unit tests for the Stage0 source-content receipt."""
from __future__ import annotations

from contextlib import redirect_stderr
import io
import json
import os
from pathlib import Path
import platform
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch


sys.path.insert(0, str(Path(__file__).resolve().parent))
import stage0_provenance


class Stage0ProvenanceFixture(unittest.TestCase):
    """A fake compiler tree, binary, and Go command for building Stage0 against."""

    def setUp(self) -> None:
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name) / "compiler"
        (self.root / "src").mkdir(parents=True)
        (self.root / "go.mod").write_text("module elisacore\n", encoding="utf-8")
        (self.root / "src" / "main.go").write_text("package main\n", encoding="utf-8")
        self.binary = self.root / "bin" / "elisac"
        self.binary.parent.mkdir()
        self.binary.write_bytes(b"old executable")
        self.binary.chmod(0o755)
        self.dependency = "dep example.com/dependency v1.2.3 h1:checksum"
        self.go_environment = {
            "GOFLAGS": "",
            "GOWORK": "",
            "GOROOT": "/fake/go/root",
            "CGO_ENABLED": "0",
            "GOTOOLCHAIN": "local",
            "CC": "cc",
            "CXX": "c++",
            "AR": "ar",
            "PKG_CONFIG": "pkg-config",
        }
        self.go_files = ["main.go"]
        self.embed_files: list[str] = []
        self.extra_packages: list[dict[str, object]] = []
        self.host_os = {"Darwin": "darwin", "Linux": "linux", "Windows": "windows"}.get(
            platform.system(), platform.system().lower()
        )
        self.host_arch = {
            "x86_64": "amd64",
            "amd64": "amd64",
            "aarch64": "arm64",
            "arm64": "arm64",
        }.get(platform.machine().lower(), platform.machine().lower())
        # Builds here find a warm cache unless a test says otherwise.
        cache_state = patch.object(stage0_provenance.rebuild_deadline, "cold_reason", return_value=None)
        self.cold_reason = cache_state.start()
        self.addCleanup(cache_state.stop)
        environment = patch.dict(os.environ)
        environment.start()
        self.addCleanup(environment.stop)
        for variable in ("ELISA_REBUILD_SUPERVISED", "ELISA_REBUILD_EXTENDABLE"):
            os.environ.pop(variable, None)

    def fake_go(self, args, **kwargs):
        if args[1] == "env":
            environment = dict(self.go_environment)
            environment.update({
                "GOOS": self.host_os,
                "GOARCH": self.host_arch,
                "GOHOSTOS": self.host_os,
                "GOHOSTARCH": self.host_arch,
            })
            return stage0_provenance.subprocess.CompletedProcess(
                args,
                0,
                stdout=json.dumps(environment),
                stderr="",
            )
        if args[1] == "list":
            packages = [{
                "ImportPath": "elisacore/src",
                "Dir": str(self.root / "src"),
                "Module": {"Path": "elisacore", "Dir": str(self.root)},
                "GoFiles": list(self.go_files),
                "EmbedFiles": list(self.embed_files),
            }, *self.extra_packages]
            return stage0_provenance.subprocess.CompletedProcess(
                args, 0, stdout="\n".join(json.dumps(package) for package in packages), stderr=""
            )
        if "build" in args and ("./src" in args or stage0_provenance.COMPILE_REUSE_PACKAGE in args):
            output = Path(args[args.index("-o") + 1])
            output.write_bytes(b"fresh fake executable")
            output.chmod(0o755)
            return stage0_provenance.subprocess.CompletedProcess(args, 0, stdout="", stderr="")
        binary = Path(args[-1])
        return stage0_provenance.subprocess.CompletedProcess(
            args,
            0,
            stdout=(
                f"{binary}: go1.25.0\n"
                " path elisacore/src\n"
                " mod elisacore (devel)\n"
                f" {self.dependency}\n"
                " build -buildmode=exe\n"
                " build -compiler=gc\n"
                " build CGO_ENABLED=0\n"
                " build GOARCH=arm64\n"
                " build GOOS=darwin\n"
            ),
            stderr="",
        )

    def build_current(self) -> Path:
        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            return stage0_provenance.build(self.root, self.binary)

    def build_commands(self) -> list[list[str]]:
        """Builds once and returns the Go build command lines it ran."""
        commands = []

        def capture(args, **kwargs):
            if "build" in args and "./src" in args:
                commands.append(list(args))
            return self.fake_go(args, **kwargs)

        with patch.object(stage0_provenance.subprocess, "run", side_effect=capture):
            stage0_provenance.build(self.root, self.binary)
        return commands


class Stage0ProvenanceTests(Stage0ProvenanceFixture):
    def test_build_gc_setting_defaults_and_preserves_override(self) -> None:
        for configured, expected in ((None, "500"), ("75", "75")):
            observed = []

            def capture(args, **kwargs):
                if "build" in args and "./src" in args:
                    observed.append(kwargs["env"]["GOGC"])
                return self.fake_go(args, **kwargs)

            with patch.dict(os.environ):
                os.environ.pop("GOGC", None)
                if configured is not None:
                    os.environ["GOGC"] = configured
                with patch.object(stage0_provenance.subprocess, "run", side_effect=capture):
                    stage0_provenance.build(self.root, self.binary)
            self.assertEqual(observed, [expected])

    def test_an_unsupervised_build_bounds_go_by_the_deadline_of_its_cache_state(self) -> None:
        self.assertEqual(self.build_commands()[0][2:4], [str(stage0_provenance.rebuild_deadline.REBUILD_SECONDS), "--grace-seconds"])
        self.cold_reason.return_value = "this tree has not been built here yet"
        with redirect_stderr(io.StringIO()) as notice:
            command = self.build_commands()[0]
        self.assertEqual(command[2], str(stage0_provenance.rebuild_deadline.COLD_BUILD_SECONDS))
        self.assertIn("cold-cache Stage0 build (this tree has not been built here yet)", notice.getvalue())

    def test_a_cold_build_asks_its_extending_guard_for_the_longer_limit_before_go_runs(self) -> None:
        os.environ.update(ELISA_REBUILD_SUPERVISED="1", ELISA_REBUILD_EXTENDABLE="1")
        events = []
        self.cold_reason.return_value = "Go would recompile 3 packages outside this module, runtime among them"

        def record_build(args, **kwargs):
            if "build" in args and "./src" in args:
                events.append("go build")
            return self.fake_go(args, **kwargs)

        with patch.object(stage0_provenance.os, "kill", side_effect=lambda *request: events.append(request)), \
                patch.object(stage0_provenance.subprocess, "run", side_effect=record_build), \
                redirect_stderr(io.StringIO()):
            stage0_provenance.build(self.root, self.binary)
        self.assertEqual(events, [(os.getppid(), stage0_provenance.signal.SIGUSR1), "go build"])
        self.cold_reason.return_value = None
        with patch.object(stage0_provenance.os, "kill") as kill:
            self.assertEqual(self.build_commands()[0][:2], ["go", "build"])
        kill.assert_not_called()

    def test_a_cold_build_asks_for_the_longer_limit_while_it_still_lists_its_inputs(self) -> None:
        os.environ.update(ELISA_REBUILD_SUPERVISED="1", ELISA_REBUILD_EXTENDABLE="1")
        self.cold_reason.return_value = "this tree has not been built here yet"
        asked = threading.Event()
        listed = stage0_provenance.list_build_inputs

        def list_after_the_request(*arguments):
            self.assertTrue(asked.wait(10), "the listing ended before the guard was asked")
            return listed(*arguments)

        with patch.object(stage0_provenance.os, "kill", side_effect=lambda *_: asked.set()), \
                patch.object(stage0_provenance, "list_build_inputs", side_effect=list_after_the_request), \
                redirect_stderr(io.StringIO()):
            self.build_commands()

    def test_a_guard_with_a_fixed_limit_leaves_the_cache_unexamined(self) -> None:
        os.environ["ELISA_REBUILD_SUPERVISED"] = "1"
        self.assertEqual(self.build_commands()[0][:2], ["go", "build"])
        self.cold_reason.assert_not_called()

    def test_link_flags_omit_dwarf_and_use_lld_on_linux_when_the_compilers_find_it(self) -> None:
        with patch.object(stage0_provenance, "_c_compilers_find_lld", return_value=True):
            self.assertEqual(stage0_provenance.link_flags({"GOOS": "linux"}),
                             ["-w", "-compressdwarf=false", "-extldflags=-fuse-ld=lld"])
            self.assertEqual(stage0_provenance.link_flags({"GOOS": "darwin"}), ["-w"])
            self.assertEqual(stage0_provenance.link_flags({"GOOS": "windows"}), [])
        with patch.object(stage0_provenance, "_c_compilers_find_lld", return_value=False):
            self.assertEqual(stage0_provenance.link_flags({"GOOS": "linux"}), ["-w", "-compressdwarf=false"])

    def test_lld_is_found_beside_the_c_compiler_or_on_path(self) -> None:
        with tempfile.TemporaryDirectory() as temporary:
            toolchain, elsewhere = Path(temporary) / "llvm" / "bin", Path(temporary) / "bin"
            toolchain.mkdir(parents=True)
            elsewhere.mkdir()
            for tool in (toolchain / "clang", toolchain / "clang++"):
                tool.write_text("#!/bin/sh\n")
                tool.chmod(0o755)
            compilers = {"CC": str(toolchain / "clang"), "CXX": str(toolchain / "clang++")}
            with patch.dict(os.environ, {"PATH": str(elsewhere)}):
                self.assertFalse(stage0_provenance._c_compilers_find_lld(compilers))
                (toolchain / "ld.lld").write_text("#!/bin/sh\n")
                (toolchain / "ld.lld").chmod(0o755)
                self.assertTrue(stage0_provenance._c_compilers_find_lld(compilers))

    def test_unchanged_inputs_are_read_once_and_changes_during_the_build_are_still_seen(self) -> None:
        # Pretend every input was last modified long before the build, so its status may vouch for it.
        sources = sys.modules["stage0_sources"]
        with patch.object(sources, "RECENT_CHANGE_NANOSECONDS", -10**18), \
                patch.object(sources, "_digest_file", wraps=sources._digest_file) as digest:
            self.build_current()
        self.assertEqual(digest.call_count, 2)  # src/main.go and go.mod, before Go runs
        # Back-date the source so a write during the build changes its status within any timestamp tick.
        os.utime(self.root / "src" / "main.go", (1_000_000_000, 1_000_000_000))

        def same_size_change_during_build(args, **kwargs):
            if "build" in args and "./src" in args:
                (self.root / "src" / "main.go").write_text("package mainX", encoding="utf-8")
            return self.fake_go(args, **kwargs)

        with patch.object(sources, "RECENT_CHANGE_NANOSECONDS", -10**18), \
                patch.object(stage0_provenance.subprocess, "run", side_effect=same_size_change_during_build):
            with self.assertRaisesRegex(RuntimeError, "changed while"):
                stage0_provenance.build(self.root, self.binary)

    def test_build_and_check_accept_unchanged_inputs_and_keep_dependency_metadata(self) -> None:
        receipt = self.build_current()
        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            stage0_provenance.check(self.root, self.binary)
        self.assertEqual(receipt, stage0_provenance.manifest_path(self.binary.resolve()))
        manifest = json.loads(receipt.read_text(encoding="utf-8"))
        self.assertEqual(manifest["schema"], stage0_provenance.SCHEMA)
        self.assertIn(self.dependency, manifest["go_build"]["metadata"])

    def test_receipt_records_the_source_revision_without_comparing_it(self) -> None:
        receipt = self.build_current()
        manifest = json.loads(receipt.read_text(encoding="utf-8"))
        self.assertEqual(set(manifest["source_revision"]), {"commit", "matches_sources"})
        manifest["source_revision"] = {"commit": "another-commit", "matches_sources": True}
        receipt.write_text(json.dumps(manifest), encoding="utf-8")
        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            stage0_provenance.check(self.root, self.binary)

    def digest_current(self) -> str:
        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            return stage0_provenance.source_digest(self.root)

    def test_source_digest_tracks_go_selected_files_and_ignores_unselected_fixtures(self) -> None:
        source = self.root / "src" / "main.go"
        source.write_text("package main\n//go:embed assets/*\nvar files embed.FS\n", encoding="utf-8")
        assets = self.root / "src" / "assets"
        assets.mkdir()
        (assets / "schema.txt").write_text("schema v1\n", encoding="utf-8")
        (assets / ".hidden").write_text("hidden v1\n", encoding="utf-8")
        self.embed_files = ["assets/schema.txt"]
        original = self.digest_current()
        (self.root / "src" / "main_test.go").write_text("package main\n// test-only\n", encoding="utf-8")
        (self.root / "src" / "fixture.json").write_text("test fixture\n", encoding="utf-8")
        (self.root / "test").mkdir()
        (self.root / "test" / "fixture.go").write_text("package fixture\n", encoding="utf-8")
        self.assertEqual(self.digest_current(), original)

        # The Go package listing omits dotfiles from ordinary wildcard embeds.
        (assets / ".hidden").write_text("hidden v2\n", encoding="utf-8")
        self.assertEqual(self.digest_current(), original)

        # `go list` includes dotfiles when an all: embed pattern selects them.
        source.write_text("package main\n//go:embed all:assets/*\nvar files embed.FS\n", encoding="utf-8")
        self.embed_files = ["assets/schema.txt", "assets/.hidden"]
        all_baseline = self.digest_current()
        (assets / ".hidden").write_text("hidden v3\n", encoding="utf-8")
        self.assertNotEqual(self.digest_current(), all_baseline)

    def test_source_digest_tracks_selected_packages_under_previously_excluded_directories(self) -> None:
        helper = self.root / "testdata" / "helpers.go"
        helper.parent.mkdir()
        helper.write_text("package helpers\n", encoding="utf-8")
        self.extra_packages = [{
            "ImportPath": "elisacore/testdata/helpers",
            "Dir": str(helper.parent),
            "Module": {"Path": "elisacore", "Dir": str(self.root)},
            "GoFiles": ["helpers.go"],
        }]
        baseline = self.digest_current()
        helper.write_text("package helpers\n// changed\n", encoding="utf-8")
        self.assertNotEqual(self.digest_current(), baseline)

    def test_source_digest_rejects_unsafe_go_list_paths(self) -> None:
        self.go_files = ["../../outside.go"]
        with self.assertRaisesRegex(RuntimeError, "unsafe GoFiles path"):
            self.digest_current()

    def test_source_digest_tracks_selected_external_module_files(self) -> None:
        dependency_root = Path(self.temporary.name) / "module-cache" / "dependency"
        dependency_root.mkdir(parents=True)
        helper = dependency_root / "helper.go"
        helper.write_text("package dependency\n", encoding="utf-8")
        self.extra_packages = [{
            "ImportPath": "example.com/dependency",
            "Dir": str(dependency_root),
            "Module": {
                "Path": "example.com/dependency",
                "Version": "v1.2.3",
                "Dir": str(dependency_root),
            },
            "GoFiles": ["helper.go"],
        }]
        baseline = self.digest_current()
        helper.write_text("package dependency\n// changed\n", encoding="utf-8")
        self.assertNotEqual(self.digest_current(), baseline)

    def test_failed_build_preserves_previous_binary_and_receipt(self) -> None:
        receipt = self.build_current()
        previous_binary = self.binary.read_bytes()
        previous_receipt = receipt.read_bytes()

        def failed_build(args, **kwargs):
            if "build" in args and "./src" in args:
                return stage0_provenance.subprocess.CompletedProcess(args, 1, stdout="", stderr="compile failed")
            return self.fake_go(args, **kwargs)

        with patch.object(stage0_provenance.subprocess, "run", side_effect=failed_build):
            with self.assertRaisesRegex(RuntimeError, "Stage0 build failed"):
                stage0_provenance.build(self.root, self.binary)
        self.assertEqual(self.binary.read_bytes(), previous_binary)
        self.assertEqual(receipt.read_bytes(), previous_receipt)

    def test_success_without_fresh_output_cannot_receipt_preexisting_binary(self) -> None:
        receipt = self.build_current()
        previous_binary = self.binary.read_bytes()
        previous_receipt = receipt.read_bytes()

        def no_output_build(args, **kwargs):
            if "build" in args and "./src" in args:
                return stage0_provenance.subprocess.CompletedProcess(args, 0, stdout="", stderr="")
            return self.fake_go(args, **kwargs)

        with patch.object(stage0_provenance.subprocess, "run", side_effect=no_output_build):
            with self.assertRaisesRegex(RuntimeError, "without producing a fresh executable"):
                stage0_provenance.build(self.root, self.binary)
        self.assertEqual(self.binary.read_bytes(), previous_binary)
        self.assertEqual(receipt.read_bytes(), previous_receipt)

    def test_source_change_during_build_preserves_previous_pair(self) -> None:
        receipt = self.build_current()
        previous_binary = self.binary.read_bytes()
        previous_receipt = receipt.read_bytes()

        def mutate_during_build(args, **kwargs):
            if "build" in args and "./src" in args:
                output = Path(args[args.index("-o") + 1])
                output.write_bytes(b"fresh but raced executable")
                output.chmod(0o755)
                (self.root / "src" / "main.go").write_text("package main\n// race\n", encoding="utf-8")
                return stage0_provenance.subprocess.CompletedProcess(args, 0, stdout="", stderr="")
            return self.fake_go(args, **kwargs)

        with patch.object(stage0_provenance.subprocess, "run", side_effect=mutate_during_build):
            with self.assertRaisesRegex(RuntimeError, "changed while"):
                stage0_provenance.build(self.root, self.binary)
        self.assertEqual(self.binary.read_bytes(), previous_binary)
        self.assertEqual(receipt.read_bytes(), previous_receipt)

    def test_source_change_while_reading_binary_metadata_is_rejected(self) -> None:
        receipt = self.build_current()
        previous_binary = self.binary.read_bytes()
        previous_receipt = receipt.read_bytes()
        original_metadata = stage0_provenance.go_build_metadata

        def mutate_during_metadata(binary):
            result = original_metadata(binary)
            (self.root / "src" / "main.go").write_text("package main\n// metadata race\n", encoding="utf-8")
            return result

        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            with patch.object(stage0_provenance, "go_build_metadata", side_effect=mutate_during_metadata):
                with self.assertRaisesRegex(RuntimeError, "changed while"):
                    stage0_provenance.build(self.root, self.binary)
        self.assertEqual(self.binary.read_bytes(), previous_binary)
        self.assertEqual(receipt.read_bytes(), previous_receipt)

    def test_receipt_publish_failure_rolls_back_existing_pair(self) -> None:
        receipt = self.build_current()
        previous_binary = self.binary.read_bytes()
        previous_receipt = receipt.read_bytes()
        real_replace = os.replace
        failed = False

        def fail_final_receipt_once(source, destination):
            nonlocal failed
            if Path(destination) == receipt and not failed:
                failed = True
                raise OSError("injected receipt publish failure")
            return real_replace(source, destination)

        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            with patch.object(stage0_provenance.os, "replace", side_effect=fail_final_receipt_once):
                with self.assertRaisesRegex(RuntimeError, "previous product was restored"):
                    stage0_provenance.build(self.root, self.binary)
        self.assertEqual(self.binary.read_bytes(), previous_binary)
        self.assertEqual(receipt.read_bytes(), previous_receipt)

    def test_source_change_after_build_invalidates_receipt(self) -> None:
        self.build_current()
        (self.root / "src" / "main.go").write_text("package main\n// changed\n", encoding="utf-8")
        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            with self.assertRaisesRegex(RuntimeError, "Go-selected compiler inputs"):
                stage0_provenance.check(self.root, self.binary)

    def test_binary_change_invalidates_receipt(self) -> None:
        self.build_current()
        self.binary.write_bytes(b"different executable")
        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            with self.assertRaisesRegex(RuntimeError, "binary contents"):
                stage0_provenance.check(self.root, self.binary)

    def test_dependency_metadata_change_invalidates_receipt(self) -> None:
        self.build_current()
        self.dependency = "dep example.com/dependency v1.2.4 h1:changed"
        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            with self.assertRaisesRegex(RuntimeError, "dependency metadata"):
                stage0_provenance.check(self.root, self.binary)

    def test_build_context_change_invalidates_receipt(self) -> None:
        self.build_current()
        self.go_environment["CC"] = "custom-cc"
        self.go_environment["PKG_CONFIG"] = "custom-pkg-config"
        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            with self.assertRaisesRegex(RuntimeError, "Go compiler build context"):
                stage0_provenance.check(self.root, self.binary)

    def test_rejects_wrong_package_or_module_identity(self) -> None:
        def wrong_identity(args, **kwargs):
            if args[1] in ("env", "list") or ("build" in args and "./src" in args):
                return self.fake_go(args, **kwargs)
            binary = Path(args[-1])
            return stage0_provenance.subprocess.CompletedProcess(
                args,
                0,
                stdout=f"{binary}: go1.25.0\n path elisacore/other\n mod wrong-module (devel)\n",
                stderr="",
            )

        with patch.object(stage0_provenance.subprocess, "run", side_effect=wrong_identity):
            with self.assertRaisesRegex(RuntimeError, "not an Elisa-core Stage0 compiler"):
                stage0_provenance.build(self.root, self.binary)
        self.assertEqual(self.binary.read_bytes(), b"old executable")

    def test_rejects_go_flags_before_touching_existing_product(self) -> None:
        receipt = self.build_current()
        previous_binary = self.binary.read_bytes()
        previous_receipt = receipt.read_bytes()
        with patch.dict(os.environ, {"GOFLAGS": "-n"}), patch.object(stage0_provenance.subprocess, "run") as run:
            with self.assertRaisesRegex(RuntimeError, "rejects GOFLAGS"):
                stage0_provenance.build(self.root, self.binary)
        run.assert_not_called()
        self.assertEqual(self.binary.read_bytes(), previous_binary)
        self.assertEqual(receipt.read_bytes(), previous_receipt)

    def test_rejects_go_workspace_and_local_module_replacement(self) -> None:
        with patch.dict(os.environ, {"GOWORK": str(self.root / "go.work")}):
            with self.assertRaisesRegex(RuntimeError, "explicit GOWORK"):
                stage0_provenance.build(self.root, self.binary)
        (self.root / "go.mod").write_text(
            "module elisacore\nreplace example.com/local => ../local\n", encoding="utf-8"
        )
        with self.assertRaisesRegex(RuntimeError, "local module replacement"):
            stage0_provenance.build(self.root, self.binary)
        self.assertEqual(self.binary.read_bytes(), b"old executable")

    def test_rejects_workspace_detected_by_go_environment(self) -> None:
        def workspace_go(args, **kwargs):
            if args[1] == "env":
                return stage0_provenance.subprocess.CompletedProcess(
                    args,
                    0,
                    stdout=json.dumps({
                        "GOFLAGS": "",
                        "GOWORK": "/tmp/go.work",
                        "GOROOT": "/fake/go/root",
                        "GOOS": self.host_os,
                        "GOARCH": self.host_arch,
                        "GOHOSTOS": self.host_os,
                        "GOHOSTARCH": self.host_arch,
                    }),
                    stderr="",
                )
            return self.fake_go(args, **kwargs)

        with patch.object(stage0_provenance.subprocess, "run", side_effect=workspace_go):
            with self.assertRaisesRegex(RuntimeError, "active Go workspace"):
                stage0_provenance.build(self.root, self.binary)
        self.assertEqual(self.binary.read_bytes(), b"old executable")

    def test_rejects_cross_target_build(self) -> None:
        def cross_target_go(args, **kwargs):
            if args[1] == "env":
                return stage0_provenance.subprocess.CompletedProcess(
                    args,
                    0,
                    stdout=json.dumps({
                        "GOFLAGS": "",
                        "GOWORK": "",
                        "GOROOT": "/fake/go/root",
                        "GOOS": "linux" if self.host_os != "linux" else "darwin",
                        "GOARCH": self.host_arch,
                        "GOHOSTOS": self.host_os,
                        "GOHOSTARCH": self.host_arch,
                    }),
                    stderr="",
                )
            return self.fake_go(args, **kwargs)

        with patch.object(stage0_provenance.subprocess, "run", side_effect=cross_target_go):
            with self.assertRaisesRegex(RuntimeError, "requires a native Go target"):
                stage0_provenance.build(self.root, self.binary)
        self.assertEqual(self.binary.read_bytes(), b"old executable")

    def test_cli_does_not_accept_go_build_dry_run_flag(self) -> None:
        receipt = self.build_current()
        previous_binary = self.binary.read_bytes()
        previous_receipt = receipt.read_bytes()
        with patch.object(stage0_provenance.subprocess, "run") as run:
            with redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                stage0_provenance.main([
                    "build", "--root", str(self.root), "--binary", str(self.binary), "--build-arg=-n"
                ])
        run.assert_not_called()
        self.assertEqual(self.binary.read_bytes(), previous_binary)
        self.assertEqual(receipt.read_bytes(), previous_receipt)

    def test_check_rejects_missing_receipt(self) -> None:
        with self.assertRaisesRegex(RuntimeError, "receipt is missing or invalid"):
            stage0_provenance.check(self.root, self.binary)

    def test_source_digest_tracks_symlink_target_and_contents(self) -> None:
        first = self.root / "first.go"
        second = self.root / "second.go"
        link = self.root / "linked.go"
        first.write_bytes(b"same")
        second.write_bytes(b"same")
        link.symlink_to(first.name)
        files = [("linked.go", link)]
        initial = stage0_provenance._digest_sources(files)
        first.write_bytes(b"changed")
        self.assertNotEqual(initial, stage0_provenance._digest_sources(files))
        first.write_bytes(b"same")
        link.unlink()
        link.symlink_to(second.name)
        self.assertNotEqual(initial, stage0_provenance._digest_sources(files))
        link.unlink()
        link.symlink_to("missing.go")
        self.assertNotEqual(initial, stage0_provenance._digest_sources(files))

    def test_external_receipt_requires_explicit_source_root(self) -> None:
        with tempfile.TemporaryDirectory() as external_directory:
            binary = Path(external_directory) / "pinned-elisac"
            binary.write_bytes(b"external compiler")
            binary.chmod(0o755)
            stage0_provenance.manifest_path(binary).write_text("{}\n", encoding="utf-8")
            environment = os.environ.copy()
            environment.pop("ELISA_STAGE0_SOURCE_ROOT", None)
            environment.pop("ELISA_ALLOW_STALE_STAGE0", None)
            checker = Path(__file__).resolve().parent / "assert_stage0_fresh.sh"
            if not checker.is_file():
                self.skipTest("consumer-shell integration belongs to the self-host checkout")
            result = subprocess.run(
                ["bash", str(checker), str(binary)],
                check=False,
                capture_output=True,
                text=True,
                env=environment,
            )
        self.assertEqual(result.returncode, 2)
        self.assertIn("ELISA_STAGE0_SOURCE_ROOT", result.stderr)


if __name__ == "__main__":
    unittest.main()
