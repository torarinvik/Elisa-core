package semantic

import (
	"strings"
	"testing"
)

// `[...]` after `is` is a list of alternative tests (docs/18), not a list pattern
// (docs/122 §2.3): `subject is [value]` names a type `value` and is refused, and the
// name binds nothing, so `value` still means the parameter afterwards.
func TestIsBracketedTargetIsNotAListPattern(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "is_bracketed_target.elisa", `
def first(subject: darray[i64]) -> i64:
    if subject is [value]:
        return 1
    return 0
`)
	all := strings.Join(result.Errors(), "\n")
	if !strings.Contains(all, `unknown type "value"`) || !strings.Contains(all, "is target must be a variant, a named-state target, or a comparable value") {
		t.Fatalf("expected the bracketed name to be refused as a type, got:\n%s", all)
	}
}
