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

// An operator on an invalid operand, and a const whose initializer is invalid, report
// only the error that made the operand invalid.
func TestInvalidOperandHasNoOperatorOrConstFollowOn(t *testing.T) {
	source := `const GREETING: sview = "hello"
const SIZE: usize = GREETING.length + 1

def main() -> i64:
    return SIZE.i64()
`
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "invalid_operand.elisa", source)
	errs := result.Errors()
	if len(errs) != 1 || !strings.Contains(errs[0], `has no field "length"`) {
		t.Fatalf("want only the field error reported, got: %s", strings.Join(errs, "\n"))
	}
}

// An operator on a valid operand of the wrong type still reports its own error.
func TestNonNumericOperandStillReportsOperatorError(t *testing.T) {
	source := `def main() -> i64:
    flag: bool = true
    return flag + 1
`
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "non_numeric_operand.elisa", source)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "operator requires numeric operands") {
		t.Fatalf("want the operator error, got: %s", strings.Join(result.Errors(), "\n"))
	}
}
