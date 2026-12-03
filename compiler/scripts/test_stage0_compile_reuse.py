"""Unit tests for building Stage0 through the compile-reuse program."""
from __future__ import annotations

import json
import os
from pathlib import Path
import sys
import unittest
from unittest.mock import patch


sys.path.insert(0, str(Path(__file__).resolve().parent))
import stage0_provenance
from test_stage0_provenance import Stage0ProvenanceFixture


class Stage0CompileReuseTests(Stage0ProvenanceFixture):
    def add_compile_reuse_program(self) -> Path:
        """Gives the fake tree the compile-reuse program and returns its source file."""
        directory = self.root / "cmd" / "compilereuse"
        directory.mkdir(parents=True)
        source = directory / "main.go"
        source.write_text("package main\n", encoding="utf-8")
        self.go_environment["GOCACHE"] = str(Path(self.temporary.name) / "cache" / "go-build")
        self.extra_packages.append({
            "ImportPath": "elisacore/cmd/compilereuse",
            "Dir": str(directory),
            "Module": {"Path": "elisacore", "Dir": str(self.root)},
            "GoFiles": ["main.go"],
        })
        return source

    def test_a_tree_with_the_compile_reuse_program_builds_through_it_and_says_so(self) -> None:
        source = self.add_compile_reuse_program()
        os.environ["ELISA_REBUILD_SUPERVISED"] = "1"
        commands: list[tuple[list[str], dict[str, str]]] = []

        def capture(args, **kwargs):
            if "build" in args or "list" in args:
                commands.append((list(args), kwargs.get("env") or {}))
            return self.fake_go(args, **kwargs)

        with patch.object(stage0_provenance.subprocess, "run", side_effect=capture):
            receipt = stage0_provenance.build(self.root, self.binary)
        tool = self.root.resolve() / "bin" / "compilereuse"
        tool_builds = [args for args, _ in commands if stage0_provenance.COMPILE_REUSE_PACKAGE in args and "build" in args]
        self.assertEqual(tool_builds, [["go", "build", "-buildvcs=false", "-o", str(tool), "./cmd/compilereuse"]])
        listings = [args for args, _ in commands if "list" in args]
        self.assertTrue(listings and all(args[-2:] == ["./src", "./cmd/compilereuse"] for args in listings))
        compiler_build, environment = next((args, env) for args, env in commands if "./src" in args and "build" in args)
        self.assertIn(f"-toolexec='{tool}'", compiler_build)
        self.assertEqual(
            environment["ELISA_COMPILE_REUSE_DIR"], str(Path(self.temporary.name) / "cache" / "elisa-compile-reuse")
        )
        manifest = json.loads(receipt.read_text(encoding="utf-8"))
        self.assertEqual(manifest["compile_output_reuse"], stage0_provenance.COMPILE_REUSE)
        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            stage0_provenance.check(self.root, self.binary)
            source.write_text("package main // changed\n", encoding="utf-8")
            with self.assertRaisesRegex(RuntimeError, "Go-selected compiler inputs"):
                stage0_provenance.check(self.root, self.binary)

    def test_a_tree_without_the_compile_reuse_program_builds_as_before(self) -> None:
        commands = self.build_commands()
        self.assertFalse(any(argument.startswith("-toolexec") for argument in commands[0]))
        manifest = json.loads(stage0_provenance.manifest_path(self.binary).read_text(encoding="utf-8"))
        self.assertEqual(manifest["compile_output_reuse"], stage0_provenance.NO_COMPILE_REUSE)

    def test_turning_compile_reuse_off_builds_without_it_and_the_receipt_still_checks(self) -> None:
        self.add_compile_reuse_program()
        os.environ["ELISA_COMPILE_REUSE"] = "0"
        commands = self.build_commands()
        self.assertFalse(any(argument.startswith("-toolexec") for argument in commands[0]))
        manifest = json.loads(stage0_provenance.manifest_path(self.binary).read_text(encoding="utf-8"))
        self.assertEqual(manifest["compile_output_reuse"], stage0_provenance.NO_COMPILE_REUSE)
        del os.environ["ELISA_COMPILE_REUSE"]
        with patch.object(stage0_provenance.subprocess, "run", side_effect=self.fake_go):
            stage0_provenance.check(self.root, self.binary)

    def test_toolexec_flag_quotes_the_program_path(self) -> None:
        self.assertEqual(stage0_provenance._toolexec_flag(Path("/a b/tool")), "-toolexec='/a b/tool'")
        self.assertEqual(stage0_provenance._toolexec_flag(Path("/it's/tool")), "-toolexec=\"/it's/tool\"")
        with self.assertRaises(RuntimeError):
            stage0_provenance._toolexec_flag(Path("/it's \"quoted\"/tool"))


if __name__ == "__main__":
    unittest.main()
