package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// kept declares its result in the program region but takes the rows from made, which allocates
// them in the region its caller passes. The rows must still be there after kept returned and
// other calls reused the memory of their own regions: accepting the program alone proves nothing.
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

def kept(rows: darray[Row]) -> darray[Row] @source:
    can Abort.Panic, Memory.Allocate:
        result: darray[Row] @source = made(rows)
        return result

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

@test
def kept_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        rows: mutable darray[Row] = []
        for index in 0..<100 |rows|:
            rows.push(Row{value: index.i64(), other: 7})
        first: darray[Row] @source = kept(rows)
        reused: i64 = noise(1000000)
        second: darray[Row] @source = kept(rows)
        reused_again: i64 = noise(2000000)
        if total(first) != 4950 or total(second) != 4950:
            panic("the kept rows were freed")
        if reused + reused_again != 3000034:
            panic("the later calls answered wrongly")
`
	path := filepath.Join(t.TempDir(), "program_region_call_result.elisa")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	var stdout, stderr bytes.Buffer
	if code := runCLI([]string{"-emit", "test", path}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "passed=1") {
		t.Fatalf("exit %d, stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
}
