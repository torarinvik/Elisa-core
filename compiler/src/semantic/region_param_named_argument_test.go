//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A caller that forwards its container parameter through a named argument threads its
// region to the parameter the name binds, the same as the positional spelling.
func TestNamedArgumentForwardsContainerRegion(t *testing.T) {
	for _, call := range []string{"grow_named(xs: xs, note: 99)", "grow_named(99, xs)", "grow_named(note: 99, xs: xs)"} {
		source := `def grow_named(note: i64, xs: mutable darray[i64]&) -> i64:
    can Memory.Allocate, Abort.Panic:
        xs.push(note)
    return 1

def forward(xs: mutable darray[i64]&) -> i64:
    return ` + call + `

def main() -> i64 can[Memory.Allocate, Abort.Panic]:
    region scratch(4096):
        values: mutable darray[i64] @scratch = []
        return forward(values) - 1
`
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "named_argument_forwarding.elisa", source)
		if errs := result.Errors(); len(errs) != 0 {
			t.Fatalf("%s must be allowed, got: %s", call, strings.Join(errs, "\n"))
		}
	}
}
