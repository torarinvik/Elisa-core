//go:build cgo

package backend

import (
	"strings"
	"testing"
)

// An array that grows on a stack of its own has to stay the last thing there. A row that is
// pushed onto it is therefore built in the region of the array.
func TestPushedRowIsNotBuiltOnTheStackOfItsArray(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "backend_pushed_value_owner.elisa", `
def rows(count: i64) -> usize:
    many: mutable darray[darray[i64]] = []
    for number in 0.i64()..<count |many|:
        many.push([number, number + 1])
    return many.count
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatalf("GenerateLLVMIRWithOpt returned error: %v", err)
	}
	for _, wanted := range []string{
		`darray.literal.alloc = call ptr @arena_alloc(ptr %__auto_1,`,
		`call ptr @arena_realloc(ptr %"__auto_1#1",`,
	} {
		if !strings.Contains(output, wanted) {
			t.Fatalf("expected the row and its array in different arenas, with %q, got:\n%s", wanted, output)
		}
	}
}
