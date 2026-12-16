package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Each kept_* function gives its result the program region but takes the rows from a function that
// allocates them in the region its caller passes. The rows must still be there after the function
// returned and other calls reused the memory of their own regions: accepting the program alone
// proves nothing.
func TestRunCLIProgramRegionResultOfAllocatingCall(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	std, err := filepath.Abs(filepath.Join(repoRootFromMainTest(t), "compiler", "runtime", "elisacore_std", "elisacore_runtime.elisa"))
	if err != nil {
		t.Fatalf("resolve std runtime path: %v", err)
	}
	src := "include \"" + std + "\"\n" + `global region source

struct Row:
    value: i64
    other: i64

def made(rows: darray[Row]) -> darray[Row]:
    can Abort.Panic, Memory.Allocate:
        result: mutable darray[Row] = []
        for row in rows |result|:
            result.push(row)
        return result

struct Holder:
    rows: mutable darray[Row]

struct Table:
    rows: mutable darray[Row] @source

def maybe(rows: darray[Row]) -> darray[Row]?:
    can Abort.Panic, Memory.Allocate:
        return made(rows) if rows.count > 0 else null

def held(rows: darray[Row]) -> Holder:
    can Abort.Panic, Memory.Allocate:
        return Holder{rows: made(rows)}

def counted(rows: darray[Row]) -> (rows: darray[Row], count: i64):
    can Abort.Panic, Memory.Allocate:
        return (made(rows), rows.count.i64())

def kept_local(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        result: darray[Row] @source = made(rows)
        return result

def kept_returned(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        return made(rows)

def kept_method(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        return rows.made()

def kept_conditional(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        return made(rows) if rows.count > 3 else []

def kept_optional(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        return get maybe(rows) else made(rows)

def kept_matched(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        return match rows.count:
            0: made(rows)
            _: made(rows)

def kept_block(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        result: darray[Row] @source =
            step: i64 = 1
            made(rows) if step == 1 else rows.made()
        return result

def kept_field(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        return held(rows).rows

def kept_tuple_field(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        return counted(rows).rows

def kept_stored(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        table: mutable Table = Table{rows: []}
        table.rows <- made(rows)
        return table.rows

def kept_stored_optional(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        table: mutable Table = Table{rows: []}
        table.rows <- get maybe(rows) else made(rows)
        return table.rows

def noise(seed: i64) -> i64:
    can Abort.Panic, Memory.Allocate:
        values: mutable darray[i64] = []
        for index in 0..<4000 |values|:
            values.push(seed + index.i64())
        return values[17]

def total(rows: darray[Row] @source) -> i64:
    can Abort.Panic:
        for row in rows |sum: mutable i64 = 0| -> sum:
            sum <- sum + row.value

def sample() -> darray[Row]:
    can Abort.Panic, Memory.Allocate:
        return [Row{value: index.i64(), other: 7} for index in 0..<100]

@test
def local_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_local(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_local(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034

@test
def returned_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_returned(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_returned(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034

@test
def method_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_method(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_method(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034

@test
def conditional_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_conditional(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_conditional(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034

@test
def optional_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_optional(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_optional(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034

@test
def matched_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_matched(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_matched(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034

@test
def block_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_block(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_block(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034

@test
def field_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_field(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_field(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034

@test
def tuple_field_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_tuple_field(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_tuple_field(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034

@test
def stored_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_stored(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_stored(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034

@test
def stored_optional_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        first: darray[Row] @source = kept_stored_optional(sample())
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept_stored_optional(sample())
        reused_again: i64 = noise(2000000)
        panic("the kept rows were freed") if total(first) != 4950 or total(second) != 4950
        panic("the later calls answered wrongly") if reused + reused_again != 3000034
`
	path := filepath.Join(t.TempDir(), "program_region_call_result.elisa")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	var stdout, stderr bytes.Buffer
	if code := runCLI([]string{"-emit", "test", path}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "passed=11") {
		t.Fatalf("exit %d, stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
}
