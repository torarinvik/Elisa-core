package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A struct whose array the function returns is passed by reference without an explicit `&`, and
// what the callee grows must live in the storage of the result: the rows are read after other
// calls reused the memory of their own regions.
func TestRunCLIReturnedStructPassedByReference(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	std, err := filepath.Abs(filepath.Join(repoRootFromMainTest(t), "compiler", "runtime", "elisacore_std", "elisacore_runtime.elisa"))
	if err != nil {
		t.Fatalf("resolve std runtime path: %v", err)
	}
	src := "include \"" + std + "\"\n" + `struct Rows:
    items: mutable darray[i64]

struct Outer:
    rows: mutable Rows

def grow(value: i64, rows: mutable Rows&) -> bool can[Memory.Allocate, Abort.Panic]:
    rows.items.push(value)
    true

def made() -> Rows:
    Rows{items: []}

def returned_field(count: i64) -> darray[i64] can[Memory.Allocate, Abort.Panic]:
    rows: mutable Rows = made()
    for value in 0..<count |rows|:
        continue if not grow(value, rows)
    rows.items

def returned_struct(count: i64) -> Rows can[Memory.Allocate, Abort.Panic]:
    rows: mutable Rows = made()
    for value in 0..<count |rows|:
        _ = grow(value, rows)
    rows

def returned_nested(count: i64) -> darray[i64] can[Memory.Allocate, Abort.Panic]:
    outer: mutable Outer = Outer{rows: made()}
    for value in 0..<count |outer|:
        _ = grow(value, outer.rows)
    outer.rows.items

def returned_beside_own_rows(count: i64) -> darray[i64] can[Memory.Allocate, Abort.Panic]:
    own: mutable Rows = Rows{items: []}
    rows: mutable Rows = made()
    for value in 0..<count |own, rows|:
        _ = grow(value * 3, own)
        _ = grow(value, rows)
    panic("the own rows are wrong") if own.items[1] != 3
    rows.items

def own_rows_alone(count: i64) -> i64 can[Memory.Allocate, Abort.Panic]:
    rows: mutable Rows = made()
    for value in 0..<count |rows|:
        _ = grow(value, rows)
    rows.items[count.usize() - 1]

def reused() -> i64 can[Memory.Allocate, Abort.Panic]:
    rows: mutable darray[i64] = []
    for index in 0..<4000 |rows|:
        rows.push(77)
    rows[0]

def holds(rows: darray[i64]) -> bool can[Abort.Panic]:
    for index, value in rows.enumerate():
        return false if value != index.i64()
    rows.count == 200

@test
def grown_rows_outlive_the_call() -> void:
    can Memory.Allocate, Abort.Panic:
        field: darray[i64] = returned_field(200)
        whole: Rows = returned_struct(200)
        nested: darray[i64] = returned_nested(200)
        beside: darray[i64] = returned_beside_own_rows(200)
        panic("the local rows are wrong") if own_rows_alone(50) != 49
        _ = reused()
        panic("the field's rows were freed") if not holds(field)
        panic("the struct's rows were freed") if not holds(whole.items)
        panic("the rows beside others were freed") if not holds(beside)
        panic("the nested rows were freed") if not holds(nested)
`
	path := filepath.Join(t.TempDir(), "returned_struct_reference.elisa")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	var stdout, stderr bytes.Buffer
	if code := runCLI([]string{"-emit", "test", path}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "passed=1") {
		t.Fatalf("exit %d, stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
}
