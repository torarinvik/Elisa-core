package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStandardLibraryIncludeResolvesBothSpellings checks that `std:NAME` and `@std/NAME`
// name the same file in the compiler's standard library directory, as Stage1 resolves them.
func TestStandardLibraryIncludeResolvesBothSpellings(t *testing.T) {
	directory := compilerStandardLibraryDirectory()
	if directory == "" {
		t.Fatal("compiler standard library directory not found")
	}
	want := filepath.Join(directory, "elisacore_json.elisa")
	for _, spelling := range []string{"std:elisacore_json.elisa", "@std/elisacore_json.elisa"} {
		got, err := resolveExpandedIncludePath(t.TempDir(), spelling, nil)
		if err != nil {
			t.Fatalf("%s: %v", spelling, err)
		}
		if got != want {
			t.Fatalf("%s resolved to %s, want %s", spelling, got, want)
		}
	}
	if _, err := resolveExpandedIncludePath(t.TempDir(), "std:no_such_file.elisa", nil); err == nil {
		t.Fatal("a missing standard library file must not resolve")
	}
}

// TestStandardLibraryIncludeExpandsInSource checks that an included std: file is spliced in.
func TestStandardLibraryIncludeExpandsInSource(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "main.elisa")
	if err := os.WriteFile(entry, []byte("include \"std:test.elisa\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	source, err := readSourceWithIncludes(entry, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), "include \"std:") {
		t.Fatal("std: include was left unexpanded")
	}
}
