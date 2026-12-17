package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const patternRegionPrelude = `global region source

error Fault:
    Empty

struct Row:
    value: i64
    other: i64

struct Holder:
    rows: darray[Row]

enum Choice:
    Some(rows: darray[Row])
    Held(holder: Holder)
    Nothing

def made(rows: darray[Row]) -> darray[Row]:
    can Abort.Panic, Memory.Allocate:
        return [row for row in rows]

def maybe(rows: darray[Row]) -> darray[Row]?:
    can Abort.Panic, Memory.Allocate:
        return made(rows) if rows.count > 0 else null

def risky(rows: darray[Row]) -> darray[Row] error[Fault]:
    can Abort.Panic, Memory.Allocate:
        raise Fault.Empty if rows.count == 0
        return made(rows)

def chosen(rows: darray[Row]) -> Choice:
    can Abort.Panic, Memory.Allocate:
        return Choice.Some(made(rows))

def held(rows: darray[Row]) -> Choice:
    can Abort.Panic, Memory.Allocate:
        return Choice.Held(Holder{rows: made(rows)})

def noise(seed: i64) -> i64:
    can Abort.Panic, Memory.Allocate:
        values: mutable darray[i64] = []
        for index in 0..<4000 |values|:
            values.push(seed + index.i64())
        return values[17]

def sample() -> darray[Row]:
    can Abort.Panic, Memory.Allocate:
        return [Row{value: index.i64(), other: 7} for index in 0..<100]
`

// Each function takes its result from a call through a name a pattern binds, the arm of a
// catch, or a conditional. The rows must still be there after it returned and another call
// reused the memory of its own region: accepting the program alone proves nothing.
func TestRunCLIRowsTakenThroughPatternsOutliveTheCall(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	cases := []struct {
		name          string
		programRegion bool
		body          string
	}{
		{"catch_success", false, `
        return catch risky(rows):
            value: value
            Fault.Empty: rows`},
		{"catch_fault", false, `
        empty: darray[Row] = []
        return catch risky(empty):
            value: rows
            Fault.Empty: made(rows)`},
		{"catch_local", false, `
        result = catch risky(rows):
            value: value
            Fault.Empty: rows
        return result`},
		{"match_value", false, `
        return match chosen(rows):
            Choice.Some(found): found
            Choice.Held(holder): holder.rows
            Choice.Nothing: rows`},
		{"match_statement", false, `
        match held(rows):
            Choice.Some(found):
                return found
            Choice.Held(holder):
                return holder.rows
            Choice.Nothing:
                return rows`},
		{"match_optional", false, `
        match maybe(rows):
            null:
                return rows
            found:
                return found`},
		{"is_statement", false, `
        choice = chosen(rows)
        if rows.count > 0 and choice is Choice.Some(found):
            return found
        return rows`},
		{"is_conditional", false, `
        choice = chosen(rows)
        return found if choice is Choice.Some(found) else rows`},
		{"kept_catch", true, `
        return catch risky(rows):
            value: value
            Fault.Empty: made(rows)`},
		{"kept_match", true, `
        return match chosen(rows):
            Choice.Some(found): found
            Choice.Held(holder): holder.rows
            Choice.Nothing: made(rows)`},
		{"kept_arm_local", true, `
        return match rows.count:
            0: made(rows)
            _:
                inner = made(rows)
                inner`},
		{"kept_conditional_local", true, `
        result: darray[Row] @source = made(rows) if rows.count > 3 else []
        return result`},
		{"kept_beside_a_container", true, `
        counts: mutable darray[i64] = []
        counts.push(3)
        result: darray[Row] @source = made(rows)
        return result`},
	}
	std, err := filepath.Abs(filepath.Join(repoRootFromMainTest(t), "compiler", "runtime", "elisacore_std", "elisacore_runtime.elisa"))
	if err != nil {
		t.Fatalf("resolve std runtime path: %v", err)
	}
	var src strings.Builder
	fmt.Fprintf(&src, "include %q\n%s", std, patternRegionPrelude)
	for _, tc := range cases {
		region := ""
		if tc.programRegion {
			region = " @source"
		}
		fmt.Fprintf(&src, `
def %[1]s(rows: darray[Row]) -> darray[Row]%[2]s:
    can Abort.Panic, Memory.Allocate:%[3]s

@test
def %[1]s_rows_outlive_the_call() -> void:
    can Abort.Panic, Memory.Allocate:
        result = %[1]s(sample())
        reused: i64 = noise(1000000)
        total = for row in result |sum: mutable i64 = 0| -> sum:
            sum <- sum + row.value
        panic("the rows were freed") if total != 4950
        panic("the later call answered wrongly") if reused != 1000017
`, tc.name, region, tc.body)
	}
	path := filepath.Join(t.TempDir(), "pattern_region_result.elisa")
	if err := os.WriteFile(path, []byte(src.String()), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	var stdout, stderr bytes.Buffer
	if code := runCLI([]string{"-emit", "test", path}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), fmt.Sprintf("passed=%d", len(cases))) {
		t.Fatalf("exit %d, stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
}
