package main

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"

	"elisacore/src/semantic"
)

// `-test-source PATH` (repeatable) keeps only the `@test` functions declared in
// the named files. A package manager compiles a package together with the
// packages it depends on, so the unit includes their sources too, and
// `-emit test` would otherwise run their tests as well.
//
// Paths are compared absolute, with every symbolic link and `..` resolved. A
// path that names no file of the unit is an error, never a silent "no tests".
// Stage1 implements the same option in
// src/driver/tests_and_reports/elisac_emit_test_sources.elisa.

// canonicalTestSource resolves path the way the unit's own file list is
// spelled.
func canonicalTestSource(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		absolute = path
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(absolute)
}

// canonicalTestSources resolves each requested path, sorted and without
// duplicates, for the early test cache key.
func canonicalTestSources(requested []string) []string {
	resolved := make([]string, 0, len(requested))
	for _, path := range requested {
		resolved = append(resolved, canonicalTestSource(path))
	}
	sort.Strings(resolved)
	return slices.Compact(resolved)
}

// unitSourceFiles is every file the program is made of, resolved.
func unitSourceFiles(program *loadedProgram) map[string]bool {
	files := map[string]bool{canonicalTestSource(program.filename): true}
	for _, path := range program.sourceFiles {
		files[canonicalTestSource(path)] = true
	}
	return files
}

// declarationSource is the resolved file fn is declared in, or the root
// source when its position names none.
func declarationSource(program *loadedProgram, fn *semantic.AnnotatedFunc) string {
	if fn.Decl != nil && fn.Decl.Position.File != "" {
		return canonicalTestSource(fn.Decl.Position.File)
	}
	return canonicalTestSource(program.filename)
}

// resultScopedToTestSources returns result with only the annotated functions
// declared in the requested files, or result itself without the option. It
// reports each requested path that is not a file of the unit and returns
// false when there was one.
func resultScopedToTestSources(program *loadedProgram, result *semantic.Result, requested []string, stderr io.Writer) (*semantic.Result, bool) {
	if len(requested) == 0 {
		return result, true
	}
	unit := unitSourceFiles(program)
	wanted := make(map[string]bool, len(requested))
	every := true
	for _, path := range requested {
		resolved := canonicalTestSource(path)
		if !unit[resolved] {
			fmt.Fprintf(stderr, "error: -test-source %s: not the source file or a file it includes\n", resolved)
			every = false
			continue
		}
		wanted[resolved] = true
	}
	if !every {
		return nil, false
	}
	scoped := *result
	scoped.AnnotatedFuncs = make([]*semantic.AnnotatedFunc, 0, len(result.AnnotatedFuncs))
	for _, fn := range result.AnnotatedFuncs {
		if fn != nil && wanted[declarationSource(program, fn)] {
			scoped.AnnotatedFuncs = append(scoped.AnnotatedFuncs, fn)
		}
	}
	return &scoped, true
}
