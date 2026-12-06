package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// End-to-end region inference: a function body with region-less allocations gets a
// synthesized auto region that owns every allocation and is freed (O(1)) at scope exit
// (docs/68; `in auto:` was hard-removed in favor of this default). A darray grown to
// 1000 elements holds correct data and the program runs clean — no explicit region
// declaration, block, or `@r` annotation needed.
func TestRunCLIInferredRegionSynthesizesScopedRegion(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	fixtureDir := t.TempDir()
	fixturePath := filepath.Join(fixtureDir, "inferred_region_runtime_fixture.elisa")
	src := `@test
def inferred_region_runtime_test() -> void:
    can Abort.Panic, Memory.Allocate:
        xs: mutable darray[i64] = []
        for i in 0..<1000:
            xs.push(i.i64())
        if xs[0] != 0 or xs[999] != 999:
            panic("auto region: data wrong")
        if xs.count != 1000:
            panic("auto region: count wrong")
`
	if err := os.WriteFile(fixturePath, []byte(src), 0o644); err != nil {
		t.Fatalf("failed to write inferred-region fixture: %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := runCLI([]string{"-emit", "test", fixturePath}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("expected inferred-region runtime test to succeed, stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	if strings.Contains(stderr.String(), "error") {
		t.Fatalf("unexpected error on stderr:\n%s", stderr.String())
	}
	for _, check := range []string{
		"[       OK ] inferred_region_runtime_test",
		"passed=1",
	} {
		if !strings.Contains(stdout.String(), check) {
			t.Fatalf("expected inferred-region output to contain %q, got:\n%s", check, stdout.String())
		}
	}
}

// A container allocated in a callee, stored into a struct FIELD, and returned with the struct
// must outlive the call: the callee has to thread the caller's region (`__region_auto`) rather
// than allocate into a per-call arena it frees before `ret`.
//
// This is a runtime test because the failure was silent. The classifier recorded a local as
// region-backed only when the assignment target was a bare ident, so `board.cells <- zeros(n)`
// left `board` unclassified; `board_new` got a local `__auto_*` region, called `arena_free` on
// it, and returned a struct whose buffer pointer aimed into the freed arena. It compiled with no
// diagnostic, `.count` read back fine (the header is copied by value), and only element reads
// segfaulted. The struct-literal spelling of the same function was already classified correctly,
// so the two spellings disagreed — which is what made it a bug and not a policy choice.
func TestRunCLIStructFieldAssignedContainerSurvivesReturn(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	fixtureDir := t.TempDir()
	fixturePath := filepath.Join(fixtureDir, "struct_field_escape_fixture.elisa")
	src := `struct Board:
    cells: mutable darray[i64]

def zeros(n: i64) -> darray[i64]:
    can Memory.Allocate, Abort.Panic:
        out: mutable darray[i64] = []
        for _i in 0..<n:
            out.push(0)
        return out

# A zeroed struct plus field assignment, NOT a struct literal: the shape that used to dangle.
def board_new(n: i64) -> Board:
    can Memory.Allocate, Abort.Panic:
        board: mutable Board = zeroed
        board.cells <- zeros(n)
        return board

@test
def struct_field_escape_test() -> void:
    can Abort.Panic, Memory.Allocate:
        b: mutable Board = board_new(64)
        if b.cells.count != 64:
            panic("field-assigned container: count wrong")
        # The read that segfaulted: the buffer, not the by-value header.
        b.cells[7] <- 9
        b.cells[63] <- 5
        if b.cells[7] != 9 or b.cells[63] != 5 or b.cells[0] != 0:
            panic("field-assigned container: data wrong")
`
	if err := os.WriteFile(fixturePath, []byte(src), 0o644); err != nil {
		t.Fatalf("failed to write struct-field-escape fixture: %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := runCLI([]string{"-emit", "test", fixturePath}, &stdout, &stderr); exitCode != 0 {
		t.Fatalf("expected struct-field-escape runtime test to succeed, stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	for _, check := range []string{"[       OK ] struct_field_escape_test", "passed=1"} {
		if !strings.Contains(stdout.String(), check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, stdout.String())
		}
	}
}

// A by-value darray parameter that the function grows and then returns (the build-and-return
// idiom `def add(xs: mutable darray[T]) -> darray[T]`) must grow into the CALLER's region. The
// inference gives the parameter and the return one region parameter, the form a user could write
// as `[@r](xs: mutable darray[T] @r) -> darray[T] @r`.
//
// Both spellings used to go wrong. With a body-local container (`scratch`), the body was wrapped
// in a synthesized `__auto_*` region, the push grew the parameter there, and that region was freed
// on return: the third call's `any` scan read freed storage and a duplicate key was pushed again
// (count 3, not 2). Without one, the push was rejected with "darray push has no region to grow
// into" although the idiom is legal.
const byValueGrownReturnBody = `
struct Pair:
    input: u64
    frozen: u64

def add_with_scratch(entries: mutable darray[Pair], key: u64) -> darray[Pair] can[Abort.Panic, Memory.Allocate]:
    return entries if any entry in entries where entry.input == key
    scratch: mutable darray[u8] = []
    scratch.push(1)
    entries.push(Pair{input: key, frozen: key * 10 + scratch.count.u64() - 1})
    entries

def add_plain(entries: mutable darray[Pair], key: u64) -> darray[Pair] can[Abort.Panic, Memory.Allocate]:
    return entries if any entry in entries where entry.input == key
    entries.push(Pair{input: key, frozen: key * 10})
    entries

# Forwards its own by-value parameter to a grower, so it needs the region too.
def add_pair(entries: mutable darray[Pair], key: u64) -> darray[Pair] can[Abort.Panic, Memory.Allocate]:
    entries <- add_with_scratch(entries, key)
    entries <- add_plain(entries, key + 1)
    entries

# Returns what its grower returns, without binding it first: the call's result lives in the
# region of the container passed in, so this function returns in that region too.
def add_forwarded(entries: mutable darray[Pair], key: u64) -> darray[Pair] can[Abort.Panic, Memory.Allocate]:
    if key == 0:
        return entries
    add_with_scratch(entries, key)

def frozen_sum(entries: darray[Pair]) -> u64:
    total: mutable u64 = 0
    for entry in entries |total|:
        total <- total + entry.frozen
    total

@test
def by_value_grown_return_with_scratch() -> void:
    can Abort.Panic, Memory.Allocate:
        entries: mutable darray[Pair] = []
        for key in [3.u64(), 5.u64(), 3.u64(), 7.u64(), 5.u64()] |entries|:
            entries <- add_with_scratch(entries, key)
        if entries.count != 3 or frozen_sum(entries) != 150:
            panic("by-value grown return with scratch: entries lost or duplicated")

@test
def by_value_grown_return_plain() -> void:
    can Abort.Panic, Memory.Allocate:
        entries: mutable darray[Pair] = []
        for key in [3.u64(), 5.u64(), 3.u64(), 7.u64(), 5.u64()] |entries|:
            entries <- add_plain(entries, key)
        if entries.count != 3 or frozen_sum(entries) != 150:
            panic("by-value grown return: entries lost or duplicated")

@test
def by_value_grown_return_forwarded() -> void:
    can Abort.Panic, Memory.Allocate:
        entries: mutable darray[Pair] = []
        for key in [3.u64(), 5.u64(), 3.u64()] |entries|:
            entries <- add_pair(entries, key)
        if entries.count != 4 or frozen_sum(entries) != 3 * 10 + 4 * 10 + 5 * 10 + 6 * 10:
            panic("forwarded by-value grown return: entries lost or duplicated")

@test
def by_value_grown_return_returned_call() -> void:
    can Abort.Panic, Memory.Allocate:
        entries: mutable darray[Pair] = []
        for key in [3.u64(), 0.u64(), 5.u64(), 3.u64(), 7.u64()] |entries|:
            entries <- add_forwarded(entries, key)
        if entries.count != 3 or frozen_sum(entries) != 150:
            panic("returned forwarded call: entries lost or duplicated")
`

func TestRunCLIByValueGrownReturnGrowsInCallerRegion(t *testing.T) {
	t.Setenv("ASAN_OPTIONS", "detect_leaks=0:abort_on_error=1")
	exit, stdout, stderr := runStressProgram(t, "by_value_grown_return", byValueGrownReturnBody, "-link", "-fsanitize=address")
	if strings.Contains(stderr, "clang not available") {
		t.Skip("clang not available")
	}
	assertAllPassed(t, exit, stdout, stderr, "by_value_grown_return_with_scratch", "by_value_grown_return_plain", "by_value_grown_return_forwarded", "by_value_grown_return_returned_call")
}
