//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A struct a region-polymorphic call builds in a region dies with that region.
func TestRegionPolymorphicStructResultDiesWithItsRegion(t *testing.T) {
	source := `struct Learner:
    seen: mutable darray[i64]

def new_learner() -> Learner:
    Learner{seen: [1, 2]}

def count() -> i64:
    region memory(4096)
    learner: Learner = new_learner()
    destroy memory
    learner.seen.count.i64()

def main() -> i64:
    count()
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "region_poly_struct_result.elisa", source, AnalyzeOptions{})
	if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, "invalidated by destroy of region \"memory\"") {
		t.Fatalf("expected the learner to die with its region, got:\n%s", errors)
	}
}
