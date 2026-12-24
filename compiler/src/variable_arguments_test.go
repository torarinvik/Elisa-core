package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The library reads a `va_list` twice. Where that is the address of a record, the first reading
// needs a copy of the record; and since C has `va_copy` and `va_end` only as macros, code that
// calls them as functions does not link.
func TestFormattingCopiesAVariableArgumentRecord(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "program.elisa")
	program := `include "std:arena.elisa"

def formatted(format: u8&, arguments: void&) -> void can[Abort.Panic, Atomics, Console, Global, Memory, Unsafe]:
    texts: mutable Arena = zeroed
    can Global{Read,Write}:
        _ = arena_vsprintf(&texts, format, arguments.cast[va_list])
        arena_free(&texts)

export fn print_formatted(format: u8&, arguments: void&) -> void = formatted
`
	if err := os.WriteFile(source, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	environment := map[string]string{"ELISACORE_STD_INTERNALS": "1", "ELISAC_BUILD_CACHE_DIR": filepath.Join(dir, "cache")}
	for _, target := range []struct {
		triple string
		copied bool
	}{
		{"x86_64-unknown-linux-gnu", true},
		{"aarch64-unknown-linux-gnu", true},
		{"x86_64-apple-macosx14.0.0", true},
		{"arm64-apple-macosx14.0.0", false},
		{"wasm32-unknown-unknown", false},
	} {
		output := filepath.Join(dir, target.triple+".ll")
		if log, code := runDiskCLIChildResult(t, environment, "-target-triple", target.triple, "-emit", "llvm", "-O0", "-o", output, source); code != 0 {
			t.Fatalf("%s: status %d: %s", target.triple, code, log)
		}
		code, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		if copied := strings.Contains(string(code), "call void @llvm.va_copy"); copied != target.copied {
			t.Errorf("%s: record copied: %v", target.triple, copied)
		}
		if strings.Contains(string(code), "@va_copy(") || strings.Contains(string(code), "@va_end(") {
			t.Errorf("%s: calls a macro of C as a function", target.triple)
		}
	}
}
