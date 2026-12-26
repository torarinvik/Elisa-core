package semantic

import (
	"strings"
	"testing"
)

// A reference whose region the function names supplies it for a new container. One whose region is
// only inferred supplies none, so the container needs a typed local or a region of its own.
func TestRegionThatAReferenceSuppliesForAStoredLiteral(t *testing.T) {
	const program = `struct Table:
    names: mutable darray[u32] = []

def record[@r](table: mutable Table& @r) -> void can[Memory.Allocate, Abort.Panic]:
    table.names <- VALUE
`
	const refused = "has no region to allocate in"
	for _, value := range []string{"[1, 2]", "[value * 2 for value in 0..<4]"} {
		named := strings.Replace(program, "VALUE", value, 1)
		if errors := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "named.elisa", named, AnalyzeOptions{}).Errors(); len(errors) != 0 {
			t.Errorf("%s in a named region: %v", value, errors)
		}
		unnamed := strings.NewReplacer("[@r]", "", " @r)", ")").Replace(named)
		errors := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "unnamed.elisa", unnamed, AnalyzeOptions{}).Errors()
		if !strings.Contains(strings.Join(errors, "\n"), refused) {
			t.Errorf("%s without a named region: got %v, want %q", value, errors, refused)
		}
	}
}
