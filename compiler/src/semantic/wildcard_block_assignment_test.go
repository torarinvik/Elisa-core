//go:build cgo

package semantic

import "testing"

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
