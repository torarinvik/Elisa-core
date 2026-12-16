//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// `_ =` followed by an indented block is a wildcard block assignment: the block's locals end
// with it and its last value, a value or a void call, is thrown away. It is accepted in a
// function body, in a branch and in a loop body.
func TestWildcardBlockAssignmentScopesItsLocals(t *testing.T) {
	analyzeTreeTestSource(t, "wildcard_block_assignment.elisa", `def note(value: i64) -> void:
    pass

def run(flag: bool) -> i64:
    _ =
        foo: i64 = 25
        note(foo)
    if flag:
        _ =
            bar: i64 = 2
            bar + 1
    for index in 0..<3:
        _ =
            foo: i64 = index
            note(foo)
    7
`)
}

func TestWildcardBlockWithTrailingLoop(t *testing.T) {
	analyzeTreeTestSource(t, "loop.elisa", `def run() -> i64:
    total: mutable i64 = 0
    _ = |total|
        count: i64 = 3
        for index in 0..<count:
            total <- total + index
    total
`)
}

func TestWildcardBlockRequiresCaptureForStatementTail(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "uncaptured.elisa", `def run() -> i64:
    total: mutable i64 = 0
    _ =
        count: i64 = 3
        for index in 0..<count:
            total <- total + index
    total
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "may not mutate the outer binding") {
		t.Fatalf("missing capture diagnostic: %s", all)
	}
}
