//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A qualifier naming a region whose block has closed is reported as unknown, and no
// lifetime claim follows about that closed region.
func TestClosedRegionQualifierReportedOnlyAsUnknown(t *testing.T) {
	source := `def main() -> void can[Memory.Allocate, Abort.Panic]:
    region a(4096):
        pass
    region b(4096):
        values: mutable darray[i64] @a = []
        values.push(1)
`
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "closed_region_qualifier.elisa", source)
	errs := result.Errors()
	if len(errs) != 1 || !strings.Contains(errs[0], `unknown region qualifier "a"`) {
		t.Fatalf("want only the unknown qualifier reported, got: %s", strings.Join(errs, "\n"))
	}
}
