package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"elisacore/src/ast"
	"elisacore/src/lexer"
	"elisacore/src/semantic"
)

func TestTestSourceOptionRepeats(t *testing.T) {
	options, err := parseArgs([]string{"-emit", "test", "-test-source", "a.elisa", "-test-source", "b.elisa", "root.elisa"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(options.testSources, []string{"a.elisa", "b.elisa"}) {
		t.Fatalf("test sources = %q", options.testSources)
	}
	if _, err := parseArgs([]string{"-emit", "test", "root.elisa", "-test-source"}); err == nil {
		t.Fatal("a trailing -test-source without a path was accepted")
	}
}

// A scoped run publishes to the early test cache, so its key must differ from
// an unscoped run of the same program, or the next unscoped run would replay
// only the scoped tests.
func TestTestSourcesSeparateEarlyCacheKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "root.elisa")
	if err := os.WriteFile(path, []byte("@test\ndef only() -> void:\n    return\n"), 0600); err != nil {
		t.Fatal(err)
	}
	program, ok := loadProgramInput(path, io.Discard)
	if !ok {
		t.Fatal("load failed")
	}
	unscoped := snapshotTestKey(t, program)
	program.testScope = canonicalTestSources([]string{path, path})
	scoped := snapshotTestKey(t, program)
	if scoped == unscoped {
		t.Fatal("a -test-source run shares the unscoped early cache key")
	}
	if len(program.testScope) != 1 {
		t.Fatalf("duplicate paths were kept: %q", program.testScope)
	}
}

func TestTestSourcesKeepDeclarationsOfNamedFiles(t *testing.T) {
	directory := t.TempDir()
	root := filepath.Join(directory, "root.elisa")
	included := filepath.Join(directory, "included.elisa")
	outside := filepath.Join(directory, "outside.elisa")
	for _, file := range []string{root, included, outside} {
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	program := &loadedProgram{filename: root, sourceFiles: []string{root, included}}
	declared := func(name string, file string) *semantic.AnnotatedFunc {
		return &semantic.AnnotatedFunc{Name: name, Decl: &ast.FuncDecl{Name: name, Position: lexer.Pos{File: file}}}
	}
	result := &semantic.Result{AnnotatedFuncs: []*semantic.AnnotatedFunc{declared("in_root", root), declared("in_included", included), declared("unpositioned", "")}}

	scoped, ok := resultScopedToTestSources(program, result, []string{filepath.Join(directory, "..", filepath.Base(directory), "included.elisa")}, io.Discard)
	if !ok || len(scoped.AnnotatedFuncs) != 1 || scoped.AnnotatedFuncs[0].Name != "in_included" {
		t.Fatalf("scoped to the included file: ok=%v functions=%v", ok, scoped)
	}
	scoped, ok = resultScopedToTestSources(program, result, []string{root}, io.Discard)
	if !ok || len(scoped.AnnotatedFuncs) != 2 {
		t.Fatalf("a declaration without a file belongs to the root source: ok=%v", ok)
	}
	if len(result.AnnotatedFuncs) != 3 {
		t.Fatal("scoping changed the analysis result it was given")
	}

	var report bytes.Buffer
	if _, ok := resultScopedToTestSources(program, result, []string{outside, included}, &report); ok {
		t.Fatal("a file outside the unit was accepted")
	}
	if !strings.Contains(report.String(), "error: -test-source "+canonicalTestSource(outside)+": not the source file or a file it includes") {
		t.Fatalf("report = %q", report.String())
	}
}
