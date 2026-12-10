//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A scalar copied out of a region reference holds no address, so destroying the region
// leaves it usable; the reference itself is invalidated.
func TestScalarCopyOfRegionReferenceSurvivesDestroy(t *testing.T) {
	source := `def main() -> i64:
    region scratch(1024)
    seed: i64& @scratch = new[scratch] 41
    copied: i64 = seed
    destroy scratch
    return copied
`
	result := analyzeFunctionAnalysisTestSource(t, "scalar_copy_survives_destroy.elisa", source)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("must be allowed, got: %s", strings.Join(errs, "\n"))
	}
}

// A duplicate region declaration is rejected once; it owns nothing, so no
// "must be consumed" follows from it.
func TestDuplicateRegionDeclarationHasNoFollowOn(t *testing.T) {
	source := `def main() -> i64:
    region scratch(1024)
    region scratch(1024)
    seed: i64& @scratch = new[scratch] 41
    copied: i64 = seed
    destroy scratch
    return copied
`
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "duplicate_region_declaration.elisa", source)
	errs := result.Errors()
	if len(errs) != 1 || !strings.Contains(errs[0], `duplicate local "scratch" (already defined as region)`) {
		t.Fatalf("want only the duplicate declaration rejected, got: %s", strings.Join(errs, "\n"))
	}
}
