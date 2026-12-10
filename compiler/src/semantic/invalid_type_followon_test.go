//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// Indexing an undefined identifier reports the identifier only; the invalid type it
// leaves behind produces no second error.
func TestUndefinedIdentifierIndexHasNoInvalidFollowOn(t *testing.T) {
	source := `def main() -> i64:
    return missing_values[0]
`
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "undefined_identifier_index.elisa", source)
	errs := result.Errors()
	if len(errs) != 1 || !strings.Contains(errs[0], `undefined identifier "missing_values"`) {
		t.Fatalf("want only the undefined identifier reported, got: %s", strings.Join(errs, "\n"))
	}
	for _, err := range errs {
		if strings.Contains(err, "<invalid>") {
			t.Fatalf("diagnostic names an invalid type: %s", err)
		}
	}
}
